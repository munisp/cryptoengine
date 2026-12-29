package reconciliation

import (
	"context"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type Service struct {
	pool       *pgxpool.Pool
	allowDrill bool
}

func NewService(pool *pgxpool.Pool, allowDrill bool) *Service {
	return &Service{pool: pool, allowDrill: allowDrill}
}

func (s *Service) ExpectedFBO(ctx context.Context) (uint64, error) {
	var value string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN e.direction='debit' THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(
			SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status IN ('posted','reversed'))
		WHERE a.user_id IS NULL AND a.kind='fbo_settlement' AND a.currency='USD'`).Scan(&value)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(value, 10, 64)
}

func classify(expected, variance uint64) string {
	if variance < 10_000 {
		return "sev-3"
	}
	if variance <= 100_000 {
		return "sev-2"
	}
	// 0.5 basis point of the aggregate = aggregate / 20,000.
	if expected > 0 && new(big.Int).Mul(new(big.Int).SetUint64(variance), big.NewInt(20_000)).Cmp(new(big.Int).SetUint64(expected)) > 0 {
		return "sev-1"
	}
	return "sev-1"
}

func (s *Service) Run(ctx context.Context, input domain.ReconciliationRequest) (domain.ReconciliationRun, error) {
	if input.Provider == "" || len(input.Provider) > 80 {
		return domain.ReconciliationRun{}, domain.NewError("validation", "Provider is required")
	}
	input.Rail = strings.ToLower(strings.TrimSpace(input.Rail))
	if input.Rail != "" && input.Rail != "ach" && input.Rail != "wire" && input.Rail != "rtp" && input.Rail != "card" && input.Rail != "crypto" {
		return domain.ReconciliationRun{}, domain.NewError("validation", "Rail must be ACH, wire, RTP, card, crypto, or empty")
	}
	if input.Cadence == "" {
		input.Cadence = "hourly"
	}
	if input.Cadence != "continuous" && input.Cadence != "hourly" && input.Cadence != "nightly" && input.Cadence != "drill" {
		return domain.ReconciliationRun{}, domain.NewError("validation", "Invalid reconciliation cadence")
	}
	if input.Cadence == "drill" && !s.allowDrill {
		return domain.ReconciliationRun{}, domain.NewError("drill_disabled", "Divergence injection is available only in sandbox")
	}
	expected, err := s.ExpectedFBO(ctx)
	if err != nil {
		return domain.ReconciliationRun{}, err
	}
	var variance uint64
	if input.ObservedMinor > expected {
		variance = input.ObservedMinor - expected
	} else {
		variance = expected - input.ObservedMinor
	}
	status := "balanced"
	severity := ""
	if variance != 0 {
		status = "break"
		severity = classify(expected, variance)
	}
	var persistent bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reconciliation_breaks WHERE provider=$1 AND status='open' AND created_at<now()-interval '4 hours')`, input.Provider).Scan(&persistent); err != nil {
		return domain.ReconciliationRun{}, err
	}
	if persistent || (expected > 0 && variance > expected/100 && variance > 10_000_000) {
		severity = "sev-0"
	}
	id := uuid.NewString()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ReconciliationRun{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO reconciliation_runs(id, provider, cadence, expected_minor, observed_minor, variance_minor, status)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, id, input.Provider, input.Cadence, expected, input.ObservedMinor, variance, status); err != nil {
		return domain.ReconciliationRun{}, err
	}
	if status == "break" {
		var fboID string
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement'`).Scan(&fboID); err != nil {
			return domain.ReconciliationRun{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO reconciliation_breaks(id, run_id, provider, account_id,
			expected_minor, observed_minor, status, variance_minor, severity, rail, detail)
			VALUES($1,$2,$3,$4,$5,$6,'open',$7,$8,NULLIF($9,''),$10)`, uuid.NewString(), id, input.Provider, fboID,
			expected, input.ObservedMinor, variance, severity, input.Rail, map[string]any{"cadence": input.Cadence}); err != nil {
			return domain.ReconciliationRun{}, err
		}
		caseSeverity := "medium"
		if severity == "sev-1" {
			caseSeverity = "high"
		} else if severity == "sev-0" {
			caseSeverity = "critical"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO compliance_cases(id, kind, status, severity, due_at, payload)
			VALUES($1,'reconciliation','open',$2,now()+interval '4 hours',$3)`, uuid.NewString(), caseSeverity,
			map[string]any{"runId": id, "provider": input.Provider, "varianceMinor": variance, "severity": severity}); err != nil {
			return domain.ReconciliationRun{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ReconciliationRun{}, err
	}
	return domain.ReconciliationRun{ID: id, Provider: input.Provider, Cadence: input.Cadence,
		ExpectedMinor: strconv.FormatUint(expected, 10), ObservedMinor: strconv.FormatUint(input.ObservedMinor, 10),
		VarianceMinor: strconv.FormatUint(variance, 10), Status: status, Severity: severity, CreatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func (s *Service) Runs(ctx context.Context) ([]domain.ReconciliationRun, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.provider, r.cadence, r.expected_minor::text,
		r.observed_minor::text, r.variance_minor::text, r.status, COALESCE(b.severity,''), r.created_at
		FROM reconciliation_runs r LEFT JOIN reconciliation_breaks b ON b.run_id=r.id
		ORDER BY r.created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.ReconciliationRun{}
	for rows.Next() {
		var item domain.ReconciliationRun
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Provider, &item.Cadence, &item.ExpectedMinor,
			&item.ObservedMinor, &item.VarianceMinor, &item.Status, &item.Severity, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) ResolveBreak(ctx context.Context, breakID, reason string) error {
	if len(strings.TrimSpace(reason)) < 8 {
		return domain.NewError("validation", "Resolution evidence of at least eight characters is required")
	}
	command, err := s.pool.Exec(ctx, `UPDATE reconciliation_breaks SET status='resolved', resolved_at=now(),
		detail=detail||jsonb_build_object('resolutionEvidence',$2::text) WHERE id=$1 AND status='open'`, breakID, strings.TrimSpace(reason))
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return domain.NewError("not_found", "Open reconciliation break not found")
	}
	return nil
}

func (s *Service) Breaks(ctx context.Context) ([]domain.ReconciliationBreak, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, run_id, provider, expected_minor::text, observed_minor::text,
		variance_minor::text, status, severity, COALESCE(rail,''), created_at FROM reconciliation_breaks
		ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.ReconciliationBreak{}
	for rows.Next() {
		var item domain.ReconciliationBreak
		var created time.Time
		if err := rows.Scan(&item.ID, &item.RunID, &item.Provider, &item.ExpectedMinor, &item.ObservedMinor,
			&item.VarianceMinor, &item.Status, &item.Severity, &item.Rail, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}
