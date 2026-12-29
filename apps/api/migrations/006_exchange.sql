ALTER TABLE accounts ALTER COLUMN currency TYPE varchar(12);
ALTER TABLE accounts DROP CONSTRAINT accounts_kind_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_kind_check CHECK (kind IN (
  'user_cash', 'user_crypto', 'fbo_settlement', 'revenue_fees', 'vendor_fee_payable',
  'network_fee_payable', 'suspense', 'ach_receivable', 'card_suspense',
  'branch_vault', 'merchant_payable', 'exchange_suspense', 'lending_pool',
  'yield_rewards_pool', 'insurance_fund'
));
ALTER TABLE bank_accounts ALTER COLUMN currency TYPE varchar(12);
ALTER TABLE invoices ALTER COLUMN currency TYPE varchar(12);
ALTER TABLE expenses ALTER COLUMN currency TYPE varchar(12);
ALTER TABLE quotes DROP CONSTRAINT quotes_asset_check;
ALTER TABLE quotes ADD CONSTRAINT quotes_asset_check CHECK (asset IN ('BTC','ETH','SOL','LTC','XRP','TRX','USDC','USDT'));
ALTER TABLE quotes DROP CONSTRAINT quotes_network_check;
ALTER TABLE quotes ADD CONSTRAINT quotes_network_check CHECK (network IN ('bitcoin','ethereum','solana','litecoin','xrp','tron'));
ALTER TABLE merchant_checkouts DROP CONSTRAINT merchant_checkouts_network_check;
ALTER TABLE merchant_checkouts ADD CONSTRAINT merchant_checkouts_network_check CHECK (network IN ('bitcoin','ethereum','solana','litecoin','xrp','tron'));
ALTER TABLE wallet_broadcasts DROP CONSTRAINT wallet_broadcasts_status_check;
ALTER TABLE wallet_broadcasts ADD CONSTRAINT wallet_broadcasts_status_check CHECK (status IN ('queued','broadcast','confirmed','failed','dropped','replaced','reorged'));

CREATE TABLE market_ticks (
  market varchar(16) PRIMARY KEY,
  base_asset varchar(8) NOT NULL,
  quote_asset varchar(8) NOT NULL DEFAULT 'USD',
  price_ticks numeric(39,0) NOT NULL CHECK (price_ticks > 0),
  best_bid_ticks numeric(39,0) NOT NULL DEFAULT 0,
  best_ask_ticks numeric(39,0) NOT NULL DEFAULT 0,
  source text NOT NULL,
  provider_mode text NOT NULL CHECK (provider_mode IN ('simulator','live')),
  sequence bigserial,
  observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE exchange_orders (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  side text NOT NULL CHECK (side IN ('buy','sell')),
  order_type text NOT NULL CHECK (order_type IN ('market','limit','stop_limit','bracket','twap')),
  status text NOT NULL CHECK (status IN ('pending_trigger','open','partially_filled','filled','cancelled','expired','failed','completed')),
  quantity_atomic numeric(39,0) NOT NULL CHECK (quantity_atomic > 0),
  remaining_atomic numeric(39,0) NOT NULL CHECK (remaining_atomic >= 0),
  limit_price_ticks numeric(39,0) NOT NULL DEFAULT 0,
  stop_price_ticks numeric(39,0) NOT NULL DEFAULT 0,
  take_profit_ticks numeric(39,0) NOT NULL DEFAULT 0,
  time_in_force text NOT NULL DEFAULT 'GTC' CHECK (time_in_force IN ('GTC','IOC','FOK','GTD')),
  reserved_minor numeric(39,0) NOT NULL DEFAULT 0,
  reserved_currency varchar(12),
  filled_quote_minor numeric(39,0) NOT NULL DEFAULT 0,
  client_order_id text NOT NULL,
  request_hash text NOT NULL,
  parent_order_id uuid REFERENCES exchange_orders(id),
  oco_order_id uuid REFERENCES exchange_orders(id),
  twap_slices integer NOT NULL DEFAULT 0,
  twap_interval_seconds integer NOT NULL DEFAULT 0,
  next_run_at timestamptz,
  expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(user_id, client_order_id)
);
CREATE INDEX exchange_order_matching ON exchange_orders(market, side, status, limit_price_ticks, created_at);
CREATE INDEX exchange_order_schedule ON exchange_orders(next_run_at) WHERE status IN ('open','pending_trigger','partially_filled');
CREATE TABLE exchange_trades (
  id uuid PRIMARY KEY,
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  buy_order_id uuid NOT NULL REFERENCES exchange_orders(id),
  sell_order_id uuid NOT NULL REFERENCES exchange_orders(id),
  buyer_id uuid NOT NULL REFERENCES users(id),
  seller_id uuid NOT NULL REFERENCES users(id),
  price_ticks numeric(39,0) NOT NULL CHECK (price_ticks > 0),
  quantity_atomic numeric(39,0) NOT NULL CHECK (quantity_atomic > 0),
  quote_minor numeric(39,0) NOT NULL CHECK (quote_minor > 0),
  buyer_fee_minor numeric(39,0) NOT NULL,
  seller_fee_minor numeric(39,0) NOT NULL,
  provider_mode text NOT NULL DEFAULT 'simulator',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX exchange_trades_market ON exchange_trades(market, created_at DESC);
CREATE INDEX exchange_trades_buyer ON exchange_trades(buyer_id, created_at DESC);
CREATE INDEX exchange_trades_seller ON exchange_trades(seller_id, created_at DESC);
CREATE TABLE exchange_order_events (
  id bigserial PRIMARY KEY,
  order_id uuid NOT NULL REFERENCES exchange_orders(id),
  event_type text NOT NULL,
  detail jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER exchange_order_events_append_only BEFORE UPDATE OR DELETE ON exchange_order_events
FOR EACH ROW EXECUTE FUNCTION reject_ledger_mutation();

CREATE TABLE recurring_buys (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  amount_minor numeric(39,0) NOT NULL CHECK (amount_minor > 0),
  cadence text NOT NULL CHECK (cadence IN ('daily','weekly','monthly')),
  status text NOT NULL CHECK (status IN ('active','paused','cancelled')),
  next_run_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recurring_buys_schedule ON recurring_buys(next_run_at) WHERE status='active';

CREATE TABLE derivative_positions (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  side text NOT NULL CHECK (side IN ('long','short')),
  leverage integer NOT NULL CHECK (leverage BETWEEN 1 AND 20),
  quantity_atomic numeric(39,0) NOT NULL CHECK (quantity_atomic > 0),
  entry_price_ticks numeric(39,0) NOT NULL CHECK (entry_price_ticks > 0),
  margin_minor numeric(39,0) NOT NULL CHECK (margin_minor > 0),
  maintenance_minor numeric(39,0) NOT NULL CHECK (maintenance_minor >= 0),
  liquidation_price_ticks numeric(39,0) NOT NULL CHECK (liquidation_price_ticks > 0),
  realized_pnl_minor numeric(39,0) NOT NULL DEFAULT 0,
  funding_accrued_minor numeric(39,0) NOT NULL DEFAULT 0,
  idempotency_key text NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed','liquidated')),
  opened_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX derivative_positions_idempotency ON derivative_positions(user_id,idempotency_key);
CREATE INDEX derivative_positions_user ON derivative_positions(user_id, status, opened_at DESC);
CREATE INDEX derivative_positions_risk ON derivative_positions(market) WHERE status='open';

CREATE TABLE margin_loans (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  collateral_asset varchar(8) NOT NULL,
  collateral_atomic numeric(39,0) NOT NULL CHECK (collateral_atomic > 0),
  principal_minor numeric(39,0) NOT NULL CHECK (principal_minor > 0),
  interest_minor numeric(39,0) NOT NULL DEFAULT 0,
  annual_rate_bps integer NOT NULL CHECK (annual_rate_bps BETWEEN 1 AND 10000),
  liquidation_ltv_bps integer NOT NULL CHECK (liquidation_ltv_bps BETWEEN 1000 AND 9500),
  idempotency_key text NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','repaid','liquidated')),
  opened_at timestamptz NOT NULL DEFAULT now(),
  last_accrued_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX margin_loans_idempotency ON margin_loans(user_id,idempotency_key);
CREATE INDEX margin_loans_user ON margin_loans(user_id, status, opened_at DESC);

CREATE TABLE yield_positions (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  asset varchar(8) NOT NULL,
  protocol text NOT NULL,
  amount_atomic numeric(39,0) NOT NULL CHECK (amount_atomic > 0),
  reward_atomic numeric(39,0) NOT NULL DEFAULT 0,
  annual_rate_bps integer NOT NULL CHECK (annual_rate_bps BETWEEN 0 AND 10000),
  idempotency_key text NOT NULL,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','unstaked')),
  started_at timestamptz NOT NULL DEFAULT now(),
  last_accrued_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX yield_positions_idempotency ON yield_positions(user_id,idempotency_key);
CREATE INDEX yield_positions_user ON yield_positions(user_id, status, started_at DESC);

INSERT INTO market_ticks(market, base_asset, quote_asset, price_ticks, best_bid_ticks, best_ask_ticks, source, provider_mode) VALUES
 ('BTC-USD','BTC','USD',6700000000000,6699000000000,6701000000000,'sandbox-reference','simulator'),
 ('ETH-USD','ETH','USD',350000000000,349900000000,350100000000,'sandbox-reference','simulator'),
 ('SOL-USD','SOL','USD',15000000000,14990000000,15010000000,'sandbox-reference','simulator'),
 ('LTC-USD','LTC','USD',10000000000,9990000000,10010000000,'sandbox-reference','simulator'),
 ('XRP-USD','XRP','USD',220000000,219000000,221000000,'sandbox-reference','simulator'),
 ('TRX-USD','TRX','USD',25000000,24900000,25100000,'sandbox-reference','simulator'),
 ('USDC-USD','USDC','USD',100000000,99900000,100100000,'sandbox-reference','simulator'),
 ('USDT-USD','USDT','USD',100000000,99900000,100100000,'sandbox-reference','simulator')
ON CONFLICT(market) DO NOTHING;

INSERT INTO accounts(id, kind, currency, normal_balance) VALUES
 ('00000000-0000-4000-8000-000000000111','lending_pool','USD','credit'),
 ('00000000-0000-4000-8000-000000000112','insurance_fund','USD','credit')
ON CONFLICT(id) DO NOTHING;
INSERT INTO feature_flags(key, enabled, rules) VALUES
 ('exchange.spot',true,'{"providerMode":"simulator","maxLeverage":1}'),
 ('exchange.advanced',true,'{"orderTypes":["market","limit","stop_limit","bracket","twap"]}'),
 ('exchange.derivatives',false,'{"approvalRequired":true,"maxLeverage":20}'),
 ('lending.collateralized',false,'{"approvalRequired":true,"maxLtvBps":5000}'),
 ('yield.staking',false,'{"approvalRequired":true,"variableRewards":true}')
ON CONFLICT(key) DO NOTHING;
