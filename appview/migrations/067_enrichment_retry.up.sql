ALTER TABLE blob_enrichment_failure ADD COLUMN retry_count integer NOT NULL DEFAULT 0;
