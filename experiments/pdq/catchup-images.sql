-- Files which arrived after seeding, before dual writes were enabled.
\set ON_ERROR_STOP on
WITH missing AS MATERIALIZED (
 SELECT DISTINCT ON (s.pds_blob_cid) s.pds_blob_cid, s.visual_identity_id
 FROM save s
 WHERE s.content_nsid='is.currents.content.image' AND s.pds_blob_cid<>''
   AND s.visual_identity_id IS NOT NULL
   AND NOT EXISTS (SELECT FROM image_features f WHERE f.blob_cid=s.pds_blob_cid)
 ORDER BY s.pds_blob_cid,s.visual_identity_id
)
INSERT INTO image_features(blob_cid,embedding,junk_score,source)
SELECT m.pds_blob_cid, v.embedding,v.junk_score,'pending'
FROM missing m JOIN visual_identity v ON v.id=m.visual_identity_id
ON CONFLICT(blob_cid) DO NOTHING;
