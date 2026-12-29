package platform

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	embedded "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/migrations"
)

type Database struct {
	Pool     *pgxpool.Pool
	embedded *embedded.EmbeddedPostgres
}

func OpenDatabase(ctx context.Context, cfg Config) (*Database, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	dsn := cfg.DatabaseURL
	var embeddedDB *embedded.EmbeddedPostgres
	if dsn == "" {
		absolute, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			return nil, err
		}
		embeddedDB = embedded.NewDatabase(embedded.DefaultConfig().
			Username("anytime").Password("anytime").Database("anytime").
			Port(5433).
			RuntimePath(filepath.Join(absolute, "runtime")).
			DataPath(filepath.Join(absolute, "data")).
			BinariesPath(filepath.Join(absolute, "binaries")))
		if err := embeddedDB.Start(); err != nil {
			return nil, fmt.Errorf("start embedded postgres: %w", err)
		}
		dsn = "postgres://anytime:anytime@127.0.0.1:5433/anytime?sslmode=disable"
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	db := &Database{Pool: pool, embedded: embeddedDB}
	if err := db.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (d *Database) Close() {
	d.Pool.Close()
	if d.embedded != nil {
		_ = d.embedded.Stop()
	}
}

func (d *Database) Migrate(ctx context.Context) error {
	if _, err := d.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		var applied bool
		if err := d.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, name).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		content, err := fs.ReadFile(migrations.Files, name)
		if err != nil {
			return err
		}
		tx, err := d.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(content)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (d *Database) SeedSandbox(ctx context.Context) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	const userID = "00000000-0000-4000-8000-000000000001"
	if _, err = tx.Exec(ctx, `INSERT INTO users(id, external_subject, full_name, email, kyc_status, roles)
		VALUES($1, 'sandbox-demo-user', 'Ada Okafor', 'demo@anytime.local', 'approved',
			ARRAY['customer','ops_admin','compliance_analyst','teller','treasury','sre'])
		ON CONFLICT(id) DO UPDATE SET roles=EXCLUDED.roles`, userID); err != nil {
		return err
	}
	accounts := []struct{ id, userID, kind, normal string }{
		{"00000000-0000-4000-8000-000000000101", userID, "user_cash", "credit"},
		{"00000000-0000-4000-8000-000000000102", "", "fbo_settlement", "debit"},
		{"00000000-0000-4000-8000-000000000103", "", "revenue_fees", "credit"},
		{"00000000-0000-4000-8000-000000000104", "", "vendor_fee_payable", "credit"},
		{"00000000-0000-4000-8000-000000000105", "", "network_fee_payable", "credit"},
		{"00000000-0000-4000-8000-000000000106", "", "suspense", "debit"},
	}
	for _, account := range accounts {
		var owner any
		if account.userID != "" {
			owner = account.userID
		}
		if _, err = tx.Exec(ctx, `INSERT INTO accounts(id, user_id, kind, currency, normal_balance)
			VALUES($1, $2, $3, 'USD', $4) ON CONFLICT(id) DO NOTHING`, account.id, owner, account.kind, account.normal); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO ledger_transactions(id, reference, idempotency_key, kind, status)
		VALUES('00000000-0000-4000-8000-000000000201', 'sandbox-opening-balance', 'seed:opening-balance', 'opening_deposit', 'posted')
		ON CONFLICT(id) DO NOTHING`); err != nil {
		return err
	}
	entries := []struct {
		id                 int64
		account, direction string
	}{
		{1, "00000000-0000-4000-8000-000000000102", "debit"},
		{2, "00000000-0000-4000-8000-000000000101", "credit"},
	}
	for _, entry := range entries {
		if _, err = tx.Exec(ctx, `INSERT INTO ledger_entries(id, transaction_id, account_id, direction, amount_minor)
			VALUES($1, '00000000-0000-4000-8000-000000000201', $2, $3, 1248025) ON CONFLICT(id) DO NOTHING`, entry.id, entry.account, entry.direction); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `SELECT setval('ledger_entries_id_seq', (SELECT COALESCE(max(id), 1) FROM ledger_entries))`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func WaitForDatabase(ctx context.Context, db *Database) error {
	deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if err := db.Pool.Ping(deadline); err == nil {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("database unavailable: %w", deadline.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func DatabaseNameFromDSN(dsn string) string {
	parts := strings.Split(dsn, "/")
	return parts[len(parts)-1]
}
