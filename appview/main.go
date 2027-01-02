package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/joho/godotenv/autoload"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"

	"github.com/gorilla/sessions"
	polargo "github.com/polarsource/polar-go"
	"github.com/polarsource/polar-go/models/operations"
	"github.com/urfave/cli/v2"
)

const defaultMobileRedirectSchemes = "currents://,is.currents.app://"

func main() {
	app := cli.App{
		Name:   "appview",
		Usage:  "AT Protocol appview server",
		Action: runServer,
		Commands: []*cli.Command{
			{
				Name: "backfill-images", Action: backfillImages,
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "limit", Usage: "process at most this many files for a pilot"},
					&cli.DurationFlag{Name: "interval", Usage: "minimum time between inference starts, serial when set (production defaults to 6s)"},
				},
			},
			{
				Name: "seed-image-palettes", Action: seedImagePalettes,
			},
			{
				Name:   "pdq-replay",
				Usage:  "rebuild PDQ groups in the separate replay schema",
				Action: runPDQReplay,
				Flags:  []cli.Flag{&cli.IntFlag{Name: "through", Usage: "last snapshot position to process", Required: true}},
			},
			{
				Name:   "purge-deleted-accounts",
				Usage:  "inspect confirmed AT Protocol account deletions; remove indexed content only with --apply",
				Action: runServer,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "restrict inspection and cleanup to this DID"},
					&cli.StringFlag{Name: "relay-url", Value: "https://relay1.us-east.bsky.network", Usage: "relay used to verify deleted account status"},
					&cli.BoolFlag{Name: "apply", Usage: "remove confirmed deleted accounts from the index"},
				},
			},
			{
				Name:   "purge-stale-saves",
				Usage:  "find stale indexed saves and remove PDS-confirmed candidates with --did and --apply",
				Action: runPurgeStaleSaves,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "check indexed saves for this DID against its PDS"},
					&cli.BoolFlag{Name: "apply", Usage: "remove confirmed stale saves from the index (requires --did)"},
				},
			},
			{
				Name:   "repair-pinterest-imports",
				Usage:  "inspect or queue recovery of legacy truncated Pinterest imports",
				Action: runServer,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "repair only this account (required when applying)"},
					&cli.BoolFlag{Name: "dry-run", Usage: "report candidates and destination checks without queuing repairs"},
				},
			},
			{
				Name:   "repair-orphans",
				Usage:  "promote orphaned sections and move orphaned saves to Unsorted on their PDS",
				Action: runServer,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "restrict inspection and repair to this DID"},
					&cli.BoolFlag{Name: "dry-run", Usage: "inspect and report without changing records or orphan observations"},
					&cli.BoolFlag{Name: "now", Usage: "bypass the 24-hour observation grace for a verified incident (requires --did)"},
				},
			},
			{
				Name:   "refresh-handles",
				Usage:  "refresh cached actor handles from DID resolution",
				Action: runServer,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "refresh only this DID"},
					&cli.BoolFlag{Name: "dry-run", Usage: "report changes without writing"},
				},
			},
			{
				Name:   "queue-jetstream-audit",
				Usage:  "inspect or queue PDS reconciliation for tracked repos",
				Action: runServer,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "did", Usage: "fully refresh this DID from its PDS"},
					&cli.BoolFlag{Name: "all", Usage: "audit record membership for every tracked repo"},
					&cli.BoolFlag{Name: "apply", Usage: "queue the audit instead of only reporting its scope"},
				},
			},
			{
				Name:   "sync-polar-subscriptions",
				Usage:  "re-sync the Polar subscription mirror (one-shot, requires subscriptions:read)",
				Action: runSyncPolarSubscriptions,
			},
			{
				Name:   "backfill-moderation",
				Usage:  "score existing saves' embeddings and apply moderation labels (one-shot, resumable)",
				Action: runBackfillModeration,
				Flags: []cli.Flag{
					&cli.IntFlag{
						Name:  "batch-size",
						Usage: "blobs per inference batch",
						Value: 512,
					},
					&cli.DurationFlag{
						Name:  "interval",
						Usage: "pause between batches so live TAP enrichment isn't starved",
						Value: 1 * time.Second,
					},
					&cli.IntFlag{
						Name:  "limit",
						Usage: "stop after processing this many blobs (0 = no limit, run to exhaustion)",
						Value: 0,
					},
					&cli.BoolFlag{
						Name:  "dry-run",
						Usage: "log decisions for the first batch and exit without writing",
						Value: false,
					},
				},
			},
			{
				Name:   "backfill-self-labels",
				Usage:  "make historical creator self-labels blob-keyed and propagate them to existing copies (one-shot, idempotent)",
				Action: runBackfillSelfLabels,
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:  "dry-run",
						Usage: "log what would change without writing",
						Value: false,
					},
				},
			},
			{
				Name:   "backfill-feed-junk",
				Usage:  "score existing visual identities with the feed junk head and fill junk_score (one-shot, resumable, no blob fetches)",
				Action: runBackfillFeedJunk,
				Flags: []cli.Flag{
					&cli.IntFlag{
						Name:  "batch-size",
						Usage: "visual identities per inference batch",
						Value: 512,
					},
					&cli.DurationFlag{
						Name:  "interval",
						Usage: "pause between batches so live TAP enrichment isn't starved",
						Value: 1 * time.Second,
					},
					&cli.IntFlag{
						Name:  "limit",
						Usage: "stop after processing this many visual identities (0 = no limit, run to exhaustion)",
						Value: 0,
					},
					&cli.BoolFlag{
						Name:  "dry-run",
						Usage: "log scores for the first batch and exit without writing",
						Value: false,
					},
				},
			},
			{
				Name:   "backfill-colors",
				Usage:  "re-extract dominant-color palettes and populate the color-search index (one-shot, resumable)",
				Action: runBackfillColors,
				Flags: []cli.Flag{
					&cli.IntFlag{
						Name:  "batch-size",
						Usage: "visual identities per batch",
						Value: 100,
					},
					&cli.IntFlag{
						Name:  "concurrency",
						Usage: "blob fetch + palette workers running in parallel",
						Value: 8,
					},
					&cli.Float64Flag{
						Name:  "rate",
						Usage: "max images per second across all workers (token bucket; <=0 disables the limiter)",
						Value: 20,
					},
					&cli.DurationFlag{
						Name:  "interval",
						Usage: "extra pause between DB pages (the --rate limiter is the primary throttle)",
						Value: 0,
					},
					&cli.IntFlag{
						Name:  "limit",
						Usage: "stop after processing this many visual identities (0 = no limit, run to exhaustion)",
						Value: 0,
					},
					&cli.BoolFlag{
						Name:  "dry-run",
						Usage: "log palettes for the first batch and exit without writing",
						Value: false,
					},
				},
			},
			{
				Name:   "backfill-mime-types",
				Usage:  "sniff blob formats and fill save.mime_type for existing image saves (one-shot, resumable)",
				Action: runBackfillMimeTypes,
				Flags: []cli.Flag{
					&cli.IntFlag{
						Name:  "batch-size",
						Usage: "distinct blobs fetched from the DB per page",
						Value: 100,
					},
					&cli.Float64Flag{
						Name:  "rate",
						Usage: "max blob fetches per second across all PDSes (token bucket; <=0 disables the limiter)",
						Value: 3,
					},
					&cli.DurationFlag{
						Name:  "interval",
						Usage: "extra pause between DB pages (the --rate limiter is the primary throttle)",
						Value: 0,
					},
					&cli.IntFlag{
						Name:  "limit",
						Usage: "stop after processing this many blobs (0 = no limit, run to exhaustion)",
						Value: 0,
					},
					&cli.BoolFlag{
						Name:  "dry-run",
						Usage: "log sniffed mime types for the first batch and exit without writing",
						Value: false,
					},
				},
			},
		},
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "mode",
				Usage:   "process mode: all or repair",
				Value:   "all",
				EnvVars: []string{"APPVIEW_MODE"},
			},
			&cli.StringFlag{
				Name:    "session-secret",
				Usage:   "random string/token used for session cookie security",
				EnvVars: []string{"SESSION_SECRET"},
			},
			&cli.StringFlag{
				Name:    "cookie-same-site",
				Usage:   "session cookie SameSite mode: lax or none",
				Value:   "lax",
				EnvVars: []string{"COOKIE_SAME_SITE"},
			},
			&cli.StringFlag{
				Name:     "database-url",
				Usage:    "PostgreSQL connection string",
				Required: true,
				EnvVars:  []string{"DATABASE_URL"},
			},
			&cli.IntFlag{
				Name:    "db-min-conns",
				Usage:   "minimum number of PostgreSQL connections to keep open",
				Value:   4,
				EnvVars: []string{"DB_MIN_CONNS"},
			},
			&cli.IntFlag{
				Name:    "db-max-conns",
				Usage:   "maximum number of PostgreSQL connections in the pool",
				Value:   12,
				EnvVars: []string{"DB_MAX_CONNS"},
			},
			&cli.DurationFlag{
				Name:    "db-max-conn-lifetime",
				Usage:   "maximum lifetime of a PostgreSQL connection",
				Value:   30 * time.Minute,
				EnvVars: []string{"DB_MAX_CONN_LIFETIME"},
			},
			&cli.DurationFlag{
				Name:    "db-max-conn-idle-time",
				Usage:   "maximum idle time of a PostgreSQL connection",
				Value:   5 * time.Minute,
				EnvVars: []string{"DB_MAX_CONN_IDLE_TIME"},
			},
			&cli.StringFlag{
				Name:    "oauth-hostname",
				Usage:   "public hostname for OAuth metadata and callback (if not localhost dev mode)",
				EnvVars: []string{"OAUTH_HOSTNAME", "CLIENT_HOSTNAME"},
			},
			&cli.StringFlag{
				Name:    "service-hostname",
				Usage:   "public hostname for the appview service DID and endpoint",
				EnvVars: []string{"SERVICE_HOSTNAME", "CLIENT_HOSTNAME"},
			},
			&cli.StringFlag{
				Name:    "client-secret-key",
				Usage:   "confidential client secret key; P-256 private key in multibase encoding",
				EnvVars: []string{"CLIENT_SECRET_KEY"},
			},
			&cli.StringFlag{
				Name:    "client-secret-key-id",
				Usage:   "key id for client-secret-key",
				Value:   "primary",
				EnvVars: []string{"CLIENT_SECRET_KEY_ID"},
			},
			&cli.StringFlag{
				Name:    "ingest-source",
				Usage:   "record ingestion source: tap or jetstream",
				Value:   "tap",
				EnvVars: []string{"INGEST_SOURCE"},
			},
			&cli.StringFlag{
				Name:    "jetstream-host",
				Usage:   "Jetstream v2 service host",
				Value:   "https://jetstream.us-east.bsky.network",
				EnvVars: []string{"JETSTREAM_HOST"},
			},
			&cli.StringFlag{
				Name:    "jetstream-api-key",
				Usage:   "API key for Jetstream archive replay after a restart",
				EnvVars: []string{"JETSTREAM_API_KEY"},
			},
			&cli.StringFlag{
				Name:    "tap-url",
				Usage:   "WebSocket URL of the TAP event stream",
				Value:   "ws://localhost:2480/channel",
				EnvVars: []string{"TAP_URL"},
			},
			&cli.StringFlag{
				Name:    "tap-admin-url",
				Usage:   "base URL of the TAP admin HTTP API (repo add/remove)",
				Value:   "http://localhost:2480",
				EnvVars: []string{"TAP_ADMIN_URL"},
			},
			&cli.StringFlag{
				Name:    "tap-admin-password",
				Usage:   "Basic auth password for the TAP admin API and event channel (username admin); empty disables auth",
				EnvVars: []string{"TAP_ADMIN_PASSWORD"},
			},
			&cli.BoolFlag{
				Name: "image-write", EnvVars: []string{"IMAGE_WRITE"}, Usage: "capture per-file features before switching search",
			},
			&cli.BoolFlag{
				Name: "image-search", EnvVars: []string{"IMAGE_SEARCH"}, Usage: "read per-file features and keep them up to date",
			},
			&cli.BoolFlag{
				Name: "image-shortlist", EnvVars: []string{"IMAGE_SHORTLIST"}, Usage: "use up to 1 GiB of INT8 codes for text and hybrid discovery with per-file search",
			},
			&cli.BoolFlag{
				Name: "pdq-assign", EnvVars: []string{"PDQ_ASSIGN"}, Usage: "use fingerprint matches for new images instead of only collecting hashes",
			},
			&cli.StringFlag{
				Name:    "pdq-url",
				Usage:   "Private PDQ service for image fingerprints",
				EnvVars: []string{"PDQ_URL"},
			},
			&cli.StringFlag{
				Name:    "inference-url",
				Usage:   "Base URL of the inference FastAPI server",
				Value:   "http://localhost:8000",
				EnvVars: []string{"INFERENCE_URL"},
			},
			&cli.StringFlag{
				Name:    "cdn-url",
				Usage:   "base URL for image CDN; defaults to appview base URL in localhost mode",
				EnvVars: []string{"CDN_URL"},
			},
			&cli.StringFlag{
				Name:    "frontend-url",
				Usage:   "URL of the SvelteKit frontend; OAuth callback redirects here after login",
				EnvVars: []string{"FRONTEND_URL"},
			},
			&cli.StringFlag{
				Name:    "mobile-origins",
				Usage:   "comma-separated additional CORS-allowed origins for native clients (capacitor://localhost and https://localhost are always allowed)",
				EnvVars: []string{"MOBILE_ORIGINS"},
			},
			&cli.StringFlag{
				Name:    "mobile-redirect-schemes",
				Usage:   "comma-separated allowed return_to URL prefixes for native deep links",
				Value:   defaultMobileRedirectSchemes,
				EnvVars: []string{"MOBILE_REDIRECT_SCHEMES"},
			},
			&cli.StringFlag{
				Name:    "hidden-dids",
				Usage:   "comma-separated author DIDs to hide from feed/search results",
				EnvVars: []string{"HIDDEN_DIDS"},
			},
			&cli.StringFlag{
				Name:    "labeler-did",
				Usage:   "DID of the moderation labeler, e.g. did:web:moderation.currents.is",
				EnvVars: []string{"LABELER_DID"},
			},
			&cli.StringFlag{
				Name:    "labeler-signing-key",
				Usage:   "multibase-encoded secp256k1 private key for signing labels; if empty, the labeler is disabled",
				EnvVars: []string{"LABELER_SIGNING_KEY"},
			},
			&cli.StringFlag{
				Name:    "polar-webhook-secret",
				Usage:   "secret of the Polar webhook endpoint; if empty, the supporter gate is disabled",
				EnvVars: []string{"POLAR_WEBHOOK_SECRET"},
			},
			&cli.StringFlag{
				Name:    "polar-access-token",
				Usage:   "Polar organization access token for checkout and customer-portal sessions; if empty, those endpoints are disabled",
				EnvVars: []string{"POLAR_ACCESS_TOKEN"},
			},
			&cli.StringFlag{
				Name:    "polar-server",
				Usage:   "Polar environment: production or sandbox",
				Value:   "production",
				EnvVars: []string{"POLAR_SERVER"},
			},
			&cli.StringFlag{
				Name:    "ops-reporting-secret",
				Usage:   "HMAC secret accepted from trusted host capacity reporters; empty disables reporting",
				EnvVars: []string{"OPS_REPORTING_SECRET"},
			},
		},
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})
	slog.SetDefault(slog.New(h))
	app.RunAndExitOnError()
}

// runSyncPolarSubscriptions repairs a missed webhook delivery and initializes
// fields added to the local mirror after subscriptions already exist.
func runSyncPolarSubscriptions(cctx *cli.Context) error {
	if cctx.String("polar-access-token") == "" {
		return fmt.Errorf("missing polar-access-token")
	}
	ctx := context.Background()
	store, err := NewPgStore(ctx, &PgStoreConfig{
		DSN:                       cctx.String("database-url"),
		SessionExpiryDuration:     time.Hour * 24 * 90,
		SessionInactivityDuration: time.Hour * 24 * 14,
		AuthRequestExpiryDuration: time.Minute * 30,
		MinConns:                  int32(cctx.Int("db-min-conns")),
		MaxConns:                  int32(cctx.Int("db-max-conns")),
		MaxConnLifetime:           cctx.Duration("db-max-conn-lifetime"),
		MaxConnIdleTime:           cctx.Duration("db-max-conn-idle-time"),
	})
	if err != nil {
		return fmt.Errorf("opening store: %w", err)
	}
	defer store.pool.Close()

	polar := polargo.New(
		polargo.WithSecurity(cctx.String("polar-access-token")),
		polargo.WithServer(cctx.String("polar-server")),
		polargo.WithClient(&http.Client{Timeout: 30 * time.Second}),
	)
	const pageSize int64 = 100
	for page := int64(1); ; page++ {
		res, err := polar.Subscriptions.List(ctx, operations.SubscriptionsListRequest{Page: &page, Limit: int64ptr(pageSize)})
		if err != nil {
			return fmt.Errorf("listing Polar subscriptions: %w", err)
		}
		if res.ListResourceSubscription == nil {
			return fmt.Errorf("listing Polar subscriptions: empty response")
		}
		for _, source := range res.ListResourceSubscription.Items {
			if source.Customer.ExternalID == nil || *source.Customer.ExternalID == "" {
				continue
			}
			if err := store.UpsertPolarSubscription(ctx, PolarSubscription{
				SubscriptionID: source.ID,
				CreatedAt:      source.CreatedAt,
				DID:            *source.Customer.ExternalID,
				CustomerID:     source.CustomerID,
				Status:         string(source.Status),
				ProductID:      source.ProductID,
				Complimentary:  complimentaryDiscount(source.Discount),
				EndsAt:         source.EndsAt,
			}); err != nil {
				return fmt.Errorf("syncing Polar subscription %s: %w", source.ID, err)
			}
		}
		slog.Info("Polar subscription sync page complete", "page", page, "subscriptions", len(res.ListResourceSubscription.Items))
		if page >= res.ListResourceSubscription.Pagination.MaxPage {
			return nil
		}
	}
}

func int64ptr(v int64) *int64 { return &v }

// splitCSV splits a comma-separated string into a slice, trimming whitespace
// and dropping empty entries. The result stays non-nil because pgx encodes a
// nil slice as SQL NULL rather than an empty array.
func splitCSV(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func runServer(cctx *cli.Context) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mode := strings.ToLower(cctx.String("mode"))
	ingestSource := strings.ToLower(cctx.String("ingest-source"))
	if ingestSource != "tap" && ingestSource != "jetstream" {
		return fmt.Errorf("invalid ingest source %q", ingestSource)
	}
	if cctx.Command.Name == "repair-orphans" || cctx.Command.Name == "refresh-handles" || cctx.Command.Name == "queue-jetstream-audit" || cctx.Command.Name == "repair-pinterest-imports" || cctx.Command.Name == "purge-deleted-accounts" {
		mode = cctx.Command.Name
		if mode == "repair-pinterest-imports" && cctx.String("did") == "" && !cctx.Bool("dry-run") {
			return fmt.Errorf("applying Pinterest repair requires --did; use --dry-run for the global plan")
		}
		if mode == "repair-orphans" && cctx.Bool("now") && cctx.String("did") == "" {
			return fmt.Errorf("--now requires --did")
		}
		if cctx.String("did") != "" {
			if _, err := syntax.ParseDID(cctx.String("did")); err != nil {
				return err
			}
		}
		if mode == "queue-jetstream-audit" && (cctx.String("did") != "") == cctx.Bool("all") {
			return fmt.Errorf("choose exactly one of --did or --all")
		}
	}
	switch mode {
	case "all", "repair", "repair-orphans", "refresh-handles", "queue-jetstream-audit", "repair-pinterest-imports", "purge-deleted-accounts":
	default:
		return fmt.Errorf("invalid mode %q", mode)
	}
	if mode == "all" && cctx.String("session-secret") == "" {
		return fmt.Errorf("missing session-secret")
	}

	// rpc:com.atproto.repo.uploadBlob?aud=* lets the appview mint a service-auth
	// token (getServiceAuth) so the browser can upload blobs straight to the
	// user's PDS from its own IP — the per-IP rate-limit workaround. aud=* because
	// the audience is each user's own (varying) PDS DID. Existing sessions lack
	// this scope until re-auth, so the client falls back to server-side upload.
	scopes := []string{"atproto", "repo:is.currents.actor.profile", "repo:is.currents.feed.collection", "repo:is.currents.feed.save", "repo:is.currents.graph.follow", "repo:is.currents.graph.block?action=create&action=delete", "repo:is.currents.graph.favourite", "blob:image/*", "rpc:com.atproto.repo.uploadBlob?aud=*"}
	bind := ":8080"
	dir := publicIdentityDirectory()

	var config oauth.ClientConfig
	oauthHostname := cctx.String("oauth-hostname")
	if oauthHostname == "" {
		config = oauth.NewLocalhostConfig(
			fmt.Sprintf("http://127.0.0.1%s/oauth/callback", bind),
			withBlueskyInboxReadScopes(scopes),
		)
		config.Scopes = scopes
		slog.Info("configuring localhost OAuth client", "CallbackURL", config.CallbackURL)
	} else {
		config = oauth.NewPublicConfig(
			fmt.Sprintf("https://%s/oauth-client-metadata.json", oauthHostname),
			fmt.Sprintf("https://%s/oauth/callback", oauthHostname),
			scopes,
		)
	}

	if cctx.String("client-secret-key") != "" && oauthHostname != "" {
		priv, err := atcrypto.ParsePrivateMultibase(cctx.String("client-secret-key"))
		if err != nil {
			return err
		}
		if err := config.SetClientSecret(priv, cctx.String("client-secret-key-id")); err != nil {
			return err
		}
		slog.Info("configuring confidential OAuth client")
	}

	store, err := NewPgStore(ctx, &PgStoreConfig{
		DSN:                       cctx.String("database-url"),
		SessionExpiryDuration:     time.Hour * 24 * 90,
		SessionInactivityDuration: time.Hour * 24 * 14,
		AuthRequestExpiryDuration: time.Minute * 30,
		MinConns:                  int32(cctx.Int("db-min-conns")),
		MaxConns:                  int32(cctx.Int("db-max-conns")),
		MaxConnLifetime:           cctx.Duration("db-max-conn-lifetime"),
		MaxConnIdleTime:           cctx.Duration("db-max-conn-idle-time"),
		HiddenDIDs:                splitCSV(cctx.String("hidden-dids")),
		ExperimentSecret:          []byte(cctx.String("session-secret")),
	})
	if err != nil {
		return err
	}
	if mode == "refresh-handles" {
		return refreshUserHandles(ctx, store, dir, cctx.String("did"), cctx.Bool("dry-run"))
	}
	if mode == "purge-deleted-accounts" {
		return purgeDeletedAccounts(ctx, store, dir, cctx.String("relay-url"), cctx.String("did"), cctx.Bool("apply"))
	}
	if mode == "queue-jetstream-audit" {
		did := cctx.String("did")
		repos, saves, err := store.JetstreamAuditPlan(ctx, did)
		if err != nil {
			return err
		}
		if did != "" && repos == 0 {
			return fmt.Errorf("DID is not an active tracked repo: %s", did)
		}
		auditMode := "membership"
		if did != "" {
			auditMode = "full"
		}
		slog.Info("Jetstream PDS audit scope", "did", did, "mode", auditMode, "repos", repos, "indexed_saves", saves, "apply", cctx.Bool("apply"))
		if cctx.Bool("apply") {
			queued, err := store.QueueJetstreamAudit(ctx, did)
			slog.Info("Jetstream PDS audit queued", "repos", queued)
			return err
		}
		return nil
	}
	oauthClient := oauth.NewClientApp(&config, store)
	oauthClient.Dir = dir // Share identity invalidations from Jetstream and TAP.
	if mode == "repair-pinterest-imports" {
		w := &ImportWorker{Store: store, OAuth: oauthClient}
		report, err := w.repairPinterestImports(ctx, cctx.String("did"), cctx.Bool("dry-run"))
		if encodeErr := json.NewEncoder(os.Stdout).Encode(report); encodeErr != nil {
			return encodeErr
		}
		return err
	}
	maintenance := &RepositoryMaintenance{Context: ctx, Store: store, OAuth: oauthClient, Dir: dir}
	if mode == "repair-orphans" {
		_, err := maintenance.repairOrphans(ctx, cctx.String("did"), cctx.Bool("dry-run"), cctx.Bool("now"))
		return err
	}

	inferenceClient := NewInferenceClient(cctx.String("inference-url"))

	labelerSigner, err := NewLabelerSigner(cctx.String("labeler-did"), cctx.String("labeler-signing-key"))
	if err != nil {
		return fmt.Errorf("labeler signer: %w", err)
	}
	labelerIssuer := NewLabelerIssuer(labelerSigner, store)
	var labelerHost string
	if labelerIssuer != nil {
		labelerHost = labelerDIDHost(labelerSigner.DID)
		slog.Info("labeler enabled", "did", labelerSigner.DID, "host", labelerHost, "publicKey", labelerSigner.PublicKeyMB)
	} else {
		slog.Warn("labeler disabled (no LABELER_SIGNING_KEY); label issuance will be skipped")
	}

	tapHandler := &TapHandler{
		Context:      ctx,
		Store:        store,
		Dir:          dir,
		Inference:    inferenceClient,
		Labeler:      labelerIssuer,
		IngestSource: ingestSource,
	}
	store.imageWrite = cctx.Bool("image-write") || cctx.Bool("image-search")
	if store.imageWrite {
		var ready bool
		if err := store.pool.QueryRow(ctx, `SELECT to_regclass('image_features') IS NOT NULL AND to_regclass('image_color') IS NOT NULL`).Scan(&ready); err != nil {
			return err
		}
		if !ready {
			return fmt.Errorf("install image_features.sql before enabling per-file writes")
		}
	}
	if cctx.Bool("image-search") {
		if err := store.pool.QueryRow(ctx, `SELECT count(*)=3 FROM pg_index WHERE indisvalid AND indexrelid IN
     (to_regclass('idx_image_embedding_half'),to_regclass('idx_image_color_cells'),to_regclass('idx_image_color_cube'))`).Scan(&store.imageSearch); err != nil {
			return err
		}
		if !store.imageSearch {
			return fmt.Errorf("per-image indexes are not ready")
		}
		slog.Info("per-image search enabled")
	}
	endpoint := cctx.String("pdq-url")
	if cctx.Bool("pdq-assign") && endpoint == "" {
		return fmt.Errorf("PDQ assignment requires PDQ_URL")
	}
	if endpoint != "" {
		// Older staging configurations enabled assignment with PDQ_URL alone.
		assign := cctx.Bool("pdq-assign") || (cctx.String("service-hostname") == "dev.currents.is" && !cctx.IsSet("pdq-assign"))
		if assign && !store.imageWrite && cctx.String("service-hostname") != "dev.currents.is" {
			return fmt.Errorf("PDQ assignment requires per-file writes")
		}
		if _, err := store.pool.Exec(ctx, pdqSchema); err != nil {
			return fmt.Errorf("prepare PDQ fingerprints: %w", err)
		}
		tapHandler.PDQURL = endpoint
		tapHandler.PDQCaptureOnly = !assign
		slog.Info("PDQ ingestion enabled", "assign", assign, "max_distance", pdqMaxDistance)
	}
	importWorker := &ImportWorker{
		Context:   ctx,
		Store:     store,
		OAuth:     oauthClient,
		Dir:       dir,
		Inference: inferenceClient,
		drains:    make(map[string]chan struct{}),
	}
	wipeWorker := &PdsWipeWorker{
		Context: ctx,
		Store:   store,
		OAuth:   oauthClient,
		wake:    make(chan struct{}, 1),
	}

	if mode == "repair" {
		report, err := runRepairPass(ctx, tapHandler)
		if err != nil {
			return err
		}
		slog.Info("repair pass completed",
			"blob_candidates", report.BlobCandidates,
			"blob_enriched", report.BlobEnriched,
			"collection_candidates", report.CollectionCandidates,
			"collections_recomputed", report.CollectionsRecomputed,
		)
		return nil
	}

	cdnURL := cctx.String("cdn-url")
	serviceHostname := cctx.String("service-hostname")
	var serviceDID string
	var serviceURL string
	if serviceHostname == "" {
		// localhost dev: did:web:localhost%3A8080 (colon in port must be percent-encoded)
		port := strings.TrimPrefix(bind, ":")
		serviceDID = "did:web:localhost%3A" + port
		serviceURL = "http://127.0.0.1" + bind
	} else {
		serviceDID = "did:web:" + serviceHostname
		serviceURL = "https://" + serviceHostname
	}
	if cdnURL == "" {
		cdnURL = serviceURL
	}

	cookieStore := sessions.NewCookieStore([]byte(cctx.String("session-secret")))
	cookieSameSite := http.SameSiteLaxMode
	if strings.EqualFold(cctx.String("cookie-same-site"), "none") {
		cookieSameSite = http.SameSiteNoneMode
	} else if !strings.EqualFold(cctx.String("cookie-same-site"), "lax") {
		return fmt.Errorf("cookie-same-site must be lax or none")
	}
	cookieStore.Options = &sessions.Options{
		Path:     "/",
		MaxAge:   86400 * 90,
		HttpOnly: true,
		Secure:   true,
		SameSite: cookieSameSite,
	}

	srv := Server{
		CookieStore: cookieStore,
		Dir:         dir,
		OAuth:       oauthClient,
		Store:       store,
		CDNBaseURL:  cdnURL,
		ServiceDID:  serviceDID,
		ServiceURL:  serviceURL,
		AuthValidator: &auth.ServiceAuthValidator{
			Audience: serviceDID,
			Dir:      dir,
		},
		Inference:             inferenceClient,
		FrontendURL:           cctx.String("frontend-url"),
		ProcessMode:           mode,
		IngestSource:          ingestSource,
		ImportWorker:          importWorker,
		Labeler:               labelerIssuer,
		LabelerHost:           labelerHost,
		MobileOrigins:         splitCSV(cctx.String("mobile-origins")),
		MobileRedirectSchemes: splitCSV(cctx.String("mobile-redirect-schemes")),
		PolarWebhookSecret:    cctx.String("polar-webhook-secret"),
		TapAdminURL:           cctx.String("tap-admin-url"),
		TapAdminPassword:      cctx.String("tap-admin-password"),
		OpsReportingSecret:    cctx.String("ops-reporting-secret"),
		WipeWorker:            wipeWorker,
	}
	if token := cctx.String("polar-access-token"); token != "" {
		srv.SupporterProducts = splitCSV(os.Getenv("PUBLIC_POLAR_PRODUCT_MONTHLY") + "," + os.Getenv("PUBLIC_POLAR_PRODUCT_YEARLY"))
		// Staging can use a production token for reads. Never revoke live plans there.
		srv.AllowPolarRevocation = cctx.String("polar-server") == "sandbox" || strings.TrimRight(srv.FrontendURL, "/") == "https://currents.is"
		srv.Polar = polargo.New(
			polargo.WithSecurity(token),
			polargo.WithServer(cctx.String("polar-server")),
			polargo.WithClient(&http.Client{Timeout: 30 * time.Second}),
		)
	}

	http.HandleFunc("GET /.well-known/did.json", srv.WellKnownDID)
	http.HandleFunc("GET /oauth-client-metadata.json", srv.ClientMetadata)
	http.HandleFunc("GET /oauth/jwks.json", srv.JWKS)
	http.HandleFunc("GET /oauth/callback", srv.OAuthCallback)

	http.HandleFunc("GET /api/me", srv.APIMe)
	http.HandleFunc("GET /api/me/role", srv.APIMeRole)
	http.HandleFunc("GET /api/profile/import-bluesky", srv.APIImportBlueskyProfile)
	http.HandleFunc("PUT /api/profile", srv.UpdateProfile)
	http.HandleFunc("POST /internal/ops/snapshot", srv.APIOperationsHostSnapshot)

	http.HandleFunc("GET /api/moderation/queue", srv.requireModerator(srv.APIAdminQueue))
	http.HandleFunc("GET /api/moderation/queue/{id}", srv.requireModerator(srv.APIAdminQueueDetail))
	http.HandleFunc("POST /api/moderation/queue/{id}/apply-label", srv.requireModerator(srv.APIAdminQueueApplyLabel))
	http.HandleFunc("POST /api/moderation/queue/{id}/takedown", srv.requireModerator(srv.APIAdminQueueTakedown))
	http.HandleFunc("POST /api/moderation/queue/{id}/dismiss", srv.requireModerator(srv.APIAdminQueueDismiss))
	http.HandleFunc("POST /api/moderation/labels/negate", srv.requireModerator(srv.APIAdminNegateLabel))
	http.HandleFunc("POST /api/moderation/labels/apply", srv.requireModerator(srv.APIAdminApplyLabel))
	http.HandleFunc("GET /api/moderation/history", srv.requireModerator(srv.APIAdminHistory))
	http.HandleFunc("GET /api/moderation/blob/{cid}", srv.requireModerator(srv.APIAdminBlobDetail))
	if srv.ServiceURL == "https://dev.currents.is" {
		http.HandleFunc("POST /api/admin/pdq", srv.requireAdmin(srv.pdqPreview))
		http.HandleFunc("GET /api/admin/dedup", srv.requireAdmin(srv.dedupReviewPairs))
		http.HandleFunc("PUT /api/admin/dedup/{id}", srv.requireAdmin(srv.dedupReviewVote))
	}
	http.HandleFunc("GET /api/admin/overview", srv.requireAdmin(srv.APIAdminOverview))
	http.HandleFunc("GET /api/admin/experiments", srv.requireAdmin(srv.adminExperiments))
	http.HandleFunc("GET /api/admin/experiments/{key}", srv.requireAdmin(srv.adminExperimentReport))
	http.HandleFunc("PUT /api/admin/experiments/exclusion", srv.requireAdmin(srv.adminExperimentExclusion))
	http.HandleFunc("PUT /api/admin/experiments/{key}", srv.requireAdmin(srv.adminChangeExperiment))
	http.HandleFunc("GET /api/admin/stats", srv.requireAdmin(srv.APIAdminStats))

	http.HandleFunc("GET /api/me/bluesky-moderation", srv.APIMeBlueskyModeration)
	http.HandleFunc("POST /oauth/bluesky-moderation", srv.OAuthBlueskyModeration)
	http.HandleFunc("GET /api/me/attestations", srv.APIMeListAttestations)
	http.HandleFunc("POST /api/me/attestations/{id}/confirm", srv.APIMeAttestationConfirm)
	http.HandleFunc("POST /api/me/attestations/{id}/ignore", srv.APIMeAttestationIgnore)
	http.HandleFunc("POST /api/me/attestations/{id}/dispute", srv.APIMeAttestationDispute)
	http.HandleFunc("GET /api/me/social", srv.APIMeSocial)
	http.HandleFunc("POST /api/me/social/seen", srv.APIMeSocialSeen)
	http.HandleFunc("GET /api/me/bluesky-follows", srv.APIMeBlueskyFollows)

	http.HandleFunc("POST /oauth/login", srv.OAuthLogin)
	// GET path is for native clients running OAuth inside @capacitor/browser (requires ?username=).
	http.HandleFunc("GET /oauth/login", srv.OAuthLogin)
	http.HandleFunc("GET /oauth/logout", srv.OAuthLogout)
	http.HandleFunc("GET /oauth/logout/legacy", srv.OAuthLegacyLogout)
	http.HandleFunc("POST /oauth/extension-session", srv.OAuthExtensionSession)

	registerLegacyAndAPI(http.DefaultServeMux, "POST /collection", srv.CreateCollection)
	registerLegacyAndAPI(http.DefaultServeMux, "GET /collection/{id}", srv.GetCollection)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /collection/{id}", srv.UpdateCollection)
	registerLegacyAndAPI(http.DefaultServeMux, "DELETE /collection/{id}", srv.DeleteCollection)

	http.HandleFunc("GET /img/{did}/{cid}", srv.ImageProxy)

	http.HandleFunc("GET /xrpc/com.atproto.label.queryLabels", srv.XRPCQueryLabels)
	http.HandleFunc("GET /xrpc/com.atproto.label.subscribeLabels", srv.XRPCSubscribeLabels)
	http.HandleFunc("POST /xrpc/com.atproto.moderation.createReport", srv.XRPCCreateReport)

	http.HandleFunc("GET /xrpc/is.currents.feed.getActorCollections", srv.XRPCGetActorCollections)
	http.HandleFunc("GET /xrpc/is.currents.actor.getProfile", srv.XRPCGetActorProfile)
	http.HandleFunc("GET /xrpc/is.currents.feed.getCollectionSaves", srv.XRPCGetCollectionSaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.getUnsortedSaves", srv.XRPCGetUnsortedSaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.getLibrarySaves", srv.XRPCGetLibrarySaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.getSaves", srv.XRPCGetSaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.searchSaves", srv.XRPCSearchSaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.searchLibrarySaves", srv.XRPCSearchLibrarySaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.searchSavesByColor", srv.XRPCSearchSavesByColor)
	http.HandleFunc("GET /xrpc/is.currents.feed.findSimilarInLibrary", srv.XRPCFindSimilarInLibrary)
	http.HandleFunc("GET /xrpc/is.currents.feed.searchCollections", srv.XRPCSearchCollections)
	http.HandleFunc("GET /xrpc/is.currents.feed.getImageCollections", srv.XRPCGetImageCollections)
	http.HandleFunc("GET /xrpc/is.currents.actor.searchActors", srv.XRPCSearchActors)
	http.HandleFunc("GET /xrpc/is.currents.graph.getFollowers", srv.XRPCGetFollowers)
	http.HandleFunc("GET /xrpc/is.currents.graph.getFollows", srv.XRPCGetFollows)
	http.HandleFunc("GET /xrpc/is.currents.graph.getFavouriteCollections", srv.XRPCGetFavouriteCollections)
	http.HandleFunc("GET /xrpc/is.currents.feed.getRelatedSaves", srv.XRPCGetRelatedSaves)
	http.HandleFunc("GET /xrpc/is.currents.feed.getFeed", srv.XRPCGetFeed)

	registerLegacyAndAPI(http.DefaultServeMux, "POST /follow", srv.CreateFollow)
	http.HandleFunc("POST /api/block", srv.CreateBlock)
	http.HandleFunc("DELETE /api/block/{rkey}", srv.DeleteBlock)
	http.HandleFunc("GET /xrpc/is.currents.graph.getBlocks", srv.GetBlocks)
	registerLegacyAndAPI(http.DefaultServeMux, "DELETE /follow/{rkey}", srv.DeleteFollow)

	registerLegacyAndAPI(http.DefaultServeMux, "POST /favourite", srv.CreateFavourite)
	registerLegacyAndAPI(http.DefaultServeMux, "DELETE /favourite/{rkey}", srv.DeleteFavourite)

	http.HandleFunc("POST /api/blob/upload-token", srv.CreateUploadToken)
	registerLegacyAndAPI(http.DefaultServeMux, "POST /save", srv.CreateSave)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/attribution", srv.UpdateSaveAttribution)
	registerLegacyAndAPI(http.DefaultServeMux, "GET /save/{id}", srv.GetSave)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/{id}", srv.UpdateSave)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/{id}/alt", srv.UpdateSaveAlt)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/{id}/origin-url", srv.UpdateSaveOriginURL)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/{id}/origin-atproto-ref", srv.UpdateSaveOriginAtprotoRef)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/{id}/labels", srv.UpdateSaveLabels)
	registerLegacyAndAPI(http.DefaultServeMux, "PUT /save/labels/bulk", srv.UpdateSaveLabelsBulk)
	registerLegacyAndAPI(http.DefaultServeMux, "DELETE /save/{id}", srv.DeleteSave)
	registerLegacyAndAPI(http.DefaultServeMux, "POST /resave", srv.CreateResave)

	http.HandleFunc("GET /api/import/pinterest/boards", srv.APIPinterestBoards)
	http.HandleFunc("GET /api/import/pinterest/sections", srv.APIPinterestSections)
	http.HandleFunc("POST /api/import/pinterest/jobs", srv.APICreatePinterestJob)
	http.HandleFunc("GET /api/import/sessions", srv.APIListImportSessions)
	http.HandleFunc("POST /api/import/sessions/{id}/retry", srv.APIRetryImportSession)
	http.HandleFunc("GET /api/import/active-session", srv.APIGetActiveImportSession)
	http.HandleFunc("GET /api/import/sessions/{id}", srv.APIGetImportSession)
	http.HandleFunc("GET /api/blob/alt", srv.APIGetBlobAlt)
	http.HandleFunc("POST /api/extract-images", srv.APIExtractImages)
	http.HandleFunc("GET /api/recent-searches", srv.APIRecentSearches)
	http.HandleFunc("POST /api/recent-searches", srv.APIRecentSearches)
	http.HandleFunc("POST /api/recent-searches/remove", srv.APIRecentSearches)
	http.HandleFunc("DELETE /api/recent-searches", srv.APIRecentSearches)
	http.HandleFunc("POST /api/experiments/events", srv.APIExperimentEvents)
	http.HandleFunc("GET /api/features/seen", srv.APIGetSeenFeatures)
	http.HandleFunc("POST /api/features/seen/{key}", srv.APIMarkFeatureSeen)
	http.HandleFunc("PUT /api/collections/pinned", srv.APISetCollectionPinned)
	http.HandleFunc("GET /api/moderation/prefs", srv.APIGetModerationPrefs)
	http.HandleFunc("PUT /api/moderation/prefs", srv.APIPutModerationPrefs)
	http.HandleFunc("GET /api/save-source", srv.APISaveSource)
	http.HandleFunc("GET /api/preferences", srv.APIGetPreferences)
	http.HandleFunc("PUT /api/preferences", srv.APIPutPreferences)
	http.HandleFunc("POST /api/save-suggestions", srv.APIGetSaveSuggestions)
	http.HandleFunc("GET /api/feed/preferences", srv.APIGetFeedPreferences)
	http.HandleFunc("PUT /api/feed/preferences", srv.APIPutFeedPreferences)
	http.HandleFunc("POST /api/feed/hidden", srv.APIHideFeedImage)
	http.HandleFunc("GET /api/supporter/status", srv.APISupporterStatus)
	http.HandleFunc("GET /api/supporter/stats", srv.APISupporterStats)
	http.HandleFunc("POST /api/supporter/portal", srv.APISupporterPortal)
	http.HandleFunc("POST /api/supporter/checkout", srv.APISupporterCheckout)
	http.HandleFunc("POST /api/polar/webhook", srv.PolarWebhook)
	http.HandleFunc("POST /api/account/delete", srv.APIAccountDelete)
	http.HandleFunc("POST /api/account/deactivate", srv.APIAccountDeactivate)
	http.HandleFunc("POST /api/account/deletion-status", srv.APIDeletionStatus)

	tapHandler.CDNBaseURL = cdnURL
	if ingestSource == "tap" {
		go runTapListener(ctx, cctx.String("tap-url"), cctx.String("tap-admin-password"), tapHandler)
		slog.Info("TAP listener started", "url", cctx.String("tap-url"))
	} else {
		go func() {
			if err := runJetstreamListener(ctx, cctx.String("jetstream-host"), cctx.String("jetstream-api-key"), tapHandler); err != nil {
				slog.Error("Jetstream listener stopped", "err", err)
				os.Exit(1)
			}
		}()
		go runJetstreamBackfill(ctx, tapHandler)
	}

	go importWorker.Run()
	slog.Info("import worker started")

	go wipeWorker.Run()
	slog.Info("pds wipe worker started")
	go maintenance.Run()
	go tapHandler.runScheduledRepairs(ctx)
	slog.Info("repository maintenance started")
	go store.RunGlobalFeedRefresh(ctx)
	go store.RunCollectionCounts(ctx)
	go inferenceClient.watchTextModel(ctx)
	if store.imageSearch && cctx.Bool("image-shortlist") {
		go store.runImageCodes(ctx)
	}
	go runBlueskyLabelStream(ctx, dir, store)

	var handler http.Handler = http.DefaultServeMux
	handler = noCacheMiddleware(handler)
	// Always enabled: native clients send an Origin (capacitor://localhost / https://localhost)
	// that must be allowed even when no web frontend URL is configured.
	handler = srv.corsMiddleware(handler)

	httpServer := &http.Server{
		Addr:              bind,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	slog.Info("starting http server",
		"mode", mode,
		"bind", bind,
		"read_header_timeout", httpServer.ReadHeaderTimeout,
		"read_timeout", httpServer.ReadTimeout,
		"write_timeout", httpServer.WriteTimeout,
		"idle_timeout", httpServer.IdleTimeout,
	)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("http shutdown", "err", err)
		return err
	}
	return nil
}

func registerLegacyAndAPI(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	method, path, _ := strings.Cut(pattern, " ")
	mux.HandleFunc(pattern, handler)
	mux.HandleFunc(method+" /api"+path, handler)
}

func publicIdentityDirectory() identity.Directory {
	dir := identity.DefaultDirectory().(*identity.CacheDirectory)
	// Preserve Indigo's caching/resolution defaults, while protecting the
	// did:web and HTTP handle requests that precede PDS blob fetching.
	base := dir.Inner.(*identity.BaseDirectory)
	transport := base.HTTPClient.Transport.(*http.Transport)
	transport.Proxy = nil
	transport.DialContext = publicDialer.DialContext
	base.HTTPClient.CheckRedirect = checkFetchRedirect
	return dir
}
