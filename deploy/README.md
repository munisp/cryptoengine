# Deployment assets

This directory contains a complete local integration topology and a hardened Kubernetes application baseline. Neither setup is evidence of regulatory approval, provider certification, or authorization to move real funds.

## Local platform stack

```bash
docker compose up --build
```

The stack starts:

- Anytime Go API and Temporal worker
- Python risk service and the installable PWA
- PostgreSQL 17 with separate Anytime, Keycloak, and Temporal databases
- Temporal and its UI
- Single-node Kafka in KRaft mode
- Dapr placement and a Kafka pub/sub sidecar
- TigerBeetle with a formatted single-replica data volume
- Keycloak with the `anytime` realm and PKCE clients
- A labeled Mojaloop quote/transfer simulator
- APISIX in standalone declarative mode
- Prometheus, alert rules, and Grafana

Local entry points:

| Service | URL |
| --- | --- |
| PWA | http://localhost:3000 |
| API through APISIX | http://localhost:9080/health |
| Direct API | http://localhost:4000/health |
| Keycloak | http://localhost:8080 |
| Temporal UI | http://localhost:8233 |
| Prometheus | http://localhost:9090 |
| Grafana | http://localhost:3100 |
| Mojaloop simulator | http://localhost:4200/health |

Keycloak and Grafana use development-only access settings. They are not production defaults.

## TigerBeetle projection

The local API uses PostgreSQL by default. To exercise the deterministic projection against the running replica, set:

```bash
LEDGER_BACKEND=tigerbeetle
TIGERBEETLE_ADDRESSES=127.0.0.1:3001
TIGERBEETLE_CLUSTER_ID=0
```

PostgreSQL remains the operational store. Review the projection checkpoint and replay runbook before treating TigerBeetle as an authoritative production ledger.

## Mojaloop callbacks

The local connector prepares real HTTP quote and transfer requests against the simulator. No callback is forged automatically. Apply a signed callback through `POST /v1/providers/mojaloop/webhook` with an `X-Mojaloop-Signature: sha256=<hex-hmac>` header calculated over the exact raw body. The callback body contains `eventId`, `transferId`, `transferState` (`COMMITTED` or `ABORTED`), and an optional `errorCode`.

Production deployments must replace the simulator URL, configure a unique callback secret, use the approved switch security profile, and complete DFSP certification. Do not reuse the local secret.

## Kubernetes

`deploy/kubernetes` contains:

- Restricted namespace and non-root application security contexts
- API, worker, risk, PWA, and APISIX deployments and services
- Readiness/liveness probes, resource requests/limits, HPA, and a PDB
- TLS ingress, CORS, and ingress network policies
- Runtime references for external PostgreSQL, TigerBeetle, Keycloak, Temporal, Kafka, and provider adapters

Before applying:

1. Build and publish the three application images under the tags in `platform.yaml`, or update those tags to your registry.
2. Replace every `example.com` host and every `REPLACE_WITH_EXTERNAL_SECRET` value through your secret manager. Do not commit rendered secrets.
3. Provision highly available external stateful services and the `anytime` Temporal namespace.
4. Create `anytime-tls` with an approved certificate.
5. Configure live partner endpoints only after their credentials and approvals exist.

```bash
kubectl apply -k deploy/kubernetes
```

The Mojaloop simulator is intentionally not part of the production Kubernetes baseline.

## Optional analytics, security, and FinOps extensions

`deploy/extensions/compose.yaml` is an isolated, single-host integration profile for Fluvio, Valkey, OpenSearch, Silo, RabbitMQ, OpenCTI, Wazuh 5.0.0, and open-appsec. It is not part of the financial runtime, is not highly available, and has not been production-certified. Published ports bind to localhost. OpenSearch security is disabled only in this explicit integration profile; Wazuh uses its own secured indexer and generated credentials.

Supply every mandatory Compose variable through an uncommitted environment file: Valkey, OpenSearch, object-storage, RabbitMQ, and OpenCTI credentials. Then prepare Wazuh from the pinned official 5.0.0 release before the first startup:

```bash
sudo -E bash deploy/extensions/prepare-wazuh.sh
docker compose --env-file .env -f deploy/extensions/compose.yaml config --quiet
docker compose --env-file .env -f deploy/extensions/compose.yaml up -d
```

The preparation script downloads the versioned Wazuh certificate tool and release configuration, then writes CA material, private keys, and credentials only under ignored runtime paths. Do not commit those files or regenerate credentials after startup. Without a container runtime, `python3 scripts/validate_assets.py` performs static asset validation but does not claim service health.

### Fluvio and the event lakehouse

The Fluvio controller is mapped to `127.0.0.1:9103`. After the extension is healthy, configure the host CLI with that endpoint. Analytics publication creates the requested topic if needed and sends one recursively sanitized NDJSON batch; signed payloads, credentials, tokens, private keys, and recovery phrases are removed before publication.

Install the core analytics dependencies and run the local lakehouse with newline-delimited JSON input:

```bash
python3 -m pip install -r apps/analytics-service/requirements.txt
PYTHONPATH=apps/analytics-service/src \
  python3 apps/analytics-service/src/pipeline.py events.ndjson var/lakehouse
```

This writes Zstandard bronze Parquet, a Delta silver table with identical-replay and changed-content protection, a Delta gold aggregate, and DataFusion query evidence. PostgreSQL export passes passwords through `PGPASSWORD`, not process arguments. `make analytics-test` runs the core regression suite.

Spark, Ray, and Sedona use the processing dependency set and a JDK 17 runtime:

```bash
python3 -m pip install -r apps/analytics-service/requirements-processing.txt
PYTHONPATH=apps/analytics-service/src \
  python3 apps/analytics-service/src/spark_job.py var/lakehouse/bronze var/spark-gold
PYTHONPATH=apps/analytics-service/src \
  python3 apps/analytics-service/src/ray_job.py events.ndjson var/ray-gold.parquet --workers 4
PYTHONPATH=apps/analytics-service/src \
  python3 apps/analytics-service/src/sedona_job.py spatial-events.parquet geofences.json var/sedona-gold
```

Flink requires its separate Python 3.11 environment because its Beam/PyArrow constraints differ from the core lakehouse. Do not force both requirement sets into one environment:

```bash
python3.11 -m venv .venv-flink
. .venv-flink/bin/activate
python3 -m pip install -r apps/analytics-service/requirements-flink.txt
PYTHONPATH=apps/analytics-service/src \
  python3 apps/analytics-service/src/flink_job.py normalized-events.ndjson var/flink-gold
```

`apps/analytics-service/Dockerfile` and `Dockerfile.flink` preserve that runtime separation. Real clustered operation, durability, and exactly-once behavior across external systems still require target-environment tests.

### open-appsec

The Nginx Proxy Manager attachment listens on localhost ports `8089` (HTTP), `8443` (HTTPS), and `8181` (administration). Configure approved proxy hosts and TLS upstreams through the administration interface, then route external traffic through that proxy rather than exposing the API directly. The supplied declarative policy starts in `detect-learn`, limits oversized requests, and excludes HTTP headers and request bodies from logs. Review detections and test false positives before changing to prevention; no default policy is a substitute for an independent application-security assessment.

### Kubecost 3.3.2

Install the supported Kubecost 3 chart into a cluster that already has the required metrics infrastructure:

```bash
helm repo add kubecost https://kubecost.github.io/kubecost/
helm repo update
helm upgrade --install kubecost kubecost/kubecost \
  --version 3.3.2 --namespace kubecost --create-namespace \
  --values deploy/extensions/kubecost-values.yaml
```

The values select the Kubecost 3 frontend, enable network-cost collection, disable the cluster controller, and do not install the legacy Prometheus server. Change `global.clusterId` per environment and apply organization-specific retention, storage, access-control, and high-availability settings before production use.

## Backup, restore, resilience, and release evidence

PostgreSQL backups use custom-format `pg_dump`, age encryption, SHA-256 checksums, and JSON evidence; plaintext dumps are removed. Store the age recipient and private key externally:

```bash
DATABASE_URL='postgresql://…' AGE_RECIPIENT='age1…' \
  BACKUP_DIR=/var/backups/anytime scripts/backup_postgres.sh
```

A restore drill requires an isolated empty database and an explicit confirmation. It refuses a non-empty target, restores with ownership/privilege changes disabled, verifies every restored ledger transaction balances, and writes restore evidence:

```bash
BACKUP_FILE=/var/backups/anytime/anytime-postgres-….dump.age \
RESTORE_DATABASE_URL='postgresql://…/anytime_restore_drill' \
AGE_KEY_FILE=/secure/external/age-key.txt \
RESTORE_DRILL_CONFIRM=restore-isolated-database \
RESTORE_EVIDENCE_FILE=var/restore-evidence.json \
  scripts/restore_drill.sh
```

Run load, soak, and operator-triggered isolated chaos checks against the target environment. Chaos mode requires `CHAOS_COMMAND`; never target a production service for an unapproved drill:

```bash
python3 scripts/resilience_test.py --mode load --duration 60 --concurrency 16 \
  --url http://127.0.0.1:4000/health --output var/load-evidence.json
python3 scripts/resilience_test.py --mode soak --duration 3600 --concurrency 16 \
  --url https://sandbox.example.com/health --output var/soak-evidence.json
CHAOS_COMMAND='approved-isolated-recovery-command' \
  python3 scripts/resilience_test.py --mode chaos --duration 120 \
  --url https://sandbox.example.com/health --output var/chaos-evidence.json
```

The runner records request counts, availability, p50/p95/p99 latency, and explicit gates. Prometheus alert rules also cover HTTP availability, latency, and overdue backups. These tools generate evidence only when run; their presence is not proof of an SLO, multi-AZ recovery, or a completed disaster-recovery drill.

Version tags trigger `.github/workflows/release.yml`, which builds API, risk, and PWA images with SBOM/provenance, signs immutable digests with keyless Cosign, and verifies signatures/attestations. Deployment policy must pin and verify those digests in the target registry and cluster. No workflow run substitutes for independent security assurance or real-money operating approval.
