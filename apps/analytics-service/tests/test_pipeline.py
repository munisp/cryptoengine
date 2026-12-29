from __future__ import annotations

import json
from pathlib import Path
from unittest.mock import patch

import pyarrow.parquet as parquet
import pytest
from deltalake import DeltaTable

from pipeline import _postgres_connection, normalize, publish_fluvio, run_pipeline


def event(event_id: str = "evt-1", amount: int = 125) -> dict:
    return {
        "event_id": event_id,
        "event_type": "exchange.order.filled",
        "occurred_at": "2026-12-29T00:00:00Z",
        "actor_id": "user-1",
        "asset": "usd",
        "amount_minor": amount,
        "provider_mode": "simulator",
        "payload": {
            "orderId": "order-1",
            "token": "never-export",
            "nested": {"private_key": "never-export", "safe": "kept"},
        },
    }


def test_delta_parquet_datafusion_pipeline_is_idempotent(tmp_path: Path):
    first = event()
    second = event("evt-2", -25)
    evidence = run_pipeline([first, second], tmp_path)

    assert evidence["bronzeRows"] == 2
    assert evidence["silverRows"] == 2
    assert evidence["gold"] == [{"asset": "USD", "events": 2, "net_minor": 100}]
    bronze = parquet.read_table(next((tmp_path / "bronze").glob("*.parquet"))).to_pylist()
    assert "token" not in bronze[0]["payload_json"]
    assert "private_key" not in bronze[0]["payload_json"]
    assert "never-export" not in bronze[0]["payload_json"]
    assert json.loads(bronze[0]["payload_json"])["nested"]["safe"] == "kept"
    initial_version = DeltaTable(str(tmp_path / "silver")).version()

    replay = run_pipeline([first, second], tmp_path)
    assert replay["silverRows"] == 2
    assert len(list((tmp_path / "bronze").glob("*.parquet"))) == 1
    assert DeltaTable(str(tmp_path / "silver")).version() >= initial_version


def test_event_identity_conflict_is_rejected(tmp_path: Path):
    run_pipeline([event()], tmp_path)
    with pytest.raises(ValueError, match="different content"):
        run_pipeline([event(amount=126)], tmp_path)
    assert DeltaTable(str(tmp_path / "silver")).to_pyarrow_table(engine="datafusion").num_rows == 1


@pytest.mark.parametrize(
    "change,message",
    [
        ({"occurred_at": "2026-12-29T00:00:00"}, "timezone"),
        ({"amount_minor": True}, "exact integer"),
        ({"amount_minor": "1.5"}, "exact integer"),
        ({"event_type": ""}, "unique event_id"),
    ],
)
def test_normalize_rejects_ambiguous_financial_events(change: dict, message: str):
    record = event() | change
    with pytest.raises(ValueError, match=message):
        normalize([record])


def test_postgres_credentials_do_not_enter_process_arguments(monkeypatch: pytest.MonkeyPatch):
    monkeypatch.delenv("PGPASSWORD", raising=False)
    command, environment = _postgres_connection(
        "postgresql://analytics:p%40ss@db.internal:5433/anytime?sslmode=require"
    )
    assert "p%40ss" not in " ".join(command)
    assert "p@ss" not in " ".join(command)
    assert environment["PGPASSWORD"] == "p@ss"
    assert environment["PGSSLMODE"] == "require"


def test_fluvio_publication_batches_and_sanitizes_records():
    calls = []

    class Result:
        returncode = 0

    def run(command, **kwargs):
        calls.append((command, kwargs))
        return Result()

    with patch("pipeline.subprocess.run", side_effect=run):
        publish_fluvio("anytime-events", [event(), event("evt-2")], profile="/tmp/profile")

    assert len(calls) == 2
    produce = calls[1]
    assert produce[0] == ["fluvio", "produce", "anytime-events"]
    assert len(produce[1]["input"].splitlines()) == 2
    assert "never-export" not in produce[1]["input"]
    assert produce[1]["env"]["FLV_PROFILE_PATH"] == "/tmp/profile"
