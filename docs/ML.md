# How Currents Ranks, Searches, and Personalizes

This document explains the ML and retrieval systems behind Currents — how images are embedded, how search works, how the discovery feed is ranked, and how the feed personalization slider changes retrieval behavior.

See the [For You baseline and A/A runbook](../experiments/for-you/README.md) for collection coverage, exposure measurement and validation.

## Embedding model

All embeddings come from **SigLIP2** (`google/siglip2-base-patch16-naflex`), a multimodal vision–language model that maps images and text into a **shared 768-dimensional vector space**. The inference server (`inference/main.py`) exposes two endpoints:

- `/embed/image` — encodes a single image (direct execution, no batching).
- `/embed/text` — encodes text queries (queue-based micro-batching, up to 32 texts per batch, 20 ms max wait).

Because images and text share the same embedding space, text-to-image retrieval is a simple nearest-neighbor lookup — no separate cross-encoder or re-ranker is needed.

### Text embedding cache

The [appview cache](../appview/text_embedding_cache.go) stores up to
1,024 successful 768-value text vectors per process, about 3 MiB plus
overhead. Entries are usable for ten minutes from insertion. An expired
entry is ignored on lookup and may stay in memory until replaced or evicted.
The key is a digest of the viewer DID and exact text sent to inference.
Anonymous searches share one scope. The cache keeps no literal query
strings or search results. The same account can reuse a phrase across
pages, library scopes and different colors. Authentication, supporter
checks, visibility, moderation, ranking and pagination still run live.

Concurrent requests for the same key share one bounded inference call.
Failed or malformed responses are never cached. Appview checks the model
name at startup and once per minute via inference health. A changed name
replaces the cache and isolates pending requests for the previous model.
Restart appview when changing weights or preprocessing under the same
model name. The cache works independently of the image search switches.

## Visual identity

Every unique image in the system is represented by a **visual identity** row (`visual_identity` table). When a save is indexed via the TAP listener:

1. Reuse a known resave's identity, then check for an existing identity with the same blob CID.
2. For a new blob, fetch it and call `/embed/image`. Apply moderation to that exact CID. Staging uses the PDQ path below. Elsewhere, `FindNearestVI` uses the FP32 HNSW index, with a cosine distance cutoff of 0.02.
3. Reuse the matching visual identity or create one with an embedding and palette. Each save retains its own dimensions and palette. A higher quality copy can become the representative save.

The `save_count` field tracks how many saves reference this visual identity (maintained by a DB trigger). The `canonical_save_uri` points to the representative save surfaced in feed and search results.

Embeddings are stored as `VECTOR(768)` columns in PostgreSQL via **pgvector**. Approximate searches use the FP16 HNSW expression index (`halfvec_cosine_ops`) when the appview detects a valid `idx_vi_embedding_half` at startup, falling back to FP32 HNSW elsewhere. Exact color-pool ranking uses the original FP32 values. See [the staging comparison](SCALING.md#staging-index-trial-december-2026).

### Staging ingestion with PDQ

Include `-f experiments/pdq/compose.yml` after `-f docker-compose.mac-mini.yml`
when starting staging. This sets `PDQ_URL` for the appview and its repair
mode, restricted to `dev.currents.is`. The appview creates the
[staging fingerprint table](../appview/pdq.sql) on startup.

The worker hashes the original bytes already fetched during enrichment.
Each new file is compared with one fixed fingerprint per active identity.
PostgreSQL counts differing bits exactly. The closest match at **64 bits or
fewer** wins, breaking ties by identity ID. A PDQ quality of zero indicates
a featureless file, so these only reuse exact files or explicit resaves.
Only the founding hash participates in matching. Changing the displayed
copy cannot extend the group through a chain of near matches.

Identity assignment, the per-blob fingerprint, save links, canonical
selection and new palettes commit together. The transaction serializes
PDQ assignment after network calls. Worker errors follow the existing
failed-enrichment and repair path. SigLIP2 still supplies embeddings,
moderation scores and recommendations.

Historical groups keep their existing memberships. For a bounded batch,
run `python3 experiments/pdq/backfill.py --limit 500` on the staging Mac.
This fingerprints missing representatives in newest-first order and
rechecks the canonical CID before inserting. It does not regroup old saves.
New near-copies can match only identities that already have a fingerprint.
Measure coverage, scan cost and write contention before a larger rollout.

### Chronological shadow replay on staging

The [replay snapshot](../experiments/pdq/replay.sql) freezes distinct
image CIDs in order of earliest available save timestamp and then CID.
This approximates upload order. Resaves can inherit a date, imported
records can arrive late, and deleted originals may have no surviving record.
The December 14 snapshot has 1,259,471 files, including 33,825 without
a previous identity. New arrivals after the snapshot use live ingestion.

The replay uses the same PDQ preprocessing and inclusive 64-bit distance.
It reads blobs from their PDSes, verifies their CIDs, and writes only
to the local `pdq_replay` schema. Downloads overlap, but matching and
checkpoints follow the frozen file order. Each file joins the nearest
earlier anchor, with ties going to the oldest. Quality-zero files stand
alone. A better display copy cannot become a new matching anchor.
The in-memory candidate index uses 16 hash slices and checks full distances
for every possible match. It rebuilds from committed anchors on restart.

Run these commands from the staging checkout with the private PDQ worker
and database running. The snapshot script preserves an existing queue.

```sh
docker exec -i currents-db-1 psql -X -v ON_ERROR_STOP=1 -U appview -d appview < experiments/pdq/replay.sql
docker compose -f docker-compose.mac-mini.yml -f experiments/pdq/compose.yml -f experiments/pdq/replay.yml up -d --build --no-deps pdq-replay
docker exec -i currents-db-1 psql -X -U appview -d appview < experiments/pdq/status.sql
```

The default stop is position 10,000. For the entire frozen December batch,
prefix the Compose command with `PDQ_THROUGH=1259471`. Repeating it resumes
after the last atomic 100-file batch. One database session lock prevents
competing workers. A failed batch is retried on restart. Individual files
that remain unavailable after retries have a failure reason and no group.
Recovering such a file later requires checking the effect on subsequent
groups before including it.

The pilot took about 27 minutes before retrying two oversized JPEGs.
All 10,000 files ultimately succeeded. An exhaustive check confirmed the
nearest eligible anchor for every match. There were 9,780 proposed groups
against 9,882 original groups, with 220 non-anchor files. The
`pdq_replay.representatives` view selects the highest-quality surviving
save, using resolution, alt text and stable order to break ties.
Before any activation, compare the proposed groups and reconcile later
arrivals, removals and unavailable sources with current saves. The replay
does not update live memberships or write records to PDSes.

#### December 2026 staging trial

The replay processed 1,259,471 files. Of these, 13,127 could not be
hashed. Among 1,213,960 comparable files the old grouping yielded
1,165,711 identities and PDQ yielded 1,128,850. These numbers describe
the frozen comparison. They do not measure accuracy or live group counts.

The [one-time staging script](../experiments/pdq/activate-staging.sql)
uses live memberships. It only merges whole identities when every save
has a successful result pointing to one anchor and that anchor survives
as an eligible canonical file. It keeps the best existing canonical
candidate with an embedding and its palette. It skips hidden identities,
mixed groups, and splits. A split needs independent embeddings, palettes
and moderation checks for the new representatives. Never run these
scripts in production.

The first script only plans the trial. Load [the procedure](../experiments/pdq/merge-staging.sql)
and run `CALL pdq_trial.merge_groups(16)` outside a transaction on staging.
It rechecks memberships and commits each batch separately. Run the same
call after an interruption. [Seed standalone anchors](../experiments/pdq/seed-staging.sql)
once. Check `SELECT applied,count(*),sum(n) FROM pdq_trial.queue GROUP BY applied`.
Null means pending, false means skipped during recheck and true means
applied. Only applied entries in the move log need reversal.

For recovery, `pdq_trial.moves` records save URI, CID, old identity and
target. The `previous_vi`, `previous_colors` and `previous_hashes`
tables preserve the previous data. Before reversing a move, check that
the URI still has the recorded CID and target. Reconcile later saves
of that CID, restore any swept identities and palettes first, then
restore memberships using normal triggers and re-elect live canonical
saves. Keep new fingerprints and restore the old anchors for reverted
groups. Never restore deleted saves from the snapshot.

Production preparation

1. Review distance bands separately. At 64, some book covers, shirts
   and text cards shared layouts despite different content. Compare
   duplicate misses and false merges in actual Explore results before
   choosing the production threshold.
2. Take a fresh backup and replay production CIDs locally to that
   environment. Reconcile new arrivals and removals. Never import
   staging IDs. Check worker memory and matching latency at full size.
3. Use short transactions per batch of complete groups. Recheck live
   memberships under lock, preserve hidden-image preferences and log
   reversible changes. Test rollback on a copy before deployment.
4. Verify counts, moderation, collection recomputation, feed refresh,
   search and related results. Keep the existing fallback and FP32
   index until the rollout is separately approved and verified.

### Staging search by individual image (December 28)

With `IMAGE_SEARCH=true` on dev.currents.is, a file's blob CID identifies
its SigLIP vector and palette. Resaving the same bytes reuses that data.
Two files within the PDQ distance of 64 can have different colors, subjects
or text. A visual identity determines which results compete for a single
discovery slot. Each query can pick a different winner.

- [Storage](../appview/image_features.sql) uses one unique CID per
  `image_features` row and up to five indexed Lab colors in `image_color`.
  [Ingestion](../appview/pdq.go) stores both in the PDQ transaction, using
  the existing inference response. Live saves determine group membership
  and visibility. A deleted save cannot be returned by an orphaned vector.
- [Search](../appview/image_search.go) ranks visible files before taking one
  per identity and applying the page offset. Global text and related search
  expand the candidate pool if filtering or duplicates leave a short page.
  Related results use the source file's vector and exclude its group.
  Hybrid keeps the existing hard color gate and semantic ordering.
  Pure color uses a GiST cube index for the 600 nearest Lab colors with
  the same distance and coverage scoring. Collections and libraries rank
  eligible saves directly. Find Similar in a library excludes the exact CID.
- The General feed still shows the elected representative. Personalized
  pools compete by group within a page. Collection samples, Quick Save and
  newly computed collection representatives use the file's own embedding.
  The collection representative maximizes the dot product of a unit vector
  with the sum of all unit vectors, equivalent to minimizing total cosine
  distance. The backfill refreshes affected collections at the end.
- Old group embeddings and palettes are still populated for rollback,
  compatibility with older jobs and cluster-based paths. The trial uses
  extra storage. It does not remove any old indexes.

The staging import uses the completed PDQ trial's move log to recover the
previous vectors. `legacy` means a sole surviving CID matching the previous
canonical file. This is inferred provenance. `pending` keeps a fallback if
available until a fresh inference pass, and `inferred` records a per-file
inference result. The worker verifies downloaded bytes against the CID,
skips unlinked files, and leaves failed files eligible on the next run.
Successful updates survive restarts. No PDS records are written.

On a fresh **staging** trial with the merge log available, use these commands
from the repository root. Enable reads only after the imports and both
index scripts complete. The index build settings assume the staging Mac.

```sh
stage_compose() {
  docker compose -f docker-compose.mac-mini.yml -f experiments/pdq/compose.yml -f experiments/pdq/images.yml "$@"
}
stage_query() {
  docker exec -i currents-db-1 psql -X -v ON_ERROR_STOP=1 -U appview -d appview
}
stage_compose build appview
stage_query < appview/image_features.sql
stage_query < experiments/pdq/seed-images.sql
stage_query < experiments/pdq/index-images.sql
stage_compose run --rm --no-deps appview seed-image-palettes
stage_query < experiments/pdq/index-colors.sql
stage_compose up -d --no-deps appview
docker exec currents-nginx-1 nginx -s reload
stage_query < experiments/pdq/catchup-images.sql
stage_compose run -d --no-deps --name currents-image-backfill appview backfill-images
docker update --restart=on-failure:5 currents-image-backfill
stage_query < experiments/pdq/image-status.sql
```

For rollback, stop the backfill and recreate the current appview build with
`IMAGE_SEARCH=false` in the overlay. Reload nginx. This switches back to
group-based retrieval without reversing earlier PDQ merges. Run catch-up
and backfill again after re-enabling. Before production, evaluate retrieval
quality, latency and storage during dual writes, historical provenance,
orphan cleanup, and a production-specific migration and rollback.

#### Per-file pagination and optional text and hybrid shortlists

The [per-file query](../appview/image_search.go) takes a small ordered
prefix before resolving visibility and collapsing groups. For text this
starts at 63 files for page one and 128 for page two. Related images
start at 29 and 100. The query keeps equal distances together, sorts tied
winners by URI and expands the pool when blocked files, deleted files or
duplicates would leave a short page. The HNSW search includes one extra
row to check ties. Pure color still uses the 600-color candidate limit.

With both `IMAGE_SEARCH` and `IMAGE_SHORTLIST` enabled, a background
reader builds [INT8 image codes](../appview/image_shortlist.go) in
appview memory. PostgreSQL serves requests throughout warmup. The
reader processes 2,048 IDs per query, releases the connection between
reads and waits 200 ms. Each appview process allocates up to 1 GiB for
the codes, with additional temporary memory for loading and searches.
No new database columns or extensions are needed for this option.

For plain discovery text, [the scan](../appview/image_text.go) compares
the quantized query with every cached file. ARM64 CPUs with dot-product
support use signed 8-bit SIMD instructions. Other CPUs use scalar Go.
A heap keeps the best 1,024 IDs and scores, plus a tie check. An in-memory
LRU cache retains 128 such lists per snapshot, shared across viewers.
Cache misses scan one at a time. The first scan runs before taking a
database connection. A new snapshot starts with an empty result cache.

PostgreSQL rescores at least 256 candidates when available with FP32
cosine distance. The candidate list grows to twice the page depth and
includes tied scores. Requests can rescan beyond 1,024 for deep pages,
large ties or heavy deduplication. Above 16,384 ranked candidates, the
request falls back to the existing index. Permissions, moderation,
exclusions and the winning save per group are always resolved live.
Personalized feeds, library search and related images bypass the scan.

Every five minutes the appview reads new files and up to 256 completed
backfills. It defers advancing the last ID if a writer could still commit
a lower ID. The next snapshot shares immutable blocks with the previous
one, packs actual files in ID order and accounts for completed codes
within the 1 GiB budget. A failed refresh leaves the previous snapshot
available. An idle poll preserves the cached query lists.

Every page also scores files above the last loaded ID and outstanding
pending files in PostgreSQL. If these exceed 4,096, text uses the index
until the cache catches up. The cap allows about 1.37 million file
slots per process. Gaps in the ID sequence no longer consume slots.

For global text plus color, the exact color gate runs first. If the
complete pool fits within 131,072 matching palette rows, appview
orders the eligible IDs using the full-precision text vector against
signed bytes scaled per image. The shortlist includes at least 256
available candidates (or the whole pool if smaller), grows with depth
and includes tied scores. Files with no cached code, including new and
pending files, always enter full scoring. PostgreSQL reranks the
shortlist by the original FP32 cosine distance and checks live visibility
and group membership. A partial color pool never limits results.
Libraries still score their scoped saves directly.

The shortlist is approximate. Test against exhaustive scoring when
changing the candidate count. Already encoded files are immutable. Restart
after a bulk model change, and watch the fraction of newer or uncached
files as the catalog grows. See the [production comparison](../deploy/scaleway/image-search/BENCHMARK.md).

### Perceptual hashing experiment (December 2026)

We compared 115 WebP files from `frontend/static/landing` with controlled
variants in memory. Counts below are pairs accepted out of 115. The last
two rows test changes we would generally want to keep distinct.

| Variant | SigLIP2 | pHash | dHash | wHash | PDQ | PDQ + pixel checks |
|---|---:|---:|---:|---:|---:|---:|
| JPEG quality 55 | 1 | 114 | 115 | 110 | 115 | 115 |
| Half width and height, JPEG quality 80 | 1 | 113 | 115 | 110 | 115 | 105 |
| Crop 5% from each edge | 36 | 30 | 26 | 65 | 1 | 0 |
| Grayscale conversion | 6 | 115 | 115 | 115 | 115 | 9 |
| Same banner, year changed by one digit | — | 115 | 115 | 115 | 115 | 0 |

SigLIP2 used the local MPS model and pairwise cosine distance ≤ 0.02.
Identical bytes and lossless PNG re-encodings passed all 115 controls.
The [ImageHash](https://github.com/JohannesBuchner/imagehash) 4.3.2
algorithms used 64 bits and up to six differing bits. For
[Meta PDQ](https://github.com/meta/ThreatExchange/tree/main/pdq) we used
`pdqhash` 0.2.10 with a 256×256 Lanczos resize and up to 30 differing
bits out of 256. Without that explicit resize PDQ matched 100 of the
115 half-size JPEGs. The pixel check compared 16×16 RGB thumbnails
(mean absolute difference ≤ 3 and maximum ≤ 20 on a 0–255 scale)
and rejected any 64×64 luminance difference above 20. These are exploratory
cutoffs tuned on this sample. The changed-year pairs share the same template,
so zero accepted edits here says little about other fonts and layouts.

### Read-only staging comparison, December 13, 2026

[`experiments/dedup.py`](../experiments/dedup.py) samples distinct blob CIDs
from the last 30 days of staging saves, excluding explicit resaves. One group
shares a visual identity. The other shares an origin URL but has different
visual identities. A source URL can represent a whole page. These initial counts
measure agreement with the existing grouping before human review.

| Candidate rule | Linked by Currents (120) | Separate on Currents (120) |
|---|---:|---:|
| Identical decoded RGB pixels and dimensions | 2 | 0 |
| pHash | 115 | 14 |
| dHash | 117 | 14 |
| wHash | 118 | 19 |
| PDQ | 115 | 12 |
| pHash or PDQ | 116 | 14 |
| Both pHash and PDQ | 114 | 12 |
| pHash with pixel checks | 102 | 10 |
| PDQ with pixel checks | 102 | 10 |

Use the local OrbStack staging stack with the inference venv. Keep the
extra dependencies outside the inference service. The optional `--review`
flag prints pairs to inspect on stderr. Only aggregate counts go to stdout.

```sh
hash_deps=$(mktemp -d)
inference/.venv/bin/python -m pip install --target "$hash_deps" --no-deps ImageHash==4.3.2 PyWavelets==1.10.0 pdqhash==0.2.10
PYTHONPATH="$hash_deps" inference/.venv/bin/python experiments/dedup.py --review
```

For the [staging review queue](https://dev.currents.is/admin/dedup), run the
same command with `--seed`. It inserts completed comparisons into the
staging-only tables in [dedup-review.sql](../experiments/dedup-review.sql).
Repeated runs preserve the original measurements and votes for each CID
pair. Both endpoints require platform admin access and are registered only
on the staging service. Reviewers see potential disagreements first, then
the other pairs, without the model predictions. The next visit starts at
the first unanswered pair. Each decision replaces only that reviewer's vote
and never changes image grouping.

Join `dedup_review_vote.pair_id` to `dedup_review_pair.id` to compare each
rule with the human verdict. Report unsure votes separately. Keep the
priority and control groups separate when analyzing the first reviews,
since the opening pairs intentionally overrepresent disagreements.

### Standalone hash evaluation

One reviewer marked 135 of 240 first-round pairs same and 105 different.
At a maximum of seven differing bits, 64-bit dHash found 130 of 135 with
two false merges. This cutoff was chosen on round one. Freeze it and the
original six-bit cutoff for round two. Compare pHash, wHash and PDQ
independently. A false merge combines unrelated saves into one search result
with one palette, so count those errors separately.

Round two uses fresh blobs and excludes all known visual identities from
round one. Of 240 pairs, 60 are controls selected without hash scores (30
linked, 30 separate with the same source URL). The other 180 stress disagreements,
threshold boundaries, changed detail or aspect ratio and near-neighbor designs.
Existing groups and embeddings help select review cases only. The reviewer
sees a shuffled mix. Report the two groups independently with
[`dedup-results.sql`](../experiments/dedup-results.sql). Neither group
estimates the frequency of duplicates across the whole service.

To reproduce the staging sample on a fresh copy of the first batch, use
the same temporary Python dependencies as above. Treat intermediate files
as private because they contain source identifiers.

```sh
umask 077
export PYTHONPATH="$hash_deps"
inference/.venv/bin/python experiments/dedup_round_two.py > "$hash_deps/pairs.jsonl"
inference/.venv/bin/python experiments/dedup_designs.py > "$hash_deps/designs.jsonl"
inference/.venv/bin/python experiments/dedup_select.py "$hash_deps/pairs.jsonl" "$hash_deps/designs.jsonl" --seed
docker exec -i currents-db-1 psql -X -U appview -d appview < experiments/dedup-results.sql
```

The sample window moves with the date. Existing round-two pairs are
preserved on retry. Labeling does not modify visual identities.

### Staging PDQ comparison

Normal grids now show stored groups. For comparison, signed-in admins can
append `?pdq=preview` to an Explore or image search URL to apply the former
extra 64-bit display filter to loaded tiles, including historical items.

The [admin preview](https://dev.currents.is/admin/pdq) holds the current
ranked page fixed while switching between Current, PDQ and Changes. It
samples up to two other distinct files from each returned visual identity.
Only unlabeled results are compared. PDQ alone determines a match at an
inclusive Hamming distance of 30, 48 or 64 bits (default). Earlier visible
results win. A hidden tile cannot hide another tile. Unscored originals
stay visible and unscored alternatives are skipped. Loading more extends
the comparison. This tests page-level grouping, with no change to stored
identities, popularity, ranking, or recommendations.

The [reviewed pairs view](https://dev.currents.is/admin/pdq?review=1)
compares stored PDQ distances with the previous grouping. It only shows
pairs already judged by this admin, so pending reviews stay blind.

On the staging Mac, include `-f experiments/pdq/compose.yml` after
`-f docker-compose.mac-mini.yml` and start the `pdq` service alongside
the appview and frontend. It has no published port. The worker reads
images through the staging proxy, applies EXIF orientation, converts to
RGB and resizes to 256×256 with Lanczos, matching the review experiment.
It caches up to 20,000 successful fingerprints in memory. Restarting it
clears the cache. Only the staging admin API can request preview comparisons.

## Search

The `searchSaves` endpoint performs **text-to-image retrieval**:

1. The query text is embedded via `/embed/text` → 768-d vector.
2. pgvector runs ANN search over `visual_identity.embedding` using cosine distance (`<=>`).
3. Results are returned ordered by cosine distance (most similar first).

There is no minimum popularity threshold — every image with an embedding is searchable. Pagination is offset-based.

### Collection autocomplete

After 150 ms without another keystroke, the web search panel requests `searchCollections?autocomplete=true`. It returns up to three literal case-insensitive matches, prioritizing exact names, then prefixes, then other substrings. Within a group, higher save counts win, followed by newer collections and then URI. The appview refreshes an in-memory count per collection (including its sections) on startup and every five minutes. Until the first refresh, counts default to zero. A failed refresh leaves the previous counts in use.

Names, blocks and thumbnail eligibility are checked live. Each suggestion takes at most one eligible image from the collection or its sections. The full **See all** search retains its existing save-count ordering, four previews and pagination.

## Discovery feed

The `getFeed` endpoint returns the discovery feed. Its behavior depends on the signed **personalization slider** (`personalized` parameter, `-1.0` to `1.0`):

- `0` = pure global feed.
- Positive values = personalized feed based on the viewer's own collection medoids.
- Negative values = serendipity feed based on nearby cluster medoids that the viewer has not touched.

The account's **default feed** preference only controls which of these modes opens when the user enters Explore. It defaults to **For you**. The labels **For you** and **Discover** use the existing `personal` and `general` slugs, respectively. Changing the default leaves ranking within each mode unchanged.

The feed is implemented as a small set of candidate pools, mixed together with weights derived from `abs(personalized)`. Search does not currently use this signed feed behavior.

### Collection-based feed

The `collection` parameter tunes the feed to a collection or section owned or favourited by the viewer. Favouriting a collection also lets the viewer choose an individual section. Favouriting just a section grants no access to the parent feed or sibling feeds.

For a whole collection, direct saves and each section with a canonical embedding are separate sources. A seeded draw picks up to three sources without replacement, each with the same chance regardless of size. Their medoids contribute equal-weight pools. This works even if the parent has no direct saves. Choosing a section limits the candidates to that section. When only one source is available, its medoid has weight 3 and up to two other distinct images sampled from it have weight 1 each.

As in **For you**, each pool starts at a seeded offset, bounded to retain enough candidates on the first page. The cursor holds the requested URI, selected source URIs, sample identities, seed, and per-pool offsets. Pagination rechecks ownership, favourites and section membership without drawing replacements. Retrieval uses the same cosine-distance index, viewer exclusions, and moderation as Personal. The feed is empty if no eligible source has a canonical embedding. Explore shows **For you**, **Discover**, and **Collection based**. Negative personalization remains available through the API.

### Global pool (`personalized = 0`)

The global pool is a single query over all visual identities, ranked by a **time-decayed popularity score**:

```
score = saver_count × exp(−0.1 × age_in_days) × jitter
```

- `saver_count` counts distinct saving users, so one user saving an image into several collections does not inflate popularity.
- Exponential decay gives a 10-day-old image ~37% of a brand-new image's score at the same popularity.
- `jitter` is in `[0.8, 1.2)`, seeded by `(save URI, UTC three-hour bucket)`.
- No minimum `saver_count` — every eligible image with a visual identity can appear. Unpopular or old images simply rank lower.
- The complete ordering is built in the background every three hours and stored in PostgreSQL as visual-identity IDs and absolute positions. New images and popularity changes enter this ordering at the next successful refresh.

The builder evaluates `ln(score)` with native double-precision arithmetic: `ln(saver_count) − 0.1 × age_in_days + ln(jitter)`. Zero-saver rows sort last; save URI and visual-identity ID break ties. It stores no image metadata, vectors or viewer state. Reads resolve the current canonical save and apply moderation, junk scores, hidden authors/images and already-saved exclusions before taking a page, so these visibility changes remain immediate.

The refresh worker checks on startup and every minute, building only when the latest version is at least three hours old. A transaction and advisory lock prevent duplicate builds across appviews and publish a complete ranking atomically. Failed builds retain the last successful version and retry on the next check. Only the two latest completed generations are retained.

Staging measurements on 2026-10-31: about 899k ranked images occupied 79 MB per generation including the position index (158 MB for two). The initial build took 15.7 s and a warm refresh 4.5 s; page retrieval used the position index, with a 4.4 ms database plan and about 71 ms median public API time. These are sample measurements, not latency guarantees.

New cursors pin a generation and the last consumed absolute position. Filtering or deleting an earlier image cannot shift later positions, and a background refresh cannot reorder an ongoing scroll. The previous generation remains available across refreshes and app restarts; after it is pruned the API returns `ExpiredCursor`, and Explore offers **Refresh feed**. Existing v1 cursors continue on the legacy daily ranking. Until the first background build completes, new sessions also use that live fallback.

### Positive personalization (`personalized > 0`)

Positive personalization builds up to 3 personalized pools from the viewer's own collections:

1. The viewer's collections are ranked by a time-decayed importance score:

	```
	importance = SUM(exp(−0.01 × age_in_days))
	```

	This is computed independently for each destination URI, including sections. A parent with no direct saves uses no candidate slot. Its sections can qualify on their own. Collections excluded under **Settings → Feed** are removed before ranking, so they cannot seed either personalized mode. Only collections with a precomputed `canonical_embedding` are eligible. Rather than taking a hard top-3, the feed takes the top `feedCollectionCandidatePool` (5) candidates and **samples 3 without replacement, weighted by importance**, using a per-request seed (see *Refresh variety* below). Bigger/more-recent collections are still favoured, but the selected set rotates between refreshes — and a smaller, less-important collection surfaces sometimes instead of never.

2. Each selected collection contributes its `canonical_embedding`, which is the **medoid** of that collection's saves' embeddings: the real embedding with minimum total cosine distance to all others.

3. Each collection medoid becomes one ANN retrieval pool by querying `visual_identity.embedding` with the same pgvector cosine-distance search used by text search. The pool doesn't always start at the nearest neighbour: it begins at a **seeded start offset** in `[0, feedVarietyWindow)` (60), so the images shown within one collection also rotate per refresh.

4. The cursor stores the selected collection URIs, their per-pool offsets, and the request seed, so later pages continue paging the same sampled pools from where they left off instead of re-sampling on every request.

### Negative personalization / serendipity (`personalized < 0`)

Negative personalization starts from the same sampled viewer collections, but swaps in **nearby unexplored cluster medoids** before retrieval:

1. Three of the viewer's non-excluded collections are sampled exactly as in positive personalization (seed-weighted, from the top-5 candidate pool).

2. Daily clustering assigns each visual identity to a cluster and stores a **cluster medoid** (a representative visual identity for that cluster).

3. For each of the viewer's top collections, the feed finds the **nearest cluster medoid** to that collection's `canonical_embedding`, subject to two exclusions:

	- Exclude clusters that already contain any of the viewer's saves.
	- Exclude clusters already selected by an earlier collection in the same request, so the 3 negative pools stay distinct.

4. Each selected cluster medoid contributes its own ANN retrieval pool, again querying the main 768-d `visual_identity.embedding` space. The cluster structure is only used to choose seeds; actual retrieval still happens in the shared SigLIP2 embedding space.

5. The cursor stores the selected cluster-medoid visual-identity IDs, per-pool offsets (seeded start included), and the request seed, so later pages continue paging the same serendipity pools even though cluster IDs themselves are not stable pagination keys.

### Refresh variety (`personalized ≠ 0`)

Users expect a fresh page load to change what they see. The personalized and serendipity feeds get this from a single per-request **seed**, minted on the first page (cursor-less request) and carried through the cursor across pages. A refresh sends no cursor, so it mints a new seed and reshuffles; scrolling reuses the cursor's seed, so pagination stays stable within a session.

Client-side navigation resumes the existing feed instead of refreshing it. Explore keeps one in-memory set of loaded saves, continuation cursor, and viewport anchor per feed level. Back from another Currents page and switching from Organize to Explore restore those images and their position after masonry layout; the Explore entry point resumes the last level used. The cache is scoped to the viewer and excluded collections. Explicit Refresh and browser reload still start fresh; nothing is persisted to browser storage. An expired continuation cursor leaves loaded images visible and offers Refresh.

On browsers with View Transitions, cached cross-page returns keep the outgoing page snapshot visible until the feed anchor is restored. The snapshot update callback waits only for navigation; grid readiness is awaited afterward, because that callback pauses the animation frames masonry needs. Image-overlay returns keep their separate retained-DOM handoff. Other page navigations have no transition.

The seed drives three levers, none of which touches the importance *formula* itself — they are all sampling on top of the existing ranking:

1. **Which collections** feed the pools — seed-weighted sampling of 3 from the top-5 (above).
2. **Which images** within each pool — a seeded start offset in `[0, 60)` per pool (above). This is the lever that gives variety even to viewers with 3 or fewer collections, where collection sampling can't vary the selection.
3. **Interleaving** — `buildFeedPage`'s weighted pool mixing is seeded from the same seed (a salted derivation, so it's independent of the collection-sampling draws).

The **global feed (`personalized = 0`) is deliberately excluded** from this per-request seed: it uses the shared three-hour ranking above.

### Mixing global and personalized pools

The feed does not pre-allocate a fixed number of "personalized slots" and "global slots". Instead, it mixes candidate pools by weight.

Let:

```text
w = abs(personalized)
```

Then:

- Total personalized weight = `w`
- Each personalized pool gets weight `w / numPersonalizedPools`
- Global pool weight = `1 - w`

This means:

- `personalized = 0` -> pure global feed
- `personalized = 0.6` -> 60% positive-personalized weight, 40% global weight
- `personalized = -0.6` -> 60% serendipity weight, 40% global weight
- `personalized = 1` or `-1` -> strict personalized/serendipity mode, with no global fallback

If there are no personalized pools available and `abs(personalized) < 1`, the feed falls back to a pure global pool.

### Feed assembly and pagination

For each pool, the server prefetches a deeper ANN page than the outward-facing page size:

```text
fetchLimit = max(limit × 3, limit + 25)
```

This gives the mixer enough headroom to skip duplicates and still fill the page. The up-to-three ANN queries for **For you** run concurrently, retaining their original pool positions before mixing; completion order never determines ranking or cursor offsets. New worlds retains sequential cluster selection because each choice excludes earlier successful choices.

Collection importance is aggregated over the viewer's saves before joining collection embeddings. A covering `(author_did, pds_blob_cid)` index also supplies collection URIs, timestamps and save URIs, serving both this aggregation and per-candidate viewer lookups without scanning the save heap.

Feed assembly then works in two phases:

1. Repeatedly choose among pools with remaining items according to their weights.
2. Consume the next unseen item from the chosen pool.
3. If weighted selection exhausts early, fill the remaining slots in pool order.

Duplicates are removed within a page, and each pool's cursor offset advances by the number of candidate items actually consumed, not just by the number of results returned to the user.

Pagination is mode-aware:

- Global mode stores a snapshot generation and an absolute position (legacy v1 cursors retain their single live-query offset).
- Positive mode stores collection URIs plus per-collection offsets.
- Negative mode stores cluster-medoid visual-identity IDs plus per-seed offsets.

Mixed modes also carry the global generation and consumed global position. Global positions advance only for candidates actually consumed by the mixer, including duplicate skips, rather than the full prefetched page.

Because the cursor keeps the chosen pools fixed, page 2 and later continue the same retrieval plan instead of recomputing it.

### Example at different slider values

| Slider | Mode | Behavior |
|--------|------|----------|
| -1.0 | Strict serendipity | Only cluster-seeded ANN pools from nearby unexplored regions |
| -0.5 | Mixed serendipity | Half cluster-seeded serendipity, half global |
| 0.0 | Global | Pure popularity × recency |
| 0.5 | Mixed personalization | Half collection-seeded personalization, half global |
| 1.0 | Strict personalization | Only ANN pools seeded by the viewer's top collections |

### Collection embedding updates

When a new save arrives in a collection, the collection's `canonical_embedding` is recomputed asynchronously (debounced, 30 s delay). The medoid is chosen because it is always a real image embedding (unlike a centroid, which may land in a sparse region of the space), making ANN lookups more reliable.

Collection embeddings are invalidated transactionally when saves are deleted,
moved, or change visual identity. TAP recomputes both affected destinations;
empty collections clear their embedding. The daily maintenance pass also
recomputes missing medoids after interrupted debounce timers. See
[repository maintenance](REPOSITORY_MAINTENANCE.md).

## Quick Save collection suggestions

Explore can suggest a destination by comparing an image's existing visual-identity embedding with the canonical embeddings of the viewer's own collections and sections. This is an exact cosine-distance scan over that viewer's small candidate set; it does not call the inference server and does not expose embeddings to the client. Collections without a canonical embedding are ineligible and the client falls back to its persistent last-used destination.

The suggestion and the collection menu order are deliberately separate. The menu always keeps the persistent last-used collection or section first. The default Quick Save mode recommends per image throughout the app; inside Explore, the first successful save temporarily changes the target to that destination, and later successful choices replace it until the user leaves Explore. The temporary destination is client memory only. Users can instead choose per-image recommendations every time or the persistent last-used destination every time under Settings → Feed. On touch grids, long-press exposes the same Quick Save target in the Quick actions drawer, alongside the shared download/copy/share actions and a path to the full collection selector.

Quick Save excludes empty collections, sections whose indexed parent is missing, and destinations pending deletion. Save writes independently validate the destination against the PDS; recovered sections become eligible as ordinary root collections.

If an image is already saved, the selector shows one of its existing destinations
and the save button reads Saved. The most recently chosen destination for that
image takes priority if the image is still saved there. Profile (unsorted) counts
as a saved destination.
