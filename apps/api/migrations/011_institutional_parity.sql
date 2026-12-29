ALTER TABLE exchange_orders DROP CONSTRAINT exchange_orders_order_type_check;
ALTER TABLE exchange_orders ADD CONSTRAINT exchange_orders_order_type_check
  CHECK (order_type IN ('market','limit','stop_limit','bracket','twap','vwap','pov','adaptive','basis'));
ALTER TABLE exchange_orders
  ADD COLUMN participation_bps integer NOT NULL DEFAULT 0 CHECK (participation_bps BETWEEN 0 AND 5000),
  ADD COLUMN max_slippage_bps integer NOT NULL DEFAULT 0 CHECK (max_slippage_bps BETWEEN 0 AND 1000),
  ADD COLUMN basis_offset_ticks numeric(39,0) NOT NULL DEFAULT 0;

ALTER TABLE derivative_positions DROP CONSTRAINT derivative_positions_status_check;
ALTER TABLE derivative_positions ADD CONSTRAINT derivative_positions_status_check
  CHECK (status IN ('open','closed','liquidated','expired'));
ALTER TABLE derivative_positions
  ADD COLUMN instrument_type text NOT NULL DEFAULT 'perpetual' CHECK (instrument_type IN ('perpetual','dated_future')),
  ADD COLUMN expiry_at timestamptz;
CREATE INDEX derivative_positions_expiry ON derivative_positions(expiry_at)
  WHERE status='open' AND instrument_type='dated_future';

CREATE TABLE portfolio_margin_accounts (
  user_id uuid PRIMARY KEY REFERENCES users(id),
  enabled boolean NOT NULL DEFAULT true,
  collateral_haircut_bps integer NOT NULL DEFAULT 8000 CHECK (collateral_haircut_bps BETWEEN 1000 AND 10000),
  loan_collateral_haircut_bps integer NOT NULL DEFAULT 7000 CHECK (loan_collateral_haircut_bps BETWEEN 1000 AND 10000),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE option_positions (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  option_type text NOT NULL CHECK (option_type IN ('call','put')),
  quantity_atomic numeric(39,0) NOT NULL CHECK (quantity_atomic > 0),
  strike_price_ticks numeric(39,0) NOT NULL CHECK (strike_price_ticks > 0),
  premium_minor numeric(39,0) NOT NULL CHECK (premium_minor > 0),
  payoff_minor numeric(39,0) NOT NULL DEFAULT 0,
  expiry_at timestamptz NOT NULL,
  idempotency_key text NOT NULL,
  request_hash text NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','expired')),
  opened_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX option_positions_idempotency ON option_positions(user_id,idempotency_key);
CREATE INDEX option_positions_expiry ON option_positions(expiry_at) WHERE status='open';

CREATE TABLE institutional_rfqs (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  side text NOT NULL CHECK (side IN ('buy','sell')),
  quantity_atomic numeric(39,0) NOT NULL CHECK (quantity_atomic > 0),
  winning_provider text NOT NULL,
  price_ticks numeric(39,0) NOT NULL CHECK (price_ticks > 0),
  quote_minor numeric(39,0) NOT NULL CHECK (quote_minor > 0),
  fee_minor numeric(39,0) NOT NULL CHECK (fee_minor >= 0),
  candidates jsonb NOT NULL,
  request_hash text NOT NULL,
  idempotency_key text NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','accepted','expired','cancelled')),
  order_id uuid REFERENCES exchange_orders(id),
  provider_mode text NOT NULL CHECK (provider_mode IN ('simulator','live')),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  accepted_at timestamptz
);
CREATE UNIQUE INDEX institutional_rfqs_idempotency ON institutional_rfqs(user_id,idempotency_key);
CREATE INDEX institutional_rfqs_user ON institutional_rfqs(user_id,created_at DESC);

ALTER TABLE wallet_broadcasts
  ADD COLUMN required_confirmations integer NOT NULL DEFAULT 0,
  ADD COLUMN network_fee_atomic numeric(39,0),
  ADD COLUMN nonce numeric(39,0),
  ADD COLUMN resource_budget jsonb NOT NULL DEFAULT '{}',
  ADD COLUMN replacement_hash text,
  ADD COLUMN provider_observed_at timestamptz,
  ADD COLUMN version integer NOT NULL DEFAULT 1;
CREATE INDEX wallet_broadcasts_reconcile ON wallet_broadcasts(status,updated_at)
  WHERE status IN ('queued','broadcast','reorged');

CREATE TABLE wallet_broadcast_events (
  id bigserial PRIMARY KEY,
  broadcast_id uuid NOT NULL REFERENCES wallet_broadcasts(id),
  from_status text,
  to_status text NOT NULL,
  confirmations integer NOT NULL DEFAULT 0,
  transaction_hash text,
  detail jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX wallet_broadcast_events_broadcast ON wallet_broadcast_events(broadcast_id,id);
CREATE TRIGGER wallet_broadcast_events_append_only BEFORE UPDATE OR DELETE ON wallet_broadcast_events
FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

INSERT INTO feature_flags(key,enabled,rules) VALUES
 ('exchange.execution_algorithms',false,'{"approvalRequired":true,"strategies":["vwap","pov","adaptive","basis"]}'),
 ('exchange.rfq',false,'{"approvalRequired":true,"liveProviderRequired":true}'),
 ('exchange.portfolio_margin',false,'{"approvalRequired":true,"hedgedOffset":true}'),
 ('exchange.options',false,'{"approvalRequired":true,"cashSettledEuropean":true,"longOnly":true}')
ON CONFLICT(key) DO NOTHING;
