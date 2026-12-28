-- Staging only. Retain the pre-merge vector as a temporary search fallback.
-- Multiple distinct files sharing an old identity have ambiguous provenance.
\set ON_ERROR_STOP on
\timing on
BEGIN;
SET LOCAL work_mem='96MB';
CREATE TEMP TABLE files ON COMMIT DROP AS
SELECT DISTINCT ON (s.pds_blob_cid) s.pds_blob_cid cid, s.visual_identity_id current_id,
       coalesce(m.id,s.visual_identity_id) old_id
FROM save s LEFT JOIN pdq_trial.moves m ON m.uri=s.uri AND m.pds_blob_cid=s.pds_blob_cid AND s.visual_identity_id=m.target
WHERE s.content_nsid='is.currents.content.image' AND s.pds_blob_cid<>''
ORDER BY s.pds_blob_cid,m.id NULLS LAST,s.visual_identity_id NULLS LAST;
ANALYZE files;
INSERT INTO image_features(blob_cid,embedding,junk_score,source)
SELECT f.cid,coalesce(old.embedding,v.embedding),coalesce(old.junk_score,v.junk_score),
 CASE WHEN f.siblings=1 AND f.cid=coalesce(old.canonical_blob_cid,v.canonical_blob_cid)
       AND coalesce(old.embedding,v.embedding) IS NOT NULL THEN 'legacy' ELSE 'pending' END
FROM (SELECT *,count(*) OVER(PARTITION BY old_id) siblings FROM files) f
LEFT JOIN pdq_trial.previous_vi old ON old.id=f.old_id
LEFT JOIN visual_identity v ON v.id=f.current_id
ON CONFLICT(blob_cid) DO NOTHING;
COMMIT;
ANALYZE image_features;
SELECT source,count(*) FROM image_features GROUP BY source;
