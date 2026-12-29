CREATE INDEX quotes_user_created ON quotes(user_id, created_at DESC);
CREATE INDEX conversions_user_created ON conversions(user_id, created_at DESC);
CREATE INDEX wallets_user_created ON wallets(user_id, created_at DESC);
CREATE INDEX ledger_transactions_created ON ledger_transactions(created_at DESC);
