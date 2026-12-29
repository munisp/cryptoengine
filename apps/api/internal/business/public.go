package business

import (
	"context"
	"strconv"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) PublicInvoice(ctx context.Context, token string) (domain.Invoice, error) {
	var item domain.Invoice
	var due, created time.Time
	err := s.pool.QueryRow(ctx, `SELECT id, invoice_number, customer_name, customer_email, currency,
		subtotal_minor::text, tax_minor::text, total_minor::text, status, recurrence, due_at,
		'', public_token, created_at FROM invoices WHERE public_token=$1`, token).Scan(
		&item.ID, &item.InvoiceNumber, &item.CustomerName, &item.CustomerEmail, &item.Currency,
		&item.SubtotalMinor, &item.TaxMinor, &item.TotalMinor, &item.Status, &item.Recurrence,
		&due, &item.NextIssueAt, &item.PublicToken, &created)
	if err != nil {
		return domain.Invoice{}, domain.NewError("not_found", "Invoice not found")
	}
	item.DueAt = due.UTC().Format(time.RFC3339)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	item.Items = []domain.InvoiceItem{}
	rows, err := s.pool.Query(ctx, `SELECT id, description, quantity, unit_amount_minor::text, amount_minor::text FROM invoice_items WHERE invoice_id=$1`, item.ID)
	if err != nil {
		return domain.Invoice{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var line domain.InvoiceItem
		var unit string
		if err := rows.Scan(&line.ID, &line.Description, &line.Quantity, &unit, &line.AmountMinor); err != nil {
			return domain.Invoice{}, err
		}
		line.UnitAmountMinor, _ = strconv.ParseUint(unit, 10, 64)
		item.Items = append(item.Items, line)
	}
	return item, rows.Err()
}
