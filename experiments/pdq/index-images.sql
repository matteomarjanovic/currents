\set ON_ERROR_STOP on
\timing on
SET maintenance_work_mem='3650MB';
SET max_parallel_maintenance_workers=3;
CREATE INDEX IF NOT EXISTS idx_image_embedding_half ON image_features USING hnsw
  ((embedding::halfvec(768)) halfvec_cosine_ops) WITH (m=16,ef_construction=64);
