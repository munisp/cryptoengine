ALTER TABLE users ADD COLUMN roles text[] NOT NULL DEFAULT '{customer}';
ALTER TABLE users DROP CONSTRAINT users_kyc_status_check;
ALTER TABLE users ADD CONSTRAINT users_kyc_status_check CHECK (kyc_status IN ('approved', 'pending', 'review', 'rejected'));

ALTER TABLE accounts DROP CONSTRAINT accounts_kind_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_kind_check CHECK (kind IN (
  'user_cash', 'user_crypto', 'fbo_settlement', 'revenue_fees', 'vendor_fee_payable',
  'network_fee_payable', 'suspense', 'ach_receivable', 'card_suspense',
  'branch_vault', 'merchant_payable'
));

ALTER TABLE ledger_transactions ADD COLUMN reverses_id uuid REFERENCES ledger_transactions(id);
ALTER TABLE ledger_transactions ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}';
DROP TRIGGER ledger_transactions_append_only ON ledger_transactions;
CREATE OR REPLACE FUNCTION protect_ledger_transaction() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    RAISE EXCEPTION 'Ledger records are append-only';
  END IF;
  IF OLD.status = 'pending' AND NEW.status IN ('posted', 'reversed')
    AND NEW.id = OLD.id AND NEW.reference = OLD.reference
    AND NEW.idempotency_key = OLD.idempotency_key AND NEW.kind = OLD.kind
    AND NEW.reverses_id IS NOT DISTINCT FROM OLD.reverses_id
    AND NEW.metadata = OLD.metadata AND NEW.created_at = OLD.created_at THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'Only a pending ledger transaction can transition to posted or reversed';
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER ledger_transactions_append_only
BEFORE UPDATE OR DELETE ON ledger_transactions
FOR EACH ROW EXECUTE FUNCTION protect_ledger_transaction();

CREATE TABLE bank_accounts (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  provider text NOT NULL,
  provider_account_id text NOT NULL UNIQUE,
  account_number_last4 char(4) NOT NULL,
  routing_number varchar(9) NOT NULL,
  currency char(3) NOT NULL DEFAULT 'USD',
  status text NOT NULL CHECK (status IN ('pending', 'active', 'frozen', 'closed')),
  provider_mode text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX bank_accounts_user ON bank_accounts(user_id, created_at DESC);

CREATE TABLE bank_transfers (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  bank_account_id uuid NOT NULL REFERENCES bank_accounts(id),
  rail text NOT NULL CHECK (rail IN ('ach', 'wire', 'rtp')),
  direction text NOT NULL CHECK (direction IN ('push', 'pull')),
  counterparty_name text NOT NULL,
  counterparty_account_ref text NOT NULL,
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  status text NOT NULL CHECK (status IN ('pending', 'initiated', 'settled', 'returned', 'failed', 'cancelled')),
  idempotency_key text NOT NULL,
  request_hash text NOT NULL DEFAULT '',
  provider_reference text NOT NULL UNIQUE,
  provider_event_id text UNIQUE,
  failure_code text,
  early_available boolean NOT NULL DEFAULT false,
  initiated_ledger_id uuid REFERENCES ledger_transactions(id),
  settlement_ledger_id uuid REFERENCES ledger_transactions(id),
  provider_mode text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, idempotency_key)
);
CREATE INDEX bank_transfers_user ON bank_transfers(user_id, created_at DESC);

CREATE TABLE cards (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  kind text NOT NULL CHECK (kind IN ('virtual', 'physical')),
  network text NOT NULL CHECK (network IN ('mastercard', 'visa')),
  status text NOT NULL CHECK (status IN ('ordered', 'active', 'frozen', 'cancelled')),
  last4 char(4) NOT NULL,
  spend_limit_minor numeric(39,0) NOT NULL CHECK (spend_limit_minor > 0),
  daily_limit_minor numeric(39,0) NOT NULL CHECK (daily_limit_minor > 0),
  atm_enabled boolean NOT NULL DEFAULT true,
  online_enabled boolean NOT NULL DEFAULT true,
  international_enabled boolean NOT NULL DEFAULT false,
  provider_reference text NOT NULL UNIQUE,
  provider_mode text NOT NULL,
  idempotency_key text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, idempotency_key)
);
CREATE INDEX cards_user ON cards(user_id, created_at DESC);

CREATE TABLE card_authorizations (
  id uuid PRIMARY KEY,
  card_id uuid NOT NULL REFERENCES cards(id),
  merchant_name text NOT NULL,
  merchant_category varchar(4) NOT NULL,
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  status text NOT NULL CHECK (status IN ('approved', 'declined', 'cleared', 'reversed', 'expired')),
  decline_reason text,
  idempotency_key text NOT NULL,
  ledger_transaction_id uuid REFERENCES ledger_transactions(id),
  clearing_ledger_id uuid REFERENCES ledger_transactions(id),
  provider_reference text NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(card_id, idempotency_key)
);
CREATE INDEX card_authorizations_card ON card_authorizations(card_id, created_at DESC);

CREATE TABLE invoices (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  invoice_number text NOT NULL,
  customer_name text NOT NULL,
  customer_email text NOT NULL,
  currency char(3) NOT NULL DEFAULT 'USD',
  subtotal_minor numeric(39,0) NOT NULL CHECK (subtotal_minor >= 0),
  tax_minor numeric(39,0) NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
  total_minor numeric(39,0) NOT NULL CHECK (total_minor > 0),
  status text NOT NULL CHECK (status IN ('draft', 'open', 'paid', 'void', 'overdue')),
  recurrence text NOT NULL DEFAULT 'none' CHECK (recurrence IN ('none', 'weekly', 'monthly', 'yearly')),
  due_at timestamptz NOT NULL,
  next_issue_at timestamptz,
  paid_at timestamptz,
  public_token text NOT NULL UNIQUE,
  ledger_transaction_id uuid REFERENCES ledger_transactions(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, invoice_number)
);
CREATE INDEX invoices_user ON invoices(user_id, created_at DESC);
CREATE INDEX invoices_recurring ON invoices(next_issue_at) WHERE status IN ('open', 'paid') AND recurrence <> 'none';

CREATE TABLE invoice_items (
  id uuid PRIMARY KEY,
  invoice_id uuid NOT NULL REFERENCES invoices(id),
  description text NOT NULL,
  quantity integer NOT NULL CHECK (quantity > 0),
  unit_amount_minor numeric(39,0) NOT NULL CHECK (unit_amount_minor >= 0),
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor >= 0)
);
CREATE INDEX invoice_items_invoice ON invoice_items(invoice_id);

CREATE TABLE expenses (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  merchant_name text NOT NULL,
  category text NOT NULL,
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  tax_minor numeric(39,0) NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
  currency char(3) NOT NULL DEFAULT 'USD',
  notes text NOT NULL DEFAULT '',
  receipt_object_key text,
  incurred_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX expenses_user_date ON expenses(user_id, incurred_at DESC);

CREATE TABLE merchant_checkouts (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  asset text NOT NULL CHECK (asset IN ('USDC', 'USDT')),
  network text NOT NULL CHECK (network IN ('ethereum', 'solana', 'tron')),
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  fee_minor numeric(39,0) NOT NULL CHECK (fee_minor >= 0),
  net_minor numeric(39,0) NOT NULL CHECK (net_minor > 0),
  deposit_address text NOT NULL,
  status text NOT NULL CHECK (status IN ('open', 'settled', 'expired', 'cancelled')),
  provider_reference text NOT NULL UNIQUE,
  provider_event_id text UNIQUE,
  ledger_transaction_id uuid REFERENCES ledger_transactions(id),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX merchant_checkouts_user ON merchant_checkouts(user_id, created_at DESC);

CREATE TABLE branches (
  id uuid PRIMARY KEY,
  code text NOT NULL UNIQUE,
  name text NOT NULL,
  address text NOT NULL,
  latitude numeric(9,6) NOT NULL,
  longitude numeric(9,6) NOT NULL,
  status text NOT NULL CHECK (status IN ('active', 'closed')),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE otc_orders (
  id uuid PRIMARY KEY,
  branch_id uuid NOT NULL REFERENCES branches(id),
  user_id uuid NOT NULL REFERENCES users(id),
  teller_id uuid NOT NULL REFERENCES users(id),
  side text NOT NULL CHECK (side IN ('buy', 'sell')),
  asset text NOT NULL,
  network text NOT NULL,
  cash_amount_minor numeric(39,0) NOT NULL CHECK (cash_amount_minor > 0),
  payout_atomic numeric(39,0) NOT NULL CHECK (payout_atomic > 0),
  destination_address text NOT NULL,
  status text NOT NULL CHECK (status IN ('pending', 'completed', 'cancelled')),
  provider_reference text NOT NULL UNIQUE,
  provider_mode text NOT NULL,
  ledger_transaction_id uuid REFERENCES ledger_transactions(id),
  idempotency_key text NOT NULL,
  request_hash text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(teller_id, idempotency_key)
);
CREATE INDEX otc_orders_branch ON otc_orders(branch_id, created_at DESC);

CREATE TABLE compliance_cases (
  id uuid PRIMARY KEY,
  user_id uuid REFERENCES users(id),
  kind text NOT NULL CHECK (kind IN ('kyc', 'ofac', 'sar', 'ctr', 'reconciliation', 'dsar')),
  status text NOT NULL CHECK (status IN ('open', 'in_review', 'approved', 'rejected', 'filed', 'resolved')),
  severity text NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
  due_at timestamptz NOT NULL,
  assignee_id uuid REFERENCES users(id),
  created_by uuid REFERENCES users(id),
  decision_reason text,
  filing_reference text,
  payload jsonb NOT NULL DEFAULT '{}',
  version integer NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX compliance_cases_queue ON compliance_cases(status, severity, due_at);
CREATE INDEX compliance_cases_user ON compliance_cases(user_id, created_at DESC);

CREATE TABLE audit_log (
  id bigserial PRIMARY KEY,
  actor_id uuid REFERENCES users(id),
  actor_subject text NOT NULL,
  action text NOT NULL,
  resource_type text NOT NULL,
  resource_id text NOT NULL,
  request_id text NOT NULL,
  step_up boolean NOT NULL DEFAULT false,
  ip_address inet,
  detail jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_resource ON audit_log(resource_type, resource_id, created_at DESC);
CREATE INDEX audit_log_actor ON audit_log(actor_id, created_at DESC);
CREATE TRIGGER audit_log_append_only
BEFORE UPDATE OR DELETE ON audit_log
FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

CREATE TABLE wallet_broadcasts (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  wallet_id uuid NOT NULL REFERENCES wallets(id),
  signed_payload text NOT NULL,
  payload_hash text NOT NULL,
  transaction_hash text,
  status text NOT NULL CHECK (status IN ('queued', 'broadcast', 'confirmed', 'failed')),
  confirmations integer NOT NULL DEFAULT 0,
  provider_reference text NOT NULL UNIQUE,
  failure_reason text,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, payload_hash)
);

CREATE TABLE workflow_instances (
  id uuid PRIMARY KEY,
  workflow_id text NOT NULL UNIQUE,
  kind text NOT NULL,
  aggregate_id uuid NOT NULL,
  status text NOT NULL CHECK (status IN ('running', 'waiting', 'completed', 'failed', 'compensated')),
  input jsonb NOT NULL,
  output jsonb,
  failure_reason text,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX workflow_instances_aggregate ON workflow_instances(aggregate_id, created_at DESC);

CREATE TABLE provider_events (
  provider text NOT NULL,
  event_id text NOT NULL,
  event_type text NOT NULL,
  payload_hash text NOT NULL,
  received_at timestamptz NOT NULL DEFAULT now(),
  processed_at timestamptz,
  PRIMARY KEY(provider, event_id)
);

CREATE TABLE reconciliation_runs (
  id uuid PRIMARY KEY,
  provider text NOT NULL,
  cadence text NOT NULL CHECK (cadence IN ('continuous', 'hourly', 'nightly', 'drill')),
  expected_minor numeric(39,0) NOT NULL,
  observed_minor numeric(39,0) NOT NULL,
  variance_minor numeric(39,0) NOT NULL,
  status text NOT NULL CHECK (status IN ('balanced', 'break')),
  created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE reconciliation_breaks ADD COLUMN run_id uuid REFERENCES reconciliation_runs(id);
ALTER TABLE reconciliation_breaks ADD COLUMN severity text NOT NULL DEFAULT 'sev-3' CHECK (severity IN ('sev-0', 'sev-1', 'sev-2', 'sev-3'));
ALTER TABLE reconciliation_breaks ADD COLUMN variance_minor numeric(39,0) NOT NULL DEFAULT 0;
ALTER TABLE reconciliation_breaks ADD COLUMN rail text;
ALTER TABLE reconciliation_breaks ADD COLUMN detail jsonb NOT NULL DEFAULT '{}';

CREATE TABLE feature_flags (
  key text PRIMARY KEY,
  enabled boolean NOT NULL DEFAULT false,
  rules jsonb NOT NULL DEFAULT '{}',
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE notifications (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  kind text NOT NULL,
  title text NOT NULL,
  body text NOT NULL,
  read_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_user ON notifications(user_id, created_at DESC);

ALTER TABLE outbox_events ADD COLUMN attempts integer NOT NULL DEFAULT 0;
ALTER TABLE outbox_events ADD COLUMN last_error text;

INSERT INTO accounts(id, kind, currency, normal_balance) VALUES
  ('00000000-0000-4000-8000-000000000107', 'ach_receivable', 'USD', 'debit'),
  ('00000000-0000-4000-8000-000000000108', 'card_suspense', 'USD', 'credit'),
  ('00000000-0000-4000-8000-000000000109', 'branch_vault', 'USD', 'debit'),
  ('00000000-0000-4000-8000-000000000110', 'merchant_payable', 'USD', 'credit')
ON CONFLICT(id) DO NOTHING;

INSERT INTO branches(id, code, name, address, latitude, longitude, status) VALUES
  ('00000000-0000-4000-8000-000000000301', 'NYC01', 'Anytime Manhattan', '125 Canal Street, New York, NY', 40.715800, -73.990300, 'active'),
  ('00000000-0000-4000-8000-000000000302', 'ATL01', 'Anytime Atlanta', '231 Peachtree Street, Atlanta, GA', 33.758900, -84.387900, 'active'),
  ('00000000-0000-4000-8000-000000000303', 'HOU01', 'Anytime Houston', '812 Main Street, Houston, TX', 29.760400, -95.369800, 'active'),
  ('00000000-0000-4000-8000-000000000304', 'MIA01', 'Anytime Miami', '1100 Brickell Avenue, Miami, FL', 25.761700, -80.191800, 'active')
ON CONFLICT(id) DO NOTHING;

INSERT INTO feature_flags(key, enabled, rules) VALUES
  ('banking.ach', true, '{"providerRequired":true}'),
  ('banking.wire', true, '{"providerRequired":true}'),
  ('banking.rtp', true, '{"providerRequired":true}'),
  ('cards.issuing', true, '{"providerRequired":true}'),
  ('wallet.broadcast', true, '{"signedPayloadOnly":true,"liveRelayRequiredInProduction":true}'),
  ('branch.otc', true, '{"tellerStepUp":true}')
ON CONFLICT(key) DO NOTHING;
