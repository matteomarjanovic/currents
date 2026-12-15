CREATE TABLE recent_search (
    viewer_did TEXT PRIMARY KEY,
    queries TEXT[] NOT NULL
);
