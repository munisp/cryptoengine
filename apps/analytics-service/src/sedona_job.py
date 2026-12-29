"""Apache Sedona geofence aggregation for location-enabled financial events."""
from __future__ import annotations

import argparse
import json
import os

from pyspark.sql import SparkSession, functions as F
from sedona.spark import SedonaContext


def assign_geofences(events, zones):
    required = {"event_id", "event_date", "asset", "amount_minor", "longitude", "latitude"}
    missing = required.difference(events.columns)
    if missing:
        raise ValueError(f"spatial events are missing columns: {sorted(missing)}")
    points = events.withColumn("location", F.expr("ST_Point(longitude, latitude)"))
    polygons = zones.withColumn("zone_geometry", F.expr("ST_GeomFromWKT(wkt)"))
    matched = points.join(F.broadcast(polygons), F.expr("ST_Contains(zone_geometry, location)"), "left")
    return (matched.groupBy("event_date", "asset", "name")
            .agg(F.countDistinct("event_id").alias("event_count"),
                 F.sum("amount_minor").alias("net_amount_minor"))
            .orderBy("event_date", "asset", "name"))


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("events", help="Parquet events with longitude/latitude")
    parser.add_argument("geofences", help="JSON geofences containing name and WKT")
    parser.add_argument("output", help="geofence aggregation Parquet destination")
    parser.add_argument("--master", default="local[*]")
    args = parser.parse_args()
    sedona_version = os.environ.get("SEDONA_VERSION", "1.7.2")
    geotools_version = os.environ.get("SEDONA_GEOTOOLS_VERSION", "1.7.2-28.5")
    packages = ",".join([
        f"org.apache.sedona:sedona-spark-shaded-3.5_2.12:{sedona_version}",
        f"org.datasyslab:geotools-wrapper:{geotools_version}",
    ])
    spark = (SparkSession.builder.appName("anytime-spatial-risk-aggregation").master(args.master)
             .config("spark.jars.packages", packages)
             .config("spark.sql.session.timeZone", "UTC").getOrCreate())
    spark = SedonaContext.create(spark)
    try:
        result = assign_geofences(spark.read.parquet(args.events), spark.read.json(args.geofences))
        result.write.mode("overwrite").parquet(args.output)
        print(json.dumps({"engine": "sedona", "groups": result.count(), "output": args.output}))
    finally:
        spark.stop()


if __name__ == "__main__":
    main()
