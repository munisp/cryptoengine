package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/bits"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

type RefundProviderEvent struct {
	EventID             string `json:"eventId"`
	RefundID            string `json:"refundId"`
	ProviderReference   string `json:"providerReference"`
	Outcome             string `json:"outcome"`
	SettlementReference string `json:"settlementReference"`
	FailureCode         string `json:"failureCode"`
}

const refundColumns = `id, checkout_id, amount_minor::text, fee_rebate_minor::text, net_minor::text,
	reason, status, provider, provider_mode, provider_reference, settlement_reference, created_at`

type refundRow interface{ Scan(...any) error }

func scanRefund(row refundRow) (domain.MerchantRefund, error) {
	var item domain.MerchantRefund
	var created time.Time
	err := row.Scan(&item.ID, &item.CheckoutID, &item.AmountMinor, &item.FeeRebateMinor, &item.NetMinor,
		&item.Reason, &item.Status, &item.Provider, &item.ProviderMode, &item.ProviderReference,
		&item.SettlementReference, &created)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	return item, err
}

func (s *Service) Refunds(ctx context.Context, userID string) ([]domain.MerchantRefund, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+refundColumns+` FROM merchant_refunds
		WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.MerchantRefund{}
	for rows.Next() {
		item, err := scanRefund(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) refundByID(ctx context.Context, id string) (domain.MerchantRefund, error) {
	return scanRefund(s.pool.QueryRow(ctx, `SELECT `+refundColumns+` FROM merchant_refunds WHERE id=$1`, id))
}

func refundByKeyTx(ctx context.Context, tx pgx.Tx, userID, key string, lock bool) (domain.MerchantRefund, error) {
	query := `SELECT ` + refundColumns + ` FROM merchant_refunds WHERE user_id=$1 AND idempotency_key=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	return scanRefund(tx.QueryRow(ctx, query, userID, key))
}

func sameRefundRequest(item domain.MerchantRefund, input domain.RefundRequest) bool {
	amount, err := strconv.ParseUint(item.AmountMinor, 10, 64)
	return err == nil && item.CheckoutID == input.CheckoutID && amount == input.AmountMinor && item.Reason == strings.TrimSpace(input.Reason)
}

func proportionalFee(amount, fee, gross uint64) (uint64, error) {
	if gross == 0 {
		return 0, domain.NewError("ledger_invariant", "Checkout gross amount is invalid")
	}
	high, low := bits.Mul64(amount, fee)
	if high != 0 {
		return 0, domain.NewError("ledger_invariant", "Refund fee calculation overflowed")
	}
	return low / gross, nil
}

func (s *Service) CreateRefund(ctx context.Context, userID string, input domain.RefundRequest) (domain.MerchantRefund, error) {
	input.Reason = strings.TrimSpace(input.Reason)
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.MerchantRefund{}, domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	if len(input.Reason) < 2 || len(input.Reason) > 500 {
		return domain.MerchantRefund{}, domain.NewError("validation", "Refund reason must contain 2–500 characters")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, 100_000_000); err != nil {
		return domain.MerchantRefund{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "merchant-refund:"+userID+":"+input.IdempotencyKey); err != nil {
		return domain.MerchantRefund{}, err
	}
	if existing, err := refundByKeyTx(ctx, tx, userID, input.IdempotencyKey, true); err == nil {
		if !sameRefundRequest(existing, input) {
			return domain.MerchantRefund{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different refund instructions")
		}
		return existing, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.MerchantRefund{}, err
	}
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		return domain.MerchantRefund{}, err
	}
	var checkoutID, status, grossText, feeText, refundedText string
	if err := tx.QueryRow(ctx, `SELECT id, status, amount_minor::text, fee_minor::text, refunded_amount_minor::text
		FROM merchant_checkouts WHERE id=$1 AND user_id=$2 FOR UPDATE`, input.CheckoutID, userID).
		Scan(&checkoutID, &status, &grossText, &feeText, &refundedText); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MerchantRefund{}, domain.NewError("not_found", "Checkout not found")
		}
		return domain.MerchantRefund{}, err
	}
	if status != "settled" && status != "partially_refunded" {
		return domain.MerchantRefund{}, domain.NewError("conflict", "Only a settled checkout can be refunded")
	}
	var pending int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM merchant_refunds WHERE checkout_id=$1 AND status='pending'`, checkoutID).Scan(&pending); err != nil {
		return domain.MerchantRefund{}, err
	}
	if pending != 0 {
		return domain.MerchantRefund{}, domain.NewError("refund_pending", "Another refund is awaiting provider settlement")
	}
	gross, err := strconv.ParseUint(grossText, 10, 64)
	if err != nil {
		return domain.MerchantRefund{}, domain.NewError("ledger_invariant", "Checkout amount is invalid")
	}
	fee, err := strconv.ParseUint(feeText, 10, 64)
	if err != nil {
		return domain.MerchantRefund{}, domain.NewError("ledger_invariant", "Checkout fee is invalid")
	}
	refundedBefore, err := strconv.ParseUint(refundedText, 10, 64)
	if err != nil || refundedBefore > gross || input.AmountMinor > gross-refundedBefore {
		return domain.MerchantRefund{}, domain.NewError("refund_exceeded", "Refund exceeds the remaining refundable amount")
	}
	refundedAfter := refundedBefore + input.AmountMinor
	rebateBefore, err := proportionalFee(refundedBefore, fee, gross)
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	rebateAfter, err := proportionalFee(refundedAfter, fee, gross)
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	rebate := rebateAfter - rebateBefore
	net := input.AmountMinor - rebate
	var cashID, fboID, revenueID string
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
		return domain.MerchantRefund{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
		return domain.MerchantRefund{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='revenue_fees' FOR UPDATE`).Scan(&revenueID); err != nil {
		return domain.MerchantRefund{}, err
	}
	balance, err := ledger.AccountBalanceTx(ctx, tx, cashID)
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	if balance < net {
		return domain.MerchantRefund{}, domain.NewError("insufficient_funds", "Available merchant cash is insufficient for the net refund")
	}
	refundID := uuid.NewString()
	execution, err := s.refunds.ExecuteRefund(ctx, adapters.CheckoutRefundRequest{
		RefundID: refundID, CheckoutID: checkoutID, IdempotencyKey: input.IdempotencyKey, UserID: userID,
		AmountMinor: input.AmountMinor, FeeRebateMinor: rebate, NetMinor: net, Reason: input.Reason,
	})
	if err != nil {
		return domain.MerchantRefund{}, domain.NewError("provider_unavailable", "Checkout provider could not execute the refund")
	}
	execution.ProviderReference = strings.TrimSpace(execution.ProviderReference)
	execution.SettlementReference = strings.TrimSpace(execution.SettlementReference)
	if execution.ProviderReference == "" || execution.Status != "completed" && execution.Status != "pending" ||
		s.refunds.Mode() == "live" && execution.Status != "pending" || execution.Status == "completed" && execution.SettlementReference == "" {
		return domain.MerchantRefund{}, domain.NewError("provider_unavailable", "Checkout provider returned an invalid refund execution")
	}
	entries := []ledger.Entry{
		{AccountID: cashID, Direction: "debit", AmountMinor: strconv.FormatUint(net, 10)},
		{AccountID: revenueID, Direction: "debit", AmountMinor: strconv.FormatUint(rebate, 10)},
		{AccountID: fboID, Direction: "credit", AmountMinor: strconv.FormatUint(input.AmountMinor, 10)},
	}
	filtered := entries[:0]
	for _, entry := range entries {
		if entry.AmountMinor != "0" {
			filtered = append(filtered, entry)
		}
	}
	ledgerStatus := "pending"
	if execution.Status == "completed" {
		ledgerStatus = "posted"
	}
	posted, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "merchant_refund:" + refundID, IdempotencyKey: "merchant_refund:" + input.IdempotencyKey,
		Kind: "merchant_refund", Status: ledgerStatus, Entries: filtered,
		Metadata: map[string]string{"checkoutId": checkoutID, "providerMode": s.refunds.Mode()},
	})
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO merchant_refunds(id, checkout_id, user_id, amount_minor,
		fee_rebate_minor, net_minor, reason, status, provider, provider_mode, provider_reference,
		settlement_reference, idempotency_key, ledger_transaction_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, refundID, checkoutID, userID,
		input.AmountMinor, rebate, net, input.Reason, execution.Status, s.refunds.Name(), s.refunds.Mode(),
		execution.ProviderReference, execution.SettlementReference, input.IdempotencyKey, posted.TransactionID); err != nil {
		return domain.MerchantRefund{}, err
	}
	if execution.Status == "completed" {
		if err := applyCompletedRefundTx(ctx, tx, checkoutID, input.AmountMinor); err != nil {
			return domain.MerchantRefund{}, err
		}
	}
	if err := insertBusinessEvent(ctx, tx, "merchant.refund."+execution.Status, refundID, map[string]any{
		"refundId": refundID, "checkoutId": checkoutID, "amountMinor": input.AmountMinor,
		"feeRebateMinor": rebate, "netMinor": net, "providerMode": s.refunds.Mode(),
	}); err != nil {
		return domain.MerchantRefund{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MerchantRefund{}, err
	}
	return s.refundByID(ctx, refundID)
}

func applyCompletedRefundTx(ctx context.Context, tx pgx.Tx, checkoutID string, amount uint64) error {
	command, err := tx.Exec(ctx, `UPDATE merchant_checkouts SET
		refunded_amount_minor=refunded_amount_minor+$2,
		status=CASE WHEN refunded_amount_minor+$2=amount_minor THEN 'refunded' ELSE 'partially_refunded' END
		WHERE id=$1 AND status IN ('settled','partially_refunded') AND refunded_amount_minor+$2<=amount_minor`, checkoutID, amount)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return domain.NewError("conflict", "Checkout refundable capacity changed")
	}
	return nil
}

func (s *Service) ApplyRefundProviderEvent(ctx context.Context, input RefundProviderEvent) (domain.MerchantRefund, error) {
	input.ProviderReference = strings.TrimSpace(input.ProviderReference)
	input.SettlementReference = strings.TrimSpace(input.SettlementReference)
	if input.EventID == "" || input.RefundID == "" || input.ProviderReference == "" || input.Outcome != "completed" && input.Outcome != "failed" {
		return domain.MerchantRefund{}, domain.NewError("validation", "A valid refund event, provider reference, and outcome are required")
	}
	if input.Outcome == "completed" && input.SettlementReference == "" {
		return domain.MerchantRefund{}, domain.NewError("validation", "Completed refunds require a settlement reference")
	}
	encoded, _ := json.Marshal(input)
	digest := sha256.Sum256(encoded)
	payloadHash := hex.EncodeToString(digest[:])
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MerchantRefund{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, checkoutID, provider, providerReference, providerMode, currentStatus, ledgerID string
	var amount uint64
	if err := tx.QueryRow(ctx, `SELECT user_id, checkout_id, provider, provider_reference, provider_mode,
		status, ledger_transaction_id, amount_minor FROM merchant_refunds WHERE id=$1 FOR UPDATE`, input.RefundID).
		Scan(&userID, &checkoutID, &provider, &providerReference, &providerMode, &currentStatus, &ledgerID, &amount); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MerchantRefund{}, domain.NewError("not_found", "Refund not found")
		}
		return domain.MerchantRefund{}, err
	}
	if providerReference != input.ProviderReference {
		return domain.MerchantRefund{}, domain.NewError("provider_mismatch", "Checkout provider reference does not match the refund")
	}
	var eventHash string
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider,event_id,event_type,payload_hash)
		VALUES($1,$2,'checkout.refund',$3) ON CONFLICT(provider,event_id) DO NOTHING RETURNING payload_hash`, provider, input.EventID, payloadHash).Scan(&eventHash); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.MerchantRefund{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT payload_hash FROM provider_events WHERE provider=$1 AND event_id=$2`, provider, input.EventID).Scan(&eventHash); err != nil {
			return domain.MerchantRefund{}, err
		}
		if eventHash != payloadHash {
			return domain.MerchantRefund{}, domain.NewError("idempotency_conflict", "Checkout event ID was reused with different evidence")
		}
		return s.refundByID(ctx, input.RefundID)
	}
	if currentStatus != "pending" {
		if currentStatus == input.Outcome {
			if _, err := tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, provider, input.EventID); err != nil {
				return domain.MerchantRefund{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return domain.MerchantRefund{}, err
			}
			return s.refundByID(ctx, input.RefundID)
		}
		return domain.MerchantRefund{}, domain.NewError("conflict", "Refund has already reached a different terminal state")
	}
	if providerMode == "live" && strings.HasPrefix(strings.ToLower(input.SettlementReference), "simulated:") {
		return domain.MerchantRefund{}, domain.NewError("invalid_settlement", "Live refund completion cannot use a simulated settlement reference")
	}
	if input.Outcome == "completed" {
		if err := ledger.TransitionPendingTx(ctx, tx, ledgerID, "posted"); err != nil {
			return domain.MerchantRefund{}, err
		}
		if err := applyCompletedRefundTx(ctx, tx, checkoutID, amount); err != nil {
			return domain.MerchantRefund{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE merchant_refunds SET status='completed', settlement_reference=$2, updated_at=now()
			WHERE id=$1 AND status='pending'`, input.RefundID, input.SettlementReference); err != nil {
			return domain.MerchantRefund{}, err
		}
	} else {
		rows, err := tx.Query(ctx, `SELECT account_id,direction,amount_minor FROM ledger_entries WHERE transaction_id=$1 ORDER BY id`, ledgerID)
		if err != nil {
			return domain.MerchantRefund{}, err
		}
		type offset struct {
			accountID string
			direction string
			amount    string
		}
		offsets := []offset{}
		for rows.Next() {
			var entry offset
			if err := rows.Scan(&entry.accountID, &entry.direction, &entry.amount); err != nil {
				rows.Close()
				return domain.MerchantRefund{}, err
			}
			if entry.direction == "debit" {
				entry.direction = "credit"
			} else {
				entry.direction = "debit"
			}
			offsets = append(offsets, entry)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return domain.MerchantRefund{}, err
		}
		for _, entry := range offsets {
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(transaction_id,account_id,direction,amount_minor)
				VALUES($1,$2,$3,$4)`, ledgerID, entry.accountID, entry.direction, entry.amount); err != nil {
				return domain.MerchantRefund{}, err
			}
		}
		if err := ledger.TransitionPendingTx(ctx, tx, ledgerID, "reversed"); err != nil {
			return domain.MerchantRefund{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE merchant_refunds SET status='failed', updated_at=now() WHERE id=$1 AND status='pending'`, input.RefundID); err != nil {
			return domain.MerchantRefund{}, err
		}
	}
	if err := insertBusinessEvent(ctx, tx, "merchant.refund."+input.Outcome, input.RefundID, map[string]any{
		"refundId": input.RefundID, "checkoutId": checkoutID, "providerEventId": input.EventID, "failureCode": input.FailureCode,
	}); err != nil {
		return domain.MerchantRefund{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, provider, input.EventID); err != nil {
		return domain.MerchantRefund{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MerchantRefund{}, err
	}
	return s.refundByID(ctx, input.RefundID)
}
