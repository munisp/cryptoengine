# Production release gate

A green repository build is only one release input. Complete and record every applicable gate before enabling live funds.

## Required evidence

1. **Deterministic verification**: Rust, Python, Go, shared contracts, PWA, native type checking, Android export, integration tests, and deployment validation pass on the exact release commit.
2. **Independent security review**: threat model, dependency/container scans, OIDC/JWKS rotation, RBAC, step-up, webhook signatures, rate limiting, penetration test, and wallet cryptography review are approved.
3. **Ledger assurance**: pending/posted/reversed behavior, idempotency conflicts, balance projections, reversals, outbox replay, TigerBeetle checkpoints, and disaster recovery are reconciled by Finance and Engineering.
4. **Provider certification**: sponsor bank, issuer, ramp, screening, chain relay, Meta, and Mojaloop/DFSP credentials and certification are environment-specific and approved.
5. **Regulatory approval**: the operating entity, jurisdictions, KYC/AML program, SAR/CTR filing path, privacy review, and consumer disclosures are approved by accountable owners.
6. **Operations**: alerts, on-call ownership, backup restoration, migration rollback, incident drills, and reconciliation dashboards are tested.

## Rollout

- Back up PostgreSQL and verify restoration before migrations.
- Deploy workers and APIs with the same compatible schema version.
- Keep all money-moving feature flags disabled until health, readiness, reconciliation, and identity checks pass.
- Enable one rail for a limited sandbox-to-live cohort, then observe balances, outbox lag, provider callbacks, and error rates.
- Never enable live WhatsApp delivery without Meta credentials and signed webhook verification.
- Never accept recovery phrases or private keys through an API. Client releases submit only public addresses and signed payloads.

## Rollback

Disable affected feature flags first. Stop new transfers while allowing authenticated provider callbacks and reconciliation to continue. Roll back application images only after checking migration compatibility. Never delete ledger rows, reverse history manually, or restore a database over unreconciled production records.

## Explicit launch boundary

Simulator balances, provider references, and settlement references are not real funds. Source-code completeness must not be reported as production approval. Any remaining external approval or untested live integration is a release blocker, not a documentation footnote.
