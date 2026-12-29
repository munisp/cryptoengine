package exchange

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

type Service struct {
	pool *pgxpool.Pool
	mode string
}

func NewService(pool *pgxpool.Pool, environment string) *Service {
	mode := "live"
	if environment != "production" {
		mode = "simulator"
	}
	return &Service{pool: pool, mode: mode}
}

func (s *Service) ProviderMode() string { return s.mode }

func requestHash(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func isUniqueViolation(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) && databaseError.Code == "23505"
}

func (s *Service) featureEnabled(ctx context.Context, key string) error {
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT enabled FROM feature_flags WHERE key=$1`, key).Scan(&enabled); err != nil || !enabled {
		return domain.NewError("feature_disabled", key+" is disabled by launch controls")
	}
	return nil
}

func (s *Service) SeedSandbox(ctx context.Context) error {
	if s.mode != "simulator" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,external_subject,full_name,email,kyc_status,roles)
		VALUES($1,'sandbox-market-maker','Anytime Sandbox Liquidity','liquidity@anytime.local','approved','{customer}')
		ON CONFLICT(id) DO NOTHING`, marketMakerID); err != nil {
		return err
	}
	usdFBO, err := s.accountTx(ctx, tx, "", "fbo_settlement", "USD")
	if err != nil {
		return err
	}
	seedUSD := []struct {
		owner, kind, reference string
		amount                 uint64
	}{
		{marketMakerID, "user_cash", "market-maker", 100_000_00},
		{"", "insurance_fund", "insurance-fund", 400_000_00},
		{"", "lending_pool", "lending-pool", 400_000_00},
	}
	for _, item := range seedUSD {
		account, err := s.accountTx(ctx, tx, item.owner, item.kind, "USD")
		if err != nil {
			return err
		}
		if err = s.postTx(ctx, tx, "seed:"+item.reference+":USD", "seed:"+item.reference+":USD", "sandbox_opening_balance",
			ledger.Entry{AccountID: usdFBO, Direction: "debit", AmountMinor: uintString(item.amount)},
			ledger.Entry{AccountID: account, Direction: "credit", AmountMinor: uintString(item.amount)}); err != nil {
			return err
		}
	}
	for asset := range decimals {
		account, err := s.accountTx(ctx, tx, marketMakerID, "user_crypto", asset)
		if err != nil {
			return err
		}
		source, err := s.accountTx(ctx, tx, "", "fbo_settlement", asset)
		if err != nil {
			return err
		}
		amount := uint64(1_000_000_000_000)
		if err = s.postTx(ctx, tx, "seed:market-maker:"+asset, "seed:market-maker:"+asset, "sandbox_asset_issuance",
			ledger.Entry{AccountID: account, Direction: "debit", AmountMinor: uintString(amount)},
			ledger.Entry{AccountID: source, Direction: "credit", AmountMinor: uintString(amount)}); err != nil {
			return err
		}
		pool, err := s.accountTx(ctx, tx, "", "yield_rewards_pool", asset)
		if err != nil {
			return err
		}
		if err = s.postTx(ctx, tx, "seed:yield-pool:"+asset, "seed:yield-pool:"+asset, "sandbox_reward_inventory",
			ledger.Entry{AccountID: pool, Direction: "debit", AmountMinor: uintString(amount / 10)},
			ledger.Entry{AccountID: source, Direction: "credit", AmountMinor: uintString(amount / 10)}); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	markets := []struct {
		name  string
		price uint64
	}{
		{"BTC-USD", 6_700_000_000_000}, {"ETH-USD", 350_000_000_000}, {"SOL-USD", 15_000_000_000},
		{"LTC-USD", 10_000_000_000}, {"XRP-USD", 220_000_000}, {"TRX-USD", 25_000_000},
		{"USDC-USD", 100_000_000}, {"USDT-USD", 100_000_000},
	}
	for _, market := range markets {
		quantity := uint64(100_000_000)
		ask := market.price + market.price/1000
		bid := market.price - market.price/1000
		for _, seed := range []struct {
			side  string
			price uint64
		}{{"sell", ask}, {"buy", bid}} {
			var count int
			if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM exchange_orders WHERE client_order_id=$1`, "seed:"+market.name+":"+seed.side).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				_, err = s.PlaceOrder(ctx, marketMakerID, domain.OrderRequest{Market: market.name, Side: seed.side, OrderType: "limit", QuantityAtomic: quantity, LimitPriceTicks: seed.price, TimeInForce: "GTC", ClientOrderID: "seed:" + market.name + ":" + seed.side})
				if err != nil {
					return fmt.Errorf("seed %s %s: %w", market.name, seed.side, err)
				}
			}
		}
	}
	return nil
}

func (s *Service) Markets(ctx context.Context) ([]domain.Market, error) {
	rows, err := s.pool.Query(ctx, `SELECT market,base_asset,quote_asset,price_ticks::text,best_bid_ticks::text,best_ask_ticks::text,source,provider_mode,sequence,observed_at FROM market_ticks ORDER BY market`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.Market{}
	for rows.Next() {
		var item domain.Market
		var observed time.Time
		if err := rows.Scan(&item.ID, &item.BaseAsset, &item.QuoteAsset, &item.PriceTicks, &item.BestBidTicks, &item.BestAskTicks, &item.Source, &item.ProviderMode, &item.Sequence, &observed); err != nil {
			return nil, err
		}
		item.ObservedAt = observed.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

type exchangeQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Service) OrderBook(ctx context.Context, market string) (domain.OrderBook, error) {
	return s.orderBook(ctx, s.pool, market)
}

func (s *Service) orderBook(ctx context.Context, query exchangeQuerier, market string) (domain.OrderBook, error) {
	if _, _, err := marketParts(market); err != nil {
		return domain.OrderBook{}, err
	}
	book := domain.OrderBook{Market: market, Bids: []domain.OrderBookLevel{}, Asks: []domain.OrderBookLevel{}, ObservedAt: domain.NowRFC3339()}
	if err := query.QueryRow(ctx, `SELECT sequence FROM market_ticks WHERE market=$1`, market).Scan(&book.Sequence); err != nil {
		return book, err
	}
	for _, side := range []string{"buy", "sell"} {
		direction := "DESC"
		if side == "sell" {
			direction = "ASC"
		}
		rows, err := query.Query(ctx, `SELECT limit_price_ticks::text,sum(remaining_atomic)::text,count(*) FROM exchange_orders
			WHERE market=$1 AND side=$2 AND status IN ('open','partially_filled') AND order_type IN ('limit','stop_limit','bracket')
			GROUP BY limit_price_ticks ORDER BY limit_price_ticks `+direction+` LIMIT 25`, market, side)
		if err != nil {
			return book, err
		}
		for rows.Next() {
			var level domain.OrderBookLevel
			if err := rows.Scan(&level.PriceTicks, &level.QuantityAtomic, &level.OrderCount); err != nil {
				rows.Close()
				return book, err
			}
			if side == "buy" {
				book.Bids = append(book.Bids, level)
			} else {
				book.Asks = append(book.Asks, level)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return book, err
		}
	}
	return book, nil
}

func (s *Service) Orders(ctx context.Context, userID string) ([]domain.ExchangeOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,market,side,order_type,status,quantity_atomic::text,remaining_atomic::text,
		limit_price_ticks::text,stop_price_ticks::text,take_profit_ticks::text,time_in_force,filled_quote_minor::text,
		client_order_id,COALESCE(parent_order_id::text,''),COALESCE(next_run_at::text,''),participation_bps,max_slippage_bps,basis_offset_ticks::text,created_at
		FROM exchange_orders WHERE user_id=$1 ORDER BY created_at DESC LIMIT 200`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.ExchangeOrder{}
	for rows.Next() {
		item, err := scanOrder(rows, s.mode)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type rowScanner interface{ Scan(...any) error }

func scanOrder(row rowScanner, mode string) (domain.ExchangeOrder, error) {
	var item domain.ExchangeOrder
	var created time.Time
	var nextRun string
	err := row.Scan(&item.ID, &item.Market, &item.Side, &item.OrderType, &item.Status, &item.QuantityAtomic,
		&item.RemainingAtomic, &item.LimitPriceTicks, &item.StopPriceTicks, &item.TakeProfitTicks,
		&item.TimeInForce, &item.FilledQuoteMinor, &item.ClientOrderID, &item.ParentOrderID, &nextRun,
		&item.ParticipationBPS, &item.MaxSlippageBPS, &item.BasisOffsetTicks, &created)
	item.ProviderMode = mode
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	if nextRun != "" {
		parsed, parseErr := time.Parse("2006-01-02T15:04:05.999999Z07:00", nextRun)
		if parseErr == nil {
			item.NextRunAt = parsed.UTC().Format(time.RFC3339)
		}
	}
	return item, err
}

func (s *Service) orderByIDTx(ctx context.Context, tx pgx.Tx, id string) (domain.ExchangeOrder, error) {
	return scanOrder(tx.QueryRow(ctx, `SELECT id,market,side,order_type,status,quantity_atomic::text,remaining_atomic::text,
		limit_price_ticks::text,stop_price_ticks::text,take_profit_ticks::text,time_in_force,filled_quote_minor::text,
		client_order_id,COALESCE(parent_order_id::text,''),COALESCE(next_run_at::text,''),participation_bps,max_slippage_bps,basis_offset_ticks::text,created_at
		FROM exchange_orders WHERE id=$1 FOR UPDATE`, id), s.mode)
}

func (s *Service) CancelOrder(ctx context.Context, userID, orderID string) (domain.ExchangeOrder, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var side, asset, status, reservationCurrency string
	var reservation uint64
	var reservationText string
	err = tx.QueryRow(ctx, `UPDATE exchange_orders SET status='cancelled',updated_at=now()
		WHERE id=$1 AND user_id=$2 AND status IN ('open','partially_filled','pending_trigger')
		RETURNING side,market,reserved_minor::text,COALESCE(reserved_currency,''),status`, orderID, userID).Scan(&side, &asset, &reservationText, &reservationCurrency, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ExchangeOrder{}, domain.NewError("conflict", "Open order not found")
	}
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	reservation, _ = strconvParseUint(reservationText)
	base, quote, err := marketParts(asset)
	if err != nil {
		return domain.ExchangeOrder{}, err
	}
	currency := quote
	if side == "sell" {
		currency = base
	}
	if reservationCurrency != "" {
		currency = reservationCurrency
	}
	if err = s.releaseTx(ctx, tx, userID, currency, "cancel:"+orderID, reservation); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE exchange_orders SET reserved_minor=0 WHERE id=$1`, orderID); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if err = insertOrderEvent(ctx, tx, orderID, "cancelled", map[string]string{"released": reservationText, "currency": currency}); err != nil {
		return domain.ExchangeOrder{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.ExchangeOrder{}, err
	}
	return s.orderByID(ctx, userID, orderID)
}

func (s *Service) OrderByClientID(ctx context.Context, userID, clientOrderID string) (domain.ExchangeOrder, error) {
	var id string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE user_id=$1 AND client_order_id=$2`, userID, clientOrderID).Scan(&id); err != nil {
		return domain.ExchangeOrder{}, domain.NewError("not_found", "Order not found")
	}
	return s.orderByID(ctx, userID, id)
}

func (s *Service) CancelOrderByClientID(ctx context.Context, userID, clientOrderID string) (domain.ExchangeOrder, error) {
	var id string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE user_id=$1 AND client_order_id=$2`, userID, clientOrderID).Scan(&id); err != nil {
		return domain.ExchangeOrder{}, domain.NewError("not_found", "Open order not found")
	}
	return s.CancelOrder(ctx, userID, id)
}

func (s *Service) orderByID(ctx context.Context, userID, orderID string) (domain.ExchangeOrder, error) {
	item, err := scanOrder(s.pool.QueryRow(ctx, `SELECT id,market,side,order_type,status,quantity_atomic::text,remaining_atomic::text,
		limit_price_ticks::text,stop_price_ticks::text,take_profit_ticks::text,time_in_force,filled_quote_minor::text,
		client_order_id,COALESCE(parent_order_id::text,''),COALESCE(next_run_at::text,''),participation_bps,max_slippage_bps,basis_offset_ticks::text,created_at
		FROM exchange_orders WHERE id=$1 AND user_id=$2`, orderID, userID), s.mode)
	if err != nil {
		return item, domain.NewError("not_found", "Order not found")
	}
	return item, nil
}

func strconvParseUint(value string) (uint64, error) {
	parsed, err := parsePositive(value)
	if err != nil {
		if value == "0" {
			return 0, nil
		}
		return 0, err
	}
	if !parsed.IsUint64() {
		return 0, fmt.Errorf("integer overflow")
	}
	return parsed.Uint64(), nil
}

func insertOrderEvent(ctx context.Context, tx pgx.Tx, orderID, eventType string, detail any) error {
	encoded, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO exchange_order_events(order_id,event_type,detail) VALUES($1,$2,$3)`, orderID, eventType, encoded)
	return err
}
