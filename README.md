# Anytime OSS

A polyglot, sandbox-first open-finance platform with working customer and operations flows across an installable PWA, Expo native application, WhatsApp channel, Go API, Rust financial core, Python risk service, and PostgreSQL.

## Implemented platform

- **Ledger**: integer minor units, exact Rust quote arithmetic, balanced entries, pending/posted/reversed transactions, immutable history, idempotency, reversals, and reconciliation exceptions.
- **Stablecoin ramps**: deterministic best-total-fee routing across providers, persisted quote/route evidence, pending cash reservations, signed provider callbacks, exactly-once completion, and append-only hold release on failure. Live responses cannot self-certify settlement.
- **Banking**: sponsor accounts, ACH/wire/RTP reservations, outgoing payouts, pending availability, early availability for pulls, settlement, returns, and compensation.
- **Mojaloop**: quote/transfer connector, persisted transfer state machine, signed callbacks, duplicate-event suppression, atomic commit/abort, and PWA/native status tracking.
- **Cards**: virtual/physical issuing, channel controls, limits, holds, clearing, reversal, expiration, full or partial disputes, optional provisional credit, safe won/lost/withdrawn resolution, and last-four-only storage.
- **Business**: exact invoices, recurring generation, public invoice documents, stablecoin checkout, separate principal/fee settlement, proportional refund fee rebates, live-pending cash reservations, expenses, category reports, and balanced accounting CSV exports.
- **Operations**: RBAC, OIDC RS256/JWKS rotation, step-up enforcement, compliance queues, filing evidence, branch OTC and CTR creation, reconciliation breaks, audit records, and feature flags.
- **Exchange**: persistent price-time matching, exact settlement, market/limit/stop-limit/bracket/TWAP/VWAP/POV/adaptive/basis orders, first-execution OCO sibling cancellation (including partial fills), shared remainder reservations, recurring buys, and concurrent idempotent replay. Launch-controlled perpetual and dated futures, long European options, unified portfolio margin with hedged offsets, deterministic sandbox RFQs, collateralized lending, liquidation, and variable-rate yield retain strict financial invariants and idempotency checks.
- **Professional connectivity**: short-lived single-use WebSocket tickets, sequence-aware public direct-market snapshots with REST fallback, and optional FIX 4.4/FIX 5.0 SP2 TCP sessions with authenticated Logon, FIX 5.0 application-version negotiation, heartbeats, market-data snapshots, execution reports, cancel/status requests, exact decimal conversion, and idempotent replay. Production FIX listeners require TLS.
- **Self-custody**: BIP-39 vaults, EVM/Solana/TRON derivation and local signing, public watch-only addresses, and signed-payload-only relay. Broadcasts include fee, nonce and resource metadata, immutable lifecycle events, finality thresholds, replacement/reorganization handling, and explicit/background reconciliation. PWA secrets remain in memory; native secrets use device-authenticated secure storage.
- **Channels**: WhatsApp linking and sandbox simulation, signed Cloud API webhooks, deterministic risk scoring, geo-velocity/device/KYC/sanctions signals, and batch risk analytics.
- **Analytics**: recursively sanitized bronze/silver/gold event processing with Zstandard Parquet, Delta Lake replay protection, DataFusion SQL, Spark and Flink aggregation, distributed Ray normalization, Sedona geofencing, PostgreSQL export, and sanitized Fluvio publication.
- **Platform**: Kafka/Dapr outbox publication, Temporal workflows, optional TigerBeetle projection, Prometheus metrics and SLO alerts, OpenAPI 3.1, versioned protobuf events, encrypted backup/restore-drill evidence, resilience evidence, and signed release images.

All provider simulations are labeled. No real credentials are included.

## Repository layout

- `apps/api` — Go HTTP API, PostgreSQL orchestration, OIDC/RBAC, financial products, providers, workflows, outbox, metrics, and integration tests
- `apps/ledger-core` — Rust static library for exact arithmetic, balanced-entry validation, EIP-55, Solana, and TRON Base58Check validation
- `apps/risk-service` — Python FastAPI deterministic scoring and risk analytics
- `apps/analytics-service` — Delta/Parquet/DataFusion lakehouse plus Spark, Flink, Ray, Sedona, and Fluvio jobs
- `apps/mojaloop-simulator` — explicitly labeled local quote/transfer switch simulator
- `apps/pwa` — React/TypeScript installable customer and operations workspace
- `apps/mobile` — Expo/React Native application with secure on-device vault
- `packages/contracts` — shared TypeScript/Zod API contracts
- `packages/wallet` — shared local wallet derivation and signing boundary
- `contracts` — OpenAPI 3.1 and protobuf event schemas
- `deploy` — container stack, gateway, identity, Dapr, Kubernetes, security, and observability assets
- `docs/runbooks` — release and financial incident procedures

## Prerequisites

- Go 1.26 or newer
- Rust stable with Cargo and a C linker
- Python 3.12+
- Node.js 22.13+ and npm

## Run the lightweight sandbox

```bash
cp .env.example .env
python3 -m pip install -r apps/risk-service/requirements.txt -r scripts/requirements.txt
npm ci
npm run dev
```

- PWA: `http://localhost:3000`
- Go API: `http://localhost:4000/health`
- Python risk service: `http://localhost:4100/health`

Without `DATABASE_URL`, the API starts a real embedded PostgreSQL 17 database under `DATA_DIR`.

Set `FIX_LISTEN_ADDRESS=127.0.0.1:4400` to enable the sandbox FIX listener. Both `FIX.4.4` and `FIX.5.0SP2` envelopes are accepted; FIX 5.0 SP2 Logon must negotiate `DefaultApplVerID(1137)=9`. Logon uses `Username(553)` as the authenticated user UUID and `Password(554)` as that user's bearer session token; `TargetCompID(56)` is `ANYTIME`. Use TLS between any untrusted networks. Production requires `FIX_TLS_CERT_FILE` and `FIX_TLS_KEY_FILE`, and plain-text FIX must never be exposed publicly.

The default ramp router selects the lowest total fee across two explicitly simulated providers. Configure `RAMP_PROVIDER`, `RAMP_API_URL`, and `RAMP_API_TOKEN` to use the live HTTP adapter contract. Live execution always starts as `pending`; the response cannot mark itself settled or supply trusted settlement evidence. Configure `RAMP_WEBHOOK_SECRET` and verify `X-Anytime-Signature-256` on `POST /v1/providers/ramp/webhook`. A signed completion posts the existing reservation once; a signed failure appends exact offsets and releases the reservation. Production API and Temporal worker startup require the live ramp settings and never fall back to sandbox providers.

Merchant refunds use cumulative proportional arithmetic so sequential partial refunds restore the exact original fee without rounding drift. A live HTTP refund response is always forced to `pending`; only a signed `POST /v1/providers/checkout/webhook` event can complete or fail it. Pending refunds reserve net merchant cash, completion posts the existing entries, and failure appends exact offsets. Production requires `CHECKOUT_PROVIDER`, `CHECKOUT_API_URL`, `CHECKOUT_API_TOKEN`, and `CHECKOUT_WEBHOOK_SECRET`; the HTTP provider receives refund requests at `/v1/checkout/refunds`. The same webhook secret and signature header protect checkout settlement and refund events.

Push payouts reuse the bank-transfer reservation, settlement, return, and idempotency lifecycle and never receive early availability. Card disputes allow one full or partial dispute per cleared authorization; provisional credit is reversed only when sufficient available cash remains. `GET /v1/accounting/export` streams every customer-related ledger transaction with all system-side entries, allowing every exported transaction to be checked for balanced debits and credits.

## Run the full local topology

```bash
docker compose up --build
```

This adds APISIX, Keycloak, Temporal, Kafka, Dapr, TigerBeetle, the Mojaloop simulator, Prometheus, and Grafana. See `deploy/README.md` for URLs, configuration, and limitations.

## Verify

```bash
make test
make build
make mobile-export
```

The suites cover Rust invariants and address checksums, Python risk analytics, Delta/Parquet/DataFusion replay and sanitization behavior, Go/Rust bridge behavior, OIDC key rotation and RBAC, conversion idempotency, ramp arithmetic and routing, pending reservations, signed completion/failure callbacks and replay safety, ACH availability and compensation, card holds, invoice arithmetic, merchant settlement, exact sequential refund rebates, live refund completion/failure, dispute provisional-credit corrections, payout replay, balanced accounting exports, OTC/CTR, SAR evidence, wallet relay/finality/reorganization/replacement history, reconciliation freezes, Mojaloop commit/abort/replay behavior, exchange matching and liquidation, partial-fill OCO reservation safety, concurrent order and institutional replay, unified margin, options, dated futures, RFQs and scheduled algorithms, WebSocket ticket/stream sequencing, and real FIX 4.4/FIX 5.0 SP2 TCP sessions. `make validate-assets` also checks institutional contracts and the optional analytics/security/FinOps deployment assets.

## WhatsApp Cloud API

Set `WHATSAPP_VERIFY_TOKEN`, `WHATSAPP_APP_SECRET`, `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_PHONE_NUMBER_ID`, and `WHATSAPP_GRAPH_VERSION`. Register `GET/POST /v1/whatsapp/webhook` with Meta. Live delivery requires the access token and phone-number ID. Sandbox simulation records replies and never claims Meta delivery.

## Production boundary

This repository is not authorization for real-money launch. Live liquidity and provider approval, qualified custody, regulatory approval, DFSP/switch certification, independent wallet/mobile/security review, and external operating approvals remain mandatory release gates. Multi-AZ/stateful operation, restore and disaster-recovery drills, resilience and SLO evidence, signed-image verification, and production migration rehearsal must be executed and evidenced in the target environment; the included assets and tests do not self-certify those outcomes. Optional Fluvio, OpenSearch, OpenCTI, Wazuh, open-appsec, and Kubecost integrations are single-host/statically validated assets, not a highly available production deployment. See `docs/runbooks/release.md` before enabling real funds. Seed phrases and private keys must never be sent to the backend.
