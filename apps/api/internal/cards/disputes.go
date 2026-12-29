package cards

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

const disputeColumns = `id, authorization_id, amount_minor::text, reason, status, provisional_credit, created_at,
	COALESCE(to_char(resolved_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),'')`

type disputeRow interface{ Scan(...any) error }

func scanDispute(row disputeRow) (domain.CardDispute, error) {
	var item domain.CardDispute
	var created time.Time
	err := row.Scan(&item.ID, &item.AuthorizationID, &item.AmountMinor, &item.Reason, &item.Status,
		&item.ProvisionalCredit, &created, &item.ResolvedAt)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	return item, err
}

func (s *Service) Disputes(ctx context.Context, userID string) ([]domain.CardDispute, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+disputeColumns+` FROM card_disputes
		WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.CardDispute{}
	for rows.Next() {
		item, err := scanDispute(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) disputeByID(ctx context.Context, id string) (domain.CardDispute, error) {
	return scanDispute(s.pool.QueryRow(ctx, `SELECT `+disputeColumns+` FROM card_disputes WHERE id=$1`, id))
}

func disputeByKeyTx(ctx context.Context, tx pgx.Tx, userID, key string) (domain.CardDispute, error) {
	return scanDispute(tx.QueryRow(ctx, `SELECT `+disputeColumns+` FROM card_disputes
		WHERE user_id=$1 AND idempotency_key=$2 FOR UPDATE`, userID, key))
}

func sameDisputeRequest(item domain.CardDispute, input domain.DisputeRequest) bool {
	amount, err := strconv.ParseUint(item.AmountMinor, 10, 64)
	return err == nil && item.AuthorizationID == input.AuthorizationID && amount == input.AmountMinor &&
		item.Reason == strings.TrimSpace(input.Reason) && item.ProvisionalCredit == input.ProvisionalCredit
}

func (s *Service) CreateDispute(ctx context.Context, userID string, input domain.DisputeRequest) (domain.CardDispute, error) {
	input.Reason = strings.TrimSpace(input.Reason)
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.CardDispute{}, domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	if len(input.Reason) < 3 || len(input.Reason) > 500 {
		return domain.CardDispute{}, domain.NewError("validation", "Dispute reason must contain 3–500 characters")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, 5_000_000); err != nil {
		return domain.CardDispute{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.CardDispute{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "card-dispute:"+userID+":"+input.IdempotencyKey); err != nil {
		return domain.CardDispute{}, err
	}
	if existing, err := disputeByKeyTx(ctx, tx, userID, input.IdempotencyKey); err == nil {
		if !sameDisputeRequest(existing, input) {
			return domain.CardDispute{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different dispute instructions")
		}
		return existing, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.CardDispute{}, err
	}
	var authorizationID, authorizedText, status string
	if err := tx.QueryRow(ctx, `SELECT a.id,a.amount_minor::text,a.status FROM card_authorizations a
		JOIN cards c ON c.id=a.card_id WHERE a.id=$1 AND c.user_id=$2 FOR UPDATE OF a`, input.AuthorizationID, userID).
		Scan(&authorizationID, &authorizedText, &status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CardDispute{}, domain.NewError("not_found", "Card authorization not found")
		}
		return domain.CardDispute{}, err
	}
	authorized, err := strconv.ParseUint(authorizedText, 10, 64)
	if err != nil {
		return domain.CardDispute{}, domain.NewError("ledger_invariant", "Authorization amount is invalid")
	}
	if status != "cleared" {
		return domain.CardDispute{}, domain.NewError("conflict", "Only a cleared card authorization can be disputed")
	}
	if input.AmountMinor > authorized {
		return domain.CardDispute{}, domain.NewError("validation", "Dispute amount cannot exceed the cleared authorization")
	}
	var existingAuthorization string
	if err := tx.QueryRow(ctx, `SELECT id FROM card_disputes WHERE authorization_id=$1`, authorizationID).Scan(&existingAuthorization); err == nil {
		return domain.CardDispute{}, domain.NewError("dispute_exists", "This authorization already has a dispute")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.CardDispute{}, err
	}
	disputeID := uuid.NewString()
	amount := strconv.FormatUint(input.AmountMinor, 10)
	var provisionalID any
	if input.ProvisionalCredit {
		var cashID, fboID string
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
			return domain.CardDispute{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
			return domain.CardDispute{}, err
		}
		result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
			Reference: "card_dispute_provisional:" + disputeID, IdempotencyKey: "card_dispute_provisional:" + input.IdempotencyKey,
			Kind: "card_dispute_provisional_credit", Entries: []ledger.Entry{
				{AccountID: fboID, Direction: "debit", AmountMinor: amount},
				{AccountID: cashID, Direction: "credit", AmountMinor: amount},
			}, Metadata: map[string]string{"authorizationId": authorizationID},
		})
		if err != nil {
			return domain.CardDispute{}, err
		}
		provisionalID = result.TransactionID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_disputes(id,authorization_id,user_id,amount_minor,reason,
		status,provisional_credit,idempotency_key,provisional_ledger_id)
		VALUES($1,$2,$3,$4,$5,'open',$6,$7,$8)`, disputeID, authorizationID, userID, amount, input.Reason,
		input.ProvisionalCredit, input.IdempotencyKey, provisionalID); err != nil {
		return domain.CardDispute{}, err
	}
	if err := insertCardEvent(ctx, tx, "card.dispute.opened", disputeID, map[string]any{
		"disputeId": disputeID, "authorizationId": authorizationID, "amountMinor": amount, "provisionalCredit": input.ProvisionalCredit,
	}); err != nil {
		return domain.CardDispute{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.CardDispute{}, err
	}
	return s.disputeByID(ctx, disputeID)
}

func (s *Service) ResolveDispute(ctx context.Context, disputeID, outcome string) (domain.CardDispute, error) {
	if outcome != "won" && outcome != "lost" && outcome != "withdrawn" {
		return domain.CardDispute{}, domain.NewError("validation", "Dispute outcome must be won, lost, or withdrawn")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.CardDispute{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, currentStatus, amount, provisionalID string
	var provisional bool
	if err := tx.QueryRow(ctx, `SELECT user_id,status,amount_minor::text,provisional_credit,
		COALESCE(provisional_ledger_id::text,'') FROM card_disputes WHERE id=$1 FOR UPDATE`, disputeID).
		Scan(&userID, &currentStatus, &amount, &provisional, &provisionalID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CardDispute{}, domain.NewError("not_found", "Dispute not found")
		}
		return domain.CardDispute{}, err
	}
	if currentStatus != "open" {
		if currentStatus == outcome {
			return s.disputeByID(ctx, disputeID)
		}
		return domain.CardDispute{}, domain.NewError("conflict", "Dispute has already been resolved")
	}
	var resolutionID any
	if outcome == "won" && !provisional {
		var cashID, fboID string
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
			return domain.CardDispute{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
			return domain.CardDispute{}, err
		}
		result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
			Reference: "card_dispute_won:" + disputeID, IdempotencyKey: "card_dispute_won:" + disputeID,
			Kind: "card_dispute_credit", Entries: []ledger.Entry{
				{AccountID: fboID, Direction: "debit", AmountMinor: amount},
				{AccountID: cashID, Direction: "credit", AmountMinor: amount},
			},
		})
		if err != nil {
			return domain.CardDispute{}, err
		}
		resolutionID = result.TransactionID
	}
	if (outcome == "lost" || outcome == "withdrawn") && provisional {
		value, err := strconv.ParseUint(amount, 10, 64)
		if err != nil {
			return domain.CardDispute{}, domain.NewError("ledger_invariant", "Dispute amount is invalid")
		}
		var cashID string
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
			return domain.CardDispute{}, err
		}
		balance, err := ledger.AccountBalanceTx(ctx, tx, cashID)
		if err != nil {
			return domain.CardDispute{}, err
		}
		if balance < value {
			return domain.CardDispute{}, domain.NewError("insufficient_funds", "Available cash is insufficient to reverse provisional credit; the dispute remains open")
		}
		result, err := ledger.ReverseTx(ctx, tx, provisionalID, "card dispute "+outcome)
		if err != nil {
			return domain.CardDispute{}, err
		}
		resolutionID = result.TransactionID
	}
	if _, err := tx.Exec(ctx, `UPDATE card_disputes SET status=$2,resolution_ledger_id=$3,
		resolved_at=now(),updated_at=now() WHERE id=$1 AND status='open'`, disputeID, outcome, resolutionID); err != nil {
		return domain.CardDispute{}, err
	}
	if err := insertCardEvent(ctx, tx, "card.dispute."+outcome, disputeID, map[string]any{"disputeId": disputeID, "outcome": outcome}); err != nil {
		return domain.CardDispute{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.CardDispute{}, err
	}
	return s.disputeByID(ctx, disputeID)
}
