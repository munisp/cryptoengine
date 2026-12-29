"""Spark batch aggregation over the sanitized bronze Parquet lake."""
from __future__ import annotations

import argparse
import json
from pathlib import Path

from pyspark.sql import SparkSession, functions as F


def aggregate_events(frame):
    required = {"event_id", "event_date", "asset", "provider_mode", "amount_minor"}
    missing = required.difference(frame.columns)
    if missing:
        raise ValueError(f"bronze data is missing columns: {sorted(missing)}")
    return (frame.groupBy("event_date", "asset", "provider_mode")
            .agg(F.countDistinct("event_id").alias("event_count"),
                 F.sum("amount_minor").alias("net_amount_minor"))
            .orderBy("event_date", "asset", "provider_mode"))


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("input", help="bronze Parquet file, directory, or glob")
    parser.add_argument("output", help="destination for Spark gold Parquet")
    parser.add_argument("--master", default="local[*]")
    args = parser.parse_args()
    spark = (SparkSession.builder.appName("anytime-daily-asset-aggregation")
             .master(args.master).config("spark.sql.session.timeZone", "UTC").getOrCreate())
    try:
        result = aggregate_events(spark.read.parquet(args.input))
        result.write.mode("overwrite").parquet(args.output)
        rows = [row.asDict() for row in result.collect()]
        Path(args.output, "_evidence.json").write_text(json.dumps({"rows": rows}, indent=2) + "\n")
        print(json.dumps({"engine": "spark", "groups": len(rows), "output": args.output}))
    finally:
        spark.stop()


if __name__ == "__main__":
    main()
