# Production search comparison, December 30, 2026

## After optimization

The optimized code is enabled on staging. The production comparison ran
inside a temporary read-only process on the main host. Production users
continued to receive the original results. No caches were flushed.

All 179 pairs across 30 cases finished within the 15-second per-statement
timeout. Median times below include database work and row decoding. They
exclude the initial cache build, text inference and HTTP requests. Compare
columns within a run. Memory pressure and cache state varied between runs.

| Discovery search | First run, live → optimized | Repeats, live → optimized | Page two, live → optimized |
|---|---:|---:|---:|
| Text | 1,537 → 2,192 ms | 21 → 26 ms | 152 → 248 ms |
| Color | 2,795 → 2,044 ms | 81 → 78 ms | 80 → 87 ms |
| Text and color | 7,800 → 1,602 ms | 294 → 167 ms | 2,065 → 296 ms |
| Related | 666 → 1,282 ms | 14 → 14 ms | 123 → 302 ms |

### Hybrid detail after optimization

| Input | First run, live → optimized | Repeats, live → optimized | Groups shared out of 50 |
|---|---:|---:|---:|
| alberi · #39e665 | 10,019 → 834 ms | 1,068 → 42 ms | 50 |
| blue chair · #2760d6 | 12,707 → 2,330 ms | 872 → 143 ms | 28 |
| bedroom · #8a9a82 | 10,401 → 1,422 ms | 161 → 115 ms | 46 |
| architecture · #988f85 | 4,380 → 1,781 ms | 205 → 375 ms | 50 |
| flowers · #dc2626 | 5,582 → 778 ms | 344 → 332 ms | 46 |
| black and white portrait · #202020 | 2,862 → 4,528 ms | 158 → 191 ms | 48 |

In the six hybrid cases, 57 of the 60 top-ten positions were occupied
by groups in both top tens. Blue chair shared 9 of 10 on page one
but no groups on page two. Review that query visually. Agreement with the
live approximate search and accuracy against exhaustive ranking measure
different things. Neither measures human preference.

### Why the shortlist helps

Read-only plans with 64 requested candidates showed 2,755 database blocks
read on the text index scan for alberi, versus 161 for the save lookups.
For blue chair, collecting 19,865 matching image IDs took 2.05 seconds.
Traversing the semantic index with that filter then hit the statement
timeout. Simply lowering the candidate count still timed out.

The optional shortlist scores matching IDs in memory using INT8 images and
the FP32 query. It then asks PostgreSQL for exact FP32 rescoring, visibility
and grouping. Color thresholds are unchanged. The production test needed
4m 50s to build the codes, reading roughly 4 GB across the local container
network. The capped process used about 1.05 GiB after loading. The full
staging app reached about 2 GiB during loading without a Go memory budget.
With a 1,450 MiB Go memory target, staging finished loading in 3m 00s.
The cap applies to the codes only, and the Go target is soft.
Allow extra headroom for service traffic and garbage collection.

In the staging exhaustive check, the shortlist retained all 750 top-150
file matches across five complete pools of 2,402 to 112,496 files. Dark
gray exceeded the 131,072 palette-row cap and used the PostgreSQL fallback.
Reproduce with the [comparison test](../../../appview/image_comparison_test.go)
using `COMPARE_IMAGE_QUERIES=read-only`, `BENCH_SHORTLIST=1` and, on
staging only, `CHECK_HYBRID_RECALL=1`. Omit the recall switch for timing.

### Isolating pagination and library costs

A separate experiment compared the previous **per-file** code to the
optimized per-file code on 12 fresh text and 12 related-image inputs.
Both ran page one before page two. Alternating the order reduces, but
cannot remove, cache effects. Page-two medians below therefore differ
from the live comparison above. The previous page-one path had already
warmed many rows used by the optimized page-two path.

| Per-file comparison | Page two before → after | Common page-one groups | Common page-two groups |
|---|---:|---:|---:|
| Text | 1,552 → 45 ms | 599/600 | 596/600 |
| Related | 857 → 28 ms | 240/240 | 595/600 |

There were no repeated groups across those pages. First-run medians
for the six inputs tested first by each path were 1,790 → 1,898 ms
for text and 1,161 → 1,227 ms for related. These are different samples
and give no clear first-run improvement. On staging, reducing the text
window again from 128 to 112 changed 33 of 600 page-two results.
The wider setting retained 504 of 600 top-50 matches against a deeper
HNSW scan, versus 497 for the smaller setting. Keep 128 for now.

A final library-only comparison moved the page limit ahead of save
metadata hydration. All 2,250 result memberships agreed across 47
pairs. Repeat medians improved from 105 to 59 ms for text, 98 to 63 ms
for color, 79 to 76 ms for hybrid and 118 to 76 ms for similar files.
The 30-case run above preceded this final library-only change and the
guard that falls back to PostgreSQL for more than 4,096 uncached IDs.
The final staging build passed the exhaustive check again.

Keep the production read switches off pending review of the differing
matches, the first-run text and related latency and concurrent memory
usage. Very broad color filters still need separate testing.

## Original pre-optimization comparison

The first per-file comparison improved repeated hybrid searches and
returned many more library color matches. It also regressed first runs
and pagination for several discovery queries. These measurements motivated
the changes above.

## What ran

The [opt-in comparison](../../../appview/image_comparison_test.go) used the
store methods from release `5f8b3ef3` on the production host. Only the
benchmark process toggled its store between the two paths. The live app
kept `IMAGE_SEARCH=false` and `PDQ_ASSIGN=false`. Both versions used the
same production memberships, including old duplicate groups.

One read-only PostgreSQL connection ran the queries sequentially, with a
15-second limit per statement, a 750 ms lock timeout and pauses between
queries. The operator received timings and aggregate counts only. Times
include store queries and row decoding. They exclude text inference
(shared input), API response assembly, network to the viewer and rendering.

The test alternated which path went first, ran four more pairs per case,
then requested the next page if available. The first run used whatever
cache state production had at the time. Repeats used the same inputs.
No cache was cleared. The old indexes already served users, while the
new ones did not. Treat the results as a production sample. There were
30 cases, 179 pairs attempted and 176 pairs completed. Timings below
are medians in milliseconds.

## Discovery

| Mode | Cases | First run, current → per-file | Repeats, current → per-file | Page two, current → per-file | First-page overlap |
|---|---:|---:|---:|---:|---:|
| Text | 6 | 1,464 → 2,504 | 19 → 26 | 167 → 1,844 | 249/300 |
| Color | 6 | 3,037 → 2,522 | 78 → 74 | 79 → 77 | 243/300 |
| Text and color | 6 | 7,611 → 12,308 | 274 → 150 | 2,042 → 494 | 279/300 |
| Related | 4 | 519 → 1,203 | 14 → 21 | 135 → 711 | 74/80 |

Overlap compares sets of visual identities from the last repeat. The
same identity can show a different file. Related images used 20 results
followed by 50. Other searches used 50 per page. The per-file path
repeated no identities across the sampled discovery pages. The current
path repeated two on the blue chair hybrid query. This measures agreement,
not whether the top images are more relevant.

### Hybrid detail

| Input | First run, current → per-file | Repeats, current → per-file | Shared out of 50 |
|---|---:|---:|---:|
| alberi · #39e665 | 9,711 → 4,701 | 624 → 83 | 50 |
| blue chair · #2760d6 | 12,780 → timeout | 544 → 187 | 40 |
| bedroom · #8a9a82 | 9,395 → 14,136 | 150 → 157 | 47 |
| architecture · #988f85 | 4,373 → 10,480 | 210 → 161 | 50 |
| flowers · #dc2626 | 5,827 → timeout | 351 → 160 | 44 |
| black and white portrait · #202020 | 2,092 → 2,542 | 139 → 109 | 48 |

The two timed-out first runs exceeded 15 seconds. They occupy the two
slowest positions, so the median uses the third and fourth observations
without imputing a completion time. The per-file path won 19 of 24
repeat comparisons but had a slower tail (95th percentile 1,181 vs 675 ms).

### Color and library behavior

Five pure colors shared 243 of 250 first-page identities. Dark gray
`#202020` shared zero. A bounded candidate check found 854 rows within
0.0001 Lab units on the per-file side for just 600 candidate slots. The
new sample of 600 had distance zero throughout. The old approximate index
returned 600 rows at about 0.49 Lab units. These are visually close shades.
The cap can exclude stronger coverage matches before reranking. Test a
stable tie rule and coverage on common neutrals.

Two library scopes covered 250–1,000 and 3,000–12,000 saves. In both, pure
color `#988f85` returned zero results on the old path and 50 on page one
with the per-file path. The current query chooses its nearest colors
globally before filtering by library. The new one scores the library's
own files. The timings for those two paths represent different work.

| Library mode | Repeat median, current → per-file |
|---|---:|
| Text | 60 → 124 |
| Color | 16 → 105 |
| Text and color | 56 → 70 |
| Similar | 74 → 124 |

The current text search timed out on the first run for the larger
library. The per-file version ran second and completed in 4,985 ms.

## Follow-up experiment, not deployed

Page one currently retrieves 128 candidates for 50 results. Page two
asks for 202. An isolated runner tested starting with
`max(128, limit + offset + 1)` instead of `max(128, 2 * (limit + offset + 1))`,
retaining the existing retry with a doubled pool when a page is short.
It ran the same per-file first page before comparing both page-two queries
in alternating order.

| Page-two sample | Current per-file depth | Smaller initial depth |
|---|---:|---:|
| Six previously tested text inputs | 96.5 ms | 26.5 ms |
| Six fresh text inputs | 1,102.5 ms | 35.5 ms |

All 600 page-two save URIs stayed in the same order, with no repeats from
page one. The fresh queries were vintage bicycle, ceramic vase, mountain
lake, poster design, minimalist kitchen and cane. The warm state differs
from the original comparison, so compare timings within each row only.
Retest deeper pages, tied scores, restrictive filters and duplicate-heavy
results before adopting the change.

## INT8 for text and related images, December 31

This experiment compares two ways to search **per-file** embeddings.
Production still serves the older group-based search. Both experimental
paths apply live visibility checks, choose a visible save and collapse
duplicates before pagination. Neither path changes the color filter.

* **Index** uses the per-file FP16 HNSW index, with search depth 129 for
  text and 101 for related images.
* **Scan** uses the hybrid cache format, quantizes the query too and
  scores every cached image with ARM signed integer dot products. It
  keeps the best 1,024 IDs. PostgreSQL then scores a shorter list with
  the original FP32 vectors. The optional refinement first uses the
  original FP32 query against those INT8 candidates.

### Production host timings

The isolated process ran with one read-only connection, half a CPU,
a 1,408 MiB memory limit and a 15-second statement timeout. Loading
1,262,739 embeddings took 5m 44s with a 280 ms pause per batch.
Its memory use reached about 1.05 GiB. Reading the original vectors
increased host I/O and memory pressure. Avoid rebuilding on every
restart if this becomes a regular search path.

The test used 12 text inputs and 12 sampled related images. Each pair
ran in alternating order across inputs. The first request followed
cache construction, with no attempt to evict PostgreSQL or OS caches.
Timings include row decoding and omit text inference, HTTP and cache
construction. They measure typical single-request costs under this
test's limits. They do not predict capacity under concurrent traffic.

These are medians in milliseconds. **160 files** went to PostgreSQL for
full scoring on the scan path, with later IDs included separately. The
repeat and second-page rows simulate retaining the 1,024 best candidates
from the first request. The application has no such result cache yet.

| Query | Index | Scan | Scan faster in |
|---|---:|---:|---:|
| Text, first 50 | 2,245 | 549 | 12 / 12 |
| Text, next 50 | 195 | 108 | 9 / 12 |
| Text, repeat first page | 22 | 28 | 5 / 12 |
| Related, first 20 | 1,140 | 492 | 11 / 12 |
| Related, next 50 | 85 | 82 | 6 / 12 |
| Related, repeat first page | 14 | 15 | 4 / 12 |

In the six pairs per mode where the scan ran first, first-page medians
were 702 vs 1,889 ms for text and 492 vs 1,072 ms for related. The scan
itself took a median 223 ms for text and 274 ms for related across all
first pages. The slowest text page two took 1,051 ms with the cached
shortlist and 254 ms with the index. No groups repeated across pages.

The speed test encoded the current fallback vectors for 574 pending
files. An additional repeat with a fresh scan and all pending IDs sent
to PostgreSQL took 268 ms for text and 346 ms for related. That round
changes two variables. It cannot isolate the cost of pending files.
A real cache must account for replaced embeddings as well as new IDs.

### Ranking check on staging

Two samples each contained 24 text searches and 24 related images.
The second added multilingual and very broad queries, plus seeds from
the largest duplicate groups in a separate sample. For each query,
we scored roughly 1.287 million non-null vectors at full precision.
We kept 2,048 leading files for the reference, expanding the pool
to 16,384 for the duplicate stress test. PostgreSQL rescored the
candidates, checked visibility and picked the best file per group.
This was an anonymous discovery test. It did not cover personalized
exclusions, concurrent ingestion or changes between pages.

Counts below are groups shared with the full-precision page. Page two
is scored separately, so earlier misses can displace later matches.

| Search | Slots | Index | Scan, 160 | Scan, 256 | Refine, 192 |
|---|---:|---:|---:|---:|---:|
| Text, page one | 2,400 | 1,898 | 2,400 | 2,400 | 2,400 |
| Text, page two | 2,400 | 1,320 | 2,380 | 2,400 | 2,400 |
| Related, page one | 960 | 950 | 960 | 960 | 960 |
| Related, page two | 2,400 | 2,319 | 2,400 | 2,400 | 2,400 |

Both 256 and refined 192 reproduced the group order and winning file
on all 8,160 slots. No approach repeated a group across the first two
pages in these samples. This measures agreement with the model's full
ranking. It cannot tell us whether people prefer the new results.

Shortlist sizes are starting points. Two related seeds needed the SQL
candidate depth to grow to 3,200 on page two. The initial reference
test stopped at 2,048. For the rerun we retained up to 16,384 related
IDs in memory and allowed up to twice the requested depth for exact
rescoring on retry. Do not truncate results at 1,024 IDs. Re-scan for a
larger pool or fall back when filtering exhausts the cached candidates.

### Recommendation

Start with plain text on staging, keeping the existing index as a fallback.
Compare 256 directly against 192 with refinement on fresh and repeated
requests under concurrent load. Neither of those settings was timed on
the production host. Cache only candidate IDs, with a size limit and
invalidation for changed files. Recheck permissions, blocked blobs,
hidden images and group membership on every page. For related images,
measure swipe traffic and retry costs first. The index already recovered
950 of 960 first-page groups, and a fresh scan reads about a gigabyte
per request. Keep the existing hybrid color rules unchanged.

The code array's 1 GiB limit covers IDs through 1,390,856. The staging
run was already above 1,382,000 and the production run reached 1,269,827.
A growing uncached tail would force extra PostgreSQL work even if many
lower IDs are empty. Test compact storage and incremental refresh before
depending on this snapshot for general search.

## In-memory INT8 graph versus full scan, December 31

This experiment ran locally on the Apple Silicon staging Mac. The test only read
local staging data. Each search selected
**256 files** from the same signed-byte embeddings. For each of 48 text
queries and 48 related images we compared these two methods.

* The full scan scored every record in a compact array of file IDs,
  768 signed bytes and an inverse norm.
* The HNSW graph followed links between nearby images. We used hnswlib
  0.8.0 with a custom ARM dot-product cosine distance. Both methods used
  the same code format and quantized the query too. The graph used
  `M=16` and `efConstruction=100`. A separate denser build on the real
  corpus used `M=32` and `efConstruction=200`. Search breadth (`ef`)
  controls how many promising candidates the graph tracks while searching.

### What the timings cover

Each method ran in a separate native process. The times below measure
candidate selection with data in RAM. The query vector was ready and the
index already loaded. Each setting had three warmups per round and three
rounds of 96 shuffled inputs on one thread. The four-worker test used one
additional round. It measures concurrent candidate selection only. Loading,
inference, PostgreSQL, deduplication and network latency are excluded.
Do not apply these speed ratios to a full page or compare the Mac's
milliseconds directly to the production VM.

### Accuracy after rescoring and grouping

The real staging corpus contained 1,286,903 non-null per-file vectors.
For each input we scored the full corpus in FP32, retaining 2,048
leading candidates for the reference. The same read-only staging SQL
reranked each list in FP32, checked anonymous visibility and selected
one visible save per group. Each method used its own fixed list for
both pages. All counts below measure agreement with the reference
page. Missing an early match can also displace a result on page two.

| Path | Selection median | Text 1 / 2, each of 2,400 | Related 1 of 960 / 2 of 2,400 | Worst text first page |
|---|---:|---:|---:|---:|
| Full scan | 15.86 ms | 2,400 / 2,400 | 960 / 2,400 | 50 of 50 |
| M16, ef 256 | 0.38 ms | 1,950 / 1,503 | 953 / 2,347 | 1 of 50 |
| M16, ef 1,024 | 1.27 ms | 2,195 / 1,972 | 959 / 2,390 | 29 of 50 |
| M16, ef 2,048 | 2.42 ms | 2,257 / 2,098 | 959 / 2,395 | 29 of 50 |
| M16, ef 4,096 | 4.49 ms | 2,296 / 2,186 | 959 / 2,397 | 29 of 50 |
| M16, ef 8,192 | 8.33 ms | 2,331 / 2,247 | 959 / 2,399 | 36 of 50 |
| M32, ef 256 | 0.55 ms | 2,148 / 1,795 | 955 / 2,375 | 34 of 50 |
| M32, ef 1,024 | 1.85 ms | 2,302 / 2,178 | 959 / 2,394 | 38 of 50 |
| M32, ef 2,048 | 3.36 ms | 2,327 / 2,246 | 959 / 2,397 | 40 of 50 |
| M32, ef 4,096 | 6.16 ms | 2,355 / 2,294 | 959 / 2,398 | 42 of 50 |
| M32, ef 8,192 | 11.17 ms | 2,373 / 2,329 | 959 / 2,399 | 43 of 50 |

The dense graph at ef 4,096 returned all 50 first-page groups for
“alberi” but 42 for “mood” and 43 for “2026”. At ef 8,192 it still
missed seven groups on “mood”. Rescoring can only recover files selected
by the graph. The full scan matched all 8,160 reference positions,
including the winning file. Every tested path filled both pages without
repeating groups. This checks model agreement, not human preference.
The separate duplicate stress test above still calls for expansion
when a single fixed list cannot fill a page.

The M16 build took 56 seconds and the denser M32 build took 131 seconds
on six threads, excluding extraction, compression and serialization.
The graph search processes peaked at 1.27 and 1.42 GiB respectively.
These were single builds. Different insertion orders can change recall.

### Simulated growth

The larger tests added 3,713,097 synthetic records incrementally to the
same M16 graph. Each new record mixed two normalized staging vectors with
the second weighted between 0.12 and 1, then was quantized again. This
tests a single larger graph, including its memory needs. Future images
can have a different distribution. The synthetic rows have no real saves,
so only the 1.29M test measured user-visible result agreement.

| Files | Full scan | Graph, ef 1,024 | Graph, ef 4,096 | Full scan / graph peak process RAM |
|---|---:|---:|---:|---:|
| 1,286,903 | 15.86 ms | 1.27 ms | 4.49 ms | 0.93 / 1.27 GiB |
| 3,000,000 | 37.08 ms | 1.60 ms | 5.74 ms | 2.17 / 2.75 GiB |
| 5,000,000 | 61.52 ms | 1.67 ms | 5.77 ms | 3.62 / 4.82 GiB |

At 5M, with four workers, median selection time reached 156 ms for the
scan and 6.51 ms for the ef 4,096 graph. Their 95th percentiles were
201 and 9.17 ms. At that search breadth the 256 graph candidates retained
2,284 of the full INT8 scan's 2,400 top-50 text files and 929 of 960
top-20 related files. This is a different reference from the real FP32
test. Faster settings sacrifice more matches.

The 5M graph file used 4.29 GiB including the codes. The 4.82 GiB
process peak already includes its own INT8 data. Keeping the separate
3.62 GiB array as well would exceed the 8 GiB production host before
PostgreSQL or the app. A graph design would need to share the codes or
run separately. Even the full scan alone needs a memory plan at 5M.

### Decision after the graph test

For the next staging trial, reuse the existing INT8 codes for full scans
of plain text searches and start FP32 reranking at 256 candidates.
Cache candidate IDs for repeat requests, keep the index fallback and
measure real response time on ARM under competing traffic. The full
scan's added cost over dense ef 4,096 was about 10 ms on this Mac.
It preserved more text results and requires no second index. The earlier
production benchmark used 160 candidates and has no graph measurements.

Keep the existing related-image path for now. M16 at ef 1,024 is a
promising future option for high-volume related searches. Before adding
a graph, measure whether scans actually cause queueing, budget for all
concurrent copies, and repeat the graph test on real expanded data. The
dense graph has only been measured at today's corpus size.

## Plain text scan on staging, December 31

Staging now uses the full signed-byte scan for plain discovery text with
`IMAGE_SEARCH` and `IMAGE_SHORTLIST`. It shares the hybrid code array.
Related images, personalized feeds and library queries still use their
previous paths. Production is unchanged.

A read-only runner compared the new Go search with the previous per-file
HNSW path for 48 text inputs on the staging Mac. The loader also computed
the FP32 reference over 1,286,921 files during the read, with a shorter
pause between batches. Its 1,650 pending or missing codes were included
in the live SQL check. The reference reranked the top 2,048 files using
the same visibility and duplicate-removal SQL. The scan starts with 256
plus uncached files. It reuses the same ranked IDs for the next page.
Queries alternated which path ran first. No caches were flushed.

| Store time, 50 results | Index median | Scan median | Index p95 | Scan p95 | Scan faster |
|---|---:|---:|---:|---:|---:|
| First request after loading | 279 ms | 100 ms | 464 ms | 201 ms | 47 / 48 |
| Page two | 43 ms | 31 ms | 244 ms | 46 ms | 32 / 48 |

A repeated first page with cached candidates took a median 5.6 ms.
These times include PostgreSQL rescoring and row decoding. They exclude
embedding inference, HTTP and cache startup. The first request for
“alberi” took 507 ms with the index and 528 ms with the scan. Both page
orders benefited from shared database caches. When the scan ran first
on page one, it took 103 ms versus 232 ms for the index, by median.

The scan matched all 4,800 reference positions including the chosen save,
with zero repeats across the first two pages. The index shared 1,898 of
2,400 groups on page one and 1,320 on page two. This tests agreement with
the model on a sample of anonymous searches. It does not measure human
preference or latency on the production server.

The database regression suite covers ties, a prefix of 1,100 files in one
group, live moderation and blocks, new and deleted saves, a pending file
receiving its real embedding, and the fallback for a stale snapshot.
Set `CHECK_IMAGE_SEARCH=1` and `BENCH_SHORTLIST=1` on staging to exercise
the cache in `TestImageSearchStaging`. This builds another private copy of
the codes, so allow memory for the extra process.

The staging app built the shared codes in 2m 57s. After startup, public
API requests through dev.currents.is for “alberi”, “blue chair”, “mood”,
“2026” and “cane” returned two pages of 50 saves each. First-page order
was stable on repeat with no shared save URIs across pages. Median HTTP
time was 287 ms for the first page, 194 ms for page two and 136 ms on
repeat. “alberi” was the first query after loading and took 821 ms, then
137 ms on repeat. Its first page shared 44 of 50 saves with the index
during startup. These five spot checks include network and inference.
They were not a controlled cold-cache comparison.

## Production handler comparison for plain text, December 31

This test ran the deployed group-based FP16 search from `5f8b3ef3` and
the staging per-file INT8 search on the same production host. Both sides
used the production database, inference service, hidden-author list and
existing visual identities. There was no PDQ regrouping, deployment or
change to live routing. This measures the combined switch to per-file
search and INT8, so it cannot isolate the effect of quantization alone.

The private runner called the actual anonymous `searchSaves` Go handler
with an in-process HTTP recorder. It requested 50 results and used each
side's own cursor. Timings include text inference, retrieval, author and
label lookups and JSON encoding. They exclude public HTTP transport and
browser work. An independent timer around the store call includes the
scan, SQL ranking, visibility, deduplication and row decoding. No user
content or result identifiers left the host.

One request ran at a time with a single read-only PostgreSQL connection,
a 15-second statement timeout, a one-CPU cap with low scheduling weight,
and a 1,408 MiB process limit. The runner yielded to busy database periods.
The snapshot loaded in 5m 52s at 300 ms between batches instead of the
application's 200 ms. It covered IDs through 1,271,145 with 574 uncached
files included in live scoring. The runner used about 1 GiB of RAM.
Loading put pressure on disk and could displace database cache pages.

The 24 inputs covered English and Italian text, people, objects, places,
design, colors expressed in words, and broad terms. Each pair alternated
which method ran first across inputs. Page two ran in reverse order, then
the first page was repeated. First use means the runner had not used that
phrase since startup. Server caches were never cleared. This was a
single pass under live traffic and does not measure concurrent capacity.
Six separate control phrases before loading had a median first response
of 1.29 s and repeat of 372 ms. Their different inputs and cache state
preclude a direct speedup calculation against the paired results.

### Server-side results

| Request | Production median | INT8 median | Production / INT8 p95 | INT8 faster |
|---|---:|---:|---:|---:|
| First page | 1,436 ms | 1,031 ms | 2,191 / 1,384 ms | 22 of 24 |
| Second page | 530 ms | 489 ms | 1,588 / 624 ms | 16 of 24 |
| Repeat first page | 344 ms | 360 ms | 442 / 433 ms | 10 of 24 |

First-page median latency fell **28.2%**. The median saving computed
within each query pair was 397 ms. The two pages together took a median
2.01 s with production and 1.54 s with INT8. Tail estimates use the
nearest rank and are sensitive to individual observations at this size.

The advantage varied. When production ran first, first-page medians
were 1,463 versus 986 ms. When INT8 ran first they were 1,436 versus
1,064 ms. Across the first twelve queries the reduction was 43%, versus
10% for the last twelve. The query mix, database cache state and live
traffic changed over time. Do not promise a fixed percentage. The two
first-page regressions were “paper collage” (+144 ms) and “mountains at
dawn” (+188 ms). “alberi” went from 2.90 to 2.17 seconds on page one
and from 541 to 665 ms on page two.

The median first-page store call went from 1,010 to 723 ms. The INT8
scan itself took 144 ms. Text inference took 317 versus 316 ms. All
24 first queries scanned once, all continuations and repeats reused
the candidate cache, and no search fell back to the index. On repeats,
the store took 19 versus 33 ms and inference still took over 300 ms.
This makes reuse of the text embedding worth measuring separately.

Every request returned 50 distinct groups. Both methods reproduced
their own first page in order and neither repeated groups on page two.
They shared 912 of 1,200 first-page groups and 186 of 240 top-ten groups.
“alberi” shared 45 of 50. “mood” shared only 4 of 50. This measures
agreement between methods. It does not establish which results are
better, and the production run did not compute exhaustive ground truth.

All 33 sampled status requests returned HTTP 200. No sampled lock waits
or queued archives were seen. The runner was removed and the production
version, search flags and restart count remained unchanged. Status probes
cannot exclude slower requests during the benchmark.
