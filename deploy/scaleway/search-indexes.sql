-- Run with psql in autocommit mode before starting the new appview.
\set ON_ERROR_STOP on

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_vi_embedding_half ON visual_identity
  USING hnsw ((embedding::halfvec(768)) halfvec_cosine_ops)
  WITH (m = 16, ef_construction = 64);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_vic_hybrid_cells
ON visual_identity_color (
  ((floor((lab::real[])[2]/4)::int * 128 + floor((lab::real[])[3]/4)::int) * 32
    + floor((lab::real[])[1]/4)::int)
) INCLUDE (lab, visual_identity_id) WHERE fraction >= 0.05;

SELECT indexrelid::regclass, indisvalid, pg_size_pretty(pg_relation_size(indexrelid)),
       pg_get_indexdef(indexrelid)
FROM pg_index
WHERE indexrelid IN ('idx_vi_embedding_half'::regclass, 'idx_vic_hybrid_cells'::regclass);

DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_index
               WHERE indexrelid IN ('idx_vi_embedding_half'::regclass, 'idx_vic_hybrid_cells'::regclass)
                 AND NOT indisvalid) THEN
        RAISE EXCEPTION 'Invalid search index. Inspect the concurrent build before deploying.';
    END IF;
END $$;
