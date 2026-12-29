#!/usr/bin/env bash
set -euo pipefail
umask 077

: "${BACKUP_FILE:?BACKUP_FILE is required}"
: "${RESTORE_DATABASE_URL:?RESTORE_DATABASE_URL must identify an isolated empty drill database}"
: "${AGE_KEY_FILE:?AGE_KEY_FILE must reference the externally managed age private key}"
[[ "${RESTORE_DRILL_CONFIRM:-}" == "restore-isolated-database" ]] || {
  echo "set RESTORE_DRILL_CONFIRM=restore-isolated-database for an isolated restore drill" >&2
  exit 1
}
for command in pg_restore psql age python3; do
  command -v "$command" >/dev/null || { echo "missing required command: $command" >&2; exit 1; }
done
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
age --decrypt --identity "$AGE_KEY_FILE" --output "$work/restore.dump" "$BACKUP_FILE"
table_count="$(psql "$RESTORE_DATABASE_URL" --no-psqlrc --tuples-only --no-align --command="SELECT count(*) FROM pg_tables WHERE schemaname='public';")"
[[ "$table_count" == "0" ]] || { echo "restore target is not empty; refusing to overwrite existing tables" >&2; exit 1; }
pg_restore --exit-on-error --no-owner --no-privileges --dbname="$RESTORE_DATABASE_URL" "$work/restore.dump"
balanced="$(psql "$RESTORE_DATABASE_URL" --no-psqlrc --tuples-only --no-align --command="SELECT NOT EXISTS(SELECT t.id FROM ledger_transactions t JOIN ledger_entries e ON e.transaction_id=t.id GROUP BY t.id HAVING sum(CASE WHEN e.direction='debit' THEN e.amount_minor ELSE -e.amount_minor END) <> 0);")"
[[ "$balanced" == "t" ]] || { echo "restored ledger is not balanced" >&2; exit 1; }
migrations="$(psql "$RESTORE_DATABASE_URL" --no-psqlrc --tuples-only --no-align --command='SELECT count(*) FROM schema_migrations;')"
RESTORE_EVIDENCE_FILE="${RESTORE_EVIDENCE_FILE:-$work/restore-evidence.json}" \
MIGRATIONS="$migrations" BACKUP_FILE="$BACKUP_FILE" python3 - <<'PY'
import datetime, json, os
from pathlib import Path
evidence = {
    "backup": Path(os.environ["BACKUP_FILE"]).name,
    "completedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "isolatedEmptyTarget": True,
    "schemaMigrations": int(os.environ["MIGRATIONS"]),
    "ledgerBalanced": True,
}
Path(os.environ["RESTORE_EVIDENCE_FILE"]).write_text(json.dumps(evidence, indent=2) + "\n")
print(json.dumps(evidence))
PY
