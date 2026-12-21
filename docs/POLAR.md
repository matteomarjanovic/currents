# Polar — Supporter tier

Semantic library search (`is.currents.feed.searchLibrarySaves`), find-similar-in-library
(`is.currents.feed.findSimilarInLibrary`), and search-by-color
(`is.currents.feed.searchSavesByColor`) are gated behind a supporter subscription
($7/month or $70/year), sold through Polar (merchant of record).

## How it works

- **The gate is one env var.** With `POLAR_WEBHOOK_SECRET` unset on the appview, every
  authenticated user counts as a supporter (dev environments need no Polar account, and
  deploying the code before configuring Polar changes nothing). Setting it turns the
  paywall on.
- **Entitlement is a webhook mirror.** Polar POSTs subscription lifecycle events to
  `POST /api/polar/webhook` (`appview/supporter.go`). After Standard-Webhooks signature
  verification, every `subscription.*` event is upserted into the `polar_subscription`
  table, keyed by the Polar subscription id. A user is a supporter while any of their
  rows has status `active`, `trialing`, or `past_due` (grace while Polar retries
  payment). A mid-period cancel keeps status `active` (with `ends_at` set) until it
  takes effect — no special handling needed; `subscription.revoked` then flips it.
- **The user ↔ subscription mapping is the external customer id.** The appview creates
  every checkout session server-side (`POST /api/supporter/checkout`) and stamps the
  viewer's DID as Polar's `external_customer_id`; Polar echoes it back as
  `data.customer.external_id` on every subscription event.
- **Enforcement is server-side**: the two XRPC handlers return `403 SupporterRequired`
  for non-supporters. The client mirrors the status via `GET /api/supporter/status`
  (`frontend/src/lib/stores/supporter.svelte.ts`, loaded by the organize layout) and
  shows the upgrade dialog (`frontend/src/lib/components/supporter-dialog.svelte`) when a
  non-supporter clicks "Find similar in library" or starts typing in the search command.
- **Checkout is embedded.** `openSupporterCheckout` (`frontend/src/lib/polar.ts`) asks
  the appview for a checkout session URL (created with `embed_origin` = `FRONTEND_URL`)
  and opens it with `@polar-sh/checkout`'s `PolarEmbedCheckout` overlay — no client
  token or Polar config exists in the frontend beyond the two public product ids.
- **Provisioning is webhook-driven, not redirect-driven.** After the embed fires its
  `success` event, the client polls the status endpoint a few times until the mirror
  catches up (usually the first attempt).
- **Subscription management is Polar's customer portal.** The settings dialog's
  Subscription section (`frontend/src/lib/components/settings-dialog.svelte`) shows the
  plans to non-subscribers and a "Manage" button to subscribers; the latter calls
  `POST /api/supporter/portal`, which mints a customer session via the Polar API
  (`POLAR_ACCESS_TOKEN`) and returns the portal URL — invoices, payment method, plan
  changes, and ordinary cancellation happen there. Account deletion follows the immediate cancellation flow below.

## Setup (sandbox first, then live)

Sandbox ([sandbox.polar.sh](https://sandbox.polar.sh)) and production
([polar.sh](https://polar.sh)) are separate Polar environments with separate
organizations, tokens, product ids, and webhook secrets. Do everything below in
sandbox first; repeat in production when ready. `POLAR_SERVER` on the appview picks
the environment (`sandbox` / `production`, default `production`) — the token itself
doesn't encode it. The Mac mini Compose file pins the appview to sandbox.
Use sandbox credentials and product IDs in its local .env, then rebuild the frontend.

1. **Catalog** — Polar > Products: create two products, `Currents Supporter (monthly)`
   at **$7 / month** and `Currents Supporter (yearly)` at **$70 / year** (Polar
   products have one price each). Note the two product UUIDs.
2. **Access token** — Polar > Settings > Developers: create an organization access
   token (`polar_oat_...`). Grant `checkouts:write`, `customer_sessions:write`,
   `subscriptions:read` and `subscriptions:write`. Account deletion uses both
   subscription scopes. Never put this token in a frontend build.
3. **Webhook endpoint** — Polar > Settings > Webhooks > Add endpoint:
   - URL: `https://dev.currents.is/api/polar/webhook` (sandbox) /
     `https://api.currents.is/api/polar/webhook` (live)
   - Format: **Raw**.
   - Events: tick all `subscription.*` events (created, updated, active, canceled,
     uncanceled, revoked). The handler converges them all with one upsert.
   - Generate a secret and note it — it's also the appview's paywall switch.
4. **Settings → Embedding** — add `dev.currents.is` in sandbox and `currents.is`
   in production. The checkout session's `embed_origin` alone does not authorize framing.
5. **Env vars**:
   - Appview: `POLAR_WEBHOOK_SECRET=...` (this is also the paywall switch),
     `POLAR_ACCESS_TOKEN=polar_oat_...` (enables checkout + billing portal), and
     `POLAR_SERVER=sandbox` while testing against sandbox.
   - Frontend (committed, not secrets): sandbox product UUIDs in
     `frontend/.env.development` (what `npm run dev` uses), production UUIDs in
     `frontend/.env.production` and the `frontend/Dockerfile` defaults. Release images
     are built outside Compose, so the Dockerfile defaults must match the live products;
     the VM's `.env.production` does not change IDs already baked into an image.
     `PUBLIC_POLAR_PRODUCT_MONTHLY` and `PUBLIC_POLAR_PRODUCT_YEARLY` are baked at build
     time, so any change needs a new frontend image. Empty IDs disable subscriptions
     and make the monthly gross estimate show $0. Never point production at sandbox
     products — visitors would see working test checkouts.

## Testing in sandbox

- Complete a checkout with the Stripe test card `4242 4242 4242 4242`, any future
  expiry, any CVC. The `subscription.created` webhook should land within a second —
  check the appview log for `polar subscription synced` and the row in
  `polar_subscription`.
- Failed deliveries are retried with exponential backoff (up to 10 attempts), and are
  replayable from the endpoint's delivery log in the dashboard. The handler answers
  non-2xx on any failure precisely so Polar retries. After 10 straight failures Polar
  disables the endpoint — re-enable it from the dashboard after fixing.

## Account deletion

For Apple billing see [StoreKit](STOREKIT.md). Only Polar subscriptions follow
the automatic cancellation procedure below.

Deactivation leaves billing unchanged. For deletion, the client displays the loss
of any remaining paid time before sending `cancelSupporter: true`. Without that
confirmation a live subscription returns 409. Clients must show the warning
and ask again. No refund request is made.

The appview uses `PUBLIC_POLAR_PRODUCT_MONTHLY` and `PUBLIC_POLAR_PRODUCT_YEARLY`
at runtime. Keep them aligned with the checkout products. Live revocation is
restricted to the production Currents origin. For staging use sandbox credentials,
sandbox product IDs and `POLAR_SERVER=sandbox`. With a live token on staging,
deletion of known subscribers is blocked before any billing changes.

The account handler lists subscriptions by external customer ID, verifies the
DID, and revokes current Supporter plans individually. Polar keeps its customer
and transaction records. Temporary failures trigger a fresh listing before
retry. If confirmation fails, deletion stops. A plan already revoked cannot
be restored by rolling back a database transaction. A repeat request can
finish deletion without revoking that plan again.

The repository opt-out records a billing cutoff. Reconciliation and webhook
updates for subscriptions created before deletion are ignored, even after
the user returns. This does not block new subscriptions.
