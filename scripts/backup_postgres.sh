#!/usr/bin/env bash
set -euo pipefail
umask 077

: "${DATABASE_URL:?DATABASE_URL is required}"
: "${AGE_RECIPIENT:?AGE_RECIPIENT is required for encrypted backups}"
BACKUP_DIR="${BACKUP_DIR:-/var/backups/anytime}"
for command in pg_dump sha256sum age; do
  command -v "$command" >/dev/null || { echo "missing required command: $command" >&2; exit 1; }
done
mkdir -p "$BACKUP_DIR"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
timestamp="$(date -u +%Y%m%dT%H%M%SZ)"
name="anytime-postgres-${timestamp}"
pg_dump --dbname="$DATABASE_URL" --format=custom --no-owner --no-privileges --file="$work/${name}.dump"
age --recipient "$AGE_RECIPIENT" --output "$work/${name}.dump.age" "$work/${name}.dump"
sha256sum "$work/${name}.dump.age" > "$work/${name}.sha256"
printf '{"backup":"%s.dump.age","createdAt":"%s","format":"pg_dump-custom+age","plainTextIncluded":false}\n' "$name" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$work/${name}.json"
mv "$work/${name}.dump.age" "$work/${name}.sha256" "$work/${name}.json" "$BACKUP_DIR/"
if [[ -n "${BACKUP_METRICS_FILE:-}" ]]; then
  printf 'anytime_backup_last_success_timestamp_seconds %s\n' "$(date +%s)" > "${BACKUP_METRICS_FILE}.tmp"
  mv "${BACKUP_METRICS_FILE}.tmp" "$BACKUP_METRICS_FILE"
fi
printf '%s\n' "$BACKUP_DIR/${name}.dump.age"
