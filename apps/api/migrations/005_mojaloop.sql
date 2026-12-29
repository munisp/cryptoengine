CREATE TABLE mojaloop_transfers (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  payee_fsp_id text NOT NULL,
  payee_party_id text NOT NULL,
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  currency char(3) NOT NULL CHECK (currency = 'USD'),
  state text NOT NULL CHECK (state IN ('RECEIVED', 'RESERVED', 'COMMITTED', 'ABORTED')),
  idempotency_key text NOT NULL,
  request_hash text NOT NULL,
  provider_reference text NOT NULL UNIQUE,
  reservation_ledger_id uuid NOT NULL REFERENCES ledger_transactions(id),
  settlement_ledger_id uuid REFERENCES ledger_transactions(id),
  provider_mode text NOT NULL,
  failure_code text,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, idempotency_key)
);
CREATE INDEX mojaloop_transfers_user ON mojaloop_transfers(user_id, created_at DESC);
CREATE INDEX mojaloop_transfers_state ON mojaloop_transfers(state, updated_at);
