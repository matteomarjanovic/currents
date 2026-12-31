# Scaling plan — what to do as the library grows

The cost driver is **unique images (visual identities), not users**: blobs
live on users' PDSes (we never store images), and the dedup ratio only
improves as the network grows (more resaves of the same content). What we
pay for is vectors + metadata, and the binding constraint is **RAM for the
ANN indexes** — pgvector's HNSW keeps full-precision vectors inside the
index, and it has to be mostly cache-resident to be fast.

Baseline measured 2026-08-04 (≈400 users, 246k visual identities, 336k
saves, 3.6 GB database):

| Hot object | Size | Rule of thumb |
|---|---|---|
| `idx_vi_embedding` (HNSW fp32 768-d) | 962 MB | ~4 KB per visual identity |
| `idx_vic_lab` (HNSW color) | 247 MB | ~1 KB per VI |
| `idx_vi_umap_embedding` | 111 MB | clustering only |
| btrees (`save`, `collection`, …) | ~400 MB | |
| whole database on disk | 3.6 GB | ~15 KB per VI |

Each phase below has a **trigger** — don't do the work early. Check where
you stand with:

```sql
-- hot-set inventory
SELECT indexrelname, pg_size_pretty(pg_relation_size(indexrelid))
FROM pg_stat_user_indexes ORDER BY pg_relation_size(indexrelid) DESC LIMIT 8;

-- cache health (should stay > 0.99; sustained lower means the hot set
-- no longer fits and queries are hitting disk)
SELECT sum(blks_hit)::float / nullif(sum(blks_hit) + sum(blks_read), 0)
FROM pg_stat_database WHERE datname = 'appview';
```

## Backup and recovery scaling

Measured 2026-10-24: 916 indexed users, 1.27M saves, 869k visual identities,
4.30M palette rows, 1.81M import items, and about 12 GB of database storage.
`visual_identity` alone holds about 4.1 GB of data/TOAST and 4.1 GB of indexes;
`import_item` holds about 653 MB of data plus 288 MB of indexes. Account count
does not predict this workload: imports and unique images drive the stored
data, and deduplicated resaves have a different cost from new images.

The first full zstd level-1 backup on that date completed in 11m22s including
upload and validation, versus 16m55s for the preceding gzip backup; its archive
was about 3.5 GB. This is a live-workload comparison, not a throughput guarantee.
The nightly logical dump remains enabled.

The production WAL counter on that date showed about 121 GB generated since
2026-10-07 (roughly 17 days). This is raw WAL generation, not a forecast of
compressed archive storage. Size PITR retention using measured write volume
and index-page churn; evaluate block-level incrementals because HNSW updates
can change existing index files broadly even when relatively few rows change.

Since 2026-12-16, production uses pgBackRest with weekly full and daily
differential backups, continuous WAL archiving, and two full backup chains.
Every appview deployment waits for an archived named restore point. An
unverified host still takes a logical dump before deploying. Nightly logical
dumps provide portability and selective recovery.

The first production snapshot covered 20.4 GiB and used 10.7 GiB of repository
storage. Its isolated restore to a named point took 497 seconds, including WAL
replay. A later marker was excluded. The initial gate took 2.84 seconds and
the repeat took 2.08 seconds, compared with 14m52s for the preceding dump.
The recovery time excludes provisioning and application cutover. Monitor WAL
backlog and disk headroom, especially after HNSW rebuilds. See the
[recovery runbook](../deploy/scaleway/pitr/README.md).

References: [PostgreSQL backup guidance](https://www.postgresql.org/docs/18/app-pgdump.html),
[continuous archiving and PITR](https://www.postgresql.org/docs/18/continuous-archiving.html),
and [pgBackRest](https://pgbackrest.org/user-guide.html).

## Phase 0 — baseline housekeeping

In December 2026 production had roughly 1.16 million visual identities,
a 17 GB database, a 4,618 MiB FP32 HNSW index and 2 GiB of PostgreSQL
shared buffers on the 8 GB instance. The OS can cache additional pages.
The index alone now meets the Phase 1 evaluation trigger.

- Prune `import_item` rows for long-completed jobs (286 MB of bookkeeping
  today, grows with every Pinterest import).
- Check whether `idx_vi_umap_embedding` (111 MB) is queried outside
  clustering runs; if not, it can be dropped and rebuilt by the clustering
  job when needed.
- Don't loosen the `FindNearestVI` dedup threshold (0.02) to save space —
  false merges are irreversible, collapse genuinely different images into
  one search result, and buy at best ~15% index size. It's a quality knob,
  not a cost knob. Natural resave-dedup at scale does the real work for
  free.

## Phase 1 — evaluate an FP16 search index

### Search index rollout

Keep the original 768-dimensional FP32 embeddings and `idx_vi_embedding`
for deduplication. The two optional search indexes took about 2.5 GiB
combined on staging. Allow extra room for growth, WAL and build overhead.
Before pushing the appview release to main, run the [setup script](../deploy/scaleway/search-indexes.sql)
once from the checkout against the target database. On the Scaleway main
VM the equivalent command with the script on stdin is

```sh
docker exec -i currents-db-1 psql -X -U appview -d appview < deploy/scaleway/search-indexes.sql
```

The script runs the builds sequentially outside a transaction, allowing
writes during each build. Check the reported definitions and sizes. An
interrupted concurrent build can leave an invalid index. Inspect it before
retrying, since `IF NOT EXISTS` skips an existing name. Build before the
appview starts or restart it after both indexes are valid. No image
re-embedding is needed. Compare `pg_stat_user_indexes.idx_scan` before and
after a text search and a global hybrid search. To inspect the chosen plan
with a bound query vector, use

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT id FROM visual_identity
WHERE embedding IS NOT NULL
ORDER BY embedding::halfvec(768) <=> $1::vector::halfvec(768)
LIMIT 50;
```

Bind the query vector through the driver. Only the matching expression uses
the new index. Both indexes take space and add write cost during evaluation.
An index-only change preserves the source vectors for exact reranking,
collection medoids, clustering and moderation. Keep the 0.02 deduplication
decision in FP32 and audit every consumer before retiring the old index.
The old index also serves query paths that still order by FP32 distance.
[pgvector half-precision indexing](https://github.com/pgvector/pgvector#half-precision-indexing)

### Precision and retrieval are separate tests

Recall@50 measures how many of the exact FP32 top 50 survive in the returned
50, averaged across queries. The December 2026 precision tests scored every
vector in each sample, so they isolate rounding errors from graph search.

| Sample | Queries | FP16 recall@50 | Simple binary recall@50 |
|---|---:|---:|---:|
| Staging, 40,000 images | 24 text | 100% | 31.8% |
| Staging, 39,960 candidates | 40 related images | 100% | 53.9% |
| Production, 12,000 images | 12 text | 99.83% | 36.83% |

All sampled staging vectors survived an FP16 round trip exactly, consistent
with MPS inference using BF16. Only 2,808 of 12,000 production vectors did.
Production still retained all ten top results for every sampled text query.
A newly built HNSW graph can return different neighbors even for identical
vectors. Compare each index with exact cosine search, including filtered
queries, and record disk reads, cold and warm latency, and index size.

### Staging index trial, December 2026

The FP16 index used **2,308 MiB** against **4,616 MiB** for FP32. Both were
valid on staging with pgvector 0.8.2, `m = 16` and `ef_construction = 64`.
Keeping both for evaluation costs an extra 2.25 GiB plus write overhead.
The source column is still FP32.

We checked the query plans, then compared each index with an exhaustive
cosine ranking over 1,163,114 eligible images in a single database snapshot.
The reference applied the same author and moderation exclusions, omitted
the source image for related searches, and used the same adaptive palette
matches for hybrid searches. The graph used strict iterative scans with
`ef_search` 100 for ordinary lookups and 500 for hybrid. Warm times are
median SQL execution times after repeating each candidate query. They
exclude text inference, palette lookup, response hydration and network time.

| Candidate query | Queries | FP32 recall@50 | FP16 recall@50 | Warm FP32 / FP16 |
|---|---:|---:|---:|---:|
| Text | 12 | 73.7% | 73.5% | 2.27 / 2.04 ms |
| Related images | 8 | 98.0% | 98.0% | 1.94 / 1.78 ms |
| Collection medoids for personalized feeds | 8 | 99.75% | 99.75% | 1.95 / 1.89 ms |
| Muted color plus text | 5 | 86.0% | 87.6% | 64.66 / 59.23 ms |

These are small samples. Text search showed the biggest differences between
individual queries. For “black and white portrait” the two indexes found
45 and 36 of the exact 50 respectively. For “alberi” they found 37 and 42.
Graph construction and precision both vary between the two indexes.
This measures agreement with the model's ranking. Human relevance needs
separate review. The rare-color path sorts matching IDs exactly and bypasses HNSW.

### Text search depth

A second snapshot of 1,163,181 eligible staging images compared four FP16
search depths on the same 12 text queries against exhaustive FP32 rankings.

| HNSW ef_search | Recall@10 | Recall@50 | Median warm candidate SQL |
|---:|---:|---:|---:|
| 100 | 73.3% | 73.5% | 2.29 ms |
| 200 | 86.7% | 85.2% | 3.13 ms |
| 350 | 89.2% | 90.5% | 4.61 ms |
| 500 | 90.8% | 92.8% | 7.40 ms |

Depth 350 is a promising text-only experiment. For “fashion” it recovered
42 of the exact 50, up from 15 at depth 100. Measure cold latency and
concurrent traffic before changing the default. The shared search helper
also serves personalized feeds, where recall was already high.

### Cold-cache comparison

We ran sage green bedrooms (`#8a9a82`) first after each reset in FP32,
FP16, FP16, FP32 order. Each reset paused staging writers, restarted
PostgreSQL and displaced host cache with about 7.5 GiB of unrelated reads.
The guest reported zero cached database pages before startup. The macOS
cache could still vary. Times include palette lookup and page SQL.

| Index | Two cold runs | Mean | Database blocks read per run |
|---|---|---:|---:|
| FP32 | 4.93 s, 4.99 s | 4.96 s | 22,751 |
| FP16 | 4.43 s, 4.51 s | 4.47 s | 22,571 |

Both returned the same 50 images with some ordering differences. Halving
index size saved about 10% of cold latency here. Each graph traversal
still touched nearly as many pages. After each first search we ran four
text, four related-image and four collection-seed queries in fixed order.
Mean candidate SQL times over eight observations per category were
408 → 358 ms, 401 → 351 ms and 423 → 308 ms respectively. These follow-up
queries share cache state. Production hardware and traffic may differ.

The staging app now selects FP16 for approximate text, related, library,
hybrid and personalized candidate queries. At startup the app checks
whether `idx_vi_embedding_half` is valid. Build it before restarting the
appview to opt in. Databases without the index use FP32. The matching
casts live in `PgStore.annOrder`. Exact small-pool color ranking, source
vectors and the deduplication threshold check still use FP32. Both indexes
currently incur writes. Before a production rollout, measure representative
traffic under memory pressure and audit individual text regressions.

## Phase 2 — alternatives if FP16 still exceeds the memory budget

### Simple binary quantization has poor recall on Currents

A 768-bit sign code uses 96 bytes per image before overhead. The proposed
200-candidate Hamming search recovered only 32.6 of the exact top 50 on
average in the production sample (65.2%). Even 1,000 candidates recovered
only 87.6% on staging text searches. Rescoring can only reorder images that
survived the first pass. Deprioritize this approach for SigLIP2.
[pgvector binary indexing](https://github.com/pgvector/pgvector#binary-quantization)

### INT8 with FP32 rescoring

The [December 30 comparison](../deploy/scaleway/image-search/BENCHMARK.md)
tested this approach for hybrid search using the full color-matching
pool when it fits. The production benchmark process spent 4m 50s loading
the compact vectors. Median first-run hybrid time dropped from 7.8 to
1.6 seconds over six queries. The production app still uses group-based
retrieval. The [staging implementation](../appview/image_shortlist.go)
retains FP32 vectors in PostgreSQL and caps the code array at 1 GiB.
This trades additional RAM for fewer random disk reads.

The [December 31 experiment](../deploy/scaleway/image-search/BENCHMARK.md#int8-for-text-and-related-images-december-31)
reused that format for plain text and related images. Scanning INT8 codes
and starting with 256 files for full-precision scoring reproduced all
8,160 result positions across two pages of 96 staging searches. Large
duplicate groups required a larger pool on retry. The production-host
timings used 160 files, which lost some page-two text matches on staging.
Prioritize text for the next trial. Include a bounded cache of candidate
IDs for repeats and pagination, keep visibility checks live, and measure
concurrent traffic and memory pressure before enabling it.

The [in-memory HNSW comparison](../deploy/scaleway/image-search/BENCHMARK.md#in-memory-int8-graph-versus-full-scan-december-31)
supports testing a full INT8 scan for text first. On the staging Mac
the dense graph at ef 4,096 selected candidates in 6.16 ms versus
15.86 ms for the scan. After FP32 rescoring, it recovered 2,355 of
2,400 first-page text groups and 959 of 960 related groups. The scan
recovered all of both. With five million entries including synthetic
images, the smaller graph at the same breadth took 5.77 ms versus
61.52 ms for the scan. Peak process memory was 4.82 versus 3.62 GiB.
These are candidate timings. Plan memory for PostgreSQL and the app
before adding a graph, and avoid keeping a second copy of the codes.

Staging now [scans the shared INT8 codes for plain text](../appview/image_text.go).
Across 48 paired staging queries, median first-page store time fell
from 279 ms to 100 ms. The first two pages matched all 4,800 reference
positions after FP32 rescoring. See the [staging measurements](../deploy/scaleway/image-search/BENCHMARK.md#plain-text-scan-on-staging-december-31).
The next production-sized comparison should include StreamingDiskANN
at comparable recall, concurrent traffic, and the cost of refreshing
an aging snapshot.

A byte per component gives a 768-byte search representation. Qdrant's scalar
quantizer selects a range for mapping floats to 256 levels. A quantile of
0.99 excludes the most extreme 1% when choosing the range, trading clipping
against finer resolution for typical values. Qdrant can keep the compressed
copy in RAM (`always_ram`), use SIMD instructions to compare candidates,
and keep original vectors on disk. With a limit of 50, `oversampling: 2`
and `rescore: true`, it retrieves 100 candidates and scores those with the
original vectors. Budget for both copies and the reads to rescore them.
[Qdrant quantization](https://qdrant.tech/documentation/manage-data/quantization/)

Our NumPy simulation scaled each vector by its own maximum absolute value
and rounded to signed integers. Text recall@50 was 91.8% with both sides
quantized and 94.2% with FP32 queries. Rescoring 100 candidates recovered
all 50 on the 24 staging text queries. This was an exhaustive simulation,
so Qdrant's calibration and approximate graph search still need evaluation.
Test calibration on representative production vectors, compare 1×, 2× and
4× shortlists, and measure filtered recall and original-vector disk reads.
pgvector 0.8.x would need another implementation for native INT8 scoring.

Cosmos reports 200–500 ms end-to-end search and keeps its five Lab vectors
per image in memory. Its case study mentions quantization but leaves the
precision of semantic search unspecified. [Cosmos case study](https://qdrant.tech/blog/case-study-cosmos/)

### RaBitQ as a research candidate

RaBitQ uses randomized rotation and a distance estimator with error bounds.
The extended method allows more bits per dimension to improve accuracy.
For cosine search, normalize image and query vectors before comparing
Euclidean distances. Test 1, 2 and 4 bits per dimension (96, 192 and 384
bytes of codes per image, plus metadata), with FP32 rescoring. Compare
against INT8 at equal recall, including filter cost, ARM CPU support,
index maintenance and memory needed for the search graph. The error bound
applies to distance estimates. Measure retrieval recall independently.
[RaBitQ](https://arxiv.org/abs/2405.12497) · [Extended RaBitQ](https://arxiv.org/abs/2409.09913)

PCA to roughly 256 dimensions is another experiment. Apply the same transform
to both image and text embeddings and validate cross-modal recall separately.

## Phase 3 — grow or split the hardware (trigger: Postgres alone wants more
RAM than a cheap instance offers, or TAP resync storms visibly hurt query
latency)

In order of preference:

1. **Resize the instance** (pgdata is on Block Storage; minutes of
   downtime). 16 GB instances are ~€50/mo — fine.
2. **Split into two VMs**: Postgres on a RAM-heavy instance, `tap + appview
   + nginx + cloudflared` on a tiny one (they idle at ~600 MB combined),
   joined by a free private network. It's a `DATABASE_URL` change; nothing
   assumes colocation.
3. **Managed PG fallback** if self-managing stops being fun — same
   ecosystem, dump/restore back in.

## Phase 4 — bare metal (trigger: ~10M+ VIs, or when instance RAM pricing
crosses Dedibox; roughly the "100k users" mark)

Dedibox dedicated servers (the Online.net side of Scaleway) are the €/GB-RAM
arbitrage: 64 GB ECC + NVMe boxes for ~€50–110/mo vs ~€7/GB/mo for managed
RAM. Postgres moves there (same docker-compose, same dump/restore path);
the light services can stay on a small instance or move along.

What you give up: snapshots, block storage, instant resize — hardware
failure becomes a support ticket plus a restore. Mitigate with the same
nightly dumps plus, at that scale, a streaming replica on a small instance.

### StreamingDiskANN evaluation

Tiger Data's pgvectorscale keeps joins and moderation in PostgreSQL.
Its compressed graph supports indexed `smallint[]` labels. Other predicates
are applied after retrieval. Version 0.9.1 rejected indexed labels with
plain storage. [pgvectorscale filtering and tuning](https://github.com/timescale/pgvectorscale/tree/0.9.1#filtered-vector-search)

In December 2026 we tested PostgreSQL 18, pgvector 0.8.2 and pgvectorscale
0.9.1 in a disposable ARM64 instance with 50,000 staging images. The
compressed, labeled graph used 33 MiB against 98 MiB for FP16 HNSW
and 195 MiB for uncompressed DiskANN.
We encoded coarse 16-unit Lab cells as labels and checked that every
eligible image had a matching label. All filtered queries also enforced
the exact palette criteria through the same ID set. These are repeated
candidate lookups on a small sample, excluding ID preparation. Currents
normally uses exact sorting for small color pools. The experiment forced
graph scans to compare the algorithms.

| Index and settings | Text recall@50 | Filtered recall@50 | Median filtered SQL |
|---|---:|---:|---:|
| FP16 HNSW, ef 100 text / 500 filtered | 89.3% | 94.3% | 13.88 ms |
| FP16 HNSW, ef 500 text / 1,000 filtered | 99.7% | 95.0% | 14.48 ms |
| Plain DiskANN, search list 100, rescore 100 | 97.0% | 99.3% | 34.51 ms |
| Compressed DiskANN, search list 100, rescore 100 | 27.7% | 34.3% | 35.76 ms |
| Same, with label filtering | 27.7% | 37.0% | 10.58 ms |
| Labels, search list 500, rescore 1,000 | 57.3% | 54.7% | 19.84 ms |
| Labels, search list 150, exact rerank of 250 survivors | 34.7% | 75.3% | 22.81 ms |

Recall compares six text queries and their six muted-color variants with
exhaustive FP32 top 50s. Timings are the median across queries of three
repeated runs per query. The 128 MiB PostgreSQL buffer pool fit the FP16
index alone but some plain DiskANN scans incurred additional reads. Labels
helped filter candidates, but the compressed graph missed too many relevant
neighbors at these settings. Plain DiskANN achieved higher filtered recall
at a larger size and higher latency. Keep FP16 as the baseline. A future
DiskANN test should compare at equal recall on a production-sized catalog
with controlled disk and memory budgets.

## Rough cost curve (2026 prices, with the phases applied)

| Scale | VIs (est.) | Setup | ~€/month |
|---|---|---|---|
| August baseline | 250k | 8 GB instance, fp32 HNSW | 28–37 |
| ~10k users | 3–6M | same instance if compression meets recall and RAM targets | 30–60 |
| ~100k users | ~30M | 16 GB instance **or** Dedibox 64 GB, Phase 2(+PCA) | 60–150 |

Revenue note: the supporter tier scales with the same user count that
drives these costs, and the paid features (library search, find-similar,
color search) are exactly the ANN surfaces the phases keep cheap.
