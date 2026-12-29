package exchange

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) createTWAP(ctx context.Context, userID string, input domain.OrderRequest, hash string) (domain.ExchangeOrder, error) {
	if err := s.featureEnabled(ctx, "exchange.advanced"); err != nil {
		return domain.ExchangeOrder{}, err
	}
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO exchange_orders(id,user_id,market,side,order_type,status,quantity_atomic,remaining_atomic,
		time_in_force,client_order_id,request_hash,twap_slices,twap_interval_seconds,next_run_at)
		VALUES($1,$2,$3,$4,'twap','open',$5,$5,'GTC',$6,$7,$8,$9,now())`, id, userID, input.Market, input.Side,
		uintString(input.QuantityAtomic), input.ClientOrderID, hash, input.TWAPSlices, input.TWAPIntervalSeconds)
	if err != nil {
		if isUniqueViolation(err) {
			var existingID string
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE user_id=$1 AND client_order_id=$2`, userID, input.ClientOrderID).Scan(&existingID); lookupErr != nil {
				return domain.ExchangeOrder{}, err
			}
			return s.replayOrder(ctx, userID, existingID, hash)
		}
		return domain.ExchangeOrder{}, err
	}
	if err := s.executeTWAPSlice(ctx, id); err != nil {
		return domain.ExchangeOrder{}, err
	}
	return s.orderByID(ctx, userID, id)
}

func (s *Service) executeTWAPSlice(ctx context.Context, parentID string) error {
	var userID, market, side, clientID, status string
	var totalText, remainingText string
	var slices, interval int
	if err := s.pool.QueryRow(ctx, `SELECT user_id,market,side,client_order_id,status,quantity_atomic::text,remaining_atomic::text,twap_slices,twap_interval_seconds
		FROM exchange_orders WHERE id=$1 AND order_type='twap' FOR UPDATE`, parentID).Scan(&userID, &market, &side, &clientID, &status, &totalText, &remainingText, &slices, &interval); err != nil {
		return err
	}
	if status != "open" && status != "partially_filled" {
		return nil
	}
	total, _ := strconvParseUint(totalText)
	remaining, _ := strconvParseUint(remainingText)
	executed := total - remaining
	base := total / uint64(slices)
	quantity := base
	if quantity == 0 {
		quantity = 1
	}
	if quantity > remaining {
		quantity = remaining
	}
	sliceNumber := executed + 1
	if base > 0 {
		sliceNumber = executed/base + 1
	}
	childInput := domain.OrderRequest{Market: market, Side: side, OrderType: "market", QuantityAtomic: quantity,
		TimeInForce: "IOC", ClientOrderID: clientID + fmt.Sprintf(":slice:%d:%s", sliceNumber, uuid.NewString())}
	child, err := s.PlaceOrder(ctx, userID, childInput)
	if err != nil {
		return err
	}
	childRemaining, _ := strconvParseUint(child.RemainingAtomic)
	filled := quantity - childRemaining
	if filled > remaining {
		return errors.New("TWAP child fill exceeds parent remaining quantity")
	}
	remaining -= filled
	nextStatus := "partially_filled"
	var nextRun any = time.Now().UTC().Add(time.Duration(interval) * time.Second)
	if remaining == 0 {
		nextStatus = "filled"
		nextRun = nil
	}
	_, err = s.pool.Exec(ctx, `UPDATE exchange_orders SET remaining_atomic=$2,status=$3,next_run_at=$4,updated_at=now() WHERE id=$1`,
		parentID, uintString(remaining), nextStatus, nextRun)
	return err
}

func (s *Service) createBracketChildrenTx(ctx context.Context, tx pgx.Tx, parentID string) error {
	var userID, market, side, status, orderType, clientID string
	var quantityText, takeText, stopText string
	if err := tx.QueryRow(ctx, `SELECT user_id,market,side,status,order_type,client_order_id,quantity_atomic::text,take_profit_ticks::text,stop_price_ticks::text
		FROM exchange_orders WHERE id=$1`, parentID).Scan(&userID, &market, &side, &status, &orderType, &clientID, &quantityText, &takeText, &stopText); err != nil {
		return err
	}
	if orderType != "bracket" || status != "filled" {
		return nil
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM exchange_orders WHERE parent_order_id=$1`, parentID).Scan(&count); err != nil || count > 0 {
		return err
	}
	quantity, _ := strconvParseUint(quantityText)
	takePrice, _ := strconvParseUint(takeText)
	stopPrice, _ := strconvParseUint(stopText)
	childSide := "sell"
	if side == "sell" {
		childSide = "buy"
	}
	base, quote, err := marketParts(market)
	if err != nil {
		return err
	}
	for _, child := range []struct {
		kind, client string
		price        uint64
		status       string
	}{{"limit", clientID + ":take-profit", takePrice, "open"}, {"stop_limit", clientID + ":stop", stopPrice, "pending_trigger"}} {
		id := uuid.NewString()
		currency := base
		reservation := quantity
		if childSide == "buy" {
			currency = quote
			cost, err := quoteCost(quantity, child.price, true)
			if err != nil {
				return err
			}
			fee, err := feeFor(cost, defaultFeeBPS)
			if err != nil {
				return err
			}
			reservation, err = safeAdd(cost, fee)
			if err != nil {
				return err
			}
		}
		reserved := reservation
		if child.kind == "stop_limit" {
			// The take-profit sibling owns the shared reservation until this stop triggers.
			reserved = 0
		} else if err := s.reserveTx(ctx, tx, userID, currency, "bracket:"+id, reservation); err != nil {
			return err
		}
		limitPrice := child.price
		stop := uint64(0)
		if child.kind == "stop_limit" {
			stop = child.price
		}
		hash, _ := requestHash(map[string]any{"parent": parentID, "kind": child.kind, "quantity": quantityText})
		if _, err := tx.Exec(ctx, `INSERT INTO exchange_orders(id,user_id,market,side,order_type,status,quantity_atomic,remaining_atomic,
			limit_price_ticks,stop_price_ticks,time_in_force,reserved_minor,reserved_currency,client_order_id,request_hash,parent_order_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8,$9,'GTC',$10,$11,$12,$13,$14)`, id, userID, market, childSide, child.kind, child.status,
			quantityText, uintString(limitPrice), uintString(stop), uintString(reserved), currency, child.client, hash, parentID); err != nil {
			return err
		}
		if err := insertOrderEvent(ctx, tx, id, "bracket_child_accepted", map[string]string{"parentOrderId": parentID}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE exchange_orders a SET oco_order_id=b.id FROM exchange_orders b
		WHERE a.parent_order_id=$1 AND b.parent_order_id=$1 AND a.order_type='limit' AND b.order_type='stop_limit'`, parentID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE exchange_orders a SET oco_order_id=b.id FROM exchange_orders b
		WHERE a.parent_order_id=$1 AND b.parent_order_id=$1 AND a.order_type='stop_limit' AND b.order_type='limit'`, parentID)
	return err
}

func (s *Service) prepareOCOStopTx(ctx context.Context, tx pgx.Tx, orderID string) (string, error) {
	var market, side, currency, userID, siblingID, remainingText, limitText string
	if err := tx.QueryRow(ctx, `SELECT market,side,reserved_currency,user_id,COALESCE(oco_order_id::text,''),remaining_atomic::text,limit_price_ticks::text
		FROM exchange_orders WHERE id=$1 FOR UPDATE`, orderID).Scan(&market, &side, &currency, &userID, &siblingID, &remainingText, &limitText); err != nil {
		return "", err
	}
	if siblingID == "" {
		return market, nil
	}
	var siblingStatus, siblingUser, siblingCurrency, siblingReservedText string
	if err := tx.QueryRow(ctx, `SELECT status,user_id,reserved_currency,reserved_minor::text FROM exchange_orders WHERE id=$1 FOR UPDATE`, siblingID).
		Scan(&siblingStatus, &siblingUser, &siblingCurrency, &siblingReservedText); err != nil {
		return "", err
	}
	if siblingStatus == "open" || siblingStatus == "partially_filled" || siblingStatus == "pending_trigger" {
		reserved, _ := strconvParseUint(siblingReservedText)
		if reserved > 0 {
			if err := s.releaseTx(ctx, tx, siblingUser, siblingCurrency, "oco-trigger:"+orderID, reserved); err != nil {
				return "", err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE exchange_orders SET status='cancelled',remaining_atomic=0,reserved_minor=0,updated_at=now() WHERE id=$1`, siblingID); err != nil {
			return "", err
		}
		if err := insertOrderEvent(ctx, tx, siblingID, "oco_sibling_cancelled", map[string]string{"triggeredOrderId": orderID}); err != nil {
			return "", err
		}
	}
	remaining, _ := strconvParseUint(remainingText)
	required := remaining
	if side == "buy" {
		limit, _ := strconvParseUint(limitText)
		cost, err := quoteCost(remaining, limit, true)
		if err != nil {
			return "", err
		}
		fee, err := feeFor(cost, defaultFeeBPS)
		if err != nil {
			return "", err
		}
		required, err = safeAdd(cost, fee)
		if err != nil {
			return "", err
		}
	}
	if err := s.reserveTx(ctx, tx, userID, currency, "oco-stop:"+orderID, required); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE exchange_orders SET reserved_minor=$2,updated_at=now() WHERE id=$1`, orderID, uintString(required)); err != nil {
		return "", err
	}
	return market, nil
}

func (s *Service) ActivateTriggers(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM exchange_orders WHERE status='pending_trigger' AND stop_price_ticks>0
		AND ((side='sell' AND stop_price_ticks >= (SELECT price_ticks FROM market_ticks WHERE market=exchange_orders.market))
		OR (side='buy' AND stop_price_ticks <= (SELECT price_ticks FROM market_ticks WHERE market=exchange_orders.market))) LIMIT 100`)
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	activated := 0
	for _, id := range ids {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return activated, err
		}
		var market string
		market, err = s.prepareOCOStopTx(ctx, tx, id)
		if err == nil {
			if err = tx.QueryRow(ctx, `UPDATE exchange_orders SET status='open',updated_at=now() WHERE id=$1 AND status='pending_trigger' RETURNING market`, id).Scan(&market); err == nil {
				if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, market); err == nil {
					err = s.matchOrderTx(ctx, tx, id)
				}
			}
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return activated, err
		}
		if err = tx.Commit(ctx); err != nil {
			return activated, err
		}
		activated++
	}
	return activated, nil
}

func (s *Service) RunScheduled(ctx context.Context) error {
	if _, err := s.ActivateTriggers(ctx); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM exchange_orders WHERE order_type='twap' AND status IN ('open','partially_filled') AND next_run_at<=now() LIMIT 20`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := s.executeTWAPSlice(ctx, id); err != nil {
			return err
		}
	}
	strategyRows, err := s.pool.Query(ctx, `SELECT id FROM exchange_orders WHERE order_type IN ('vwap','pov','adaptive','basis')
		AND status IN ('open','partially_filled') AND next_run_at<=now() LIMIT 20`)
	if err != nil {
		return err
	}
	strategyIDs := []string{}
	for strategyRows.Next() {
		var id string
		if err := strategyRows.Scan(&id); err != nil {
			strategyRows.Close()
			return err
		}
		strategyIDs = append(strategyIDs, id)
	}
	strategyRows.Close()
	for _, id := range strategyIDs {
		if err := s.executeStrategySlice(ctx, id); err != nil {
			return err
		}
	}
	return s.runRecurring(ctx)
}

func (s *Service) CreateRecurringBuy(ctx context.Context, userID string, input domain.RecurringBuyRequest) (domain.RecurringBuy, error) {
	if _, _, err := marketParts(input.Market); err != nil {
		return domain.RecurringBuy{}, err
	}
	if input.AmountMinor < 100 || input.AmountMinor > 10_000_000 {
		return domain.RecurringBuy{}, domain.NewError("validation", "Recurring buy amount must be between 1.00 and 100,000.00 USD")
	}
	if input.Cadence != "daily" && input.Cadence != "weekly" && input.Cadence != "monthly" {
		return domain.RecurringBuy{}, domain.NewError("validation", "Cadence must be daily, weekly, or monthly")
	}
	item := domain.RecurringBuy{ID: uuid.NewString(), Market: input.Market, AmountMinor: uintString(input.AmountMinor), Cadence: input.Cadence, Status: "active", NextRunAt: domain.NowRFC3339()}
	_, err := s.pool.Exec(ctx, `INSERT INTO recurring_buys(id,user_id,market,amount_minor,cadence,status,next_run_at) VALUES($1,$2,$3,$4,$5,'active',now())`,
		item.ID, userID, item.Market, item.AmountMinor, item.Cadence)
	return item, err
}

func (s *Service) RecurringBuys(ctx context.Context, userID string) ([]domain.RecurringBuy, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,market,amount_minor::text,cadence,status,next_run_at FROM recurring_buys WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.RecurringBuy{}
	for rows.Next() {
		var item domain.RecurringBuy
		var next time.Time
		if err := rows.Scan(&item.ID, &item.Market, &item.AmountMinor, &item.Cadence, &item.Status, &next); err != nil {
			return nil, err
		}
		item.NextRunAt = next.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) UpdateRecurringBuy(ctx context.Context, userID, id, action string) error {
	if action != "pause" && action != "resume" && action != "cancel" {
		return domain.NewError("validation", "Action must be pause, resume, or cancel")
	}
	status := map[string]string{"pause": "paused", "resume": "active", "cancel": "cancelled"}[action]
	command, err := s.pool.Exec(ctx, `UPDATE recurring_buys SET status=$3,next_run_at=CASE WHEN $3='active' THEN now() ELSE next_run_at END WHERE id=$1 AND user_id=$2`, id, userID, status)
	if command.RowsAffected() != 1 {
		return domain.NewError("not_found", "Recurring buy not found")
	}
	return err
}

func (s *Service) runRecurring(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id,user_id,market,amount_minor::text,cadence FROM recurring_buys WHERE status='active' AND next_run_at<=now() LIMIT 20`)
	if err != nil {
		return err
	}
	type schedule struct{ id, userID, market, amount, cadence string }
	items := []schedule{}
	for rows.Next() {
		var item schedule
		if err := rows.Scan(&item.id, &item.userID, &item.market, &item.amount, &item.cadence); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	rows.Close()
	for _, item := range items {
		var priceText string
		if err := s.pool.QueryRow(ctx, `SELECT best_ask_ticks::text FROM market_ticks WHERE market=$1`, item.market).Scan(&priceText); err != nil {
			return err
		}
		price, _ := strconvParseUint(priceText)
		amount, _ := strconvParseUint(item.amount)
		fee, _ := feeFor(amount, defaultFeeBPS)
		quantityBig := mulDiv(new(big.Int).SetUint64(amount-fee), new(big.Int).SetUint64(costScale), new(big.Int).SetUint64(price), false)
		if !quantityBig.IsUint64() || quantityBig.Sign() == 0 {
			continue
		}
		_, err = s.PlaceOrder(ctx, item.userID, domain.OrderRequest{Market: item.market, Side: "buy", OrderType: "market", QuantityAtomic: quantityBig.Uint64(), TimeInForce: "IOC", ClientOrderID: "recurring:" + item.id + ":" + time.Now().UTC().Format("20060102150405")})
		if err != nil {
			return err
		}
		interval := "1 day"
		if item.cadence == "weekly" {
			interval = "7 days"
		} else if item.cadence == "monthly" {
			interval = "1 month"
		}
		if _, err = s.pool.Exec(ctx, `UPDATE recurring_buys SET next_run_at=now()+$2::interval WHERE id=$1`, item.id, interval); err != nil {
			return err
		}
	}
	return nil
}
