# Anytime OSS

A polyglot, sandbox-first open-finance platform with working customer and operations flows across an installable PWA, Expo native application, WhatsApp channel, Go API, Rust financial core, Python risk service, and PostgreSQL.

## Implemented platform

- **Ledger**: integer minor units, exact Rust quote arithmetic, balanced entries, pending/posted/reversed transactions, immutable history, idempotency, reversals, and reconciliation exceptions.
- **Banking**: sponsor accounts, ACH/wire/RTP reservations, pending availability, early availability, settlement, returns, and compensation.
- **Mojaloop**: quote/transfer connector, persisted transfer state machine, signed callbacks, duplicate-event suppression, atomic commit/abort, and PWA/native status tracking.
- **Cards**: virtual/physical issuing, channel controls, limits, holds, clearing, reversal, expiration, and last-four-only storage.
- **Business**: exact invoices, recurring generation, public invoice documents, stablecoin checkout, separate principal/fee settlement, expenses, and category reports.
- **Operations**: RBAC, OIDC RS256/JWKS rotation, step-up enforcement, compliance queues, filing evidence, branch OTC and CTR creation, reconciliation breaks, audit records, and feature flags.
- **Self-custody**: BIP-39 vaults, EVM/Solana/TRON derivation and local signing, public watch-only addresses, and signed-payload-only relay. PWA secrets remain in memory; native secrets use device-authenticated secure storage.
- **Channels**: WhatsApp linking and sandbox simulation, signed Cloud API webhooks, deterministic risk scoring, geo-velocity/device/KYC/sanctions signals, and batch risk analytics.
- **Platform**: Kafka/Dapr outbox publication, Temporal workflows, optional TigerBeetle projection, Prometheus metrics, OpenAPI 3.1, and versioned protobuf events.

All provider simulations are labeled. No real credentials are included.

## Repository layout

- `apps/api` — Go HTTP API, PostgreSQL orchestration, OIDC/RBAC, financial products, providers, workflows, outbox, metrics, and integration tests
- `apps/ledger-core` — Rust static library for exact arithmetic, balanced-entry validation, EIP-55, Solana, and TRON Base58Check validation
- `apps/risk-service` — Python FastAPI deterministic scoring and analytics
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

The suites cover Rust invariants and address checksums, Python risk analytics, Go/Rust bridge behavior, OIDC key rotation and RBAC, conversion idempotency, ACH availability and compensation, card holds, invoice arithmetic, merchant settlement, OTC/CTR, SAR evidence, wallet relay, reconciliation freezes, and Mojaloop commit/abort/replay behavior.

## WhatsApp Cloud API

Set `WHATSAPP_VERIFY_TOKEN`, `WHATSAPP_APP_SECRET`, `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_PHONE_NUMBER_ID`, and `WHATSAPP_GRAPH_VERSION`. Register `GET/POST /v1/whatsapp/webhook` with Meta. Live delivery requires the access token and phone-number ID. Sandbox simulation records replies and never claims Meta delivery.

## Production boundary

This repository is not authorization for real-money launch. Live provider approval, regulatory approval, DFSP/switch certification, independent wallet/security review, high-availability stateful deployment, disaster-recovery evidence, and production migration rehearsal remain mandatory release gates. See `docs/runbooks/release.md` before enabling real funds. Seed phrases and private keys must never be sent to the backend.
