package banking

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

type Service struct {
	pool *pgxpool.Pool
	bank adapters.BankPort
}

func NewService(pool *pgxpool.Pool, bank adapters.BankPort) *Service {
	return &Service{pool: pool, bank: bank}
}

func (s *Service) Accounts(ctx context.Context, userID string) ([]domain.BankAccount, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, provider, provider_account_id, account_number_last4,
		routing_number, currency, status, provider_mode, created_at FROM bank_accounts WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.BankAccount{}
	for rows.Next() {
		var item domain.BankAccount
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Provider, &item.ProviderAccountID, &item.AccountNumberLast4,
			&item.RoutingNumber, &item.Currency, &item.Status, &item.ProviderMode, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) OpenAccount(ctx context.Context, userID string) (domain.BankAccount, error) {
	if existing, err := s.Accounts(ctx, userID); err == nil && len(existing) > 0 {
		return existing[0], nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.BankAccount{}, err
	}
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		_ = tx.Rollback(ctx)
		return domain.BankAccount{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.BankAccount{}, err
	}
	result, err := s.bank.CreateAccount(ctx, userID)
	if err != nil {
		return domain.BankAccount{}, domain.NewError("provider_unavailable", "Sponsor bank account creation failed")
	}
	account := domain.BankAccount{
		ID: uuid.NewString(), Provider: s.bank.Name(), ProviderAccountID: result.ProviderAccountID,
		AccountNumberLast4: result.AccountNumberLast4, RoutingNumber: result.RoutingNumber,
		Currency: "USD", Status: result.Status, ProviderMode: s.bank.Mode(), CreatedAt: ledger.Now(),
	}
	if account.Status != "active" {
		account.Status = "pending"
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO bank_accounts(id, user_id, provider, provider_account_id,
		account_number_last4, routing_number, currency, status, provider_mode)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(provider_account_id) DO NOTHING`, account.ID, userID,
		account.Provider, account.ProviderAccountID, account.AccountNumberLast4, account.RoutingNumber,
		account.Currency, account.Status, account.ProviderMode)
	if err != nil {
		return domain.BankAccount{}, err
	}
	items, err := s.Accounts(ctx, userID)
	if err != nil || len(items) == 0 {
		return domain.BankAccount{}, domain.NewError("provider_unavailable", "Bank account could not be read after creation")
	}
	return items[0], nil
}

func (s *Service) Transfers(ctx context.Context, userID string) ([]domain.BankTransfer, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, bank_account_id, rail, direction, counterparty_name,
		amount_minor::text, status, provider_reference, COALESCE(failure_code,''), early_available,
		provider_mode, created_at, updated_at FROM bank_transfers WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.BankTransfer{}
	for rows.Next() {
		item, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type rowScanner interface{ Scan(...any) error }

func scanTransfer(row rowScanner) (domain.BankTransfer, error) {
	var item domain.BankTransfer
	var created, updated time.Time
	err := row.Scan(&item.ID, &item.BankAccountID, &item.Rail, &item.Direction, &item.CounterpartyName,
		&item.AmountMinor, &item.Status, &item.ProviderReference, &item.FailureCode, &item.EarlyAvailable,
		&item.ProviderMode, &created, &updated)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	item.UpdatedAt = updated.UTC().Format(time.RFC3339)
	return item, err
}

func (s *Service) transferByKey(ctx context.Context, userID, key string) (domain.BankTransfer, error) {
	return scanTransfer(s.pool.QueryRow(ctx, `SELECT id, bank_account_id, rail, direction, counterparty_name,
		amount_minor::text, status, provider_reference, COALESCE(failure_code,''), early_available,
		provider_mode, created_at, updated_at FROM bank_transfers WHERE user_id=$1 AND idempotency_key=$2`, userID, key))
}

func (s *Service) transferByID(ctx context.Context, userID, id string) (domain.BankTransfer, error) {
	return scanTransfer(s.pool.QueryRow(ctx, `SELECT id, bank_account_id, rail, direction, counterparty_name,
		amount_minor::text, status, provider_reference, COALESCE(failure_code,''), early_available,
		provider_mode, created_at, updated_at FROM bank_transfers WHERE user_id=$1 AND id=$2`, userID, id))
}

func validateTransfer(input domain.BankTransferRequest) error {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	input.CounterpartyName = strings.TrimSpace(input.CounterpartyName)
	if len(input.CounterpartyName) < 2 || len(input.CounterpartyName) > 100 || strings.TrimSpace(input.CounterpartyAccountRef) == "" {
		return domain.NewError("validation", "Counterparty details are required")
	}
	limits := map[string]uint64{"ach": 25_000_000, "wire": 100_000_000, "rtp": 10_000_000}
	limit, ok := limits[input.Rail]
	if !ok {
		return domain.NewError("validation", "Rail must be ACH, wire, or RTP")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, limit); err != nil {
		return err
	}
	if input.Direction != "push" && input.Direction != "pull" {
		return domain.NewError("validation", "Direction must be push or pull")
	}
	if input.Rail != "ach" && input.Direction == "pull" {
		return domain.NewError("validation", "Pull transfers are supported only for ACH")
	}
	if input.EarlyAvailable && (input.Rail != "ach" || input.Direction != "pull") {
		return domain.NewError("validation", "Early availability applies only to ACH pulls")
	}
	return nil
}

func (s *Service) CreateTransfer(ctx context.Context, userID string, input domain.BankTransferRequest) (domain.BankTransfer, error) {
	if err := validateTransfer(input); err != nil {
		return domain.BankTransfer{}, err
	}
	input.CounterpartyName = strings.TrimSpace(input.CounterpartyName)
	input.CounterpartyAccountRef = strings.TrimSpace(input.CounterpartyAccountRef)
	canonical, _ := json.Marshal(input)
	requestHash := sha256.Sum256(canonical)
	requestHashText := hex.EncodeToString(requestHash[:])
	var existingHash string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM bank_transfers WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existingHash); err == nil {
		if existingHash != "" && existingHash != requestHashText {
			return domain.BankTransfer{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different transfer instructions")
		}
		return s.transferByKey(ctx, userID, input.IdempotencyKey)
	}
	transferID := uuid.NewString()
	amount := strconv.FormatUint(input.AmountMinor, 10)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.BankTransfer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		return domain.BankTransfer{}, err
	}
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT enabled FROM feature_flags WHERE key=$1`, "banking."+input.Rail).Scan(&enabled); err != nil || !enabled {
		return domain.BankTransfer{}, domain.NewError("rail_disabled", "This transfer rail is currently disabled")
	}
	var frozen bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reconciliation_breaks WHERE status='open'
		AND severity IN ('sev-0','sev-1') AND (rail=$1 OR rail IS NULL))`, input.Rail).Scan(&frozen); err != nil {
		return domain.BankTransfer{}, err
	}
	if frozen {
		return domain.BankTransfer{}, domain.NewError("rail_frozen", "Transfers are paused by an open reconciliation break")
	}
	var accountStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM bank_accounts WHERE id=$1 AND user_id=$2 FOR UPDATE`, input.BankAccountID, userID).Scan(&accountStatus); err != nil {
		return domain.BankTransfer{}, domain.NewError("not_found", "Bank account not found")
	}
	if accountStatus != "active" {
		return domain.BankTransfer{}, domain.NewError("account_unavailable", "Bank account is not active")
	}
	cashID, suspenseID, _, receivableID, err := financialAccountsTx(ctx, tx, userID)
	if err != nil {
		return domain.BankTransfer{}, fmt.Errorf("load financial accounts: %w", err)
	}
	initialStatus := "pending"
	if input.Direction == "push" || input.EarlyAvailable {
		initialStatus = "posted"
	}
	post := ledger.PostInput{
		Reference: "bank_transfer:" + transferID, IdempotencyKey: "bank_transfer:" + input.IdempotencyKey,
		Kind: "bank_" + input.Rail + "_" + input.Direction + "_reserve", Status: initialStatus,
		Metadata: map[string]string{"rail": input.Rail, "direction": input.Direction},
	}
	if input.Direction == "push" {
		balance, err := ledger.AccountBalanceTx(ctx, tx, cashID)
		if err != nil {
			return domain.BankTransfer{}, err
		}
		if balance < input.AmountMinor {
			return domain.BankTransfer{}, domain.NewError("insufficient_funds", "Available cash balance is insufficient")
		}
		post.Entries = []ledger.Entry{{AccountID: cashID, Direction: "debit", AmountMinor: amount}, {AccountID: suspenseID, Direction: "credit", AmountMinor: amount}}
	} else {
		post.Entries = []ledger.Entry{{AccountID: receivableID, Direction: "debit", AmountMinor: amount}, {AccountID: cashID, Direction: "credit", AmountMinor: amount}}
	}
	initial, err := ledger.PostTx(ctx, tx, post)
	if err != nil {
		return domain.BankTransfer{}, fmt.Errorf("post transfer reservation: %w", err)
	}
	localReference := "pending:" + transferID
	_, err = tx.Exec(ctx, `INSERT INTO bank_transfers(id, user_id, bank_account_id, rail, direction,
		counterparty_name, counterparty_account_ref, amount_minor, status, idempotency_key, request_hash,
		provider_reference, early_available, initiated_ledger_id, provider_mode)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,'pending',$9,$10,$11,$12,$13,$14)`, transferID, userID,
		input.BankAccountID, input.Rail, input.Direction, strings.TrimSpace(input.CounterpartyName),
		strings.TrimSpace(input.CounterpartyAccountRef), amount, input.IdempotencyKey, requestHashText, localReference,
		input.EarlyAvailable, initial.TransactionID, s.bank.Mode())
	if err != nil {
		return domain.BankTransfer{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workflow_instances(id, workflow_id, kind, aggregate_id, status, input)
		VALUES($1,$2,'AchTransferSaga',$1,'waiting',$3)`, transferID, "ach-"+transferID, map[string]any{"transferId": transferID, "rail": input.Rail}); err != nil {
		return domain.BankTransfer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.BankTransfer{}, err
	}
	providerReference, providerErr := s.bank.InitiateTransfer(ctx, input, transferID)
	if providerErr != nil {
		_ = s.compensateInitiationFailure(ctx, transferID, "provider_initiation_failed")
		return domain.BankTransfer{}, domain.NewError("provider_unavailable", "Transfer could not be initiated; any reservation has been released")
	}
	_, err = s.pool.Exec(ctx, `UPDATE bank_transfers SET status='initiated', provider_reference=$2, updated_at=now() WHERE id=$1 AND status='pending'`, transferID, providerReference)
	if err != nil {
		return domain.BankTransfer{}, err
	}
	return s.transferByID(ctx, userID, transferID)
}

func financialAccountsTx(ctx context.Context, tx pgx.Tx, userID string) (cash, suspense, fbo, receivable string, err error) {
	if err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cash); err != nil {
		err = fmt.Errorf("customer cash account: %w", err)
		return
	}
	systemAccounts := []struct {
		kind   string
		target *string
	}{{"suspense", &suspense}, {"fbo_settlement", &fbo}, {"ach_receivable", &receivable}}
	for _, account := range systemAccounts {
		if err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind=$1 FOR UPDATE`, account.kind).Scan(account.target); err != nil {
			err = fmt.Errorf("system account %s: %w", account.kind, err)
			return
		}
	}
	return
}

func (s *Service) compensateInitiationFailure(ctx context.Context, transferID, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, direction, initialID string
	var early bool
	if err := tx.QueryRow(ctx, `SELECT user_id, direction, early_available, initiated_ledger_id FROM bank_transfers WHERE id=$1 FOR UPDATE`, transferID).
		Scan(&userID, &direction, &early, &initialID); err != nil {
		return err
	}
	if direction == "push" || early {
		if _, err := ledger.ReverseTx(ctx, tx, initialID, reason); err != nil {
			return err
		}
	} else if err := ledger.TransitionPendingTx(ctx, tx, initialID, "reversed"); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE bank_transfers SET status='failed', failure_code=$2, updated_at=now() WHERE id=$1`, transferID, reason)
	if err != nil {
		return err
	}
	_, _ = tx.Exec(ctx, `UPDATE workflow_instances SET status='compensated', failure_reason=$2, updated_at=now() WHERE aggregate_id=$1`, transferID, reason)
	return tx.Commit(ctx)
}

// ApplyProviderEvent settles or returns a transfer exactly once. provider_events
// and financial effects commit in the same database transaction.
func (s *Service) ApplyProviderEvent(ctx context.Context, eventID, providerReference, outcome, failureCode string) (domain.BankTransfer, error) {
	if eventID == "" || providerReference == "" {
		return domain.BankTransfer{}, domain.NewError("validation", "Provider event and transfer reference are required")
	}
	if outcome != "settled" && outcome != "returned" && outcome != "failed" {
		return domain.BankTransfer{}, domain.NewError("validation", "Outcome must be settled, returned, or failed")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.BankTransfer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var inserted bool
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider, event_id, event_type, payload_hash)
		VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING true`, s.bank.Name(), eventID, "bank.transfer."+outcome, providerReference).Scan(&inserted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			return s.transferByProviderReference(ctx, providerReference)
		}
		return domain.BankTransfer{}, err
	}
	var item domain.BankTransfer
	var created, updated time.Time
	var userID, transferID, direction, initialID string
	var early bool
	var currentStatus, amount string
	err = tx.QueryRow(ctx, `SELECT user_id, id, direction, early_available, initiated_ledger_id, status,
		amount_minor::text, bank_account_id, rail, counterparty_name, provider_mode, created_at, updated_at
		FROM bank_transfers WHERE provider_reference=$1 FOR UPDATE`, providerReference).Scan(
		&userID, &transferID, &direction, &early, &initialID, &currentStatus, &amount,
		&item.BankAccountID, &item.Rail, &item.CounterpartyName, &item.ProviderMode, &created, &updated)
	if err != nil {
		return domain.BankTransfer{}, domain.NewError("not_found", "Transfer for provider reference not found")
	}
	if currentStatus != "initiated" && currentStatus != "pending" {
		return domain.BankTransfer{}, domain.NewError("conflict", "Transfer is already final")
	}
	_, suspenseID, fboID, receivableID, err := financialAccountsTx(ctx, tx, userID)
	if err != nil {
		return domain.BankTransfer{}, err
	}
	if outcome == "settled" {
		if direction == "pull" {
			if !early {
				if err := ledger.TransitionPendingTx(ctx, tx, initialID, "posted"); err != nil {
					return domain.BankTransfer{}, err
				}
			}
			result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
				Reference: "bank_settlement:" + transferID, IdempotencyKey: "bank_settlement:" + transferID,
				Kind: "bank_ach_pull_settlement", Entries: []ledger.Entry{
					{AccountID: fboID, Direction: "debit", AmountMinor: amount},
					{AccountID: receivableID, Direction: "credit", AmountMinor: amount},
				},
			})
			if err != nil {
				return domain.BankTransfer{}, err
			}
			_, err = tx.Exec(ctx, `UPDATE bank_transfers SET settlement_ledger_id=$2 WHERE id=$1`, transferID, result.TransactionID)
			if err != nil {
				return domain.BankTransfer{}, err
			}
		} else {
			result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
				Reference: "bank_settlement:" + transferID, IdempotencyKey: "bank_settlement:" + transferID,
				Kind: "bank_" + item.Rail + "_push_settlement", Entries: []ledger.Entry{
					{AccountID: suspenseID, Direction: "debit", AmountMinor: amount},
					{AccountID: fboID, Direction: "credit", AmountMinor: amount},
				},
			})
			if err != nil {
				return domain.BankTransfer{}, err
			}
			_, err = tx.Exec(ctx, `UPDATE bank_transfers SET settlement_ledger_id=$2 WHERE id=$1`, transferID, result.TransactionID)
			if err != nil {
				return domain.BankTransfer{}, err
			}
		}
	} else {
		if direction == "push" || early {
			if _, err := ledger.ReverseTx(ctx, tx, initialID, "bank transfer "+outcome); err != nil {
				return domain.BankTransfer{}, err
			}
		} else if err := ledger.TransitionPendingTx(ctx, tx, initialID, "reversed"); err != nil {
			return domain.BankTransfer{}, err
		}
	}
	status := outcome
	_, err = tx.Exec(ctx, `UPDATE bank_transfers SET status=$2, failure_code=NULLIF($3,''), provider_event_id=$4, updated_at=now() WHERE id=$1`, transferID, status, failureCode, eventID)
	if err != nil {
		return domain.BankTransfer{}, err
	}
	workflowStatus := "completed"
	if outcome != "settled" {
		workflowStatus = "compensated"
	}
	_, _ = tx.Exec(ctx, `UPDATE workflow_instances SET status=$2, updated_at=now() WHERE aggregate_id=$1`, transferID, workflowStatus)
	_, _ = tx.Exec(ctx, `INSERT INTO notifications(id, user_id, kind, title, body) VALUES($1,$2,'bank_transfer',$3,$4)`, uuid.NewString(), userID, "Bank transfer "+status, fmt.Sprintf("%s transfer of %s minor units is %s", item.Rail, amount, status))
	if err := insertBankEvent(ctx, tx, "bank.transfer."+status, transferID, map[string]any{"transferId": transferID, "providerEventId": eventID}); err != nil {
		return domain.BankTransfer{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, s.bank.Name(), eventID); err != nil {
		return domain.BankTransfer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.BankTransfer{}, err
	}
	return s.transferByID(ctx, userID, transferID)
}

func insertBankEvent(ctx context.Context, tx pgx.Tx, eventType, aggregateID string, payload any) error {
	encoded, err := jsonMarshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(id, event_type, aggregate_id, payload) VALUES($1,$2,$3,$4)`, uuid.NewString(), eventType, aggregateID, encoded)
	return err
}

func jsonMarshal(value any) ([]byte, error) {
	switch v := value.(type) {
	case []byte:
		return v, nil
	default:
		return json.Marshal(v)
	}
}

func (s *Service) transferByProviderReference(ctx context.Context, reference string) (domain.BankTransfer, error) {
	return scanTransfer(s.pool.QueryRow(ctx, `SELECT id, bank_account_id, rail, direction, counterparty_name,
		amount_minor::text, status, provider_reference, COALESCE(failure_code,''), early_available,
		provider_mode, created_at, updated_at FROM bank_transfers WHERE provider_reference=$1`, reference))
}
