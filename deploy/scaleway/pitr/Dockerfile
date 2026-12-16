# Extend the exact pgvector image already running on the main VM.
ARG BASE=pgvector/pgvector@sha256:78bf48b801e792f99e3ac62b5036fd3876e9be48afda16c1e331af1c75ceb2ff
FROM ${BASE}
RUN apt-get update && apt-get install -y --no-install-recommends pgbackrest ca-certificates \
    && pgbackrest version && rm -rf /var/lib/apt/lists/*
