\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT source,count(*) files,count(embedding) with_vector FROM image_features GROUP BY source;
SELECT indexrelid::regclass,indisvalid,pg_size_pretty(pg_relation_size(indexrelid)) size
FROM pg_index WHERE indrelid IN ('image_color'::regclass,'image_features'::regclass);
WITH live AS (
 SELECT pds_blob_cid,bool_or(visual_identity_id IS NOT NULL) linked FROM save
 WHERE content_nsid='is.currents.content.image' AND pds_blob_cid<>'' GROUP BY pds_blob_cid
)
SELECT linked,count(*) files,count(f.embedding) with_vector,count(c.image_id) with_palette
FROM live l LEFT JOIN image_features f ON f.blob_cid=l.pds_blob_cid
LEFT JOIN image_color c ON c.image_id=f.id AND c.rank=0 GROUP BY linked;
ROLLBACK;
