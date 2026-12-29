# Anytime OSS

A polyglot, sandbox-first vertical slice of the Anytime financial platform. The repository contains a working customer journey across a PWA, native mobile app, WhatsApp channel, Go backend, Rust financial core, Python risk service, and PostgreSQL.

## Implemented flow

1. Create a sandbox session with the seeded, KYC-approved demo identity.
2. Read the customer cash balance and immutable activity history.
3. Request a USDC/USDT quote with exact integer fee calculations in Rust.
4. Validate the destination address in Rust and score the conversion in Python.
5. Post customer cash, FBO settlement, vendor payable, network payable, and platform revenue entries atomically in PostgreSQL.
6. Replay the same conversion request without duplicating its financial effect.
7. Link a WhatsApp number with a single-use code, then use `BALANCE`, `HISTORY`, `QUOTE`, and `STATUS` through the same Go handler as the signed Cloud API webhook.

The PWA and Expo app both expose overview, conversion, activity, watch-only wallet registration, and WhatsApp simulation. WhatsApp cannot execute conversions.

## Repository layout

- `apps/api` — Go HTTP API, embedded/external PostgreSQL, JWT sandbox auth, ledger persistence, outbox dispatcher, WhatsApp Cloud API integration, and integration tests
- `apps/ledger-core` — Rust static library for quote arithmetic, balanced-entry checks, and address validation
- `apps/risk-service` — Python FastAPI deterministic risk scoring and tests
- `apps/pwa` — React/TypeScript installable PWA with auto-updating service worker
- `apps/mobile` — Expo/React Native Android and iOS application
- `packages/contracts` — shared TypeScript/Zod contracts

## Prerequisites

- Go 1.25 or newer
- Rust stable with Cargo and a C linker
- Python 3.12+
- Node.js 22.13+ and npm

## Run the sandbox

```bash
cp .env.example .env
python3 -m pip install -r apps/risk-service/requirements.txt -r scripts/requirements.txt
npm install
npm run dev
```

- PWA: `http://localhost:3000`
- Go API: `http://localhost:4000/health`
- Python risk service: `http://localhost:4100/health`

Without `DATABASE_URL`, the Go API starts a real embedded PostgreSQL 17 database under `DATA_DIR`. To use Docker PostgreSQL instead:

```bash
docker compose up -d postgres
export DATABASE_URL='postgres://anytime:anytime@127.0.0.1:5432/anytime?sslmode=disable'
make api
```

## Verify

```bash
make test
make build
make mobile-export
```

The test suite includes Rust unit tests, Python risk tests, Go/Rust bridge tests, and full HTTP/PostgreSQL integration tests for conversion idempotency, balances, reconciliation, WhatsApp signatures, and duplicate webhook suppression.

## WhatsApp Cloud API

Set `WHATSAPP_VERIFY_TOKEN`, `WHATSAPP_APP_SECRET`, `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_PHONE_NUMBER_ID`, and `WHATSAPP_GRAPH_VERSION`. Register `GET/POST /v1/whatsapp/webhook` with Meta. Live mode requires the access token and phone-number ID; unsigned webhooks are accepted only in sandbox mode when no app secret is configured. Sandbox simulation persists replies as `recorded` and never claims Meta delivery.

## Production boundary

This is a functioning sandbox vertical slice, not authorization for real-money launch. The following remain release-gated: TigerBeetle as the production ledger, Keycloak/passkeys, Temporal and Kafka deployment, real sponsor-bank/card/ramp adapters, on-chain key generation/signing and broadcast, compliance filing integrations, independent wallet/security review, and regulatory/partner approvals. Seed phrases and private keys are intentionally not implemented in this slice. Simulated settlement references are labeled throughout the API and user interfaces.
