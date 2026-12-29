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
