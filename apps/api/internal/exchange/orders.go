package exchange

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

func validateOrder(input domain.OrderRequest) error {
	if _, _, err := marketParts(input.Market); err != nil {
		return err
	}
	if input.Side != "buy" && input.Side != "sell" {
		return domain.NewError("validation", "Order side must be buy or sell")
	}
	if input.QuantityAtomic == 0 {
		return domain.NewError("validation", "Order quantity must be positive")
	}
	if len(input.ClientOrderID) < 8 || len(input.ClientOrderID) > 128 {
		return domain.NewError("validation", "Client order ID must contain 8–128 characters")
	}
	if input.TimeInForce == "" {
		input.TimeInForce = "GTC"
	}
	switch input.OrderType {
	case "market":
		if input.LimitPriceTicks != 0 || input.StopPriceTicks != 0 || input.TakeProfitTicks != 0 {
			return domain.NewError("validation", "Market orders cannot include limit, stop, or take-profit prices")
		}
	case "limit":
		if input.LimitPriceTicks == 0 {
			return domain.NewError("validation", "Limit price is required")
		}
	case "stop_limit":
		if input.LimitPriceTicks == 0 || input.StopPriceTicks == 0 {
			return domain.NewError("validation", "Stop-limit orders require stop and limit prices")
		}
	case "bracket":
		if input.LimitPriceTicks == 0 || input.StopPriceTicks == 0 || input.TakeProfitTicks == 0 {
			return domain.NewError("validation", "Bracket orders require entry, stop, and take-profit prices")
		}
	case "twap":
		if input.TWAPSlices < 2 || input.TWAPSlices > 100 || input.TWAPIntervalSeconds < 1 || input.TWAPIntervalSeconds > 86400 {
			return domain.NewError("validation", "TWAP requires 2–100 slices and an interval of 1–86400 seconds")
		}
	case "vwap", "pov", "adaptive", "basis":
		if input.TWAPSlices < 2 || input.TWAPSlices > 100 || input.TWAPIntervalSeconds < 1 || input.TWAPIntervalSeconds > 86400 {
			return domain.NewError("validation", "Execution algorithms require 2–100 slices and an interval of 1–86400 seconds")
		}
		if input.OrderType == "pov" && (input.ParticipationBPS < 1 || input.ParticipationBPS > 5000) {
			return domain.NewError("validation", "POV participation must be between 1 and 5000 basis points")
		}
		if input.OrderType == "adaptive" && (input.MaxSlippageBPS < 1 || input.MaxSlippageBPS > 1000) {
			return domain.NewError("validation", "Adaptive execution requires a slippage cap of 1–1000 basis points")
		}
	default:
		return domain.NewError("validation", "Unsupported order type")
	}
	return nil
}

func (s *Service) PlaceOrder(ctx context.Context, userID string, input domain.OrderRequest) (domain.ExchangeOrder, error) {
	if err := s.featureEnabled(ctx, "exchange.spot"); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if err := validateOrder(input); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if input.TimeInForce == "" {
		input.TimeInForce = "GTC"
	}
	hash, err := requestHash(input)
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	var existingID string
	err = s.pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE user_id=$1 AND client_order_id=$2`, userID, input.ClientOrderID).Scan(&existingID)
	if err == nil {
		return s.replayOrder(ctx, userID, existingID, hash)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ExchangeOrder{}, err
	}
	if input.OrderType == "twap" {
		return s.createTWAP(ctx, userID, input, hash)
	}
	if input.OrderType == "vwap" || input.OrderType == "pov" || input.OrderType == "adaptive" || input.OrderType == "basis" {
		if err := s.featureEnabled(ctx, "exchange.execution_algorithms"); err != nil {
			return domain.ExchangeOrder{}, err
		}
		return s.createExecutionStrategy(ctx, userID, input, hash)
	}
	if input.OrderType == "bracket" {
		if err := s.featureEnabled(ctx, "exchange.advanced"); err != nil {
			return domain.ExchangeOrder{}, err
		}
	}
	orderID := uuid.NewString()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, input.Market); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if err = ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		return domain.ExchangeOrder{}, err
	}
	base, quote, err := marketParts(input.Market)
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	reservationCurrency := quote
	reservation := input.QuantityAtomic
	if input.Side == "buy" {
		price := input.LimitPriceTicks
		if input.OrderType == "market" {
			price, err = s.executionEstimateTx(ctx, tx, input.Market, "buy")
			if err != nil {
				return domain.ExchangeOrder{}, err
			}
			price += price / 50 // explicit two-percent market reservation bound
		}
		cost, err := quoteCost(input.QuantityAtomic, price, true)
		if err != nil {
			return domain.ExchangeOrder{}, err
		}
		fee, err := feeFor(cost, defaultFeeBPS)
		if err != nil {
			return domain.ExchangeOrder{}, err
		}
		reservation, err = safeAdd(cost, fee)
		if err != nil {
			return domain.ExchangeOrder{}, err
		}
	} else {
		reservationCurrency = base
	}
	if err = s.reserveTx(ctx, tx, userID, reservationCurrency, "order:"+orderID, reservation); err != nil {
		return domain.ExchangeOrder{}, err
	}
	status := "open"
	if input.OrderType == "stop_limit" {
		status = "pending_trigger"
	}
	var expires any
	if input.TimeInForce == "GTD" {
		expires = time.Now().UTC().Add(24 * time.Hour)
	}
	_, err = tx.Exec(ctx, `INSERT INTO exchange_orders(id,user_id,market,side,order_type,status,quantity_atomic,remaining_atomic,
		limit_price_ticks,stop_price_ticks,take_profit_ticks,time_in_force,reserved_minor,reserved_currency,client_order_id,request_hash,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, orderID, userID, input.Market, input.Side,
		input.OrderType, status, uintString(input.QuantityAtomic), uintString(input.LimitPriceTicks), uintString(input.StopPriceTicks),
		uintString(input.TakeProfitTicks), input.TimeInForce, uintString(reservation), reservationCurrency, input.ClientOrderID, hash, expires)
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			var existingID string
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE user_id=$1 AND client_order_id=$2`, userID, input.ClientOrderID).Scan(&existingID); lookupErr != nil {
				return domain.ExchangeOrder{}, err
			}
			return s.replayOrder(ctx, userID, existingID, hash)
		}
		return domain.ExchangeOrder{}, err
	}
	if err = insertOrderEvent(ctx, tx, orderID, "accepted", map[string]any{"reserved": uintString(reservation), "currency": reservationCurrency, "providerMode": s.mode}); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if status == "open" {
		if err = s.matchOrderTx(ctx, tx, orderID); err != nil {
			return domain.ExchangeOrder{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.ExchangeOrder{}, err
	}
	return s.orderByID(ctx, userID, orderID)
}

func (s *Service) replayOrder(ctx context.Context, userID, orderID, hash string) (domain.ExchangeOrder, error) {
	var storedHash string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM exchange_orders WHERE id=$1 AND user_id=$2`, orderID, userID).Scan(&storedHash); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if storedHash != hash {
		return domain.ExchangeOrder{}, domain.NewError("idempotency_conflict", "Client order ID was used with different instructions")
	}
	return s.orderByID(ctx, userID, orderID)
}

func (s *Service) executionEstimateTx(ctx context.Context, tx pgx.Tx, market, side string) (uint64, error) {
	column := "best_ask_ticks"
	if side == "sell" {
		column = "best_bid_ticks"
	}
	var text string
	err := tx.QueryRow(ctx, `SELECT `+column+`::text FROM market_ticks WHERE market=$1 FOR UPDATE`, market).Scan(&text)
	if err != nil {
		return 0, err
	}
	price, err := strconvParseUint(text)
	if err != nil || price == 0 {
		if err := tx.QueryRow(ctx, `SELECT price_ticks::text FROM market_ticks WHERE market=$1`, market).Scan(&text); err != nil {
			return 0, err
		}
		price, err = strconvParseUint(text)
	}
	if err != nil || price == 0 {
		return 0, domain.NewError("insufficient_liquidity", "No executable reference price is available")
	}
	return price, nil
}

func (s *Service) matchOrderTx(ctx context.Context, tx pgx.Tx, orderID string) error {
	var market, side, orderType, tif, status string
	var remaining, limit uint64
	var remainingText, limitText string
	if err := tx.QueryRow(ctx, `SELECT market,side,order_type,time_in_force,status,remaining_atomic::text,limit_price_ticks::text
		FROM exchange_orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&market, &side, &orderType, &tif, &status, &remainingText, &limitText); err != nil {
		return err
	}
	if status != "open" && status != "partially_filled" {
		return nil
	}
	remaining, _ = strconvParseUint(remainingText)
	limit, _ = strconvParseUint(limitText)
	for remaining > 0 {
		opposite := "sell"
		operator := "<="
		orderDirection := "ASC"
		if side == "sell" {
			opposite = "buy"
			operator = ">="
			orderDirection = "DESC"
		}
		priceClause := ""
		args := []any{market, opposite, userIDFromOrder(ctx, tx, orderID)}
		if limit > 0 {
			priceClause = "AND limit_price_ticks " + operator + " $4"
			args = append(args, uintString(limit))
		}
		var restingID, restingPriceText, restingRemainingText string
		err := tx.QueryRow(ctx, `SELECT id,limit_price_ticks::text,remaining_atomic::text FROM exchange_orders
			WHERE market=$1 AND side=$2 AND user_id<>$3 AND status IN ('open','partially_filled')
			AND order_type IN ('limit','stop_limit','bracket') `+priceClause+`
			ORDER BY limit_price_ticks `+orderDirection+`,created_at,id FOR UPDATE LIMIT 1`, args...).Scan(&restingID, &restingPriceText, &restingRemainingText)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		price, _ := strconvParseUint(restingPriceText)
		restingRemaining, _ := strconvParseUint(restingRemainingText)
		quantity := remaining
		if restingRemaining < quantity {
			quantity = restingRemaining
		}
		if err := s.settleTradeTx(ctx, tx, orderID, restingID, price, quantity); err != nil {
			return err
		}
		remaining -= quantity
	}
	if tif == "FOK" && remaining > 0 {
		return domain.NewError("insufficient_liquidity", "Fill-or-kill order could not execute in full")
	}
	if remaining > 0 && (orderType == "market" || tif == "IOC") {
		var userID, currency string
		var reservedText string
		if err := tx.QueryRow(ctx, `SELECT user_id,reserved_currency,reserved_minor::text FROM exchange_orders WHERE id=$1`, orderID).Scan(&userID, &currency, &reservedText); err != nil {
			return err
		}
		reserved, _ := strconvParseUint(reservedText)
		if err := s.releaseTx(ctx, tx, userID, currency, "ioc:"+orderID+":"+uintString(remaining), reserved); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE exchange_orders SET status='cancelled',remaining_atomic=$2,reserved_minor=0,updated_at=now() WHERE id=$1`, orderID, uintString(remaining)); err != nil {
			return err
		}
		return insertOrderEvent(ctx, tx, orderID, "liquidity_cancelled", map[string]string{"remainingAtomic": uintString(remaining)})
	}
	return s.rebalanceReservationTx(ctx, tx, orderID)
}

func userIDFromOrder(ctx context.Context, tx pgx.Tx, orderID string) string {
	var id string
	_ = tx.QueryRow(ctx, `SELECT user_id FROM exchange_orders WHERE id=$1`, orderID).Scan(&id)
	return id
}

func (s *Service) cancelOCOSiblingOnFillTx(ctx context.Context, tx pgx.Tx, filledOrderID string) error {
	var status, siblingID string
	if err := tx.QueryRow(ctx, `SELECT status,COALESCE(oco_order_id::text,'') FROM exchange_orders WHERE id=$1`, filledOrderID).Scan(&status, &siblingID); err != nil {
		return err
	}
	// OCO means the first execution of either exit cancels the other leg,
	// including a partial fill. The surviving leg keeps only its unfilled
	// reservation, preventing the sibling from selling the filled quantity.
	if (status != "filled" && status != "partially_filled") || siblingID == "" {
		return nil
	}
	var siblingStatus, userID, currency, reservedText string
	if err := tx.QueryRow(ctx, `SELECT status,user_id,reserved_currency,reserved_minor::text FROM exchange_orders WHERE id=$1 FOR UPDATE`, siblingID).
		Scan(&siblingStatus, &userID, &currency, &reservedText); err != nil {
		return err
	}
	if siblingStatus != "open" && siblingStatus != "partially_filled" && siblingStatus != "pending_trigger" {
		return nil
	}
	reserved, _ := strconvParseUint(reservedText)
	if reserved > 0 {
		if err := s.releaseTx(ctx, tx, userID, currency, "oco-fill:"+filledOrderID, reserved); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE exchange_orders SET status='cancelled',remaining_atomic=0,reserved_minor=0,updated_at=now() WHERE id=$1`, siblingID); err != nil {
		return err
	}
	return insertOrderEvent(ctx, tx, siblingID, "oco_sibling_cancelled", map[string]string{"filledOrderId": filledOrderID})
}

func (s *Service) settleTradeTx(ctx context.Context, tx pgx.Tx, takerID, restingID string, price, quantity uint64) error {
	var takerSide, market string
	if err := tx.QueryRow(ctx, `SELECT side,market FROM exchange_orders WHERE id=$1`, takerID).Scan(&takerSide, &market); err != nil {
		return err
	}
	buyID, sellID := takerID, restingID
	if takerSide == "sell" {
		buyID, sellID = restingID, takerID
	}
	var buyer, seller string
	if err := tx.QueryRow(ctx, `SELECT (SELECT user_id FROM exchange_orders WHERE id=$1),(SELECT user_id FROM exchange_orders WHERE id=$2)`, buyID, sellID).Scan(&buyer, &seller); err != nil {
		return err
	}
	base, quote, err := marketParts(market)
	if err != nil {
		return err
	}
	quoteMinor, err := quoteCost(quantity, price, false)
	if err != nil {
		return err
	}
	buyerFee, err := feeFor(quoteMinor, defaultFeeBPS)
	if err != nil {
		return err
	}
	sellerFee, err := feeFor(quoteMinor, defaultFeeBPS)
	if err != nil {
		return err
	}
	tradeID := uuid.NewString()
	buyerCash, err := s.accountTx(ctx, tx, "", "exchange_suspense", quote)
	if err != nil {
		return err
	}
	sellerCash, err := s.accountTx(ctx, tx, seller, "user_cash", quote)
	if err != nil {
		return err
	}
	revenueCash, err := s.accountTx(ctx, tx, "", "revenue_fees", quote)
	if err != nil {
		return err
	}
	buyerDebit, err := safeAdd(quoteMinor, buyerFee)
	if err != nil {
		return err
	}
	sellerCredit := quoteMinor - sellerFee
	if sellerCredit == 0 {
		return domain.NewError("fee_exhaustion", "Trade value is exhausted by fees")
	}
	totalFee, err := safeAdd(buyerFee, sellerFee)
	if err != nil {
		return err
	}
	if err = s.postTx(ctx, tx, "trade:"+tradeID+":USD", "exchange:trade:"+tradeID+":USD", "exchange_trade_cash",
		ledger.Entry{AccountID: buyerCash, Direction: "debit", AmountMinor: uintString(buyerDebit)},
		ledger.Entry{AccountID: sellerCash, Direction: "credit", AmountMinor: uintString(sellerCredit)},
		ledger.Entry{AccountID: revenueCash, Direction: "credit", AmountMinor: uintString(totalFee)}); err != nil {
		return err
	}
	sellerSuspense, err := s.accountTx(ctx, tx, "", "exchange_suspense", base)
	if err != nil {
		return err
	}
	buyerAsset, err := s.accountTx(ctx, tx, buyer, "user_crypto", base)
	if err != nil {
		return err
	}
	if err = s.postTx(ctx, tx, "trade:"+tradeID+":"+base, "exchange:trade:"+tradeID+":"+base, "exchange_trade_asset",
		ledger.Entry{AccountID: sellerSuspense, Direction: "credit", AmountMinor: uintString(quantity)},
		ledger.Entry{AccountID: buyerAsset, Direction: "debit", AmountMinor: uintString(quantity)}); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO exchange_trades(id,market,buy_order_id,sell_order_id,buyer_id,seller_id,price_ticks,quantity_atomic,quote_minor,buyer_fee_minor,seller_fee_minor,provider_mode)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, tradeID, market, buyID, sellID, buyer, seller,
		uintString(price), uintString(quantity), uintString(quoteMinor), uintString(buyerFee), uintString(sellerFee), s.mode); err != nil {
		return err
	}
	for _, item := range []struct {
		id, user, side string
		fee            uint64
	}{{buyID, buyer, "buy", buyerFee}, {sellID, seller, "sell", sellerFee}} {
		var reservedText string
		if err := tx.QueryRow(ctx, `UPDATE exchange_orders SET remaining_atomic=remaining_atomic-$2,
			filled_quote_minor=filled_quote_minor+$3,reserved_minor=GREATEST(reserved_minor-$4,0),updated_at=now()
			WHERE id=$1 RETURNING reserved_minor::text`, item.id, uintString(quantity), uintString(quoteMinor), uintString(func() uint64 {
			if item.side == "buy" {
				value, _ := safeAdd(quoteMinor, item.fee)
				return value
			}
			return quantity
		}())).Scan(&reservedText); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE exchange_orders SET status=CASE WHEN remaining_atomic=0 THEN 'filled' ELSE 'partially_filled' END WHERE id=$1`, item.id); err != nil {
			return err
		}
		if err := insertOrderEvent(ctx, tx, item.id, "fill", map[string]any{"tradeId": tradeID, "quantityAtomic": uintString(quantity), "priceTicks": uintString(price)}); err != nil {
			return err
		}
		if err := s.cancelOCOSiblingOnFillTx(ctx, tx, item.id); err != nil {
			return err
		}
	}
	if err = s.createBracketChildrenTx(ctx, tx, buyID); err != nil {
		return err
	}
	if err = s.createBracketChildrenTx(ctx, tx, sellID); err != nil {
		return err
	}
	return nil
}

func (s *Service) rebalanceReservationTx(ctx context.Context, tx pgx.Tx, orderID string) error {
	var userID, side, orderType, status, currency string
	var remainingText, limitText, reservedText string
	if err := tx.QueryRow(ctx, `SELECT user_id,side,order_type,status,reserved_currency,remaining_atomic::text,limit_price_ticks::text,reserved_minor::text
		FROM exchange_orders WHERE id=$1`, orderID).Scan(&userID, &side, &orderType, &status, &currency, &remainingText, &limitText, &reservedText); err != nil {
		return err
	}
	remaining, _ := strconvParseUint(remainingText)
	limit, _ := strconvParseUint(limitText)
	reserved, _ := strconvParseUint(reservedText)
	required := remaining
	if side == "buy" {
		if status == "filled" || status == "cancelled" {
			required = 0
		} else {
			cost, err := quoteCost(remaining, limit, true)
			if err != nil {
				return err
			}
			fee, err := feeFor(cost, defaultFeeBPS)
			if err != nil {
				return err
			}
			required, err = safeAdd(cost, fee)
			if err != nil {
				return err
			}
		}
	}
	if side == "sell" && (status == "filled" || status == "cancelled") {
		required = 0
	}
	if reserved < required {
		return fmt.Errorf("order %s reservation invariant: reserved %d required %d", orderID, reserved, required)
	}
	excess := reserved - required
	if excess > 0 {
		if err := s.releaseTx(ctx, tx, userID, currency, "rebalance:"+orderID+":"+uintString(required), excess); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE exchange_orders SET reserved_minor=$2,updated_at=now() WHERE id=$1`, orderID, uintString(required))
	return err
}

func (s *Service) Trades(ctx context.Context, userID, market string) ([]domain.Trade, error) {
	return s.trades(ctx, s.pool, userID, market)
}

func (s *Service) trades(ctx context.Context, query exchangeQuerier, userID, market string) ([]domain.Trade, error) {
	rows, err := query.Query(ctx, `SELECT id,market,buy_order_id,sell_order_id,price_ticks::text,quantity_atomic::text,quote_minor::text,
		buyer_fee_minor::text,seller_fee_minor::text,provider_mode,created_at FROM exchange_trades
		WHERE ($1='' OR market=$1) AND ($2='' OR buyer_id::text=$2 OR seller_id::text=$2) ORDER BY created_at DESC LIMIT 200`, market, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.Trade{}
	for rows.Next() {
		var item domain.Trade
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Market, &item.BuyOrderID, &item.SellOrderID, &item.PriceTicks,
			&item.QuantityAtomic, &item.QuoteMinor, &item.BuyerFeeMinor, &item.SellerFeeMinor, &item.ProviderMode, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}
