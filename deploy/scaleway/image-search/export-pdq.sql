-- Only export successful replay downloads. The replay verifies the CID from
-- the original bytes. Exclude rows that may have reused a pre-existing hash.
\set ON_ERROR_STOP on
COPY (
 SELECT f.cid,r.bits,r.quality
 FROM pdq_replay.files f JOIN pdq_replay.results r USING(pos)
 WHERE r.failure IS NULL AND NOT EXISTS (
   SELECT FROM pdq_trial.previous_hashes p
   WHERE p.blob_cid=f.cid AND p.visual_identity_id=f.original_vi
 )
) TO STDOUT WITH (FORMAT csv);
