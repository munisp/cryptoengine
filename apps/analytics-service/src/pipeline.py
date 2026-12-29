"""Bronze/silver/gold event lakehouse with Delta, Parquet, Fluvio, and DataFusion."""
from __future__ import annotations

import hashlib
import json
import os
import subprocess
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Iterable
from urllib.parse import parse_qs, unquote, urlsplit

import datafusion
import pyarrow as pa
import pyarrow.parquet as parquet
from deltalake import DeltaTable, write_deltalake

SECRET_FIELDS = {
    "signedpayload", "privatekey", "seedphrase", "token", "secret", "password",
    "authorization", "apikey", "credential", "credentials", "secretkey", "accesskey",
}


def _canonical_key(key: object) -> str:
    return str(key).lower().replace("_", "").replace("-", "")


def sanitize(value):
    if isinstance(value, dict):
        return {key: sanitize(item) for key, item in value.items() if _canonical_key(key) not in SECRET_FIELDS}
    if isinstance(value, list):
        return [sanitize(item) for item in value]
    return value


def normalize(records: Iterable[dict]) -> list[dict]:
    normalized = []
    seen = set()
    for record in records:
        if not isinstance(record, dict):
            raise ValueError("every event must be a JSON object")
        event = sanitize(record)
        event_id = str(event.get("event_id") or event.get("id") or "").strip()
        event_type = str(event.get("event_type") or event.get("type") or "").strip()
        if not event_id or not event_type or event_id in seen:
            raise ValueError("every event requires a unique event_id and event_type")
        seen.add(event_id)
        occurred = str(event.get("occurred_at") or event.get("created_at") or "")
        occurred_at = datetime.fromisoformat(occurred.replace("Z", "+00:00"))
        if occurred_at.tzinfo is None:
            raise ValueError("event timestamps must include a timezone")
        raw_amount = event.get("amount_minor", 0)
        if isinstance(raw_amount, bool):
            raise ValueError("amount_minor must be an exact integer")
        try:
            amount = int(raw_amount)
        except (TypeError, ValueError) as error:
            raise ValueError("amount_minor must be an exact integer") from error
        if str(amount) != str(raw_amount).strip() and not isinstance(raw_amount, int):
            raise ValueError("amount_minor must be an exact integer")
        normalized.append({
            "event_id": event_id,
            "event_type": event_type,
            "occurred_at": occurred,
            "event_date": occurred[:10],
            "actor_id": str(event.get("actor_id", "")),
            "asset": str(event.get("asset", "USD")).upper(),
            "amount_minor": amount,
            "status": str(event.get("status", "")),
            "provider_mode": str(event.get("provider_mode", "simulator")),
            "payload_json": json.dumps(event.get("payload", {}), sort_keys=True, separators=(",", ":")),
        })
    return normalized


def aggregate(rows: list[dict]) -> list[dict]:
    grouped = defaultdict(lambda: {"event_count": 0, "net_amount_minor": 0})
    for row in rows:
        key = (row["event_date"], row["asset"], row["provider_mode"])
        grouped[key]["event_count"] += 1
        grouped[key]["net_amount_minor"] += row["amount_minor"]
    return [
        {"event_date": key[0], "asset": key[1], "provider_mode": key[2], **values}
        for key, values in sorted(grouped.items())
    ]


def run_pipeline(records: Iterable[dict], output_dir: str | Path) -> dict:
    rows = normalize(records)
    if not rows:
        raise ValueError("an analytics batch cannot be empty")
    output = Path(output_dir)
    bronze, silver, gold = output / "bronze", output / "silver", output / "gold"
    for directory in (bronze, silver, gold):
        directory.mkdir(parents=True, exist_ok=True)
    batch = hashlib.sha256("\n".join(sorted(row["event_id"] for row in rows)).encode()).hexdigest()[:24]
    parquet.write_table(pa.Table.from_pylist(rows), bronze / f"{batch}.parquet", compression="zstd")
    silver_table = pa.Table.from_pylist(rows)
    if DeltaTable.is_deltatable(str(silver)):
        delta = DeltaTable(str(silver))
        existing = {row["event_id"]: row for row in delta.to_pyarrow_table(engine="datafusion").to_pylist()}
        for row in rows:
            if row["event_id"] in existing and existing[row["event_id"]] != row:
                raise ValueError(f"event_id {row['event_id']} was replayed with different content")
        (delta.merge(
            source=silver_table, predicate="target.event_id = source.event_id", source_alias="source", target_alias="target"
        ).when_not_matched_insert_all().execute())
    else:
        write_deltalake(str(silver), silver_table, mode="overwrite")
    all_silver = DeltaTable(str(silver)).to_pyarrow_table(engine="datafusion").to_pylist()
    gold_table = pa.Table.from_pylist(aggregate(all_silver))
    write_deltalake(str(gold), gold_table, mode="overwrite")
    context = datafusion.SessionContext()
    context.from_arrow(gold_table, name="gold")
    evidence = context.sql("SELECT asset, SUM(event_count) AS events, SUM(net_amount_minor) AS net_minor FROM gold GROUP BY asset ORDER BY asset").to_pylist()
    return {"batch": batch, "bronzeRows": len(rows), "silverRows": len(all_silver), "gold": evidence,
            "completedAt": datetime.now(timezone.utc).isoformat()}


def _postgres_connection(database_url: str) -> tuple[list[str], dict[str, str]]:
    parsed = urlsplit(database_url)
    if parsed.scheme not in {"postgres", "postgresql"} or not parsed.hostname or not parsed.path.lstrip("/"):
        raise ValueError("a valid PostgreSQL connection URL is required")
    environment = dict(os.environ)
    environment.update({
        "PGHOST": parsed.hostname,
        "PGPORT": str(parsed.port or 5432),
        "PGUSER": unquote(parsed.username or ""),
        "PGPASSWORD": unquote(parsed.password or ""),
        "PGDATABASE": unquote(parsed.path.lstrip("/")),
    })
    query = parse_qs(parsed.query)
    if query.get("sslmode"):
        environment["PGSSLMODE"] = query["sslmode"][-1]
    return ["psql", "--no-psqlrc", "--tuples-only", "--no-align"], environment


def export_postgres(database_url: str, output_file: str | Path):
    command, environment = _postgres_connection(database_url)
    query = "COPY (SELECT json_build_object('event_id',id,'event_type',event_type,'occurred_at',occurred_at,'actor_id',aggregate_id,'provider_mode',coalesce(payload->>'providerMode','simulator'),'asset',coalesce(payload->>'asset','USD'),'amount_minor',coalesce(payload->>'amountMinor','0'),'payload',payload) FROM outbox_events ORDER BY occurred_at,id) TO STDOUT"
    result = subprocess.run([*command, "--command", query], check=True, capture_output=True, text=True,
                            timeout=120, env=environment)
    records = [json.loads(line) for line in result.stdout.splitlines() if line.strip()]
    Path(output_file).write_text("\n".join(json.dumps(record, sort_keys=True) for record in records) + "\n")
    return records


def publish_fluvio(topic: str, records: Iterable[dict], profile: str | None = None):
    if not topic or len(topic) > 255 or any(character.isspace() for character in topic):
        raise ValueError("a valid Fluvio topic is required")
    environment = dict(os.environ)
    if profile:
        environment["FLV_PROFILE_PATH"] = profile
    subprocess.run(["fluvio", "topic", "create", topic, "--if-not-exists"],
                   check=True, capture_output=True, timeout=60, env=environment)
    batch = list(records)
    if batch:
        payload = "\n".join(json.dumps(sanitize(record), sort_keys=True) for record in batch) + "\n"
        subprocess.run(["fluvio", "produce", topic], input=payload, text=True,
                       check=True, capture_output=True, timeout=60, env=environment)


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser()
    parser.add_argument("input", help="newline-delimited JSON event file")
    parser.add_argument("output", help="lakehouse output directory")
    args = parser.parse_args()
    with open(args.input, encoding="utf-8") as handle:
        events = [json.loads(line) for line in handle if line.strip()]
    print(json.dumps(run_pipeline(events, args.output), indent=2))
