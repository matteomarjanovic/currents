-- Only the isolated staging replay writes here. Freeze the input before
-- downloading anything, including the previous grouping for comparison.
BEGIN;
CREATE SCHEMA IF NOT EXISTS pdq_replay;
CREATE TABLE IF NOT EXISTS pdq_replay.files (
    pos integer PRIMARY KEY,
    cid text UNIQUE NOT NULL,
    first_saved timestamptz,
    original_vi uuid
);
CREATE TABLE IF NOT EXISTS pdq_replay.results (
    pos integer PRIMARY KEY REFERENCES pdq_replay.files,
    bits bit(256),
    quality smallint CHECK (quality BETWEEN 0 AND 100),
    anchor integer REFERENCES pdq_replay.files,
    distance smallint CHECK (distance BETWEEN 0 AND 64),
    failure text,
    processed_at timestamptz NOT NULL DEFAULT now(),
    CHECK (anchor <= pos),
    CHECK ((failure IS NULL AND bits IS NOT NULL AND quality IS NOT NULL
            AND anchor IS NOT NULL AND distance IS NOT NULL) OR
           (failure IS NOT NULL AND bits IS NULL AND quality IS NULL
            AND anchor IS NULL AND distance IS NULL))
);
LOCK TABLE pdq_replay.files IN SHARE ROW EXCLUSIVE MODE;
INSERT INTO pdq_replay.files (pos,cid,first_saved,original_vi)
SELECT row_number() OVER (ORDER BY first_saved NULLS LAST, cid COLLATE "C"), cid, first_saved, original_vi
FROM (
    SELECT pds_blob_cid AS cid, min(created_at) AS first_saved,
           min(visual_identity_id::text)::uuid AS original_vi
    FROM public.save
    WHERE content_nsid='is.currents.content.image' AND pds_blob_cid <> ''
      AND NOT EXISTS (SELECT FROM pdq_replay.files)
    GROUP BY pds_blob_cid
) snapshot;
-- Resolve the best still-live representative separately from the fixed anchor.
CREATE OR REPLACE VIEW pdq_replay.representatives AS
SELECT DISTINCT ON (r.anchor) r.anchor, r.pos, s.uri, s.quality_score
FROM pdq_replay.results r
JOIN pdq_replay.files f USING (pos)
JOIN public.save s ON s.pds_blob_cid = f.cid AND s.content_nsid='is.currents.content.image'
WHERE r.anchor IS NOT NULL
ORDER BY r.anchor, s.quality_score DESC NULLS LAST, (s.width::bigint*s.height) DESC NULLS LAST,
         (coalesce(s.alt_text,'') <> '') DESC, r.pos, s.uri;
CREATE OR REPLACE VIEW pdq_replay.comparison AS
WITH pairs AS (
    SELECT original_vi,anchor,count(*) AS files
    FROM pdq_replay.files JOIN pdq_replay.results USING(pos)
    WHERE original_vi IS NOT NULL AND anchor IS NOT NULL GROUP BY original_vi,anchor
)
SELECT (SELECT sum(files) FROM pairs) AS compared,
       (SELECT count(DISTINCT original_vi) FROM pairs) AS original_groups,
       (SELECT count(DISTINCT anchor) FROM pairs) AS proposed_groups,
       (SELECT count(*) FROM (SELECT original_vi FROM pairs GROUP BY original_vi HAVING count(*)>1) s) AS split_groups,
       (SELECT count(*) FROM (SELECT anchor FROM pairs GROUP BY anchor HAVING count(*)>1) m) AS combined_groups;
COMMIT;
