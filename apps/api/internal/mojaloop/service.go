package mojaloop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	pool           *pgxpool.Pool
	connector      adapters.MojaloopPort
	callbackSecret string
}

func NewService(pool *pgxpool.Pool, connector adapters.MojaloopPort, callbackSecret string) *Service {
	return &Service{pool: pool, connector: connector, callbackSecret: callbackSecret}
}

func (s *Service) ValidCallback(body []byte, signature string) bool {
	if s.callbackSecret == "" || !strings.HasPrefix(signature, "sha256=") {
		return false
	}
	expected, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.callbackSecret))
	_, _ = mac.Write(body)
	return hmac.Equal(expected, mac.Sum(nil))
}

type rowScanner interface{ Scan(...any) error }

func scanTransfer(row rowScanner) (domain.MojaloopTransfer, error) {
	var item domain.MojaloopTransfer
	var created, updated time.Time
	err := row.Scan(&item.ID, &item.PayeeFSPID, &item.PayeePartyID, &item.AmountMinor, &item.Currency,
		&item.State, &item.ProviderReference, &item.ProviderMode, &item.FailureCode, &created, &updated)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	item.UpdatedAt = updated.UTC().Format(time.RFC3339)
	return item, err
}

const transferColumns = `id, payee_fsp_id, payee_party_id, amount_minor::text, currency, state,
	provider_reference, provider_mode, COALESCE(failure_code,''), created_at, updated_at`

func (s *Service) transferByKey(ctx context.Context, userID, key string) (domain.MojaloopTransfer, error) {
	return scanTransfer(s.pool.QueryRow(ctx, `SELECT `+transferColumns+` FROM mojaloop_transfers WHERE user_id=$1 AND idempotency_key=$2`, userID, key))
}

func (s *Service) transferByID(ctx context.Context, id string) (domain.MojaloopTransfer, error) {
	return scanTransfer(s.pool.QueryRow(ctx, `SELECT `+transferColumns+` FROM mojaloop_transfers WHERE id=$1`, id))
}

func (s *Service) Transfers(ctx context.Context, userID string) ([]domain.MojaloopTransfer, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+transferColumns+` FROM mojaloop_transfers WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.MojaloopTransfer{}
	for rows.Next() {
		item, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func validate(input domain.MojaloopTransferRequest) error {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	if len(strings.TrimSpace(input.PayeeFSPID)) < 2 || len(input.PayeeFSPID) > 64 || len(strings.TrimSpace(input.PayeePartyID)) < 2 || len(input.PayeePartyID) > 128 {
		return domain.NewError("validation", "Payee FSP and party identifiers are required")
	}
	if input.Currency != "USD" {
		return domain.NewError("validation", "This ledger currently supports USD Mojaloop transfers")
	}
	return ledger.ValidateAmount(input.AmountMinor, 100_000_000)
}

func accountForUpdate(ctx context.Context, tx pgx.Tx, userID, kind string) (string, error) {
	var id string
	var err error
	if userID == "" {
		err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind=$1 FOR UPDATE`, kind).Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind=$2 FOR UPDATE`, userID, kind).Scan(&id)
	}
	return id, err
}

func (s *Service) CreateTransfer(ctx context.Context, userID string, input domain.MojaloopTransferRequest) (domain.MojaloopTransfer, error) {
	if err := validate(input); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	input.PayeeFSPID = strings.TrimSpace(input.PayeeFSPID)
	input.PayeePartyID = strings.TrimSpace(input.PayeePartyID)
	canonical, _ := json.Marshal(input)
	digest := sha256.Sum256(canonical)
	requestHash := hex.EncodeToString(digest[:])
	var existingHash string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM mojaloop_transfers WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existingHash); err == nil {
		if existingHash != requestHash {
			return domain.MojaloopTransfer{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different transfer instructions")
		}
		return s.transferByKey(ctx, userID, input.IdempotencyKey)
	}

	transferID := uuid.NewString()
	amount := strconv.FormatUint(input.AmountMinor, 10)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	var frozen bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reconciliation_breaks WHERE status='open' AND severity IN ('sev-0','sev-1') AND rail IS NULL)`).Scan(&frozen); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	if frozen {
		return domain.MojaloopTransfer{}, domain.NewError("rail_frozen", "Transfers are paused by an open reconciliation break")
	}
	cashID, err := accountForUpdate(ctx, tx, userID, "user_cash")
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	suspenseID, err := accountForUpdate(ctx, tx, "", "suspense")
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	balance, err := ledger.AccountBalanceTx(ctx, tx, cashID)
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	if balance < input.AmountMinor {
		return domain.MojaloopTransfer{}, domain.NewError("insufficient_funds", "Available cash balance is insufficient")
	}
	reservation, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "mojaloop_reservation:" + transferID, IdempotencyKey: "mojaloop_reservation:" + input.IdempotencyKey,
		Kind: "mojaloop_reservation", Status: "posted", Metadata: map[string]string{"payeeFspId": input.PayeeFSPID},
		Entries: []ledger.Entry{{AccountID: cashID, Direction: "debit", AmountMinor: amount}, {AccountID: suspenseID, Direction: "credit", AmountMinor: amount}},
	})
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO mojaloop_transfers(id, user_id, payee_fsp_id, payee_party_id,
		amount_minor, currency, state, idempotency_key, request_hash, provider_reference, reservation_ledger_id, provider_mode)
		VALUES($1,$2,$3,$4,$5,'USD','RECEIVED',$6,$7,$8,$9,$10)`, transferID, userID, input.PayeeFSPID,
		input.PayeePartyID, amount, input.IdempotencyKey, requestHash, "pending:"+transferID, reservation.TransactionID, s.connector.Mode())
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MojaloopTransfer{}, err
	}

	providerReference, err := s.connector.Prepare(ctx, userID, input, transferID)
	if err != nil {
		_ = s.abortReservation(ctx, transferID, "provider_preparation_failed")
		return domain.MojaloopTransfer{}, domain.NewError("provider_unavailable", "Mojaloop preparation failed; the local reservation was released")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE mojaloop_transfers SET state='RESERVED', provider_reference=$2, updated_at=now() WHERE id=$1 AND state='RECEIVED'`, transferID, providerReference); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	return s.transferByID(ctx, transferID)
}

func (s *Service) abortReservation(ctx context.Context, transferID, reason string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var reservationID string
	if err := tx.QueryRow(ctx, `SELECT reservation_ledger_id FROM mojaloop_transfers WHERE id=$1 AND state IN ('RECEIVED','RESERVED') FOR UPDATE`, transferID).Scan(&reservationID); err != nil {
		return err
	}
	if _, err := ledger.ReverseTx(ctx, tx, reservationID, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE mojaloop_transfers SET state='ABORTED', failure_code=$2, updated_at=now() WHERE id=$1`, transferID, reason); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) ApplyCallback(ctx context.Context, input domain.MojaloopCallback) (domain.MojaloopTransfer, error) {
	if input.EventID == "" || input.TransferID == "" {
		return domain.MojaloopTransfer{}, domain.NewError("validation", "Event and transfer identifiers are required")
	}
	input.TransferState = strings.ToUpper(strings.TrimSpace(input.TransferState))
	if input.TransferState != "COMMITTED" && input.TransferState != "ABORTED" {
		return domain.MojaloopTransfer{}, domain.NewError("validation", "Callback state must be COMMITTED or ABORTED")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var inserted bool
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider, event_id, event_type, payload_hash)
		VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING true`, s.connector.Name(), input.EventID, "mojaloop.transfer."+input.TransferState, input.TransferID).Scan(&inserted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			return s.transferByID(ctx, input.TransferID)
		}
		return domain.MojaloopTransfer{}, err
	}
	var amount, currentState, reservationID, providerReference, providerMode string
	if err := tx.QueryRow(ctx, `SELECT amount_minor::text, state, reservation_ledger_id, provider_reference, provider_mode
		FROM mojaloop_transfers WHERE id=$1 FOR UPDATE`, input.TransferID).Scan(&amount, &currentState, &reservationID, &providerReference, &providerMode); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MojaloopTransfer{}, domain.NewError("not_found", "Mojaloop transfer not found")
		}
		return domain.MojaloopTransfer{}, err
	}
	if currentState == input.TransferState {
		_ = tx.Rollback(ctx)
		return s.transferByID(ctx, input.TransferID)
	}
	if currentState != "RESERVED" {
		return domain.MojaloopTransfer{}, domain.NewError("conflict", "Mojaloop transfer cannot transition from "+currentState+" to "+input.TransferState)
	}

	settlementID := ""
	if input.TransferState == "COMMITTED" {
		suspenseID, err := accountForUpdate(ctx, tx, "", "suspense")
		if err != nil {
			return domain.MojaloopTransfer{}, err
		}
		fboID, err := accountForUpdate(ctx, tx, "", "fbo_settlement")
		if err != nil {
			return domain.MojaloopTransfer{}, err
		}
		settlement, err := ledger.PostTx(ctx, tx, ledger.PostInput{
			Reference: "mojaloop_settlement:" + input.TransferID, IdempotencyKey: "mojaloop_settlement:" + input.EventID,
			Kind: "mojaloop_settlement", Status: "posted",
			Entries: []ledger.Entry{{AccountID: suspenseID, Direction: "debit", AmountMinor: amount}, {AccountID: fboID, Direction: "credit", AmountMinor: amount}},
		})
		if err != nil {
			return domain.MojaloopTransfer{}, err
		}
		settlementID = settlement.TransactionID
	} else {
		if _, err := ledger.ReverseTx(ctx, tx, reservationID, "mojaloop_aborted"); err != nil {
			return domain.MojaloopTransfer{}, err
		}
	}
	failureCode := ""
	if input.TransferState == "ABORTED" {
		failureCode = input.ErrorCode
		if failureCode == "" {
			failureCode = "mojaloop_aborted"
		}
	}
	_, err = tx.Exec(ctx, `UPDATE mojaloop_transfers SET state=$2, settlement_ledger_id=NULLIF($3,'')::uuid,
		failure_code=NULLIF($4,''), updated_at=now() WHERE id=$1`, input.TransferID, input.TransferState, settlementID, failureCode)
	if err != nil {
		return domain.MojaloopTransfer{}, err
	}
	payload, _ := json.Marshal(map[string]any{"transferId": input.TransferID, "state": input.TransferState, "providerReference": providerReference, "providerMode": providerMode})
	if _, err := tx.Exec(ctx, `INSERT INTO outbox_events(id, event_type, aggregate_id, payload) VALUES($1,$2,$3,$4)`, uuid.NewString(), "mojaloop.transfer."+strings.ToLower(input.TransferState), input.TransferID, payload); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MojaloopTransfer{}, err
	}
	return s.transferByID(ctx, input.TransferID)
}
