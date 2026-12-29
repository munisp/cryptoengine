"""Distributed Ray normalization and deterministic gold aggregation."""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path

import pyarrow as pa
import pyarrow.parquet as parquet
import ray

from pipeline import aggregate, normalize


@ray.remote
def normalize_partition(records: list[dict]) -> list[dict]:
    return normalize(records)


def distributed_normalize(records: list[dict], workers: int) -> list[dict]:
    if not records:
        raise ValueError("a Ray analytics batch cannot be empty")
    workers = max(1, min(workers, len(records)))
    partitions = [records[index::workers] for index in range(workers)]
    results = ray.get([normalize_partition.remote(partition) for partition in partitions])
    rows = [row for partition in results for row in partition]
    by_id = {row["event_id"]: row for row in rows}
    if len(by_id) != len(rows):
        raise ValueError("duplicate event_id across Ray partitions")
    return [by_id[event_id] for event_id in sorted(by_id)]


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("input", help="newline-delimited JSON event file")
    parser.add_argument("output", help="gold Parquet destination")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    with open(args.input, encoding="utf-8") as handle:
        records = [json.loads(line) for line in handle if line.strip()]
    address = os.environ.get("RAY_ADDRESS") or None
    ray.init(address=address, ignore_reinit_error=True, include_dashboard=False)
    try:
        rows = distributed_normalize(records, args.workers)
        gold = aggregate(rows)
        output = Path(args.output)
        output.parent.mkdir(parents=True, exist_ok=True)
        parquet.write_table(pa.Table.from_pylist(gold), output, compression="zstd")
        print(json.dumps({"engine": "ray", "inputRows": len(rows), "groups": len(gold), "output": str(output)}))
    finally:
        ray.shutdown()


if __name__ == "__main__":
    main()
