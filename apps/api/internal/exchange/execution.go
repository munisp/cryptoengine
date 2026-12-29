package exchange

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) createExecutionStrategy(ctx context.Context, userID string, input domain.OrderRequest, hash string) (domain.ExchangeOrder, error) {
	id := uuid.NewString()
	_, err := s.pool.Exec(ctx, `INSERT INTO exchange_orders(id,user_id,market,side,order_type,status,quantity_atomic,remaining_atomic,
		time_in_force,client_order_id,request_hash,twap_slices,twap_interval_seconds,next_run_at,participation_bps,max_slippage_bps,basis_offset_ticks)
		VALUES($1,$2,$3,$4,$5,'open',$6,$6,'GTC',$7,$8,$9,$10,now(),$11,$12,$13)`, id, userID, input.Market, input.Side, input.OrderType,
		uintString(input.QuantityAtomic), input.ClientOrderID, hash, input.TWAPSlices, input.TWAPIntervalSeconds,
		input.ParticipationBPS, input.MaxSlippageBPS, input.BasisOffsetTicks)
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
	if err := s.executeStrategySlice(ctx, id); err != nil {
		return domain.ExchangeOrder{}, err
	}
	return s.orderByID(ctx, userID, id)
}

func (s *Service) strategyReferencePrice(ctx context.Context, market, side, strategy string, basisOffset int64, slippageBPS int) (uint64, error) {
	column := "best_ask_ticks"
	if side == "sell" {
		column = "best_bid_ticks"
	}
	var priceText string
	if err := s.pool.QueryRow(ctx, `SELECT `+column+`::text FROM market_ticks WHERE market=$1`, market).Scan(&priceText); err != nil {
		return 0, err
	}
	price, err := strconvParseUint(priceText)
	if err != nil {
		return 0, err
	}
	if strategy == "vwap" {
		var quoteText, quantityText string
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(quote_minor),0)::text,COALESCE(sum(quantity_atomic),0)::text
			FROM (SELECT quote_minor,quantity_atomic FROM exchange_trades WHERE market=$1 ORDER BY created_at DESC LIMIT 100) recent`, market).Scan(&quoteText, &quantityText); err != nil {
			return 0, err
		}
		quote, _ := new(big.Int).SetString(quoteText, 10)
		quantity, _ := new(big.Int).SetString(quantityText, 10)
		if quote.Sign() > 0 && quantity.Sign() > 0 {
			weighted := mulDiv(quote, new(big.Int).SetUint64(costScale), quantity, false)
			if weighted.IsUint64() && weighted.Sign() > 0 {
				price = weighted.Uint64()
			}
		}
	}
	if strategy == "basis" {
		adjusted := new(big.Int).Add(new(big.Int).SetUint64(price), big.NewInt(basisOffset))
		if !adjusted.IsUint64() || adjusted.Sign() <= 0 {
			return 0, domain.NewError("validation", "Basis adjustment produces an invalid execution price")
		}
		price = adjusted.Uint64()
	}
	if strategy == "adaptive" {
		factor := int64(10_000 + slippageBPS)
		if side == "sell" {
			factor = int64(10_000 - slippageBPS)
		}
		adjusted := mulDiv(new(big.Int).SetUint64(price), big.NewInt(factor), big.NewInt(10_000), side == "buy")
		if !adjusted.IsUint64() || adjusted.Sign() <= 0 {
			return 0, domain.NewError("validation", "Adaptive price exceeds exact integer limits")
		}
		price = adjusted.Uint64()
	}
	return price, nil
}

func (s *Service) executeStrategySlice(ctx context.Context, parentID string) error {
	var userID, market, side, clientID, status, strategy, totalText, remainingText string
	var slices, interval, participation, slippage int
	var basis int64
	if err := s.pool.QueryRow(ctx, `SELECT user_id,market,side,client_order_id,status,order_type,quantity_atomic::text,remaining_atomic::text,
		twap_slices,twap_interval_seconds,participation_bps,max_slippage_bps,basis_offset_ticks FROM exchange_orders
		WHERE id=$1 AND order_type IN ('vwap','pov','adaptive','basis') FOR UPDATE`, parentID).
		Scan(&userID, &market, &side, &clientID, &status, &strategy, &totalText, &remainingText, &slices, &interval, &participation, &slippage, &basis); err != nil {
		return err
	}
	if status != "open" && status != "partially_filled" {
		return nil
	}
	total, _ := strconvParseUint(totalText)
	remaining, _ := strconvParseUint(remainingText)
	base := total / uint64(slices)
	if base == 0 {
		base = 1
	}
	quantity := base
	if strategy == "pov" {
		var volumeText string
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(quantity_atomic),0)::text FROM exchange_trades
			WHERE market=$1 AND created_at>=now()-make_interval(secs=>$2)`, market, interval).Scan(&volumeText); err != nil {
			return err
		}
		volume, _ := strconvParseUint(volumeText)
		participationQuantity := mulDiv(new(big.Int).SetUint64(volume), big.NewInt(int64(participation)), big.NewInt(10_000), false)
		if participationQuantity.IsUint64() && participationQuantity.Sign() > 0 && participationQuantity.Uint64() < quantity {
			quantity = participationQuantity.Uint64()
		}
	}
	if quantity > remaining {
		quantity = remaining
	}
	if quantity == 0 {
		return nil
	}
	var completedSlices int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM exchange_orders WHERE parent_order_id=$1`, parentID).Scan(&completedSlices); err != nil {
		return err
	}
	if completedSlices >= slices {
		return nil
	}
	price, err := s.strategyReferencePrice(ctx, market, side, strategy, basis, slippage)
	if err != nil {
		return err
	}
	childInput := domain.OrderRequest{Market: market, Side: side, OrderType: "limit", QuantityAtomic: quantity,
		LimitPriceTicks: price, TimeInForce: "IOC", ClientOrderID: fmt.Sprintf("%s:%s:%d", clientID, strategy, completedSlices+1)}
	child, err := s.PlaceOrder(ctx, userID, childInput)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE exchange_orders SET parent_order_id=$2 WHERE id=$1`, child.ID, parentID); err != nil {
		return err
	}
	childRemaining, _ := strconvParseUint(child.RemainingAtomic)
	filled := quantity - childRemaining
	if filled > remaining {
		return fmt.Errorf("%s child fill exceeds parent remaining quantity", strategy)
	}
	remaining -= filled
	filledQuote, _ := strconvParseUint(child.FilledQuoteMinor)
	nextStatus := "partially_filled"
	var nextRun any = time.Now().UTC().Add(time.Duration(interval) * time.Second)
	if remaining == 0 || completedSlices+1 >= slices {
		if remaining > 0 {
			nextStatus = "cancelled"
		} else {
			nextStatus = "filled"
		}
		nextRun = nil
	}
	_, err = s.pool.Exec(ctx, `UPDATE exchange_orders SET remaining_atomic=$2,filled_quote_minor=filled_quote_minor+$3,status=$4,next_run_at=$5,updated_at=now() WHERE id=$1`,
		parentID, uintString(remaining), uintString(filledQuote), nextStatus, nextRun)
	return err
}
