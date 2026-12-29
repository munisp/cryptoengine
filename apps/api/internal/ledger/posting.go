package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledgercore"
)

// Entry is one immutable financial movement. AmountMinor is always a positive
// integer in the account currency's smallest unit.
type Entry struct {
	AccountID   string
	Direction   string
	AmountMinor string
}

type PostInput struct {
	Reference      string
	IdempotencyKey string
	Kind           string
	Status         string
	ReversesID     string
	Entries        []Entry
	Metadata       any
}

type PostResult struct {
	TransactionID string
	Created       bool
}

// PostTx is the single posting path used by every product module. The caller's
// database transaction makes the financial entries and operational state atomic.
func PostTx(ctx context.Context, tx pgx.Tx, input PostInput) (PostResult, error) {
	if input.Reference == "" || len(input.IdempotencyKey) < 3 || input.Kind == "" {
		return PostResult{}, domain.NewError("validation", "A reference, kind, and idempotency key are required")
	}
	if input.Status == "" {
		input.Status = "posted"
	}
	if input.Status != "posted" && input.Status != "pending" {
		return PostResult{}, domain.NewError("validation", "A new ledger transaction must be posted or pending")
	}
	if len(input.Entries) < 2 {
		return PostResult{}, domain.NewError("ledger_invariant", "At least two entries are required")
	}
	var debits, credits []uint64
	for _, entry := range input.Entries {
		amount, err := strconv.ParseUint(entry.AmountMinor, 10, 64)
		if err != nil || amount == 0 {
			return PostResult{}, domain.NewError("validation", "Ledger amounts must be positive integer minor units")
		}
		switch entry.Direction {
		case "debit":
			debits = append(debits, amount)
		case "credit":
			credits = append(credits, amount)
		default:
			return PostResult{}, domain.NewError("validation", "Ledger direction must be debit or credit")
		}
	}
	if !ledgercore.ValidateBalanced(debits, credits) {
		return PostResult{}, domain.NewError("ledger_invariant", "Debits and credits must balance")
	}
	metadata := []byte("{}")
	if input.Metadata != nil {
		var err error
		metadata, err = json.Marshal(input.Metadata)
		if err != nil {
			return PostResult{}, err
		}
	}
	id := uuid.NewString()
	var returnedID string
	var reverses any
	if input.ReversesID != "" {
		reverses = input.ReversesID
	}
	err := tx.QueryRow(ctx, `INSERT INTO ledger_transactions(id, reference, idempotency_key, kind, status, reverses_id, metadata)
		VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(idempotency_key) DO NOTHING RETURNING id`,
		id, input.Reference, input.IdempotencyKey, input.Kind, input.Status, reverses, metadata).Scan(&returnedID)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx, `SELECT id FROM ledger_transactions WHERE idempotency_key=$1`, input.IdempotencyKey).Scan(&returnedID); err != nil {
			return PostResult{}, err
		}
		return PostResult{TransactionID: returnedID, Created: false}, nil
	}
	if err != nil {
		return PostResult{}, err
	}
	for _, entry := range input.Entries {
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(transaction_id, account_id, direction, amount_minor)
			VALUES($1,$2,$3,$4)`, returnedID, entry.AccountID, entry.Direction, entry.AmountMinor); err != nil {
			return PostResult{}, err
		}
	}
	if input.Status == "posted" {
		if err := insertOutbox(ctx, tx, "ledger.posted", returnedID, map[string]any{
			"transactionId": returnedID, "reference": input.Reference, "kind": input.Kind,
		}); err != nil {
			return PostResult{}, err
		}
	}
	return PostResult{TransactionID: returnedID, Created: true}, nil
}

func TransitionPendingTx(ctx context.Context, tx pgx.Tx, transactionID, nextStatus string) error {
	if nextStatus != "posted" && nextStatus != "reversed" {
		return domain.NewError("validation", "Pending transaction can only be posted or reversed")
	}
	command, err := tx.Exec(ctx, `UPDATE ledger_transactions SET status=$2 WHERE id=$1 AND status='pending'`, transactionID, nextStatus)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return domain.NewError("conflict", "Pending ledger transaction is no longer available")
	}
	if nextStatus == "posted" {
		return insertOutbox(ctx, tx, "ledger.posted", transactionID, map[string]any{"transactionId": transactionID})
	}
	return nil
}

// ReverseTx preserves the original transaction and appends an inverse set of
// entries. A reversal can itself be replayed safely using the original key.
func ReverseTx(ctx context.Context, tx pgx.Tx, originalID, reason string) (PostResult, error) {
	var reference, key, kind, status string
	if err := tx.QueryRow(ctx, `SELECT reference, idempotency_key, kind, status FROM ledger_transactions WHERE id=$1 FOR UPDATE`, originalID).
		Scan(&reference, &key, &kind, &status); err != nil {
		return PostResult{}, err
	}
	if status != "posted" {
		return PostResult{}, domain.NewError("conflict", "Only posted transactions can be reversed")
	}
	rows, err := tx.Query(ctx, `SELECT account_id, direction, amount_minor::text FROM ledger_entries WHERE transaction_id=$1 ORDER BY id`, originalID)
	if err != nil {
		return PostResult{}, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.AccountID, &entry.Direction, &entry.AmountMinor); err != nil {
			return PostResult{}, err
		}
		if entry.Direction == "debit" {
			entry.Direction = "credit"
		} else {
			entry.Direction = "debit"
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return PostResult{}, err
	}
	return PostTx(ctx, tx, PostInput{
		Reference: "reversal:" + reference, IdempotencyKey: "reversal:" + key,
		Kind: kind + "_reversal", Status: "posted", ReversesID: originalID,
		Entries: entries, Metadata: map[string]string{"reason": reason},
	})
}

func AccountBalanceTx(ctx context.Context, tx pgx.Tx, accountID string) (uint64, error) {
	var value string
	err := tx.QueryRow(ctx, `SELECT COALESCE(sum(CASE
		WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(
			SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND
				(t.status IN ('posted','reversed') OR (t.status='pending' AND t.kind IN ('stablecoin_conversion','merchant_refund'))))
		WHERE a.id=$1 GROUP BY a.id, a.normal_balance`, accountID).Scan(&value)
	if err != nil {
		return 0, err
	}
	balance, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("negative or invalid balance for account %s", accountID)
	}
	return balance, nil
}

func RequireApprovedCustomerTx(ctx context.Context, tx pgx.Tx, userID string) error {
	var status string
	if err := tx.QueryRow(ctx, `SELECT kyc_status FROM users WHERE id=$1`, userID).Scan(&status); err != nil {
		return err
	}
	if status != "approved" {
		return domain.NewError("kyc_required", "Approved KYC is required before moving funds")
	}
	return nil
}

func ValidateAmount(amount uint64, maximum uint64) error {
	if amount == 0 || (maximum > 0 && amount > maximum) {
		return domain.NewError("validation", fmt.Sprintf("Amount must be between 1 and %d minor units", maximum))
	}
	return nil
}

func Now() string { return time.Now().UTC().Format(time.RFC3339) }
