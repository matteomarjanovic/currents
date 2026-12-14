-- Run in a read-only transaction. Keep whole visual identities out of
-- the second sample if any of their blobs appeared in the first review.
WITH used AS MATERIALIZED (
    SELECT left_cid AS cid FROM dedup_review_pair
    UNION SELECT right_cid FROM dedup_review_pair
), excluded AS MATERIALIZED (
    SELECT DISTINCT visual_identity_id AS vi FROM save JOIN used ON pds_blob_cid=cid
    WHERE visual_identity_id IS NOT NULL
), recent AS MATERIALIZED (
    SELECT DISTINCT ON (s.pds_blob_cid)
        s.pds_blob_cid AS cid, s.author_did AS did,
        s.visual_identity_id AS vi, s.origin_url AS origin, s.collection_uri AS collection,
        s.width::float / s.height AS aspect, s.width, s.height,
        coalesce(c.name ~* 'poster|typograph|logo|lettering|graphic|screenshot|design|affich|branding|print|palette|color|colour|illustrat|layout|typeface|interface',false) AS design
    FROM save s LEFT JOIN collection c ON c.uri=s.collection_uri
    WHERE s.created_at >= now() - interval '60 days'
      AND s.content_nsid = 'is.currents.content.image'
      AND s.visual_identity_id IS NOT NULL AND s.pds_blob_cid <> ''
      AND s.width > 0 AND s.height > 0
      AND coalesce(s.resave_of_uri, '') = ''
      AND s.author_did <> ALL(string_to_array(:'hidden', ','))
      AND NOT EXISTS (SELECT FROM used WHERE cid=s.pds_blob_cid)
      AND NOT EXISTS (SELECT FROM excluded WHERE vi=s.visual_identity_id)
      AND NOT EXISTS (SELECT FROM blob_moderation_state b
                      WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state <> 'clean')
      AND NOT EXISTS (SELECT FROM label l WHERE l.blob_cid=s.pds_blob_cid AND NOT l.neg)
      AND NOT EXISTS (SELECT FROM external_label l WHERE l.uri=s.uri AND NOT l.neg)
    ORDER BY s.pds_blob_cid, s.uri
), linked AS (
    SELECT vi, array_agg(cid ORDER BY aspect,cid) AS blobs
    FROM recent GROUP BY vi HAVING count(*) > 1
), separate AS (
    SELECT origin, array_agg(cid ORDER BY vi,cid) AS blobs
    FROM recent WHERE origin <> '' GROUP BY origin HAVING count(DISTINCT vi)>1
), designs AS (
    SELECT collection,width,height,array_agg(cid ORDER BY vi,cid) AS blobs
    FROM recent WHERE design GROUP BY collection,width,height HAVING count(DISTINCT vi)>1
), pairs AS (
    (SELECT 'linked' AS cohort, blobs[1] AS a, blobs[cardinality(blobs)] AS b
     FROM linked ORDER BY md5(blobs[1]) LIMIT 360)
    UNION ALL
    (SELECT 'source', blobs[1], blobs[cardinality(blobs)]
     FROM separate ORDER BY md5(blobs[1]) LIMIT 500)
    UNION ALL
    (SELECT 'design', blobs[1], blobs[cardinality(blobs)]
     FROM designs ORDER BY md5(blobs[1]) LIMIT 140)
)
SELECT json_build_array(cohort,a.did,a.cid,b.did,b.cid,a.vi,b.vi,
       a.design OR b.design, greatest(a.aspect/b.aspect,b.aspect/a.aspect)-1)
FROM pairs JOIN recent a ON a.cid=pairs.a JOIN recent b ON b.cid=pairs.b
ORDER BY md5(a.cid || b.cid);
