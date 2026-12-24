-- One row per ranked page. Array positions are the one-based ranks on the wire.
CREATE TABLE ml_request (
    id uuid PRIMARY KEY,
    experiment text NOT NULL,
    variant text NOT NULL,
    participant uuid NOT NULL,
    run_id bigint NOT NULL,
    first_page boolean NOT NULL,
    images bigint[] NOT NULL,
    sources bigint[] NOT NULL,
    latency_ms integer NOT NULL,
    served_at timestamptz NOT NULL DEFAULT now(),
    CHECK (cardinality(images) = cardinality(sources))
);
CREATE INDEX ON ml_request (served_at);
CREATE INDEX ON ml_request (participant);

CREATE TABLE ml_event (
    request_id uuid REFERENCES ml_request ON DELETE CASCADE,
    position smallint NOT NULL CHECK (position > 0),
    kind text NOT NULL CHECK (kind IN ('view', 'open', 'save')),
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, position, kind)
);
