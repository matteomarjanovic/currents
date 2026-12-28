-- Membership and visibility always come from live saves.
CREATE TABLE IF NOT EXISTS image_features (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    blob_cid text UNIQUE NOT NULL,
    embedding vector(768),
    junk_score real,
    source text NOT NULL CHECK (source IN ('inferred','legacy','pending'))
);
CREATE TABLE IF NOT EXISTS image_color (
    image_id bigint NOT NULL REFERENCES image_features(id) ON DELETE CASCADE,
    rank smallint NOT NULL,
    lab vector(3) NOT NULL,
    fraction real NOT NULL,
    PRIMARY KEY (image_id, rank)
);
