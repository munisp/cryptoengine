ALTER TABLE quotes
  ADD COLUMN provider_quote_reference text NOT NULL DEFAULT '',
  ADD COLUMN routing_strategy text NOT NULL DEFAULT 'legacy_fixed',
  ADD COLUMN candidate_count integer NOT NULL DEFAULT 1 CHECK (candidate_count > 0);

ALTER TABLE conversions
  ADD COLUMN provider text NOT NULL DEFAULT 'sandbox-ramp',
  ADD COLUMN routing_strategy text NOT NULL DEFAULT 'legacy_fixed';
CREATE INDEX conversions_provider ON conversions(provider, created_at DESC);
