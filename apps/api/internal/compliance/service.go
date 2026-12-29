package compliance

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type Service struct {
	pool      *pgxpool.Pool
	screening adapters.ScreeningPort
}

func NewService(pool *pgxpool.Pool, screening adapters.ScreeningPort) *Service {
	return &Service{pool: pool, screening: screening}
}

func caseDue(kind string) (time.Time, error) {
	now := time.Now().UTC()
	switch kind {
	case "kyc":
		return now.Add(72 * time.Hour), nil
	case "ofac", "reconciliation":
		return now.Add(4 * time.Hour), nil
	case "sar":
		return now.AddDate(0, 0, 30), nil
	case "ctr":
		return now.Add(24 * time.Hour), nil
	case "dsar":
		return now.AddDate(0, 0, 30), nil
	default:
		return time.Time{}, domain.NewError("validation", "Unsupported compliance case kind")
	}
}

func validSeverity(value string) bool {
	return value == "low" || value == "medium" || value == "high" || value == "critical"
}

func (s *Service) CreateCase(ctx context.Context, actorID string, input domain.CaseRequest) (domain.ComplianceCase, error) {
	input.Kind = strings.ToLower(strings.TrimSpace(input.Kind))
	due, err := caseDue(input.Kind)
	if err != nil {
		return domain.ComplianceCase{}, err
	}
	if input.Severity == "" {
		input.Severity = "medium"
	}
	if !validSeverity(input.Severity) {
		return domain.ComplianceCase{}, domain.NewError("validation", "Invalid case severity")
	}
	if input.Payload == nil {
		input.Payload = map[string]any{}
	}
	var user any
	if input.UserID != "" {
		user = input.UserID
	}
	id := uuid.NewString()
	_, err = s.pool.Exec(ctx, `INSERT INTO compliance_cases(id, user_id, kind, status, severity, due_at, created_by, payload)
		VALUES($1,$2,$3,'open',$4,$5,$6,$7)`, id, user, input.Kind, input.Severity, due, actorID, input.Payload)
	if err != nil {
		return domain.ComplianceCase{}, err
	}
	return s.CaseByID(ctx, id)
}

func (s *Service) StartScreening(ctx context.Context, userID string) (domain.ComplianceCase, error) {
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM compliance_cases WHERE user_id=$1 AND kind='kyc' AND status IN ('open','in_review') ORDER BY created_at DESC LIMIT 1`, userID).Scan(&existing); err == nil {
		return s.CaseByID(ctx, existing)
	}
	var fullName string
	if err := s.pool.QueryRow(ctx, `SELECT full_name FROM users WHERE id=$1`, userID).Scan(&fullName); err != nil {
		return domain.ComplianceCase{}, domain.NewError("not_found", "Customer not found")
	}
	result, err := s.screening.Screen(ctx, userID, fullName)
	if err != nil {
		return domain.ComplianceCase{}, domain.NewError("screening_unavailable", "KYC/OFAC screening provider is unavailable")
	}
	severity := "medium"
	if result.Matched {
		severity = "high"
	}
	item, err := s.CreateCase(ctx, userID, domain.CaseRequest{UserID: userID, Kind: "kyc", Severity: severity,
		Payload: map[string]any{"screening": result, "providerMode": s.screening.Mode()}})
	if err != nil {
		return domain.ComplianceCase{}, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE users SET kyc_status='review' WHERE id=$1 AND kyc_status<>'approved'`, userID)
	return item, nil
}

func (s *Service) List(ctx context.Context, status string) ([]domain.ComplianceCase, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, COALESCE(user_id::text,''), kind, status, severity, due_at,
		COALESCE(assignee_id::text,''), COALESCE(decision_reason,''), COALESCE(filing_reference,''), payload, version, created_at, updated_at
		FROM compliance_cases WHERE ($1='' OR status=$1) ORDER BY due_at, created_at LIMIT 200`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.ComplianceCase{}
	for rows.Next() {
		item, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanCase(row interface{ Scan(...any) error }) (domain.ComplianceCase, error) {
	var item domain.ComplianceCase
	var due, created, updated time.Time
	var payload []byte
	err := row.Scan(&item.ID, &item.UserID, &item.Kind, &item.Status, &item.Severity, &due,
		&item.AssigneeID, &item.DecisionReason, &item.FilingReference, &payload, &item.Version, &created, &updated)
	if err == nil {
		item.DueAt = due.UTC().Format(time.RFC3339)
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		item.UpdatedAt = updated.UTC().Format(time.RFC3339)
		if err = json.Unmarshal(payload, &item.Payload); err != nil {
			return item, err
		}
	}
	return item, err
}

func (s *Service) CaseByID(ctx context.Context, id string) (domain.ComplianceCase, error) {
	return scanCase(s.pool.QueryRow(ctx, `SELECT id, COALESCE(user_id::text,''), kind, status, severity, due_at,
		COALESCE(assignee_id::text,''), COALESCE(decision_reason,''), COALESCE(filing_reference,''), payload, version, created_at, updated_at
		FROM compliance_cases WHERE id=$1`, id))
}

func (s *Service) Review(ctx context.Context, actorID, caseID string, input domain.CaseReviewRequest) (domain.ComplianceCase, error) {
	allowed := map[string]bool{"in_review": true, "approved": true, "rejected": true, "filed": true, "resolved": true}
	if !allowed[input.Status] {
		return domain.ComplianceCase{}, domain.NewError("validation", "Unsupported review status")
	}
	if len(strings.TrimSpace(input.DecisionReason)) < 5 {
		return domain.ComplianceCase{}, domain.NewError("validation", "A decision reason of at least five characters is required")
	}
	if input.Status == "filed" && strings.TrimSpace(input.FilingReference) == "" {
		return domain.ComplianceCase{}, domain.NewError("filing_evidence_required", "An external regulator filing reference is required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ComplianceCase{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var kind, userID string
	if err := tx.QueryRow(ctx, `SELECT kind, COALESCE(user_id::text,'') FROM compliance_cases WHERE id=$1 FOR UPDATE`, caseID).Scan(&kind, &userID); err != nil {
		return domain.ComplianceCase{}, domain.NewError("not_found", "Compliance case not found")
	}
	command, err := tx.Exec(ctx, `UPDATE compliance_cases SET status=$3, decision_reason=$4,
		filing_reference=NULLIF($5,''), assignee_id=$6, version=version+1, updated_at=now()
		WHERE id=$1 AND version=$2`, caseID, input.Version, input.Status, strings.TrimSpace(input.DecisionReason),
		strings.TrimSpace(input.FilingReference), actorID)
	if err != nil {
		return domain.ComplianceCase{}, err
	}
	if command.RowsAffected() != 1 {
		return domain.ComplianceCase{}, domain.NewError("version_conflict", "Case was changed by another reviewer; reload and review again")
	}
	if kind == "kyc" && (input.Status == "approved" || input.Status == "rejected") && userID != "" {
		if _, err := tx.Exec(ctx, `UPDATE users SET kyc_status=$2 WHERE id=$1`, userID, input.Status); err != nil {
			return domain.ComplianceCase{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ComplianceCase{}, err
	}
	return s.CaseByID(ctx, caseID)
}

// ExportUserData produces a portable DSAR snapshot while excluding provider
// credentials, full account numbers, private key material, and other customers.
func (s *Service) ExportUserData(ctx context.Context, userID string) (json.RawMessage, error) {
	var encoded []byte
	err := s.pool.QueryRow(ctx, `SELECT jsonb_build_object(
		'exportedAt', to_jsonb(now()),
		'profile', (SELECT jsonb_build_object('id',id,'fullName',full_name,'email',email,'kycStatus',kyc_status,'createdAt',created_at) FROM users WHERE id=$1),
		'bankAccounts', COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'provider',provider,'last4',account_number_last4,'status',status,'createdAt',created_at)) FROM bank_accounts WHERE user_id=$1),'[]'),
		'bankTransfers', COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'rail',rail,'direction',direction,'amountMinor',amount_minor,'status',status,'createdAt',created_at)) FROM bank_transfers WHERE user_id=$1),'[]'),
		'cards', COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'kind',kind,'network',network,'last4',last4,'status',status,'createdAt',created_at)) FROM cards WHERE user_id=$1),'[]'),
		'invoices', COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'invoiceNumber',invoice_number,'customerName',customer_name,'customerEmail',customer_email,'totalMinor',total_minor,'status',status,'dueAt',due_at)) FROM invoices WHERE user_id=$1),'[]'),
		'expenses', COALESCE((SELECT jsonb_agg(jsonb_build_object('merchant',merchant_name,'category',category,'amountMinor',amount_minor,'taxMinor',tax_minor,'incurredAt',incurred_at)) FROM expenses WHERE user_id=$1),'[]'),
		'wallets', COALESCE((SELECT jsonb_agg(jsonb_build_object('label',label,'asset',asset,'network',network,'address',address,'watchOnly',watch_only)) FROM wallets WHERE user_id=$1),'[]'),
		'complianceCases', COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'kind',kind,'status',status,'createdAt',created_at)) FROM compliance_cases WHERE user_id=$1),'[]')
	)`, userID).Scan(&encoded)
	return json.RawMessage(encoded), err
}
