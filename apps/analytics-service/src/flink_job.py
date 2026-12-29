"""Flink Table API aggregation for newline-delimited JSON event files."""
from __future__ import annotations

import argparse
import json
from pathlib import Path

from pyflink.table import EnvironmentSettings, TableEnvironment


def run_flink(input_path: str, output_path: str) -> None:
    settings = EnvironmentSettings.in_batch_mode()
    table = TableEnvironment.create(settings)
    # Flink's local filesystem connector treats percent-encoded URI paths as
    # literal filenames. Keep spaces and apostrophes literal, and apply SQL
    # string escaping only after constructing the absolute file: URI.
    source = f"file:{Path(input_path).resolve().as_posix()}".replace("'", "''")
    sink = f"file:{Path(output_path).resolve().as_posix()}".replace("'", "''")
    table.execute_sql(f"""
        CREATE TABLE anytime_events (
          event_id STRING,
          event_type STRING,
          occurred_at STRING,
          event_date STRING,
          actor_id STRING,
          asset STRING,
          amount_minor BIGINT,
          status STRING,
          provider_mode STRING,
          payload_json STRING
        ) WITH (
          'connector' = 'filesystem',
          'path' = '{source}',
          'format' = 'json'
        )
    """)
    table.execute_sql(f"""
        CREATE TABLE anytime_gold (
          event_date STRING,
          asset STRING,
          provider_mode STRING,
          event_count BIGINT,
          net_amount_minor BIGINT
        ) WITH (
          'connector' = 'filesystem',
          'path' = '{sink}',
          'format' = 'json'
        )
    """)
    result = table.execute_sql("""
        INSERT INTO anytime_gold
        SELECT event_date, asset, provider_mode,
               COUNT(DISTINCT event_id) AS event_count,
               SUM(amount_minor) AS net_amount_minor
        FROM anytime_events
        GROUP BY event_date, asset, provider_mode
    """)
    result.wait()


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("input", help="newline-delimited JSON file or directory")
    parser.add_argument("output", help="Flink JSON output directory")
    args = parser.parse_args()
    run_flink(args.input, args.output)
    print(json.dumps({"engine": "flink", "output": args.output, "status": "completed"}))


if __name__ == "__main__":
    main()
