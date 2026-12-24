# For You baseline and instrumentation

Only `for-you-aa-v1` is implemented. Both groups receive the current For You
algorithm, including its cursor, ranking and moderation behavior. No ranking
test is running by default. Search and other feeds are outside this baseline.

## Offline baseline

Run from the repository root on local staging. This read-only query enumerates
the possible ordered draws from the top five. For each eligible collection with
inclusion probability *p*, its expected contribution to the overlap between
two independent loads is *p²*. Its chance of appearing at least once in five
loads is *1 − (1 − p)⁵*. Scores and library membership stay fixed.

```sh
docker exec -i currents-db-1 psql -X -v ON_ERROR_STOP=1 -U appview -d appview < experiments/for-you/baseline.sql
```

Local staging on December 23, 2026 yielded these means across 660 libraries.
Each eligible section counts independently. Libraries without eligible sources
are absent. These are selection probabilities, before image retrieval. Two
different sources may represent the same interest.

| Eligible sources | Libraries | Mean eligible | Outside top five | Shared by two fresh loads | Distinct across five |
|---|---:|---:|---:|---:|---:|
| 1–3 | 274 | 1.59 | 0 | 1.59 | 1.59 |
| 4–5 | 58 | 4.45 | 0 | 2.34 | 4.14 |
| 6–10 | 73 | 7.66 | 2.66 | 2.06 | 4.70 |
| 11–20 | 65 | 15.48 | 10.48 | 1.99 | 4.81 |
| 21+ | 190 | 76.82 | 71.82 | 1.94 | 4.85 |

Keep [baseline.sql](baseline.sql) in sync with `GetCollectionsByImportance`
and `sampleCollections` when comparing against this version.

## Operate the baseline

The appview applies migrations 074–076 at startup. The initial state is
**Ready**, with measurement off. No environment variable or Compose change is
needed. The definition and 50/50 split live in Go. Only platform admins can
open **Admin → Experiments** at `/admin/experiments` and operate the baseline.

- **Start** measures the selected percentage (1–100) of eligible signed-in
  web viewers. A deterministic traffic bucket selects the sample independently
  of group assignment. At 20% traffic each group gets about 10% of viewers.
- **Pause** stops recording pages and interactions. **Resume** permits changing
  traffic and keeps A/B membership stable. Previously issued page IDs expire
  at pause. Refresh For You to measure a new page after resuming.
- **Stop** requires confirmation and is final for this key. Data remains
  available until expiry. The dashboard reads the last 30 days, so export
  the aggregate report before the oldest observations age out.

PostgreSQL records each state change as a revision. Stale admin edits return
409. Each appview caches the revision, traffic percentage and excluded
participant keys in Go for five seconds, including when measurement is off. The first eligible request after
expiry refreshes the cache with a 50 ms timeout. Concurrent requests share
that read. If it fails, measurement stays off until the next refresh.
An admin change clears the local cache immediately. Other instances can
take up to five seconds to pick it up. PostgreSQL still checks the active
revision and exclusions before recording a page and rejects events from
earlier runs or excluded participants.

### Internal accounts

Turn on **Exclude my account from experiments** to remove your own activity
from the baseline across devices. The setting is independent of traffic and
experiment state. No other admin or moderator is automatically excluded.
The feed stays unchanged. New pages receive no measurement token and events
from older pages are ignored while the exclusion is active.

The summary, daily chart and SQL report omit the account's historical data
immediately on refresh. Turning the switch off makes any retained results
visible again. Excluded activity is never backfilled. The exclusion list
stores only participant keys and account deletion removes the entry. After
rotating the session secret, reapply any internal exclusions.

## Validate A/A

1. Start at 100% on staging so the test account is included.
2. With a signed-in web account, load For You. Check for an opaque
   `X-Currents-Request` response header and a batched
   `POST /api/experiments/events` returning 204. Scroll, open an image,
   swipe and save. Back should restore the same page. Refresh should start a
   new run. Check another feed and repeat with Do Not Track enabled. Neither
   should receive a request ID. No production Stardust traffic is needed.
3. Refresh the dashboard or run the read-only [report](report.sql) below.
   Both use the same PostgreSQL view. Verify that only the expected events counted. A 204 alone cannot prove attribution. Cross-account, stale
   (over 24 hours), duplicate and unknown ranks are silently ignored.
4. Before comparing rankers, validate on real traffic for at least one full
   seven-day observation window. Read out before the oldest rows expire.
   Keep the same experiment key and session secret across instances. Use a new
   experiment key for a new protocol. Never reuse this key for different ranking.

```sh
docker exec -i currents-db-1 psql -X -x -v ON_ERROR_STOP=1 -U appview -d appview < experiments/for-you/report.sql
```

The dashboard refreshes once per minute while visible. Its daily chart
attributes each action to the UTC date of page delivery. It flags group
overlap, an imbalanced split, ten or more empty pages without any results,
or ten nonempty pages without a view overall or in the past hour. These are
on-screen checks. No external notifications or scheduled reports run.

- **Allocation.** The appview assigns a participant deterministically before
  retrieval. Check zero crossovers and similar distinct participant counts
  in both arms. The absolute 50/50 split statistic is |A − B| / √(A + B).
  Investigate a large imbalance (around 3 or more with sufficient traffic).
  This is a diagnostic. A small sample cannot establish equivalence.
- **Delivery.** Pages are recorded after hydration, including empty responses.
  The p95 measures server work up to the measurement write. That write has
  a 100 ms timeout. A failure logs a warning and omits the header, so check
  appview logs alongside the report. Delivered ranks may be discarded by
  deduplication, navigation or viewer preferences.
- **Exposure.** A view requires a loaded, unblurred tile at least half in
  the viewport for 500 continuous ms in a visible tab without the detail
  overlay. Opens include detail navigation through the sequence. A save is
  reported by the web client after successful resave, including Quick Save.
  Fast actions can precede dwell. The report counts a user as exposed at
  the first view, open or save. Each event kind counts once per request
  and original position. Network loss and blockers can undercount actions.
- **Diversity and freshness.** Compare distinct contributing collections per
  viewed run and the percentage of views repeating a previously viewed exact
  blob for that participant. Cached navigation does not create another request.
  These metrics cannot detect visually similar images with different bytes.
- **Outcomes.** Only users with seven complete days since exposure contribute
  to unique blobs saved per person, its sample standard deviation, percentage
  saving at least one and percentage interacting again 24–168 hours after
  exposure. Viewers whose first 168 hours cross a pause or stop are excluded.
  The approximate 95% interval compares B minus A using the two independent
  participant-level standard errors in quadrature. It requires 30 complete
  observations per arm and nonzero combined variance. It is descriptive and
  does not adjust for repeated checks. Check both groups' exposure rates, telemetry loss, empty pages and
  latency. Estimate achievable sensitivity from user counts and variance
  before choosing a sample size for any ranking test.

The appview stores keyed pseudonyms for accounts, blobs, runs and collection
sources. Item codes are viewer-specific. The session secret is domain-separated
for this purpose. Rotating it changes the codes. Clear retained measurements
before a planned rotation to preserve account erasure. Account deletion
removes the participant's requests and cascades to events. Daily maintenance
removes requests older than 30 days even with collection disabled. No raw DID,
URI, query, embedding or destination is written to the experiment tables.
Treat the tables as sensitive. Share aggregate results only.

## Stardust website analytics

The production website uses the Stardust collector directly with credentials
omitted and no HTTP referrer. One eligible non-shallow navigation produces one
pageview. Dynamic routes use fixed templates. Staff and unknown paths are
excluded. Both measurement paths respect Do Not Track and Global Privacy
Control. Native clients do not participate.

Merge the following fields into the existing Currents site in Stardust,
preserving other settings. Stardust rejects unregistered names and property
values. If strict path templates are enabled, include the public templates in
[analytics-path.ts](../../frontend/src/lib/analytics-path.ts) in the path rules.

```json
{
  "origins": ["https://currents.is"],
  "event_names": ["landing_cta_clicked", "auth_started", "auth_succeeded", "paywall_viewed", "checkout_started", "checkout_succeeded"],
  "properties": {
    "destination": ["explore"],
    "intent": ["login", "signup"],
    "provider": ["bluesky", "eurosky", "blacksky", "custom"],
    "surface": ["web", "extension"],
    "plan": ["monthly", "yearly"],
    "placement": ["feature_gate", "paywall", "settings", "support_page"],
    "feature": ["library_search", "similar_library", "color_search"]
  }
}
```

Use daily event rules grouped by `event_name` and `prop.provider` for sign-ins,
or `event_name` and `prop.plan` for checkout. Confirm HTTP 202 and check counts
after the next flush. Stardust counts occurrences. It receives no experiment
tokens, viewer identifiers, image ranks or interaction batches.
