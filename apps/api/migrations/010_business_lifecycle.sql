ALTER TABLE merchant_checkouts DROP CONSTRAINT merchant_checkouts_status_check;
ALTER TABLE merchant_checkouts ADD CONSTRAINT merchant_checkouts_status_check
  CHECK (status IN ('open', 'settled', 'partially_refunded', 'refunded', 'expired', 'cancelled'));
ALTER TABLE merchant_checkouts
  ADD COLUMN refunded_amount_minor numeric(39,0) NOT NULL DEFAULT 0
    CHECK (refunded_amount_minor >= 0 AND refunded_amount_minor <= amount_minor);

CREATE TABLE merchant_refunds (
  id uuid PRIMARY KEY,
  checkout_id uuid NOT NULL REFERENCES merchant_checkouts(id),
  user_id uuid NOT NULL REFERENCES users(id),
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  fee_rebate_minor numeric(39,0) NOT NULL CHECK (fee_rebate_minor >= 0),
  net_minor numeric(39,0) NOT NULL CHECK (net_minor >= 0),
  reason text NOT NULL,
  status text NOT NULL CHECK (status IN ('pending', 'completed', 'failed')),
  provider text NOT NULL,
  provider_mode text NOT NULL CHECK (provider_mode IN ('simulator', 'live')),
  provider_reference text NOT NULL UNIQUE,
  settlement_reference text NOT NULL DEFAULT '',
  idempotency_key text NOT NULL,
  ledger_transaction_id uuid NOT NULL REFERENCES ledger_transactions(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, idempotency_key)
);
CREATE INDEX merchant_refunds_user ON merchant_refunds(user_id, created_at DESC);
CREATE INDEX merchant_refunds_checkout ON merchant_refunds(checkout_id, status);

CREATE TABLE card_disputes (
  id uuid PRIMARY KEY,
  authorization_id uuid NOT NULL UNIQUE REFERENCES card_authorizations(id),
  user_id uuid NOT NULL REFERENCES users(id),
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  reason text NOT NULL,
  status text NOT NULL CHECK (status IN ('open', 'won', 'lost', 'withdrawn')),
  provisional_credit boolean NOT NULL DEFAULT false,
  idempotency_key text NOT NULL,
  provisional_ledger_id uuid REFERENCES ledger_transactions(id),
  resolution_ledger_id uuid REFERENCES ledger_transactions(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz,
  UNIQUE(user_id, idempotency_key)
);
CREATE INDEX card_disputes_user ON card_disputes(user_id, created_at DESC);
