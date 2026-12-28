-- Run before any historical regrouping. Repeatable while capture is enabled.
-- No data from staging or previous trials is required.
\set ON_ERROR_STOP on
SET lock_timeout='3s';
SET work_mem='32MB';
SET max_parallel_workers_per_gather=0;
CREATE TEMP TABLE seed_files AS
WITH files AS (
 SELECT pds_blob_cid AS cid, min(visual_identity_id::text)::uuid AS vi,
        count(DISTINCT visual_identity_id)>1 AS ambiguous
 FROM save WHERE content_nsid='is.currents.content.image' AND pds_blob_cid<>''
   AND visual_identity_id IS NOT NULL
 GROUP BY pds_blob_cid
)
SELECT row_number() OVER (ORDER BY vi,cid) AS pos,cid,vi,
       ambiguous OR count(*) OVER (PARTITION BY vi)>1 AS needs_inference
FROM files;
CREATE UNIQUE INDEX ON seed_files(pos);
ANALYZE seed_files;
-- psql runs each batch in its own transaction. A rerun fills gaps.
SELECT format($batch$
 INSERT INTO image_features(blob_cid,embedding,junk_score,source)
 SELECT b.cid,v.embedding,v.junk_score,
        CASE WHEN b.needs_inference OR v.canonical_blob_cid IS DISTINCT FROM b.cid
          OR v.embedding IS NULL THEN 'pending' ELSE 'legacy' END
 FROM seed_files b JOIN visual_identity v ON v.id=b.vi
 WHERE b.pos BETWEEN %s AND %s
   AND EXISTS(SELECT FROM save s WHERE s.pds_blob_cid=b.cid AND s.visual_identity_id=b.vi)
   AND NOT EXISTS(SELECT FROM image_features f WHERE f.blob_cid=b.cid)
 ON CONFLICT(blob_cid) DO NOTHING
$batch$,i,i+4999) FROM generate_series(1,(SELECT max(pos) FROM seed_files),5000) i
\gexec
ANALYZE image_features;
SELECT source,count(*) FROM image_features GROUP BY source;
