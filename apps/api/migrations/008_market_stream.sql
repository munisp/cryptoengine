CREATE TABLE exchange_stream_tickets (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  market varchar(16) NOT NULL REFERENCES market_ticks(market),
  token_hash char(64) NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  consumed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX exchange_stream_tickets_expiry ON exchange_stream_tickets(expires_at) WHERE consumed_at IS NULL;

CREATE OR REPLACE FUNCTION refresh_market_sequence_from_order() RETURNS trigger AS $$
DECLARE
  changed_market varchar(16);
BEGIN
  changed_market := COALESCE(NEW.market, OLD.market);
  UPDATE market_ticks SET
    best_bid_ticks=COALESCE((SELECT max(limit_price_ticks) FROM exchange_orders
      WHERE market=changed_market AND side='buy' AND status IN ('open','partially_filled')
        AND order_type IN ('limit','stop_limit','bracket')),0),
    best_ask_ticks=COALESCE((SELECT min(limit_price_ticks) FROM exchange_orders
      WHERE market=changed_market AND side='sell' AND status IN ('open','partially_filled')
        AND order_type IN ('limit','stop_limit','bracket')),0),
    sequence=sequence+1,
    observed_at=now()
  WHERE market=changed_market;
  RETURN COALESCE(NEW, OLD);
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER exchange_orders_market_sequence
AFTER INSERT OR DELETE OR UPDATE OF market,side,order_type,status,remaining_atomic,limit_price_ticks ON exchange_orders
FOR EACH ROW EXECUTE FUNCTION refresh_market_sequence_from_order();

CREATE OR REPLACE FUNCTION refresh_market_sequence_from_trade() RETURNS trigger AS $$
BEGIN
  UPDATE market_ticks SET price_ticks=NEW.price_ticks,sequence=sequence+1,observed_at=now()
  WHERE market=NEW.market;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER exchange_trades_market_sequence
AFTER INSERT ON exchange_trades
FOR EACH ROW EXECUTE FUNCTION refresh_market_sequence_from_trade();
