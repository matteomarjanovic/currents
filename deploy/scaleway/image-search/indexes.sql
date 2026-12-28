-- Production's /dev/shm is 1 GiB. Keep builds serial and outside transactions.
\set ON_ERROR_STOP on
SET maintenance_work_mem='512MB';
SET max_parallel_maintenance_workers=0;
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_image_embedding_half ON image_features
  USING hnsw ((embedding::halfvec(768)) halfvec_cosine_ops) WITH (m=16,ef_construction=64);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_image_color_cells ON image_color (
  ((floor((lab::real[])[2]/4)::int * 128 + floor((lab::real[])[3]/4)::int) * 32
   + floor((lab::real[])[1]/4)::int)
) INCLUDE (lab, image_id) WHERE fraction >= 0.05;
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_image_color_cube ON image_color USING gist
  (cube(lab::real[]::double precision[]));
ANALYZE image_color;
DO $$
BEGIN
 IF (SELECT count(*) FROM pg_index WHERE indisvalid AND indisready AND indexrelid IN
     ('idx_image_embedding_half'::regclass,'idx_image_color_cells'::regclass,'idx_image_color_cube'::regclass)) <> 3
 THEN RAISE EXCEPTION 'Invalid concurrent build. Inspect before enabling reads.'; END IF;
END $$;
