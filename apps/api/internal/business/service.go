package business

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/ledgercore"
)

type Service struct {
	pool         *pgxpool.Pool
	checkoutMode string
	refunds      adapters.CheckoutRefundPort
}

func NewService(pool *pgxpool.Pool, checkoutMode string, refundAdapters ...adapters.CheckoutRefundPort) *Service {
	refundAdapter := adapters.CheckoutRefundPort(adapters.SandboxCheckoutRefund{})
	if len(refundAdapters) > 0 && refundAdapters[0] != nil {
		refundAdapter = refundAdapters[0]
		checkoutMode = refundAdapter.Mode()
	}
	return &Service{pool: pool, checkoutMode: checkoutMode, refunds: refundAdapter}
}

func (s *Service) Invoices(ctx context.Context, userID string) ([]domain.Invoice, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, invoice_number, customer_name, customer_email, currency,
		subtotal_minor::text, tax_minor::text, total_minor::text, status, recurrence, due_at,
		COALESCE(to_char(next_issue_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),''),
		public_token, created_at FROM invoices WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.Invoice{}
	for rows.Next() {
		var item domain.Invoice
		var due, created time.Time
		if err := rows.Scan(&item.ID, &item.InvoiceNumber, &item.CustomerName, &item.CustomerEmail,
			&item.Currency, &item.SubtotalMinor, &item.TaxMinor, &item.TotalMinor, &item.Status,
			&item.Recurrence, &due, &item.NextIssueAt, &item.PublicToken, &created); err != nil {
			return nil, err
		}
		item.DueAt = due.UTC().Format(time.RFC3339)
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		item.Items = []domain.InvoiceItem{}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for index := range items {
		itemRows, err := s.pool.Query(ctx, `SELECT id, description, quantity, unit_amount_minor::text, amount_minor::text FROM invoice_items WHERE invoice_id=$1 ORDER BY id`, items[index].ID)
		if err != nil {
			return nil, err
		}
		for itemRows.Next() {
			var line domain.InvoiceItem
			var unit string
			if err := itemRows.Scan(&line.ID, &line.Description, &line.Quantity, &unit, &line.AmountMinor); err != nil {
				itemRows.Close()
				return nil, err
			}
			line.UnitAmountMinor, _ = strconv.ParseUint(unit, 10, 64)
			items[index].Items = append(items[index].Items, line)
		}
		itemRows.Close()
	}
	return items, nil
}

func (s *Service) CreateInvoice(ctx context.Context, userID string, input domain.InvoiceRequest) (domain.Invoice, error) {
	input.CustomerName = strings.TrimSpace(input.CustomerName)
	input.CustomerEmail = strings.TrimSpace(input.CustomerEmail)
	if len(input.CustomerName) < 2 || len(input.CustomerName) > 120 {
		return domain.Invoice{}, domain.NewError("validation", "Customer name is required")
	}
	if _, err := mail.ParseAddress(input.CustomerEmail); err != nil {
		return domain.Invoice{}, domain.NewError("validation", "A valid customer email is required")
	}
	if len(input.Items) == 0 || len(input.Items) > 100 {
		return domain.Invoice{}, domain.NewError("validation", "Invoice requires 1–100 line items")
	}
	if input.Recurrence == "" {
		input.Recurrence = "none"
	}
	if input.Recurrence != "none" && input.Recurrence != "weekly" && input.Recurrence != "monthly" && input.Recurrence != "yearly" {
		return domain.Invoice{}, domain.NewError("validation", "Recurrence must be none, weekly, monthly, or yearly")
	}
	due, err := time.Parse(time.RFC3339, input.DueAt)
	if err != nil || due.Before(time.Now().Add(-24*time.Hour)) {
		return domain.Invoice{}, domain.NewError("validation", "A valid current or future RFC3339 due date is required")
	}
	var subtotal uint64
	for index := range input.Items {
		line := &input.Items[index]
		line.Description = strings.TrimSpace(line.Description)
		if len(line.Description) < 2 || len(line.Description) > 200 || line.Quantity <= 0 || line.Quantity > 10_000 {
			return domain.Invoice{}, domain.NewError("validation", "Each invoice item requires a description and valid quantity")
		}
		if line.UnitAmountMinor > math.MaxUint64/uint64(line.Quantity) {
			return domain.Invoice{}, domain.NewError("validation", "Invoice amount is too large")
		}
		amount := line.UnitAmountMinor * uint64(line.Quantity)
		if math.MaxUint64-subtotal < amount {
			return domain.Invoice{}, domain.NewError("validation", "Invoice total is too large")
		}
		subtotal += amount
		line.AmountMinor = strconv.FormatUint(amount, 10)
	}
	if subtotal == 0 || math.MaxUint64-subtotal < input.TaxMinor || subtotal+input.TaxMinor > 100_000_000 {
		return domain.Invoice{}, domain.NewError("validation", "Invoice total must be positive and no more than 100,000,000 minor units")
	}
	id := uuid.NewString()
	status := "draft"
	var nextIssue any
	if input.Publish {
		status = "open"
		if input.Recurrence != "none" {
			nextIssue = nextRecurrence(due, input.Recurrence)
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	invoiceNumber := "INV-" + strings.ToUpper(uuid.NewString()[:8])
	_, err = tx.Exec(ctx, `INSERT INTO invoices(id, user_id, invoice_number, customer_name, customer_email,
		subtotal_minor, tax_minor, total_minor, status, recurrence, due_at, next_issue_at, public_token)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, userID, invoiceNumber, input.CustomerName,
		input.CustomerEmail, subtotal, input.TaxMinor, subtotal+input.TaxMinor, status, input.Recurrence,
		due, nextIssue, uuid.NewString()+uuid.NewString())
	if err != nil {
		return domain.Invoice{}, err
	}
	for _, line := range input.Items {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_items(id, invoice_id, description, quantity, unit_amount_minor, amount_minor)
			VALUES($1,$2,$3,$4,$5,$6)`, uuid.NewString(), id, line.Description, line.Quantity, line.UnitAmountMinor, line.AmountMinor); err != nil {
			return domain.Invoice{}, err
		}
	}
	if err := insertBusinessEvent(ctx, tx, "invoice."+status, id, map[string]any{"invoiceId": id, "totalMinor": subtotal + input.TaxMinor}); err != nil {
		return domain.Invoice{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Invoice{}, err
	}
	return s.invoiceByID(ctx, userID, id)
}

func nextRecurrence(value time.Time, recurrence string) time.Time {
	switch recurrence {
	case "weekly":
		return value.AddDate(0, 0, 7)
	case "monthly":
		return value.AddDate(0, 1, 0)
	case "yearly":
		return value.AddDate(1, 0, 0)
	default:
		return value
	}
}

func (s *Service) invoiceByID(ctx context.Context, userID, id string) (domain.Invoice, error) {
	items, err := s.Invoices(ctx, userID)
	if err != nil {
		return domain.Invoice{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return domain.Invoice{}, domain.NewError("not_found", "Invoice not found")
}

func (s *Service) MarkInvoicePaid(ctx context.Context, userID, invoiceID string) (domain.Invoice, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status, amount string
	if err := tx.QueryRow(ctx, `SELECT status, total_minor::text FROM invoices WHERE id=$1 AND user_id=$2 FOR UPDATE`, invoiceID, userID).Scan(&status, &amount); err != nil {
		return domain.Invoice{}, domain.NewError("not_found", "Invoice not found")
	}
	if status == "paid" {
		_ = tx.Rollback(ctx)
		return s.invoiceByID(ctx, userID, invoiceID)
	}
	if status != "open" && status != "overdue" {
		return domain.Invoice{}, domain.NewError("conflict", "Only an open invoice can be paid")
	}
	var cashID, fboID string
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
		return domain.Invoice{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
		return domain.Invoice{}, err
	}
	result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "invoice_payment:" + invoiceID, IdempotencyKey: "invoice_payment:" + invoiceID,
		Kind: "invoice_payment", Entries: []ledger.Entry{
			{AccountID: fboID, Direction: "debit", AmountMinor: amount},
			{AccountID: cashID, Direction: "credit", AmountMinor: amount},
		},
	})
	if err != nil {
		return domain.Invoice{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE invoices SET status='paid', paid_at=now(), ledger_transaction_id=$2, updated_at=now() WHERE id=$1`, invoiceID, result.TransactionID); err != nil {
		return domain.Invoice{}, err
	}
	if err := insertBusinessEvent(ctx, tx, "invoice.paid", invoiceID, map[string]any{"invoiceId": invoiceID}); err != nil {
		return domain.Invoice{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Invoice{}, err
	}
	return s.invoiceByID(ctx, userID, invoiceID)
}

func (s *Service) GenerateRecurring(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id FROM invoices WHERE recurrence<>'none'
		AND status IN ('open','paid') AND next_issue_at<=now() ORDER BY next_issue_at LIMIT 50`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type parent struct{ id, userID string }
	parents := []parent{}
	for rows.Next() {
		var p parent
		if err := rows.Scan(&p.id, &p.userID); err != nil {
			return 0, err
		}
		parents = append(parents, p)
	}
	rows.Close()
	created := 0
	for _, p := range parents {
		if err := s.cloneRecurring(ctx, p.id, p.userID); err != nil {
			return created, err
		}
		created++
	}
	return created, nil
}

func (s *Service) cloneRecurring(ctx context.Context, parentID, userID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var name, email, recurrence, subtotal, tax, total string
	var due, next time.Time
	if err := tx.QueryRow(ctx, `SELECT customer_name, customer_email, recurrence, subtotal_minor::text,
		tax_minor::text, total_minor::text, due_at, next_issue_at FROM invoices
		WHERE id=$1 AND user_id=$2 FOR UPDATE`, parentID, userID).Scan(&name, &email, &recurrence, &subtotal, &tax, &total, &due, &next); err != nil {
		return err
	}
	if next.After(time.Now()) {
		return nil
	}
	newID := uuid.NewString()
	newDue := nextRecurrence(due, recurrence)
	following := nextRecurrence(next, recurrence)
	if _, err := tx.Exec(ctx, `INSERT INTO invoices(id, user_id, invoice_number, customer_name, customer_email,
		subtotal_minor, tax_minor, total_minor, status, recurrence, due_at, next_issue_at, public_token)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,'open',$9,$10,$11,$12)`, newID, userID,
		"INV-"+strings.ToUpper(uuid.NewString()[:8]), name, email, subtotal, tax, total, recurrence, newDue, following, uuid.NewString()+uuid.NewString()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO invoice_items(id, invoice_id, description, quantity, unit_amount_minor, amount_minor)
		SELECT gen_random_uuid(), $1, description, quantity, unit_amount_minor, amount_minor FROM invoice_items WHERE invoice_id=$2`, newID, parentID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE invoices SET next_issue_at=$2, updated_at=now() WHERE id=$1`, parentID, following); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) CreateExpense(ctx context.Context, userID string, input domain.ExpenseRequest) (domain.Expense, error) {
	input.MerchantName = strings.TrimSpace(input.MerchantName)
	input.Category = strings.ToLower(strings.TrimSpace(input.Category))
	if len(input.MerchantName) < 2 || len(input.Category) < 2 || len(input.Notes) > 1000 {
		return domain.Expense{}, domain.NewError("validation", "Merchant, category, and notes within 1,000 characters are required")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, 100_000_000); err != nil {
		return domain.Expense{}, err
	}
	if input.TaxMinor > input.AmountMinor {
		return domain.Expense{}, domain.NewError("validation", "Tax cannot exceed the expense amount")
	}
	incurred, err := time.Parse(time.RFC3339, input.IncurredAt)
	if err != nil || incurred.After(time.Now().Add(24*time.Hour)) {
		return domain.Expense{}, domain.NewError("validation", "A valid incurred timestamp is required")
	}
	id := uuid.NewString()
	_, err = s.pool.Exec(ctx, `INSERT INTO expenses(id, user_id, merchant_name, category, amount_minor, tax_minor, notes, incurred_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, userID, input.MerchantName, input.Category, input.AmountMinor, input.TaxMinor, strings.TrimSpace(input.Notes), incurred)
	if err != nil {
		return domain.Expense{}, err
	}
	return domain.Expense{ID: id, MerchantName: input.MerchantName, Category: input.Category,
		AmountMinor: strconv.FormatUint(input.AmountMinor, 10), TaxMinor: strconv.FormatUint(input.TaxMinor, 10),
		Currency: "USD", Notes: strings.TrimSpace(input.Notes), IncurredAt: incurred.UTC().Format(time.RFC3339)}, nil
}

func (s *Service) ExpenseReport(ctx context.Context, userID string) (domain.ExpenseReport, error) {
	report := domain.ExpenseReport{ByCategory: map[string]string{}, Items: []domain.Expense{}}
	rows, err := s.pool.Query(ctx, `SELECT id, merchant_name, category, amount_minor::text, tax_minor::text,
		currency, notes, incurred_at FROM expenses WHERE user_id=$1 ORDER BY incurred_at DESC LIMIT 500`, userID)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	var total, tax uint64
	categoryTotals := map[string]uint64{}
	for rows.Next() {
		var item domain.Expense
		var incurred time.Time
		if err := rows.Scan(&item.ID, &item.MerchantName, &item.Category, &item.AmountMinor,
			&item.TaxMinor, &item.Currency, &item.Notes, &incurred); err != nil {
			return report, err
		}
		item.IncurredAt = incurred.UTC().Format(time.RFC3339)
		amount, _ := strconv.ParseUint(item.AmountMinor, 10, 64)
		taxAmount, _ := strconv.ParseUint(item.TaxMinor, 10, 64)
		total += amount
		tax += taxAmount
		categoryTotals[item.Category] += amount
		report.Items = append(report.Items, item)
	}
	report.TotalMinor = strconv.FormatUint(total, 10)
	report.TaxMinor = strconv.FormatUint(tax, 10)
	for category, amount := range categoryTotals {
		report.ByCategory[category] = strconv.FormatUint(amount, 10)
	}
	return report, rows.Err()
}

func (s *Service) CreateCheckout(ctx context.Context, userID string, input domain.CheckoutRequest) (domain.MerchantCheckout, error) {
	if input.Asset != "USDC" && input.Asset != "USDT" {
		return domain.MerchantCheckout{}, domain.NewError("validation", "Checkout asset must be USDC or USDT")
	}
	if !ledgercore.ValidateAddress(input.Network, input.DepositAddress) {
		return domain.MerchantCheckout{}, domain.NewError("invalid_address", "A valid network-specific settlement address is required")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, 100_000_000); err != nil || input.AmountMinor < 100 {
		return domain.MerchantCheckout{}, domain.NewError("validation", "Checkout amount must be between 100 and 100,000,000 minor units")
	}
	fee := (input.AmountMinor + 99) / 100
	if fee >= input.AmountMinor {
		return domain.MerchantCheckout{}, domain.NewError("validation", "Checkout amount is too small after fees")
	}
	id := uuid.NewString()
	mode := s.checkoutMode
	if mode == "" {
		mode = "simulator"
	}
	providerReference := "sandbox-checkout-" + id
	if mode == "live" {
		providerReference = "checkout-" + id
	}
	item := domain.MerchantCheckout{ID: id, Asset: input.Asset, Network: input.Network,
		AmountMinor: strconv.FormatUint(input.AmountMinor, 10), FeeMinor: strconv.FormatUint(fee, 10),
		NetMinor: strconv.FormatUint(input.AmountMinor-fee, 10), RefundedAmountMinor: "0", DepositAddress: input.DepositAddress,
		Status: "open", ProviderReference: providerReference,
		ExpiresAt: time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339), CreatedAt: ledger.Now()}
	_, err := s.pool.Exec(ctx, `INSERT INTO merchant_checkouts(id, user_id, asset, network, amount_minor,
		fee_minor, net_minor, deposit_address, status, provider_reference, expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, item.ID, userID, item.Asset, item.Network,
		item.AmountMinor, item.FeeMinor, item.NetMinor, item.DepositAddress, item.Status, item.ProviderReference, item.ExpiresAt)
	return item, err
}

func (s *Service) Checkouts(ctx context.Context, userID string) ([]domain.MerchantCheckout, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, asset, network, amount_minor::text, fee_minor::text,
		net_minor::text, refunded_amount_minor::text, deposit_address, status, provider_reference, expires_at, created_at
		FROM merchant_checkouts WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.MerchantCheckout{}
	for rows.Next() {
		var item domain.MerchantCheckout
		var expires, created time.Time
		if err := rows.Scan(&item.ID, &item.Asset, &item.Network, &item.AmountMinor, &item.FeeMinor,
			&item.NetMinor, &item.RefundedAmountMinor, &item.DepositAddress, &item.Status, &item.ProviderReference, &expires, &created); err != nil {
			return nil, err
		}
		item.ExpiresAt = expires.UTC().Format(time.RFC3339)
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) SettleCheckout(ctx context.Context, checkoutID, eventID string) (domain.MerchantCheckout, error) {
	if eventID == "" {
		return domain.MerchantCheckout{}, domain.NewError("validation", "Provider event ID is required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MerchantCheckout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, amount, fee, net, status string
	if err := tx.QueryRow(ctx, `SELECT user_id, amount_minor::text, fee_minor::text, net_minor::text, status
		FROM merchant_checkouts WHERE id=$1 FOR UPDATE`, checkoutID).Scan(&userID, &amount, &fee, &net, &status); err != nil {
		return domain.MerchantCheckout{}, domain.NewError("not_found", "Checkout not found")
	}
	if status == "settled" {
		_ = tx.Rollback(ctx)
		return s.checkoutByID(ctx, userID, checkoutID)
	}
	if status != "open" {
		return domain.MerchantCheckout{}, domain.NewError("conflict", "Checkout is not open")
	}
	var inserted bool
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider, event_id, event_type, payload_hash)
		VALUES('merchant-checkout',$1,'checkout.settled',$2) ON CONFLICT DO NOTHING RETURNING true`, eventID, checkoutID).Scan(&inserted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			return s.checkoutByID(ctx, userID, checkoutID)
		}
		return domain.MerchantCheckout{}, err
	}
	var cashID, fboID, revenueID string
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
		return domain.MerchantCheckout{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
		return domain.MerchantCheckout{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='revenue_fees' FOR UPDATE`).Scan(&revenueID); err != nil {
		return domain.MerchantCheckout{}, err
	}
	result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "merchant_checkout:" + checkoutID, IdempotencyKey: "merchant_checkout:" + eventID,
		Kind: "merchant_stablecoin_settlement", Entries: []ledger.Entry{
			{AccountID: fboID, Direction: "debit", AmountMinor: amount},
			{AccountID: cashID, Direction: "credit", AmountMinor: net},
			{AccountID: revenueID, Direction: "credit", AmountMinor: fee},
		},
	})
	if err != nil {
		return domain.MerchantCheckout{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE merchant_checkouts SET status='settled', provider_event_id=$2, ledger_transaction_id=$3 WHERE id=$1`, checkoutID, eventID, result.TransactionID); err != nil {
		return domain.MerchantCheckout{}, err
	}
	if err := insertBusinessEvent(ctx, tx, "merchant.checkout.settled", checkoutID, map[string]any{"checkoutId": checkoutID, "netMinor": net}); err != nil {
		return domain.MerchantCheckout{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MerchantCheckout{}, err
	}
	return s.checkoutByID(ctx, userID, checkoutID)
}

func (s *Service) checkoutByID(ctx context.Context, userID, id string) (domain.MerchantCheckout, error) {
	items, err := s.Checkouts(ctx, userID)
	if err != nil {
		return domain.MerchantCheckout{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return domain.MerchantCheckout{}, domain.NewError("not_found", "Checkout not found")
}

func insertBusinessEvent(ctx context.Context, tx pgx.Tx, eventType, aggregateID string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(id, event_type, aggregate_id, payload) VALUES($1,$2,$3,$4)`, uuid.NewString(), eventType, aggregateID, encoded)
	return err
}
