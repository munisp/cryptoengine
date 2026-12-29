package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) CreateRFQ(ctx context.Context, userID string, input domain.RFQRequest) (domain.InstitutionalRFQ, error) {
	if err := s.featureEnabled(ctx, "exchange.rfq"); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	if s.mode != "simulator" {
		return domain.InstitutionalRFQ{}, domain.NewError("provider_unavailable", "Live RFQ requires approved liquidity-provider adapters")
	}
	if _, _, err := marketParts(input.Market); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	if (input.Side != "buy" && input.Side != "sell") || input.QuantityAtomic == 0 || len(input.IdempotencyKey) < 12 {
		return domain.InstitutionalRFQ{}, domain.NewError("validation", "Valid market, side, quantity, and idempotency key are required")
	}
	hash, err := requestHash(input)
	if err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM institutional_rfqs WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); err == nil {
		return s.replayRFQ(ctx, userID, existing, hash)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.InstitutionalRFQ{}, err
	}
	column := "best_ask_ticks"
	if input.Side == "sell" {
		column = "best_bid_ticks"
	}
	var referenceText string
	if err := s.pool.QueryRow(ctx, `SELECT `+column+`::text FROM market_ticks WHERE market=$1`, input.Market).Scan(&referenceText); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	reference, err := strconvParseUint(referenceText)
	if err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	providers := []struct {
		name     string
		priceBPS uint64
		feeBPS   uint64
	}{{"sandbox-liquidity-a", 0, 40}, {"sandbox-liquidity-b", 2, 30}, {"sandbox-liquidity-c", 5, 20}}
	candidates := make([]domain.RFQCandidate, 0, len(providers))
	for _, provider := range providers {
		adjustment := uint64(10_000) + provider.priceBPS
		if input.Side == "sell" {
			adjustment = uint64(10_000) - provider.priceBPS
		}
		priceBig := mulDiv(newBigUint(reference), newBigUint(adjustment), newBigUint(10_000), input.Side == "buy")
		if !priceBig.IsUint64() || priceBig.Sign() == 0 {
			return domain.InstitutionalRFQ{}, domain.NewError("validation", "RFQ price exceeds exact integer limits")
		}
		price := priceBig.Uint64()
		quote, err := quoteCost(input.QuantityAtomic, price, input.Side == "buy")
		if err != nil {
			return domain.InstitutionalRFQ{}, err
		}
		fee, err := feeFor(quote, provider.feeBPS)
		if err != nil {
			return domain.InstitutionalRFQ{}, err
		}
		total := quote + fee
		if input.Side == "sell" {
			if fee >= quote {
				return domain.InstitutionalRFQ{}, domain.NewError("validation", "RFQ fee exhausts execution proceeds")
			}
			total = quote - fee
		}
		candidates = append(candidates, domain.RFQCandidate{Provider: provider.name, PriceTicks: uintString(price),
			QuoteMinor: uintString(quote), FeeMinor: uintString(fee), TotalMinor: uintString(total)})
	}
	sort.Slice(candidates, func(i, j int) bool {
		left, _ := strconvParseUint(candidates[i].TotalMinor)
		right, _ := strconvParseUint(candidates[j].TotalMinor)
		if left == right {
			return candidates[i].Provider < candidates[j].Provider
		}
		if input.Side == "buy" {
			return left < right
		}
		return left > right
	})
	winner := candidates[0]
	encoded, _ := json.Marshal(candidates)
	id := uuid.NewString()
	expires := time.Now().UTC().Add(30 * time.Second)
	_, err = s.pool.Exec(ctx, `INSERT INTO institutional_rfqs(id,user_id,market,side,quantity_atomic,winning_provider,price_ticks,quote_minor,fee_minor,
		candidates,request_hash,idempotency_key,provider_mode,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		id, userID, input.Market, input.Side, uintString(input.QuantityAtomic), winner.Provider, winner.PriceTicks, winner.QuoteMinor,
		winner.FeeMinor, encoded, hash, input.IdempotencyKey, s.mode, expires)
	if err != nil {
		if isUniqueViolation(err) {
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM institutional_rfqs WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); lookupErr != nil {
				return domain.InstitutionalRFQ{}, err
			}
			return s.replayRFQ(ctx, userID, existing, hash)
		}
		return domain.InstitutionalRFQ{}, err
	}
	return s.rfqByID(ctx, userID, id)
}

func newBigUint(value uint64) *big.Int { return new(big.Int).SetUint64(value) }

func (s *Service) replayRFQ(ctx context.Context, userID, id, hash string) (domain.InstitutionalRFQ, error) {
	var stored string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM institutional_rfqs WHERE id=$1 AND user_id=$2`, id, userID).Scan(&stored); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	if stored != hash {
		return domain.InstitutionalRFQ{}, domain.NewError("idempotency_conflict", "RFQ idempotency key was used with different instructions")
	}
	return s.rfqByID(ctx, userID, id)
}

func (s *Service) rfqByID(ctx context.Context, userID, id string) (domain.InstitutionalRFQ, error) {
	var item domain.InstitutionalRFQ
	var encoded []byte
	var expires, created time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,market,side,quantity_atomic::text,winning_provider,price_ticks::text,quote_minor::text,fee_minor::text,
		candidates,status,COALESCE(order_id::text,''),provider_mode,expires_at,created_at FROM institutional_rfqs WHERE id=$1 AND user_id=$2`, id, userID).
		Scan(&item.ID, &item.Market, &item.Side, &item.QuantityAtomic, &item.WinningProvider, &item.PriceTicks, &item.QuoteMinor,
			&item.FeeMinor, &encoded, &item.Status, &item.OrderID, &item.ProviderMode, &expires, &created)
	if err != nil {
		return item, domain.NewError("not_found", "RFQ not found")
	}
	if err := json.Unmarshal(encoded, &item.Candidates); err != nil {
		return item, err
	}
	item.ExpiresAt, item.CreatedAt = expires.UTC().Format(time.RFC3339), created.UTC().Format(time.RFC3339)
	return item, nil
}

func (s *Service) AcceptRFQ(ctx context.Context, userID, id string) (domain.InstitutionalRFQ, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var market, side, quantity, price, status, orderID string
	var expires time.Time
	if err := tx.QueryRow(ctx, `SELECT market,side,quantity_atomic::text,price_ticks::text,status,COALESCE(order_id::text,''),expires_at
		FROM institutional_rfqs WHERE id=$1 AND user_id=$2 FOR UPDATE`, id, userID).Scan(&market, &side, &quantity, &price, &status, &orderID, &expires); err != nil {
		return domain.InstitutionalRFQ{}, domain.NewError("not_found", "RFQ not found")
	}
	if status == "accepted" {
		if err := tx.Commit(ctx); err != nil {
			return domain.InstitutionalRFQ{}, err
		}
		return s.rfqByID(ctx, userID, id)
	}
	if status != "open" || !expires.After(time.Now().UTC()) {
		_, _ = tx.Exec(ctx, `UPDATE institutional_rfqs SET status='expired' WHERE id=$1 AND status='open' AND expires_at<=now()`, id)
		return domain.InstitutionalRFQ{}, domain.NewError("quote_expired", "RFQ is no longer executable")
	}
	quantityValue, _ := strconvParseUint(quantity)
	priceValue, _ := strconvParseUint(price)
	order, err := s.PlaceOrder(ctx, userID, domain.OrderRequest{Market: market, Side: side, OrderType: "limit", QuantityAtomic: quantityValue,
		LimitPriceTicks: priceValue, TimeInForce: "IOC", ClientOrderID: "rfq:" + id})
	if err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE institutional_rfqs SET status='accepted',order_id=$2,accepted_at=now() WHERE id=$1`, id, order.ID); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.InstitutionalRFQ{}, err
	}
	return s.rfqByID(ctx, userID, id)
}

func (s *Service) RFQs(ctx context.Context, userID string) ([]domain.InstitutionalRFQ, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM institutional_rfqs WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	items := []domain.InstitutionalRFQ{}
	for _, id := range ids {
		item, err := s.rfqByID(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
