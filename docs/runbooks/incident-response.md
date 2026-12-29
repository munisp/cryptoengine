# Financial operations incident response

## Severity response

- **Sev-0 / Sev-1**: stop affected money movement through feature flags, preserve evidence, notify the incident commander and Finance, and keep callback ingestion available for settlement resolution.
- **Sev-2**: pause only the affected rail when evidence supports isolation; require step-up for every operational mutation.
- **Sev-3**: investigate without interrupting unrelated rails, but resolve and document the variance before closing the case.

An open reconciliation break must never be resolved without evidence. The API records its status, rail, severity, expected amount, observed amount, and variance.

## Reservation or settlement mismatch

1. Identify the provider reference and local transaction ID.
2. Confirm whether the provider event is a duplicate before taking action.
3. Compare pending, posted, reversed, and compensating entries; do not edit financial history.
4. Reconcile provider statements against the local projection and open a break for any unexplained variance.
5. Apply only the supported idempotent settle, return, abort, or reversal path.
6. Confirm customer balance, suspense, FBO, outbox, and TigerBeetle checkpoint projections before unfreezing the rail.

## Outbox or Kafka outage

Financial commits and outbox rows commit atomically in PostgreSQL. Keep the API available if safe, monitor unpublished events, restore Kafka or Dapr, and allow replay. Do not republish ad hoc events outside the outbox dispatcher because downstream consumers rely on stable aggregate and event identifiers.

## Wallet secret exposure

Anytime APIs must never receive a recovery phrase or private key. If a user exposes one through another channel, instruct them to move assets to a newly generated vault using an independently verified process. Remove exposed material from logs or support systems under the privacy incident procedure. Do not ask the user to send the phrase again.

## Live WhatsApp incident

Disable live delivery by removing the live provider configuration through the approved secret/deployment process. Sandbox simulation must continue to label replies `recorded`; it must never claim Meta delivery. Verify `X-Hub-Signature-256` before restoring the webhook.
