-- Private CSV on stdin with CID, 256 binary digits, quality. No group IDs.
-- Invoke with psql -f import-pdq.sql, before freezing the production replay.
\set ON_ERROR_STOP on
BEGIN;
CREATE TEMP TABLE fingerprints (
 cid text PRIMARY KEY, bits text NOT NULL CHECK(length(bits)=256 AND bits !~ '[^01]'),
 quality smallint NOT NULL CHECK(quality BETWEEN 0 AND 100)
) ON COMMIT DROP;
\copy fingerprints FROM pstdin CSV
ANALYZE fingerprints;
INSERT INTO visual_identity_pdq(visual_identity_id,blob_cid,fingerprint,quality,anchor)
SELECT DISTINCT s.visual_identity_id,s.pds_blob_cid,h.bits::bit(256),h.quality,false
FROM fingerprints h JOIN save s ON s.pds_blob_cid=h.cid
WHERE s.content_nsid='is.currents.content.image' AND s.visual_identity_id IS NOT NULL
ON CONFLICT DO NOTHING;
COMMIT;
