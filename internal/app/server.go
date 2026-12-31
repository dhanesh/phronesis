// Package app composes the HTTP server. server.go owns the Config, the
// Server struct, and the lifecycle (NewServer / Serve / Close). Handlers,
// middleware, audit fan-out, route assembly, and the snapshot source are
// each in their own file; see routes.go for the entry point.
package app

import (
	"context"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dhanesh/phronesis/internal/audit"
	"github.com/dhanesh/phronesis/internal/auth"
	"github.com/dhanesh/phronesis/internal/auth/oauth"
	"github.com/dhanesh/phronesis/internal/auth/oidc"
	"github.com/dhanesh/phronesis/internal/blob"
	"github.com/dhanesh/phronesis/internal/crdt"
	"github.com/dhanesh/phronesis/internal/journal"
	"github.com/dhanesh/phronesis/internal/mcp"
	"github.com/dhanesh/phronesis/internal/media"
	"github.com/dhanesh/phronesis/internal/principal"
	"github.com/dhanesh/phronesis/internal/ratelimit"
	"github.com/dhanesh/phronesis/internal/sessions"
	"github.com/dhanesh/phronesis/internal/snapshot"
	"github.com/dhanesh/phronesis/internal/store/sqlite"
	"github.com/dhanesh/phronesis/internal/webfs"
	"github.com/dhanesh/phronesis/internal/wiki"
)

type Config struct {
	Addr          string
	PagesDir      string
	FrontendDist  string
	AdminUser     string
	AdminPassword string

	// Wave-2/3 additions (INT-4, INT-11).
	BlobDir        string // where media blobs live; default "./data/blobs"
	BlobQuotaBytes int64  // per-workspace storage quota (S6); default 5GB
	MaxUploadBytes int64  // per-request upload cap (S5/T5); default 2MB

	// INT-2: opt-in API-KEY authentication. If set, requests bearing a
	// matching API-KEY header authenticate as a workspace service account.
	// This is a v1 single-key stub; full user-PAT + per-workspace service-
	// account key management (S1) is deferred to a later wave.
	APIKey string

	// INT-5: audit log destination. Default "./data/audit.log". Auth + write
	// + read events are buffered and flushed asynchronously so the S9
	// off-hot-path contract holds.
	AuditLog string

	// RT-7 / RT-8 (Wave-5): push-journal file path. When set, /readyz blocks
	// on journal being empty (RT-7.2 gating). When empty, the journal check
	// is skipped — useful for tests and for deployments that have not yet
	// wired git-push spillover.
	JournalPath string

	// INT-14 (Wave-4): auth-endpoint rate-limit tuning. RT-10/TN7 floor
	// applies to /api/login + /api/auth/*. Default window=1min, max=50
	// (generous enough that legitimate users + tests never trip it; strict
	// enough that credential-stuffing at scale gets throttled).
	AuthRateLimitWindow time.Duration
	AuthRateLimitMax    int

	// user-mgmt-mcp Stage 2c-ratelimit: per-bearer-key sliding-window
	// limit (RT-7, S6). Applies to authenticated service-account
	// requests; user-cookie/OIDC sessions are not gated by this limiter
	// (their floor is the per-IP auth-endpoint check above).
	// Default window=1min, max=60 — matches the S6 manifest rationale.
	KeyRateLimitWindow time.Duration
	KeyRateLimitMax    int

	// Stage 3d (S6 closure): per-key in-flight concurrency cap.
	// Pairs with the sliding-window limiter above — windowing bounds
	// rate over time, this bounds parallel work at any one instant.
	// Default 5 in-flight per the S6 manifest rationale (prevents one
	// rogue agent from monopolising the worker pool).
	KeyConcurrencyMax int

	// INT-6 (Wave-3): snapshot scheduler. When SnapshotDir is non-empty,
	// NewServer constructs a snapshot.LocalFSTarget + Scheduler that
	// periodically backs up wiki.Store + blob.LocalFSStore.
	SnapshotDir      string        // default "./data/snapshots" when PagesDir is set
	SnapshotInterval time.Duration // default 1h per O7

	// INT-8 (Wave-3): OIDC login. Two modes:
	//   - real IdP (OIDCClientID set): browser SSO via authorization code +
	//     PKCE (/api/auth/oidc/start, /callback), RS256 over the IdP's JWKS
	//     found by discovery. The HMAC verifier is never active here.
	//   - stub (OIDCSecret set, no client id): HMAC-signed dev tokens posted
	//     to /api/auth/oidc/login. Dev and tests only.
	OIDCEnabled      bool
	OIDCIssuer       string
	OIDCAudience     string // default: OIDCClientID in real-IdP mode
	OIDCSecret       string // HMAC shared secret (stub mode only)
	OIDCClientID     string
	OIDCClientSecret string
	// OIDCProviderURL is the server-to-IdP base URL when it differs from
	// the browser-facing issuer (Docker/Kubernetes service DNS).
	OIDCProviderURL string
	// OIDCRedirectURL defaults to PublicURL + /api/auth/oidc/callback.
	OIDCRedirectURL string
	// PublicURL is the browser-facing base URL of this server.
	PublicURL string

	// Env is "production" in the container image (PHRONESIS_ENV). It turns
	// unsafe defaults into startup errors (validateProduction).
	Env string

	// user-mgmt-mcp Stage 1a/1b: SQLite-backed projection store for
	// users + api_keys + key_requests + audit_events. Empty disables
	// the store; admin endpoints that depend on it return 503.
	//
	// Default (when unset and PagesDir is set) is "data/phronesis.db",
	// derived in applyConfigDefaults so tests with an empty Config get
	// the in-memory-feeling temp-dir behaviour they expect.
	StorePath string

	// user-mgmt-mcp Stage 3a: OAuth 2.1 authorization server.
	// OAuthEnabled mounts /oauth/{authorize,token,register} and the
	// matching /.well-known/{oauth-authorization-server,jwks.json}.
	// OAuthIssuer is the canonical iss claim (e.g.
	// https://phronesis.example.com); required when OAuthEnabled=true.
	// OAuthKeyPath is the on-disk RSA private key; generated on first
	// start if absent.
	OAuthEnabled bool
	OAuthIssuer  string
	OAuthKeyPath string
}

type Server struct {
	cfg        Config
	auth       *auth.Manager
	workspaces *wiki.Workspaces
	http       *http.Server
	staticFS   http.Handler

	// shutdownCh is closed by http.Server's RegisterOnShutdown callback.
	// Long-lived handlers (e.g., SSE) select on it alongside r.Context().Done()
	// so http.Shutdown doesn't have to wait for every client to disconnect.
	// Without this, a single open /api/pages/<name>/events stream would hold
	// Shutdown for the full drainTimeout budget. See commit log for the bug
	// that motivated this (Ctrl-C with active SSE = 30s hang).
	shutdownCh chan struct{}

	// Wave-2/3 additions (INT-3, INT-4, INT-5).
	blobStore    blob.Store
	media        *media.Handler
	auditSink    audit.Sink
	auditDrainer *audit.BufferedDrainer

	// INT-1: externalizable session store (optional).
	sessionStore sessions.Store

	// INT-6: periodic workspace snapshots (nil when disabled).
	snapshotScheduler *snapshot.Scheduler

	// INT-7: CRDT broadcaster + push-spillover journal (composed but not
	// yet consumed by editor handlers — deferred to editor-feature work).
	broadcaster *crdt.InProcBroadcaster
	journal     *journal.Journal

	// INT-8: OIDC adapter (nil when OIDCEnabled=false).
	oidc *oidc.Adapter
	// sso is the real-IdP browser sign-in (nil unless OIDCClientID set).
	sso *ssoProvider

	// user-mgmt-mcp Stage 1a/1b: SQLite-backed projection store. Nil
	// when StorePath is empty; admin endpoints that depend on it
	// return 503 in that mode.
	store *sqlite.Store

	// Stage 2b-retention: daily audit compactor. Nil when StorePath
	// is empty (FileSink-only path). Stop is called from Server.Close.
	auditCompactor *audit.Compactor

	// Stage 2c-cache: in-process cache mapping bearer-key prefix
	// (phr_live_<...>) to resolved Principal. TTL=30s per TN4 belt;
	// Invalidate is called by revoke/suspend handlers. Nil when
	// StorePath is empty (no keys exist; nothing to cache).
	authCache *auth.Cache

	// Stage 3a: OAuth 2.1 authorization server. Nil when
	// OAuthEnabled=false; oauth route handlers short-circuit to 503
	// in that mode so a misconfigured deploy fails closed instead of
	// silently issuing tokens.
	oauth *oauthHandlers

	// Stage 3b: MCP HTTP transport. Mounted at /mcp behind isolated
	// recover middleware (RT-11 / T6). Nil when OAuthEnabled=false
	// since MCP requires Bearer-JWT auth; without OAuth there is no
	// way to authenticate an MCP client.
	mcp *mcp.Server

	// m6-integrate INT-P1/P2/P3: periodic janitor that calls
	// Cleanup() on the oauth.Store, mcp.SessionStore, and ratelimit
	// per-key buckets. Single goroutine drives all three. Always
	// non-nil — the constructor passes whichever subset is wired.
	janitor *janitor
}

// defaultWorkspaceID names the single implicit workspace v1 ships with.
// Wave-3b (or later) introduces real workspace resolution from URL/subdomain.
const defaultWorkspaceID = "default"

// defaultAdminPassword is the password used when PHRONESIS_ADMIN_PASSWORD is
// unset. NewServer logs a loud warning when the running config still uses it
// so a misconfigured production deploy is impossible to miss.
const defaultAdminPassword = "admin123"

func LoadConfig() Config {
	return Config{
		Addr:          env("PHRONESIS_ADDR", ":8080"),
		PagesDir:      env("PHRONESIS_PAGES_DIR", "./data/pages"),
		FrontendDist:  env("PHRONESIS_FRONTEND_DIST", "./frontend/dist"),
		AdminUser:     env("PHRONESIS_ADMIN_USER", "admin"),
		AdminPassword: env("PHRONESIS_ADMIN_PASSWORD", defaultAdminPassword),

		// Wave-2/3 defaults (S5 2MB body cap, S6 5GB per-workspace quota).
		BlobDir:        env("PHRONESIS_BLOB_DIR", "./data/blobs"),
		BlobQuotaBytes: blob.DefaultQuotaBytes,
		MaxUploadBytes: 2 * 1024 * 1024,

		// INT-2: API-KEY auth is off unless explicitly configured.
		APIKey: env("PHRONESIS_API_KEY", ""),

		// INT-5: audit log default under data dir.
		AuditLog: env("PHRONESIS_AUDIT_LOG", "./data/audit.log"),

		// Wave-5: journal path. Empty disables journal readiness check.
		// Populate via env when wiring git-push spillover (future integration).
		JournalPath: env("PHRONESIS_JOURNAL_PATH", ""),

		// INT-6: snapshot scheduler defaults.
		SnapshotDir:      env("PHRONESIS_SNAPSHOT_DIR", ""),
		SnapshotInterval: time.Hour,

		// INT-8: OIDC disabled by default. Enable by setting
		// PHRONESIS_OIDC_ENABLED to a parseable bool ("1", "true", "yes")
		// plus the provider fields below. Anything else (including unset,
		// "false", "0", "no", or unparseable values) leaves OIDC off.
		OIDCEnabled:  envBool("PHRONESIS_OIDC_ENABLED"),
		OIDCIssuer:   env("PHRONESIS_OIDC_ISSUER", ""),
		OIDCAudience: env("PHRONESIS_OIDC_AUDIENCE", ""),
		OIDCSecret:   env("PHRONESIS_OIDC_SECRET", ""),

		OIDCClientID:     env("PHRONESIS_OIDC_CLIENT_ID", ""),
		OIDCClientSecret: env("PHRONESIS_OIDC_CLIENT_SECRET", ""),
		OIDCProviderURL:  env("PHRONESIS_OIDC_PROVIDER_URL", ""),
		OIDCRedirectURL:  env("PHRONESIS_OIDC_REDIRECT_URL", ""),
		PublicURL:        env("PHRONESIS_PUBLIC_URL", ""),
		Env:              env("PHRONESIS_ENV", ""),

		// user-mgmt-mcp Stage 1a/1b: SQLite-backed store. Empty disables
		// (admin endpoints return 503). Default for the bundled binary is
		// "data/phronesis.db"; tests pass a temp path explicitly.
		StorePath: env("PHRONESIS_STORE_PATH", "./data/phronesis.db"),

		// Stage 3a: OAuth 2.1 substrate. Off by default — enabling
		// requires setting both PHRONESIS_OAUTH_ENABLED and
		// PHRONESIS_OAUTH_ISSUER (a public URL clients can reach).
		OAuthEnabled: envBool("PHRONESIS_OAUTH_ENABLED"),
		OAuthIssuer:  env("PHRONESIS_OAUTH_ISSUER", ""),
		OAuthKeyPath: env("PHRONESIS_OAUTH_KEY_PATH", "./data/oauth-key.pem"),
	}
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// envBool reads a bool-shaped environment variable. Recognises the values
// strconv.ParseBool accepts ("1", "t", "true", "0", "f", "false", and their
// case variants). Unset or unparseable values return false — the strict
// failure mode that matters for security flags like OIDCEnabled.
func envBool(key string) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false
	}
	return v
}

func applyConfigDefaults(cfg Config) Config {
	if cfg.BlobDir == "" {
		cfg.BlobDir = filepath.Join(cfg.PagesDir, "..", "blobs")
	}
	if cfg.BlobQuotaBytes == 0 {
		cfg.BlobQuotaBytes = blob.DefaultQuotaBytes
	}
	if cfg.MaxUploadBytes == 0 {
		cfg.MaxUploadBytes = 2 * 1024 * 1024
	}
	if cfg.AuditLog == "" {
		cfg.AuditLog = filepath.Join(cfg.PagesDir, "..", "audit.log")
	}
	if cfg.AuthRateLimitWindow == 0 {
		cfg.AuthRateLimitWindow = time.Minute
	}
	if cfg.AuthRateLimitMax == 0 {
		cfg.AuthRateLimitMax = 50
	}
	if cfg.KeyRateLimitWindow == 0 {
		cfg.KeyRateLimitWindow = time.Minute
	}
	if cfg.KeyRateLimitMax == 0 {
		cfg.KeyRateLimitMax = 60
	}
	if cfg.KeyConcurrencyMax == 0 {
		cfg.KeyConcurrencyMax = 5
	}
	return cfg
}

func NewServer(cfg Config) (*Server, error) {
	// Review response I5/M5: emit the frontend-mode signal at construction
	// time so operators see it immediately in logs rather than on the first
	// HTTP request. The stub warning is explicitly loud so a missing
	// -tags=prod on a production build is impossible to overlook.
	if webfs.IsStub() {
		slog.Warn("dev-stub frontend active; build with `make build` or "+
			"`go build -tags=prod ./cmd/phronesis` for production",
			slog.String("component", "phronesis"),
			slog.String("frontend", "stub"),
		)
	} else {
		slog.Info("serving embedded production frontend assets",
			slog.String("component", "phronesis"),
			slog.String("frontend", "embedded"),
		)
	}

	if err := validateProduction(cfg); err != nil {
		return nil, err
	}
	if cfg.AdminPassword == defaultAdminPassword {
		slog.Warn("PHRONESIS_ADMIN_PASSWORD is set to the built-in default; "+
			"set the env var to a real value before exposing this server outside localhost",
			slog.String("component", "phronesis"),
		)
	}

	// Satisfies: RT-12 (stub OIDC dev path with loud startup warning).
	// The HMAC stub is the only verifier wired today; until a real OIDC
	// verifier ships, OIDCEnabled implies stub mode. Mirror the
	// webfs.IsStub() loud-warning convention so an operator scanning logs
	// can't miss it.
	if cfg.OIDCEnabled && cfg.OIDCClientID == "" {
		slog.Warn("OIDC adapter is using the HMAC-stub verifier; suitable for dev/eval only. "+
			"Configure a real IdP before exposing this server beyond a trusted network.",
			slog.String("component", "phronesis"),
			slog.String("oidc", "stub"),
		)
	}

	cfg = applyConfigDefaults(cfg)

	workspaceMetaPath := filepath.Join(filepath.Dir(cfg.PagesDir), "workspaces.json")
	workspaces, err := wiki.NewWorkspaces(cfg.PagesDir, workspaceMetaPath)
	if err != nil {
		return nil, err
	}

	// user-mgmt-mcp Stage 1a/1b: open the SQLite store when StorePath
	// is set. Empty disables; admin user/key endpoints fall back to 503
	// rather than crashing — preserves backward compatibility for tests
	// that pass minimal Config{}.
	//
	// O3: Open returns an error and leaves the DB closed if any
	// migration fails; we propagate that as a NewServer failure so the
	// binary refuses to bind a port on a half-migrated schema.
	var sqliteStore *sqlite.Store
	if cfg.StorePath != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.StorePath), 0o755); err != nil {
			return nil, fmt.Errorf("create store dir: %w", err)
		}
		sqliteStore, err = sqlite.Open(cfg.StorePath)
		if err != nil {
			return nil, fmt.Errorf("open sqlite store: %w", err)
		}
	}

	// INT-4: blob store for media. Keeps binary content OUT of the markdown
	// corpus (TN4). Per-workspace quota and content-type allow-list are
	// enforced inside the store (S6).
	blobStore, err := blob.NewLocalFSStore(cfg.BlobDir, blob.Config{
		QuotaBytes: cfg.BlobQuotaBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("create blob store: %w", err)
	}

	// INT-3: media HTTP handler. Serves GET /media/<sha> and POST /media.
	mediaHandler := media.NewHandler(blobStore, cfg.MaxUploadBytes)

	// INT-5 / RT-10: audit sink + async buffered drainer. The drainer
	// enforces S9 (off-hot-path) by accepting events in O(1) Enqueue
	// calls and flushing from a background goroutine.
	//
	// Stage 2b-substrate: prefer the SQLiteSink when a store is
	// configured. Stage 2b-retention: wrap with SpilloverSink so a
	// crash between batch-append and inner-Write is bounded — the
	// next startup's ReplaySpillover drains pending events into the
	// sink before serving.
	//
	// Tests and configs without a StorePath fall back to the FileSink
	// path so behaviour is preserved for legacy paths.
	var auditSink audit.Sink
	if sqliteStore != nil {
		base := audit.NewSQLiteSink(sqliteStore.DB())

		// Replay any pending spillover from a previous incarnation
		// BEFORE wrapping the sink — the replay path doesn't go
		// through the spillover layer (avoids re-appending the
		// events we're trying to drain).
		spilloverPath := filepath.Join(filepath.Dir(cfg.StorePath), "audit-spillover.jsonl")
		if n, err := audit.ReplaySpillover(context.Background(), spilloverPath, base); err != nil {
			slog.Warn("audit spillover replay failed; continuing with empty journal",
				slog.String("component", "phronesis"),
				slog.String("path", spilloverPath),
				slog.String("err", err.Error()))
		} else if n > 0 {
			slog.Info("audit spillover replayed",
				slog.String("component", "phronesis"),
				slog.Int("events", n))
		}

		spilloverSink, err := audit.NewSpilloverSink(base, spilloverPath)
		if err != nil {
			return nil, fmt.Errorf("open audit spillover: %w", err)
		}
		auditSink = spilloverSink
	} else {
		var err error
		auditSink, err = audit.NewFileSink(cfg.AuditLog)
		if err != nil {
			return nil, fmt.Errorf("open audit log: %w", err)
		}
	}
	auditDrainer := audit.NewBufferedDrainer(auditSink, audit.DrainerConfig{})

	// Stage 2b-retention: schedule the daily compactor when a SQLite
	// store is wired. Folds raw audit_events older than 90 days into
	// per-day audit_aggregates. Stop is called from Server.Close.
	var auditCompactor *audit.Compactor
	if sqliteStore != nil {
		auditCompactor = audit.NewCompactor(sqliteStore.DB(), audit.CompactorConfig{})
		auditCompactor.Start(context.Background())
	}

	// Stage 2c-cache: auth cache for bearer-key resolution. TTL=30s
	// per TN4 belt; revoke/suspend handlers call Invalidate to
	// short-circuit the belt. Nil when StorePath is empty (no keys
	// exist; the cache would have nothing to cache).
	var authCache *auth.Cache
	if sqliteStore != nil {
		authCache = auth.NewCache(30 * time.Second)
	}

	// INT-1: externalizable session store. Default is in-process MemStore,
	// consumed by auth.Manager via WithStore. A future deployment can swap
	// in a Postgres/Redis-backed Store without touching auth.Manager's API.
	sessionStore := sessions.NewMemStore()
	authManager := auth.NewManager(cfg.AdminUser, cfg.AdminPassword).WithStore(sessionStore)

	// INT-7: CRDT broadcaster (in-process fan-out). Composed as Server
	// field so a future editor-feature wave can consume it; no handler
	// wiring happens at this layer to preserve the TN3 resolution
	// (single-replica v1 with abstractions).
	broadcaster := crdt.NewInProcBroadcaster(64)

	// INT-7: push-spillover journal. Opened when JournalPath is set; the
	// /readyz check (Wave-5) already guards against unreplayed entries.
	var journalFile *journal.Journal
	if cfg.JournalPath != "" {
		journalFile, err = journal.Open(cfg.JournalPath)
		if err != nil {
			return nil, fmt.Errorf("open journal: %w", err)
		}
	}

	oidcAdapter, err := buildOIDCAdapter(cfg)
	if err != nil {
		return nil, err
	}
	ssoProv, err := newSSOProvider(cfg)
	if err != nil {
		return nil, err
	}

	oauthSubstrate, err := buildOAuthSubstrate(cfg)
	if err != nil {
		return nil, err
	}

	// Stage 3b: MCP server is constructed only when OAuth is enabled
	// (Bearer-JWT auth is the only way an MCP client can authenticate).
	// Stage 3c: register the baseline echo tool so the MCP transport
	// has something in tools/list and the spec smoke test exercises a
	// real tools/call round-trip.
	var mcpServer *mcp.Server
	if oauthSubstrate != nil {
		mcpServer = mcp.NewServer()
		mcpServer.ResourceMetadataURL = stripTrailingSlash(cfg.OAuthIssuer) + "/.well-known/oauth-protected-resource"
		if err := mcpServer.Tools.Register(mcp.EchoTool()); err != nil {
			return nil, fmt.Errorf("mcp: register echo tool: %w", err)
		}
	}
	// Wiki MCP tools need the Server (workspaces + audit); registered
	// after construction below.

	app := &Server{
		cfg:            cfg,
		auth:           authManager,
		workspaces:     workspaces,
		staticFS:       staticHandler(cfg.FrontendDist),
		blobStore:      blobStore,
		media:          mediaHandler,
		auditSink:      auditSink,
		auditDrainer:   auditDrainer,
		sessionStore:   sessionStore,
		broadcaster:    broadcaster,
		journal:        journalFile,
		oidc:           oidcAdapter,
		sso:            ssoProv,
		store:          sqliteStore,
		auditCompactor: auditCompactor,
		authCache:      authCache,
		oauth:          oauthSubstrate,
		mcp:            mcpServer,
	}

	// INT-6: snapshot scheduler. When SnapshotDir is non-empty, construct
	// a LocalFSTarget + Scheduler walking wiki.Store + blob.LocalFSStore
	// on the default workspace. Scheduler is started after the server is
	// assembled (so tests can observe it) and stopped by Server.Close.
	if cfg.SnapshotDir != "" {
		target, err := snapshot.NewLocalFSTarget(cfg.SnapshotDir)
		if err != nil {
			return nil, fmt.Errorf("snapshot target: %w", err)
		}
		app.snapshotScheduler = snapshot.NewScheduler(target, &wikiSource{workspaces: workspaces, blobs: blobStore}, cfg.SnapshotInterval, nil)
	}

	// INT-14: always-on rate-limit floor for auth endpoints. Satisfies RT-10,
	// TN7 (server-side backstop even if reverse proxy is misconfigured).
	authRateLimiter := ratelimit.NewLimiter(cfg.AuthRateLimitWindow, cfg.AuthRateLimitMax)

	// Stage 2c-ratelimit: per-bearer-key sliding window. Applied to
	// every authenticated service-account request after attachPrincipal
	// resolves the prefix. Closes RT-7 / S6.
	keyRateLimiter := ratelimit.NewLimiter(cfg.KeyRateLimitWindow, cfg.KeyRateLimitMax)

	// Stage 3d: per-key in-flight cap. Pairs with the sliding window
	// — windowing for rate, semaphore for parallel work.
	keyConcurrency := ratelimit.NewSemaphore(cfg.KeyConcurrencyMax)

	// m6-integrate INT-P1/P2/P3: periodic Cleanup driver. Closes the
	// memory-growth gap on stores that bound user-facing behavior via
	// TTL-on-lookup but don't otherwise reclaim entries.
	var oauthStore *oauth.Store
	var mcpSessions *mcp.SessionStore
	if oauthSubstrate != nil {
		oauthStore = oauthSubstrate.store
	}
	if mcpServer != nil {
		mcpSessions = mcpServer.Sessions
	}
	app.janitor = newJanitor(JanitorInterval, oauthStore, mcpSessions, authRateLimiter, keyRateLimiter)

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.routes(authRateLimiter, keyRateLimiter, keyConcurrency),
		ReadHeaderTimeout: 5 * time.Second,
	}
	app.http = server

	// Wire the server-shutdown signal so long-lived handlers (SSE) can exit
	// promptly instead of waiting for the client to disconnect.
	app.shutdownCh = make(chan struct{})
	server.RegisterOnShutdown(func() { close(app.shutdownCh) })

	// INT-6: start the snapshot scheduler after the Server is fully
	// assembled. Stop is handled by Server.Close.
	if app.snapshotScheduler != nil {
		if err := app.snapshotScheduler.Start(); err != nil {
			return nil, fmt.Errorf("snapshot scheduler: %w", err)
		}
	}

	// m6-integrate INT-P1/P2/P3: drive periodic Cleanup. Stop is
	// handled by Server.Close.
	app.janitor.Start()

	if app.mcp != nil {
		for _, t := range app.wikiMCPTools() {
			if err := app.mcp.Tools.Register(t); err != nil {
				return nil, fmt.Errorf("mcp: register %s: %w", t.Name(), err)
			}
		}
	}
	return app, nil
}

// buildOAuthSubstrate constructs the Stage 3a OAuth 2.1 server when
// cfg.OAuthEnabled is true. Returns (nil, nil) when disabled — the
// /oauth/* and /.well-known/* handlers fall back to 503 in that mode.
//
// On enable: load (or generate) the RSA-2048 signing key, build the
// signer + state store, and assemble the handler bundle. The issuer
// must be set explicitly — deriving it from the listen addr is too
// brittle (reverse proxies, host headers).
//
// Satisfies: RT-2 (OAuth 2.1 server bootstraps with a stable signing
//
//	key persisted across restarts).
func buildOAuthSubstrate(cfg Config) (*oauthHandlers, error) {
	if !cfg.OAuthEnabled {
		return nil, nil
	}
	if cfg.OAuthIssuer == "" {
		return nil, fmt.Errorf("oauth: PHRONESIS_OAUTH_ISSUER is required when OAuth is enabled")
	}
	if cfg.OAuthKeyPath == "" {
		return nil, fmt.Errorf("oauth: PHRONESIS_OAUTH_KEY_PATH is required when OAuth is enabled")
	}
	key, kid, err := loadOrGenerateOAuthKey(cfg.OAuthKeyPath)
	if err != nil {
		return nil, fmt.Errorf("oauth: load signing key: %w", err)
	}
	signer, err := oidc.NewRS256Signer(key, kid)
	if err != nil {
		return nil, fmt.Errorf("oauth: signer: %w", err)
	}
	now := time.Now

	// Stage 3b: a JWKSCache pre-seeded with our own public key
	// drives the self-token verifier. The cache.TTL is generous
	// because the key only changes when the operator replaces
	// data/oauth-key.pem; a long TTL avoids needless re-seeding.
	cache := oidc.NewJWKSCache("self", 24*time.Hour)
	jwksDoc, err := signer.JWKSDocument()
	if err != nil {
		return nil, fmt.Errorf("oauth: marshal JWKS: %w", err)
	}
	keyBytes, err := extractFirstJWK(jwksDoc)
	if err != nil {
		return nil, fmt.Errorf("oauth: extract JWK: %w", err)
	}
	cache.Set(kid, keyBytes, "RS256")

	verifier := &oauth.Verifier{
		Cache:    cache,
		Inner:    &oidc.RS256Verifier{Cache: cache},
		Issuer:   cfg.OAuthIssuer,
		Audience: cfg.OAuthIssuer,
		Now:      now,
	}

	return &oauthHandlers{
		store:         oauth.NewStore(now),
		signer:        signer,
		issuer:        cfg.OAuthIssuer,
		audience:      cfg.OAuthIssuer, // self-issued tokens; aud == iss
		now:           now,
		tokenVerifier: verifier,
	}, nil
}

// extractFirstJWK parses the marshalled JWKS document the signer
// produces and returns the first key entry as raw JSON bytes — the
// shape JWKSCache.Set expects.
func extractFirstJWK(doc []byte) ([]byte, error) {
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(doc, &set); err != nil {
		return nil, err
	}
	if len(set.Keys) == 0 {
		return nil, fmt.Errorf("oauth: empty JWKS")
	}
	return set.Keys[0], nil
}

// loadOrGenerateOAuthKey reads an RSA private key from path. If the
// file does not exist, it generates a fresh 2048-bit key, writes it
// (mode 0600), and returns it. The kid is derived from the modulus
// hash so the same key always produces the same kid — JWKS rotation
// is implicit when the operator replaces the file.
func loadOrGenerateOAuthKey(path string) (*rsa.PrivateKey, string, error) {
	if data, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "RSA PRIVATE KEY" {
			return nil, "", fmt.Errorf("oauth: %s does not contain a PKCS#1 RSA PRIVATE KEY", path)
		}
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, "", fmt.Errorf("oauth: parse key: %w", err)
		}
		return key, kidForKey(key), nil
	} else if !os.IsNotExist(err) {
		return nil, "", err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, "", err
	}
	key, err := rsa.GenerateKey(crand.Reader, 2048)
	if err != nil {
		return nil, "", err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		return nil, "", err
	}
	slog.Info("oauth: generated new signing key",
		slog.String("component", "phronesis"),
		slog.String("path", path),
	)
	return key, kidForKey(key), nil
}

func kidForKey(key *rsa.PrivateKey) string {
	sum := sha256.Sum256(key.PublicKey.N.Bytes())
	return "phronesis-oauth-" + hex.EncodeToString(sum[:6])
}

// buildOIDCAdapter constructs the OIDC adapter when OIDC is enabled in cfg.
// Returns (nil, nil) when disabled — the OIDC route is always mounted but
// returns 404 when the adapter is nil.
func buildOIDCAdapter(cfg Config) (*oidc.Adapter, error) {
	if !cfg.OIDCEnabled || cfg.OIDCClientID != "" {
		// Real-IdP mode builds its RS256 adapter lazily after discovery
		// (newSSOProvider), so the server starts even if the IdP is not up.
		return nil, nil
	}
	if cfg.OIDCIssuer == "" || cfg.OIDCAudience == "" || cfg.OIDCSecret == "" {
		return nil, fmt.Errorf("oidc: Issuer, Audience, and Secret are required when OIDCEnabled=true")
	}
	adapter, err := oidc.NewAdapter(oidc.Config{
		Issuer:   cfg.OIDCIssuer,
		Audience: cfg.OIDCAudience,
		Verifier: &oidc.HMACVerifier{Secret: []byte(cfg.OIDCSecret)},
		ClaimMapping: oidc.ClaimMapping{
			SchemaVersion:    oidc.CurrentSchemaVersion,
			UserIDClaim:      "sub",
			DisplayNameClaim: "name",
			EmailClaim:       "email",
			// Decision 2026-11-27: a new OIDC user is a viewer. The real
			// role comes from the projected users row on every request
			// (principalFromRequest); admins promote in-app.
			RoleBinding:      func(map[string]any) principal.Role { return principal.RoleViewer },
			WorkspaceBinding: func(map[string]any) string { return defaultWorkspaceID },
		},
	})
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}
	return adapter, nil
}

// HTTP returns the underlying *http.Server so callers can call ListenAndServe
// or Shutdown directly. Most callers should use Server.Serve and Server.Close
// instead (they compose the HTTP lifecycle with background goroutine drain).
func (s *Server) HTTP() *http.Server { return s.http }

// Serve runs the HTTP server until ctx is cancelled, then performs graceful
// shutdown: stops accepting new connections (bounded by drainTimeout),
// finishes in-flight requests, and drains background goroutines via Close.
// Returns nil on clean shutdown, or an error from either ListenAndServe
// (pre-shutdown failures) or the shutdown chain.
//
// Satisfies: O5 (graceful drain), RT-12.1 (bounded drain window), INT-10
//
// Typical usage (main.go):
//
//	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
//	defer cancel()
//	if err := server.Serve(ctx, 30*time.Second); err != nil { slog.Error("serve", slog.String("err", err.Error())); os.Exit(1) }
func (s *Server) Serve(ctx context.Context, drainTimeout time.Duration) error {
	return s.ServeReady(ctx, drainTimeout, nil)
}

// ServeReady is Serve with a hook: it binds the listen address first and
// calls ready with the bound address before accepting connections, so the
// caller announces "listening" (and the URL) only once the port is really
// open. A bind failure returns before ready runs; a port already in use
// gets a hint naming PHRONESIS_ADDR.
func (s *Server) ServeReady(ctx context.Context, drainTimeout time.Duration, ready func(net.Addr)) error {
	if drainTimeout <= 0 {
		drainTimeout = 30 * time.Second
	}

	addr := s.http.Addr
	if addr == "" {
		addr = ":http" // net/http's ListenAndServe default
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			err = fmt.Errorf("%w: another program is using this port; pick a free one with PHRONESIS_ADDR, e.g. PHRONESIS_ADDR=127.0.0.1:8090", err)
		}
		// Still drain the audit buffer so any events that made it past
		// the hot path during construction are persisted.
		closeCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()
		_ = s.Close(closeCtx)
		return err
	}
	if ready != nil {
		ready(ln.Addr())
	}

	// Serve in a goroutine so we can select on it alongside ctx.
	// http.ErrServerClosed is the expected termination from Shutdown and is
	// not surfaced as an error.
	serverErr := make(chan error, 1)
	go func() {
		err := s.http.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		// Serve failed BEFORE any shutdown signal. Still drain audit buffer so any events that made it past the hot
		// path are persisted.
		closeCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()
		_ = s.Close(closeCtx)
		return err
	case <-ctx.Done():
		// Graceful shutdown path. Bound both phases by drainTimeout.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()

		var firstErr error
		if err := s.http.Shutdown(shutdownCtx); err != nil {
			firstErr = fmt.Errorf("http shutdown: %w", err)
		}
		if err := s.Close(shutdownCtx); err != nil {
			if firstErr != nil {
				return fmt.Errorf("%w; close: %v", firstErr, err)
			}
			firstErr = fmt.Errorf("close: %w", err)
		}
		// Wait for the ListenAndServe goroutine to actually exit so we don't
		// leak it past Serve's return.
		<-serverErr
		return firstErr
	}
}

// Close drains background goroutines: audit buffer (INT-5), and later the
// snapshot scheduler (INT-6) + CRDT rooms (INT-7). It DOES NOT stop the HTTP
// listener — call s.HTTP().Shutdown(ctx) first, then Close(ctx). This split
// lets SIGTERM handling drain in-flight requests before flushing audit events
// queued by those requests.
//
// Satisfies: O5 partial (INT-5 audit drain), RT-12.2 partial (INT-10 full drain)
//
// Close order (important):
//  1. Stop snapshot scheduler (INT-6) — no new snapshots kick off during drain.
//  2. Close audit drainer (INT-5) — flush in-flight events to disk.
//  3. Close journal (INT-7) — flush any queued push entries.
//
// Each step's error is collected so operators see the full picture even if
// multiple subsystems misbehave.
func (s *Server) Close(ctx context.Context) error {
	var firstErr error
	if s.janitor != nil {
		if err := s.janitor.Stop(ctx); err != nil {
			firstErr = fmt.Errorf("janitor stop: %w", err)
		}
	}
	if s.snapshotScheduler != nil {
		if err := s.snapshotScheduler.Stop(ctx); err != nil {
			if firstErr != nil {
				return fmt.Errorf("%w; snapshot scheduler stop: %v", firstErr, err)
			}
			firstErr = fmt.Errorf("snapshot scheduler stop: %w", err)
		}
	}
	if s.auditDrainer != nil {
		if err := s.auditDrainer.Close(ctx); err != nil {
			if firstErr != nil {
				return fmt.Errorf("%w; audit drainer close: %v", firstErr, err)
			}
			firstErr = fmt.Errorf("audit drainer close: %w", err)
		}
	}
	if s.journal != nil {
		if err := s.journal.Close(); err != nil {
			if firstErr != nil {
				return fmt.Errorf("%w; journal close: %v", firstErr, err)
			}
			firstErr = fmt.Errorf("journal close: %w", err)
		}
	}
	// Stop the compactor BEFORE closing the SQLite store so its
	// in-flight tx (if any) commits cleanly.
	if s.auditCompactor != nil {
		s.auditCompactor.Stop()
	}
	if s.store != nil {
		if err := s.store.Close(); err != nil {
			if firstErr != nil {
				return fmt.Errorf("%w; sqlite store close: %v", firstErr, err)
			}
			firstErr = fmt.Errorf("sqlite store close: %w", err)
		}
	}
	return firstErr
}

// Must panics if err is non-nil. Useful at startup where there's no recovery.
func Must(err error) {
	if err != nil {
		panic(err)
	}
}

// validateProduction refuses unsafe settings when PHRONESIS_ENV=production
// (set in the container image): the built-in default admin password and the
// HMAC stub OIDC verifier. Beta scope decision 2026-11-27 (prod guards).
func validateProduction(cfg Config) error {
	if cfg.Env != "production" {
		return nil
	}
	var problems []string
	if cfg.AdminPassword == "" || cfg.AdminPassword == defaultAdminPassword {
		problems = append(problems, "PHRONESIS_ADMIN_PASSWORD must be set to a non-default value")
	}
	if cfg.OIDCEnabled && cfg.OIDCClientID == "" {
		problems = append(problems, "OIDC stub mode (no PHRONESIS_OIDC_CLIENT_ID) is for development only")
	}
	if len(problems) > 0 {
		return fmt.Errorf("refusing to start with PHRONESIS_ENV=production: %s", strings.Join(problems, "; "))
	}
	return nil
}
