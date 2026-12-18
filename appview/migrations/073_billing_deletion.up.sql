-- Keep only a cutoff on the existing repository opt-out, not customer or plan IDs.
ALTER TABLE jetstream_repo ADD COLUMN billing_deleted_at timestamptz;
