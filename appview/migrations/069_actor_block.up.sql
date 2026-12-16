CREATE TABLE actor_block (
    uri text PRIMARY KEY,
    blocker_did text NOT NULL,
    subject_did text NOT NULL,
    CHECK (blocker_did <> subject_did)
);
CREATE INDEX actor_block_outgoing ON actor_block(blocker_did, subject_did);
CREATE INDEX actor_block_incoming ON actor_block(subject_did, blocker_did);

CREATE VIEW blocked_pair AS
    SELECT blocker_did AS viewer, subject_did AS actor FROM actor_block
    UNION ALL SELECT subject_did, blocker_did FROM actor_block;

-- Only resolve another copy when the canonical author is blocked.
CREATE FUNCTION visible_save_uri(identity_id uuid, canonical text, owner_did text, blocked text[], hidden text[])
RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN owner_did = ANY(blocked) THEN (
        SELECT s.uri FROM save s
        WHERE s.visual_identity_id = identity_id
          AND s.author_did <> ALL(blocked) AND s.author_did <> ALL(hidden)
          AND s.content_nsid = 'is.currents.content.image'
          AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state='blocked')
        ORDER BY s.created_at ASC NULLS LAST, s.uri LIMIT 1
    ) ELSE canonical END
$$;
