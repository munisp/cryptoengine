CREATE TABLE users (
  id uuid PRIMARY KEY,
  external_subject text UNIQUE,
  full_name text NOT NULL,
  email text NOT NULL UNIQUE,
  kyc_status text NOT NULL CHECK (kyc_status IN ('approved', 'pending', 'rejected')),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
  id uuid PRIMARY KEY,
  user_id uuid REFERENCES users(id),
  kind text NOT NULL CHECK (kind IN ('user_cash', 'fbo_settlement', 'revenue_fees', 'vendor_fee_payable', 'network_fee_payable', 'suspense')),
  currency char(3) NOT NULL,
  normal_balance text NOT NULL CHECK (normal_balance IN ('debit', 'credit')),
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'frozen', 'closed')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX accounts_owner_kind_currency ON accounts (COALESCE(user_id::text, 'system'), kind, currency);

CREATE TABLE ledger_transactions (
  id uuid PRIMARY KEY,
  reference text NOT NULL UNIQUE,
  idempotency_key text NOT NULL UNIQUE,
  kind text NOT NULL,
  status text NOT NULL CHECK (status IN ('pending', 'posted', 'reversed')),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ledger_entries (
  id bigserial PRIMARY KEY,
  transaction_id uuid NOT NULL REFERENCES ledger_transactions(id),
  account_id uuid NOT NULL REFERENCES accounts(id),
  direction text NOT NULL CHECK (direction IN ('debit', 'credit')),
  amount_minor numeric(39, 0) NOT NULL CHECK (amount_minor > 0),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ledger_entries_account ON ledger_entries(account_id, id);
CREATE INDEX ledger_entries_transaction ON ledger_entries(transaction_id);

CREATE TABLE quotes (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  asset text NOT NULL CHECK (asset IN ('USDC', 'USDT')),
  network text NOT NULL CHECK (network IN ('ethereum', 'solana', 'tron')),
  funding_amount_minor numeric(39, 0) NOT NULL CHECK (funding_amount_minor > 0),
  vendor_fee_minor numeric(39, 0) NOT NULL CHECK (vendor_fee_minor >= 0),
  platform_fee_minor numeric(39, 0) NOT NULL CHECK (platform_fee_minor >= 0),
  network_fee_minor numeric(39, 0) NOT NULL CHECK (network_fee_minor >= 0),
  total_fee_minor numeric(39, 0) NOT NULL CHECK (total_fee_minor >= 0),
  payout_amount_minor numeric(39, 0) NOT NULL CHECK (payout_amount_minor > 0),
  payout_atomic numeric(39, 0) NOT NULL CHECK (payout_atomic > 0),
  asset_decimals integer NOT NULL,
  status text NOT NULL CHECK (status IN ('open', 'used', 'expired', 'cancelled')),
  provider text NOT NULL,
  provider_mode text NOT NULL,
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE conversions (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  quote_id uuid NOT NULL UNIQUE REFERENCES quotes(id),
  ledger_transaction_id uuid NOT NULL REFERENCES ledger_transactions(id),
  destination_address text NOT NULL,
  status text NOT NULL CHECK (status IN ('pending', 'completed', 'failed', 'reversed')),
  provider_reference text NOT NULL UNIQUE,
  settlement_reference text NOT NULL,
  provider_mode text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE wallets (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  label text NOT NULL,
  asset text NOT NULL,
  network text NOT NULL,
  address text NOT NULL,
  balance_atomic numeric(39, 0) NOT NULL DEFAULT 0,
  watch_only boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, network, address)
);

CREATE TABLE outbox_events (
  id uuid PRIMARY KEY,
  event_type text NOT NULL,
  aggregate_id uuid NOT NULL,
  payload jsonb NOT NULL,
  occurred_at timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz
);
CREATE INDEX outbox_unpublished ON outbox_events(occurred_at) WHERE published_at IS NULL;

CREATE TABLE channel_identities (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  channel text NOT NULL CHECK (channel = 'whatsapp'),
  external_id text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(channel, external_id)
);

CREATE TABLE link_codes (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  channel text NOT NULL CHECK (channel = 'whatsapp'),
  code_hash text NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  used_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE channel_messages (
  id uuid PRIMARY KEY,
  channel text NOT NULL CHECK (channel = 'whatsapp'),
  external_id text NOT NULL,
  user_id uuid REFERENCES users(id),
  direction text NOT NULL CHECK (direction IN ('inbound', 'outbound')),
  body text NOT NULL,
  provider_message_id text UNIQUE,
  delivery_status text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX channel_messages_identity ON channel_messages(channel, external_id, created_at);

CREATE TABLE reconciliation_breaks (
  id uuid PRIMARY KEY,
  provider text NOT NULL,
  account_id uuid REFERENCES accounts(id),
  expected_minor numeric(39, 0) NOT NULL,
  observed_minor numeric(39, 0) NOT NULL,
  status text NOT NULL CHECK (status IN ('open', 'resolved')),
  created_at timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz
);

CREATE OR REPLACE FUNCTION reject_ledger_mutation() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'Ledger records are append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER ledger_entries_append_only
BEFORE UPDATE OR DELETE ON ledger_entries
FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

CREATE TRIGGER ledger_transactions_append_only
BEFORE UPDATE OR DELETE ON ledger_transactions
FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

CREATE OR REPLACE FUNCTION assert_ledger_balanced() RETURNS trigger AS $$
DECLARE
  debits numeric(39, 0);
  credits numeric(39, 0);
BEGIN
  SELECT COALESCE(sum(amount_minor), 0) INTO debits
    FROM ledger_entries WHERE transaction_id = NEW.id AND direction = 'debit';
  SELECT COALESCE(sum(amount_minor), 0) INTO credits
    FROM ledger_entries WHERE transaction_id = NEW.id AND direction = 'credit';
  IF debits <> credits OR debits <= 0 THEN
    RAISE EXCEPTION 'Unbalanced ledger transaction %: debits % credits %', NEW.id, debits, credits;
  END IF;
  RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE CONSTRAINT TRIGGER ledger_transaction_must_balance
AFTER INSERT ON ledger_transactions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION assert_ledger_balanced();
