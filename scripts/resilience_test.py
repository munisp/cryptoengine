#!/usr/bin/env python3
"""Dependency-free load, soak, and operator-triggered recovery verification."""
import argparse
import concurrent.futures
import json
import os
import statistics
import subprocess
import threading
import time
import urllib.error
import urllib.request
from collections import Counter
from datetime import datetime, timezone


def percentile(values, quantile):
    if not values:
        return 0.0
    ordered = sorted(values)
    return ordered[min(len(ordered) - 1, int(len(ordered) * quantile))]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", default="http://127.0.0.1:4000/health")
    parser.add_argument("--mode", choices=("load", "soak", "chaos"), default="load")
    parser.add_argument("--duration", type=int, default=30)
    parser.add_argument("--concurrency", type=int, default=8)
    parser.add_argument("--output")
    args = parser.parse_args()
    if args.duration < 1 or not 1 <= args.concurrency <= 256:
        parser.error("duration must be positive and concurrency must be between 1 and 256")
    stop = threading.Event()
    lock = threading.Lock()
    latencies, statuses, failures = [], Counter(), Counter()

    def worker():
        while not stop.is_set():
            started = time.perf_counter()
            try:
                with urllib.request.urlopen(args.url, timeout=10) as response:
                    status = response.status
                    response.read(64 * 1024)
            except urllib.error.HTTPError as error:
                status = error.code
            except Exception:
                status = 0
            elapsed = time.perf_counter() - started
            with lock:
                statuses[status] += 1
                if status != 200:
                    failures[status] += 1
                latencies.append(elapsed)

    threads = [threading.Thread(target=worker, daemon=True) for _ in range(args.concurrency)]
    for thread in threads:
        thread.start()
    if args.mode == "chaos":
        command = os.environ.get("CHAOS_COMMAND")
        if not command:
            parser.error("CHAOS_COMMAND is required in chaos mode and must target an isolated test service")
        time.sleep(max(1, args.duration // 3))
        subprocess.run(command, shell=True, check=True, timeout=60)
    time.sleep(args.duration if args.mode != "chaos" else max(1, args.duration - max(1, args.duration // 3)))
    stop.set()
    for thread in threads:
        thread.join(timeout=15)
    total = len(latencies)
    evidence = {
        "mode": args.mode,
        "completedAt": datetime.now(timezone.utc).isoformat(),
        "durationSeconds": args.duration,
        "concurrency": args.concurrency,
        "requests": total,
        "statusCounts": {str(key): value for key, value in statuses.items()},
        "availability": (total - sum(failures.values())) / total if total else 0,
        "p50LatencyMs": round(statistics.median(latencies) * 1000, 2) if latencies else 0,
        "p95LatencyMs": round(percentile(latencies, 0.95) * 1000, 2),
        "p99LatencyMs": round(percentile(latencies, 0.99) * 1000, 2),
    }
    availability_floor = 0.99 if args.mode == "chaos" else 0.999 if args.mode == "soak" else 0.995
    evidence["gates"] = {
        "availability": evidence["availability"] >= availability_floor,
        "p95UnderTwoSeconds": evidence["p95LatencyMs"] < 2000,
        "requestsObserved": total >= args.concurrency,
    }
    evidence["passed"] = all(evidence["gates"].values())
    rendered = json.dumps(evidence, indent=2) + "\n"
    if args.output:
        with open(args.output, "w", encoding="utf-8") as handle:
            handle.write(rendered)
    print(rendered, end="")
    raise SystemExit(0 if evidence["passed"] else 1)


if __name__ == "__main__":
    main()
