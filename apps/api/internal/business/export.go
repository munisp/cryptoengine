package business

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func accountingTime(value, field string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		parsed, err = time.Parse("2006-01-02", value)
	}
	if err != nil {
		return time.Time{}, domain.NewError("validation", field+" must be an RFC3339 timestamp or YYYY-MM-DD date")
	}
	return parsed.UTC(), nil
}

// ExportAccounting streams complete, balanced ledger transactions that touch a
// customer account. System-side entries are included so every exported
// transaction remains self-contained and auditable. The optional upper bound is
// exclusive, making adjacent daily/monthly exports non-overlapping.
func (s *Service) ExportAccounting(ctx context.Context, userID, fromValue, toValue string, output io.Writer) error {
	from, err := accountingTime(fromValue, "from")
	if err != nil {
		return err
	}
	to, err := accountingTime(toValue, "to")
	if err != nil {
		return err
	}
	if !from.IsZero() && !to.IsZero() && !to.After(from) {
		return domain.NewError("validation", "The export end bound must be after the start bound")
	}
	query := `SELECT t.id,t.reference,t.kind,t.status,t.created_at,e.id,a.id,a.kind,
		CASE WHEN a.user_id=$1 THEN 'customer' ELSE 'system' END,a.currency,e.direction,e.amount_minor::text
		FROM ledger_transactions t JOIN ledger_entries e ON e.transaction_id=t.id JOIN accounts a ON a.id=e.account_id
		WHERE EXISTS(SELECT 1 FROM ledger_entries owned JOIN accounts customer ON customer.id=owned.account_id
			WHERE owned.transaction_id=t.id AND customer.user_id=$1)`
	args := []any{userID}
	if !from.IsZero() {
		args = append(args, from)
		query += fmt.Sprintf(" AND t.created_at>=$%d", len(args))
	}
	if !to.IsZero() {
		args = append(args, to)
		query += fmt.Sprintf(" AND t.created_at<$%d", len(args))
	}
	query += " ORDER BY t.created_at,t.id,e.id"
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	writer := csv.NewWriter(output)
	if err := writer.Write([]string{"transaction_id", "reference", "kind", "status", "created_at", "entry_id", "account_id", "account_kind", "account_owner", "currency", "direction", "amount_minor"}); err != nil {
		return err
	}
	var count int
	for rows.Next() {
		var transactionID, reference, kind, status, accountID, accountKind, owner, currency, direction, amount string
		var entryID uint64
		var created time.Time
		if err := rows.Scan(&transactionID, &reference, &kind, &status, &created, &entryID, &accountID,
			&accountKind, &owner, &currency, &direction, &amount); err != nil {
			return err
		}
		if err := writer.Write([]string{transactionID, reference, kind, status, created.UTC().Format(time.RFC3339),
			strconv.FormatUint(entryID, 10), accountID, accountKind, owner, strings.TrimSpace(currency), direction, amount}); err != nil {
			return err
		}
		count++
		if count%1000 == 0 {
			writer.Flush()
			if err := writer.Error(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writer.Flush()
	return writer.Error()
}
