CREATE TABLE ledger_projections (
  transaction_id uuid PRIMARY KEY REFERENCES ledger_transactions(id),
  projected_status text NOT NULL CHECK (projected_status IN ('pending', 'posted', 'reversed')),
  projected_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ledger_projection_pending ON ledger_transactions(status, created_at);
