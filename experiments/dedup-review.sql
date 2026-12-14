-- Only installed by the local staging experiment, outside appview migrations.
CREATE TABLE IF NOT EXISTS dedup_review_pair (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    left_did text NOT NULL,
    left_cid text NOT NULL,
    right_did text NOT NULL,
    right_cid text NOT NULL,
    linked boolean NOT NULL,
    phash smallint NOT NULL,
    dhash smallint NOT NULL,
    whash smallint NOT NULL,
    pdq smallint NOT NULL,
    quality smallint NOT NULL,
    verified boolean NOT NULL,
    identical boolean NOT NULL,
    priority boolean NOT NULL,
    CHECK (left_cid < right_cid),
    UNIQUE (left_cid, right_cid)
);

CREATE TABLE IF NOT EXISTS dedup_review_vote (
    pair_id bigint REFERENCES dedup_review_pair(id),
    reviewer text NOT NULL,
    verdict text NOT NULL CHECK (verdict IN ('same', 'different', 'unsure')),
    reviewed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (pair_id, reviewer)
);

ALTER TABLE dedup_review_pair
    ADD COLUMN IF NOT EXISTS batch integer NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS sample_group text NOT NULL DEFAULT 'original';
