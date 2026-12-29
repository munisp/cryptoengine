package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/events"
	"github.com/munisp/cryptoengine/apps/api/internal/ledgercore"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
)

type Service struct {
	pool      *pgxpool.Pool
	risk      *risk.Client
	publisher events.Publisher
	ramp      *adapters.RampRouter
}

func NewService(pool *pgxpool.Pool, riskClient *risk.Client) *Service {
	return &Service{pool: pool, risk: riskClient, publisher: events.LogPublisher{}, ramp: adapters.NewSandboxRampRouter()}
}

func (s *Service) SetRampRouter(router *adapters.RampRouter) {
	if router != nil {
		s.ramp = router
	}
}

func (s *Service) SetPublisher(publisher events.Publisher) {
	if publisher != nil {
		s.publisher = publisher
	}
}

func (s *Service) CreateQuote(ctx context.Context, userID, asset, network string, funding uint64) (domain.Quote, error) {
	if userID == "" || funding == 0 || funding > 1_000_000_000 {
		return domain.Quote{}, domain.NewError("validation", "Funding amount must be between 0.01 and 10,000,000 USD")
	}
	if asset != "USDC" && asset != "USDT" {
		return domain.Quote{}, domain.NewError("validation", "Asset must be USDC or USDT")
	}
	selected, candidateCount, err := s.ramp.BestQuote(ctx, adapters.RampQuoteRequest{UserID: userID, Asset: asset, Network: network, FundingMinor: funding})
	if err != nil {
		return domain.Quote{}, domain.NewError("provider_unavailable", "No ramp provider returned a valid executable quote")
	}
	quote := domain.Quote{
		ID: uuid.NewString(), Asset: asset, Network: network,
		FundingAmountMinor: strconv.FormatUint(funding, 10),
		VendorFeeMinor:     strconv.FormatUint(selected.VendorFeeMinor, 10),
		PlatformFeeMinor:   strconv.FormatUint(selected.PlatformFeeMinor, 10),
		NetworkFeeMinor:    strconv.FormatUint(selected.NetworkFeeMinor, 10),
		TotalFeeMinor:      strconv.FormatUint(selected.TotalFeeMinor, 10),
		PayoutAmountMinor:  strconv.FormatUint(selected.PayoutMinor, 10),
		PayoutAtomic:       strconv.FormatUint(selected.PayoutMinor*10_000, 10),
		AssetDecimals:      6, Status: "open", ExpiresAt: time.Now().UTC().Add(60 * time.Second).Format(time.RFC3339),
		Provider: selected.Provider, ProviderMode: selected.ProviderMode, ProviderQuoteReference: selected.ProviderQuoteReference,
		RoutingStrategy: "best_total_fee", CandidateCount: candidateCount,
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO quotes(
		id, user_id, asset, network, funding_amount_minor, vendor_fee_minor, platform_fee_minor,
		network_fee_minor, total_fee_minor, payout_amount_minor, payout_atomic, asset_decimals,
		status, provider, provider_mode, provider_quote_reference, routing_strategy, candidate_count, expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		quote.ID, userID, quote.Asset, quote.Network, quote.FundingAmountMinor, quote.VendorFeeMinor,
		quote.PlatformFeeMinor, quote.NetworkFeeMinor, quote.TotalFeeMinor, quote.PayoutAmountMinor,
		quote.PayoutAtomic, quote.AssetDecimals, quote.Status, quote.Provider, quote.ProviderMode,
		quote.ProviderQuoteReference, quote.RoutingStrategy, quote.CandidateCount, quote.ExpiresAt)
	return quote, err
}

func (s *Service) CreateConversion(ctx context.Context, userID string, input domain.ConversionRequest, channel string) (domain.Conversion, error) {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.Conversion{}, domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	if existing, err := s.findConversionByKey(ctx, userID, "conversion:"+input.IdempotencyKey); err == nil {
		if existing.QuoteID != input.QuoteID || existing.DestinationAddress != input.DestinationAddress {
			return domain.Conversion{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different conversion instructions")
		}
		return existing, nil
	}
	if !ledgercore.ValidateAddress(inputDestinationNetwork(ctx, s.pool, userID, input.QuoteID), input.DestinationAddress) {
		return domain.Conversion{}, domain.NewError("invalid_address", "Destination address is invalid for the quote network")
	}
	quote, err := s.quoteByID(ctx, userID, input.QuoteID, false)
	if err != nil {
		return domain.Conversion{}, err
	}
	funding, _ := strconv.ParseUint(quote.FundingAmountMinor, 10, 64)
	var recentCount int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM conversions WHERE user_id=$1 AND created_at > now()-interval '1 hour'`, userID).Scan(&recentCount); err != nil {
		return domain.Conversion{}, err
	}
	var destinationExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallets WHERE user_id=$1 AND address=$2)`, userID, input.DestinationAddress).Scan(&destinationExists); err != nil {
		return domain.Conversion{}, err
	}
	var settlementFrozen bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reconciliation_breaks WHERE status='open' AND severity IN ('sev-0','sev-1'))`).Scan(&settlementFrozen); err != nil {
		return domain.Conversion{}, err
	}
	if settlementFrozen {
		return domain.Conversion{}, domain.NewError("rail_frozen", "Conversions are paused by an open reconciliation break")
	}
	decision, err := s.risk.Score(ctx, userID, funding, recentCount, !destinationExists, channel)
	if err != nil {
		return domain.Conversion{}, domain.NewError("risk_unavailable", "Risk scoring is required before conversion")
	}
	if decision.Decision != "allow" {
		return domain.Conversion{}, domain.NewError("risk_"+decision.Decision,
			fmt.Sprintf("Conversion requires %s (risk score %d)", decision.Decision, decision.Score))
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Conversion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if existing, err := findConversionByKeyTx(ctx, tx, userID, "conversion:"+input.IdempotencyKey); err == nil {
		if existing.QuoteID != input.QuoteID || existing.DestinationAddress != input.DestinationAddress {
			return domain.Conversion{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different conversion instructions")
		}
		return existing, nil
	}
	quote, err = s.quoteByIDTx(ctx, tx, userID, input.QuoteID, true)
	if err != nil {
		return domain.Conversion{}, err
	}
	if quote.Status != "open" {
		return domain.Conversion{}, domain.NewError("quote_used", "Quote is no longer open")
	}
	expires, _ := time.Parse(time.RFC3339, quote.ExpiresAt)
	if time.Now().UTC().After(expires) {
		_, _ = tx.Exec(ctx, `UPDATE quotes SET status='expired' WHERE id=$1`, quote.ID)
		return domain.Conversion{}, domain.NewError("quote_expired", "Quote has expired; request a fresh price")
	}
	cashID, err := accountID(ctx, tx, userID, "user_cash")
	if err != nil {
		return domain.Conversion{}, err
	}
	fboID, err := accountID(ctx, tx, "", "fbo_settlement")
	if err != nil {
		return domain.Conversion{}, err
	}
	revenueID, err := accountID(ctx, tx, "", "revenue_fees")
	if err != nil {
		return domain.Conversion{}, err
	}
	vendorID, err := accountID(ctx, tx, "", "vendor_fee_payable")
	if err != nil {
		return domain.Conversion{}, err
	}
	networkID, err := accountID(ctx, tx, "", "network_fee_payable")
	if err != nil {
		return domain.Conversion{}, err
	}
	var balanceText string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN e.direction='credit' THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id
		WHERE e.account_id=$1 AND (t.status IN ('posted','reversed') OR (t.status='pending' AND t.kind IN ('stablecoin_conversion','merchant_refund')))`, cashID).Scan(&balanceText); err != nil {
		return domain.Conversion{}, err
	}
	balance, _ := strconv.ParseUint(balanceText, 10, 64)
	if balance < funding {
		return domain.Conversion{}, domain.NewError("insufficient_funds", "Available cash balance is insufficient")
	}
	conversionID := uuid.NewString()
	execution, err := s.ramp.Execute(ctx, quote.Provider, adapters.RampExecuteRequest{
		ConversionID: conversionID, IdempotencyKey: input.IdempotencyKey, UserID: userID,
		DestinationAddress: input.DestinationAddress, Quote: adapterRampQuote(quote), Asset: quote.Asset, Network: quote.Network,
	})
	if err != nil {
		return domain.Conversion{}, domain.NewError("provider_unavailable", "Selected ramp provider could not execute the conversion")
	}
	if execution.Status != "completed" && execution.Status != "pending" || execution.ProviderReference == "" {
		return domain.Conversion{}, domain.NewError("provider_unavailable", "Selected ramp provider returned an invalid execution")
	}
	conversion := domain.Conversion{
		ID: conversionID, QuoteID: quote.ID, Status: execution.Status,
		DestinationAddress: input.DestinationAddress, ProviderReference: execution.ProviderReference,
		SettlementReference: execution.SettlementReference, ProviderMode: quote.ProviderMode,
		Provider: quote.Provider, RoutingStrategy: quote.RoutingStrategy, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	transactionID := uuid.NewString()
	entries := []struct {
		account, direction, amount string
	}{
		{cashID, "debit", quote.FundingAmountMinor},
		{fboID, "credit", quote.PayoutAmountMinor},
		{vendorID, "credit", quote.VendorFeeMinor},
		{revenueID, "credit", quote.PlatformFeeMinor},
		{networkID, "credit", quote.NetworkFeeMinor},
	}
	var debits, credits []uint64
	filtered := entries[:0]
	for _, entry := range entries {
		value, parseErr := strconv.ParseUint(entry.amount, 10, 64)
		if parseErr != nil {
			return domain.Conversion{}, domain.NewError("ledger_invariant", "Generated entry amount is invalid")
		}
		if value == 0 {
			continue
		}
		filtered = append(filtered, entry)
		if entry.direction == "debit" {
			debits = append(debits, value)
		} else {
			credits = append(credits, value)
		}
	}
	entries = filtered
	if !ledgercore.ValidateBalanced(debits, credits) {
		return domain.Conversion{}, domain.NewError("ledger_invariant", "Generated entries are not balanced")
	}
	transactionStatus := "pending"
	if conversion.Status == "completed" {
		transactionStatus = "posted"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO ledger_transactions(id, reference, idempotency_key, kind, status)
		VALUES($1,$2,$3,'stablecoin_conversion',$4)`, transactionID, "conversion:"+conversion.ID, "conversion:"+input.IdempotencyKey, transactionStatus); err != nil {
		return domain.Conversion{}, err
	}
	for _, entry := range entries {
		if _, err = tx.Exec(ctx, `INSERT INTO ledger_entries(transaction_id, account_id, direction, amount_minor)
			VALUES($1,$2,$3,$4)`, transactionID, entry.account, entry.direction, entry.amount); err != nil {
			return domain.Conversion{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO conversions(id, user_id, quote_id, ledger_transaction_id, destination_address,
		status, provider_reference, settlement_reference, provider_mode, provider, routing_strategy)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, conversion.ID, userID, quote.ID, transactionID,
		conversion.DestinationAddress, conversion.Status, conversion.ProviderReference,
		conversion.SettlementReference, conversion.ProviderMode, conversion.Provider, conversion.RoutingStrategy); err != nil {
		return domain.Conversion{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE quotes SET status='used' WHERE id=$1`, quote.ID); err != nil {
		return domain.Conversion{}, err
	}
	ledgerEvent := "ledger.pending"
	if conversion.Status == "completed" {
		ledgerEvent = "ledger.posted"
	}
	if err = insertOutbox(ctx, tx, ledgerEvent, transactionID, map[string]any{"conversionId": conversion.ID, "transactionId": transactionID}); err != nil {
		return domain.Conversion{}, err
	}
	conversionEvent := "conversion.pending"
	if conversion.Status == "completed" {
		conversionEvent = "conversion.completed"
	}
	if err = insertOutbox(ctx, tx, conversionEvent, conversion.ID, map[string]any{"conversion": conversion, "risk": decision}); err != nil {
		return domain.Conversion{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.Conversion{}, err
	}
	return conversion, nil
}

func adapterRampQuote(quote domain.Quote) adapters.RampQuote {
	vendor, _ := strconv.ParseUint(quote.VendorFeeMinor, 10, 64)
	platform, _ := strconv.ParseUint(quote.PlatformFeeMinor, 10, 64)
	network, _ := strconv.ParseUint(quote.NetworkFeeMinor, 10, 64)
	total, _ := strconv.ParseUint(quote.TotalFeeMinor, 10, 64)
	payout, _ := strconv.ParseUint(quote.PayoutAmountMinor, 10, 64)
	return adapters.RampQuote{Provider: quote.Provider, ProviderMode: quote.ProviderMode,
		ProviderQuoteReference: quote.ProviderQuoteReference, VendorFeeMinor: vendor, PlatformFeeMinor: platform,
		NetworkFeeMinor: network, TotalFeeMinor: total, PayoutMinor: payout}
}

func inputDestinationNetwork(ctx context.Context, pool *pgxpool.Pool, userID, quoteID string) string {
	var network string
	_ = pool.QueryRow(ctx, `SELECT network FROM quotes WHERE id=$1 AND user_id=$2`, quoteID, userID).Scan(&network)
	return network
}

func (s *Service) quoteByID(ctx context.Context, userID, quoteID string, lock bool) (domain.Quote, error) {
	return quoteByIDQuerier(ctx, s.pool, userID, quoteID, lock)
}

func (s *Service) quoteByIDTx(ctx context.Context, tx pgx.Tx, userID, quoteID string, lock bool) (domain.Quote, error) {
	return quoteByIDQuerier(ctx, tx, userID, quoteID, lock)
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func quoteByIDQuerier(ctx context.Context, q querier, userID, quoteID string, lock bool) (domain.Quote, error) {
	var quote domain.Quote
	var expires time.Time
	query := `SELECT id, asset, network, funding_amount_minor::text, vendor_fee_minor::text,
		platform_fee_minor::text, network_fee_minor::text, total_fee_minor::text, payout_amount_minor::text,
		payout_atomic::text, asset_decimals, status, provider, provider_mode, provider_quote_reference,
		routing_strategy, candidate_count, expires_at
		FROM quotes WHERE id=$1 AND user_id=$2`
	if lock {
		query += " FOR UPDATE"
	}
	err := q.QueryRow(ctx, query, quoteID, userID).Scan(&quote.ID, &quote.Asset, &quote.Network,
		&quote.FundingAmountMinor, &quote.VendorFeeMinor, &quote.PlatformFeeMinor, &quote.NetworkFeeMinor,
		&quote.TotalFeeMinor, &quote.PayoutAmountMinor, &quote.PayoutAtomic, &quote.AssetDecimals,
		&quote.Status, &quote.Provider, &quote.ProviderMode, &quote.ProviderQuoteReference,
		&quote.RoutingStrategy, &quote.CandidateCount, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return quote, domain.NewError("not_found", "Quote not found")
	}
	quote.ExpiresAt = expires.UTC().Format(time.RFC3339)
	return quote, err
}

func accountID(ctx context.Context, tx pgx.Tx, userID, kind string) (string, error) {
	var id string
	var err error
	if userID == "" {
		err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind=$1 FOR UPDATE`, kind).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind=$2 FOR UPDATE`, userID, kind).Scan(&id)
	}
	return id, err
}

func insertOutbox(ctx context.Context, tx pgx.Tx, eventType, aggregateID string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(id, event_type, aggregate_id, payload) VALUES($1,$2,$3,$4)`,
		uuid.NewString(), eventType, aggregateID, encoded)
	return err
}

func (s *Service) findConversionByKey(ctx context.Context, userID, key string) (domain.Conversion, error) {
	return findConversionByKeyQuerier(ctx, s.pool, userID, key)
}

func findConversionByKeyTx(ctx context.Context, tx pgx.Tx, userID, key string) (domain.Conversion, error) {
	return findConversionByKeyQuerier(ctx, tx, userID, key)
}

func findConversionByKeyQuerier(ctx context.Context, q querier, userID, key string) (domain.Conversion, error) {
	var conversion domain.Conversion
	var created time.Time
	err := q.QueryRow(ctx, `SELECT c.id, c.quote_id, c.status, c.destination_address, c.provider_reference,
		c.settlement_reference, c.provider_mode, c.provider, c.routing_strategy, c.created_at FROM conversions c
		JOIN ledger_transactions t ON t.id=c.ledger_transaction_id
		WHERE c.user_id=$1 AND t.idempotency_key=$2`, userID, key).Scan(&conversion.ID, &conversion.QuoteID,
		&conversion.Status, &conversion.DestinationAddress, &conversion.ProviderReference,
		&conversion.SettlementReference, &conversion.ProviderMode, &conversion.Provider, &conversion.RoutingStrategy, &created)
	conversion.CreatedAt = created.UTC().Format(time.RFC3339)
	return conversion, err
}

func (s *Service) Accounts(ctx context.Context, userID string) ([]domain.Account, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.kind, a.currency,
		COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text,
		a.normal_balance FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(
			SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND
				(t.status IN ('posted','reversed') OR (t.status='pending' AND t.kind IN ('stablecoin_conversion','merchant_refund'))))
		WHERE a.user_id=$1 GROUP BY a.id, a.kind, a.currency, a.normal_balance ORDER BY a.kind`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := []domain.Account{}
	for rows.Next() {
		var account domain.Account
		if err := rows.Scan(&account.ID, &account.Kind, &account.Currency, &account.BalanceMinor, &account.NormalBalance); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}

func (s *Service) Wallets(ctx context.Context, userID string) ([]domain.Wallet, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, label, asset, network, address, balance_atomic::text, watch_only
		FROM wallets WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	wallets := []domain.Wallet{}
	for rows.Next() {
		var wallet domain.Wallet
		if err := rows.Scan(&wallet.ID, &wallet.Label, &wallet.Asset, &wallet.Network, &wallet.Address,
			&wallet.BalanceAtomic, &wallet.WatchOnly); err != nil {
			return nil, err
		}
		wallets = append(wallets, wallet)
	}
	return wallets, rows.Err()
}

func (s *Service) CreateWallet(ctx context.Context, userID string, input domain.WalletRequest) (domain.Wallet, error) {
	input.Label = strings.TrimSpace(input.Label)
	input.Address = strings.TrimSpace(input.Address)
	if len(input.Label) < 2 || len(input.Label) > 40 {
		return domain.Wallet{}, domain.NewError("validation", "Wallet label must contain 2–40 characters")
	}
	nativeAsset := map[string]string{"bitcoin": "BTC", "ethereum": "ETH", "solana": "SOL", "litecoin": "LTC", "xrp": "XRP", "tron": "TRX"}[input.Network]
	stablecoin := input.Asset == "USDC" || input.Asset == "USDT"
	stablecoinNetwork := input.Network == "ethereum" || input.Network == "solana" || input.Network == "tron"
	if nativeAsset == "" || input.Asset != nativeAsset && (!stablecoin || !stablecoinNetwork) {
		return domain.Wallet{}, domain.NewError("validation", "The wallet asset is not supported on the selected network")
	}
	if !ledgercore.ValidateAddress(input.Network, input.Address) {
		return domain.Wallet{}, domain.NewError("invalid_address", "Address is invalid for the selected network")
	}
	wallet := domain.Wallet{ID: uuid.NewString(), Label: input.Label, Asset: input.Asset, Network: input.Network,
		Address: input.Address, BalanceAtomic: "0", WatchOnly: true}
	_, err := s.pool.Exec(ctx, `INSERT INTO wallets(id, user_id, label, asset, network, address, balance_atomic, watch_only)
		VALUES($1,$2,$3,$4,$5,$6,0,true)`, wallet.ID, userID, wallet.Label, wallet.Asset, wallet.Network, wallet.Address)
	return wallet, err
}

func (s *Service) Activity(ctx context.Context, userID string, limit int) ([]domain.ActivityItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT t.id, t.kind, t.reference, t.status,
		(CASE WHEN e.direction='credit' THEN e.amount_minor ELSE -e.amount_minor END)::text,
		a.currency, t.kind, t.created_at, COALESCE(c.provider_mode,'') FROM ledger_transactions t
		JOIN ledger_entries e ON e.transaction_id=t.id JOIN accounts a ON a.id=e.account_id
		LEFT JOIN conversions c ON c.ledger_transaction_id=t.id
		WHERE a.user_id=$1 AND (t.status IN ('posted','reversed') OR
			(t.status='pending' AND t.kind='stablecoin_conversion'))
		ORDER BY t.created_at DESC, e.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.ActivityItem{}
	for rows.Next() {
		var item domain.ActivityItem
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Kind, &item.Reference, &item.Status, &item.AmountMinor,
			&item.Currency, &item.Description, &created, &item.ProviderMode); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		item.Description = strings.ReplaceAll(item.Description, "_", " ")
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) Reconciliation(ctx context.Context) (domain.Reconciliation, error) {
	result := domain.Reconciliation{LastCheckedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := s.pool.QueryRow(ctx, `SELECT NOT EXISTS(
		SELECT t.id FROM ledger_transactions t JOIN ledger_entries e ON e.transaction_id=t.id
		GROUP BY t.id HAVING sum(CASE WHEN e.direction='debit' THEN e.amount_minor ELSE -e.amount_minor END) <> 0)`).Scan(&result.LedgerBalanced); err != nil {
		return result, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM reconciliation_breaks WHERE status='open'`).Scan(&result.UnreconciledBreaks); err != nil {
		return result, err
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE published_at IS NULL`).Scan(&result.PendingOutbox)
	return result, err
}

func (s *Service) Dashboard(ctx context.Context, user domain.User, environment string) (domain.Dashboard, error) {
	accounts, err := s.Accounts(ctx, user.ID)
	if err != nil {
		return domain.Dashboard{}, err
	}
	wallets, err := s.Wallets(ctx, user.ID)
	if err != nil {
		return domain.Dashboard{}, err
	}
	activity, err := s.Activity(ctx, user.ID, 8)
	if err != nil {
		return domain.Dashboard{}, err
	}
	reconciliation, err := s.Reconciliation(ctx)
	if err != nil {
		return domain.Dashboard{}, err
	}
	return domain.Dashboard{User: user, Accounts: accounts, Wallets: wallets, RecentActivity: activity,
		Reconciliation: reconciliation, Environment: environment}, nil
}

func (s *Service) DispatchOutboxOnce(ctx context.Context) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id, eventType, aggregateID string
	var payload []byte
	var occurred time.Time
	err = tx.QueryRow(ctx, `SELECT id, event_type, aggregate_id, payload, occurred_at FROM outbox_events
		WHERE published_at IS NULL ORDER BY occurred_at FOR UPDATE SKIP LOCKED LIMIT 1`).
		Scan(&id, &eventType, &aggregateID, &payload, &occurred)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.publisher.Publish(ctx, events.Event{ID: id, Type: eventType, AggregateID: aggregateID, Payload: payload, OccurredAt: occurred}); err != nil {
		_ = tx.Rollback(ctx)
		_, _ = s.pool.Exec(ctx, `UPDATE outbox_events SET attempts=attempts+1, last_error=$2 WHERE id=$1`, id, err.Error())
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE outbox_events SET published_at=now(), attempts=attempts+1, last_error=NULL WHERE id=$1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
