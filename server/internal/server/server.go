package server

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/claude/freereps/internal/accounts"
	"github.com/claude/freereps/internal/alerts"
	"github.com/claude/freereps/internal/hevy"
	"github.com/claude/freereps/internal/ingest/alpha"
	"github.com/claude/freereps/internal/ingest/health"
	freerepsmcp "github.com/claude/freereps/internal/mcp"
	"github.com/claude/freereps/internal/opengym"
	"github.com/claude/freereps/internal/oura"
	"github.com/claude/freereps/internal/storage"
	"github.com/claude/freereps/internal/whoop"
	"github.com/claude/freereps/internal/withings"
	"github.com/go-chi/chi/v5"
	"github.com/meltforce/meltkit/pkg/auth"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"tailscale.com/client/local"
)

// Server holds dependencies for HTTP handlers.
type Server struct {
	db     *storage.DB
	health *health.Provider
	// recounting is set while RecountIngestCheckpoints runs.
	recounting atomic.Bool
	alpha  *alpha.Provider
	log    *slog.Logger
	lc     *local.Client
	router chi.Router

	// Application login (nil without an auth: block). users loads the user
	// row behind an authenticated request; it is db outside tests.
	auth     *auth.Auth
	accounts *accounts.Accounts
	users    userLoader
	// Pending app logins (handlers_app_login.go).
	appLogins appLoginCodes

	// Oura integration (nil if disabled)
	ouraTokenMgr *oura.TokenManager
	ouraSyncer   *oura.Syncer
	ouraNudge    ouraNudge

	// Hevy integration (nil if not wired up)
	hevySyncer *hevy.Syncer

	// openGym integration (nil if not wired up)
	openGymSyncer *opengym.Syncer

	// Withings integration (nil if not wired up)
	withingsTokenMgr *withings.TokenManager
	withingsSyncer   *withings.Syncer

	// WHOOP integration (nil if not wired up)
	whoopTokenMgr *whoop.TokenManager
	whoopSyncer   *whoop.Syncer

	// baseURL overrides the origin the OAuth redirect URIs are built from. Empty
	// means: derive it from the request that starts the flow.
	baseURL string

	// Alert watcher (nil if not wired up). The handler needs it for the Settings
	// screen's test message; the periodic checks run in the watcher's own
	// goroutine.
	alerts *alerts.Watcher
}

// SetOura configures the Oura integration components.
// Must be called before the server starts handling requests.
func (s *Server) SetOura(tm *oura.TokenManager, syncer *oura.Syncer) {
	s.ouraTokenMgr = tm
	s.ouraSyncer = syncer
}

// SetHevy configures the Hevy integration.
// Must be called before the server starts handling requests.
func (s *Server) SetHevy(syncer *hevy.Syncer) {
	s.hevySyncer = syncer
}

// SetBaseURL fixes the origin the OAuth redirect URIs are built from. Empty
// keeps the default, which derives it per request.
// Must be called before the server starts handling requests.
func (s *Server) SetBaseURL(u string) {
	s.baseURL = strings.TrimSuffix(u, "/")
}

// callbackURL returns the absolute redirect URI for an OAuth callback path.
//
// The origin comes from the request unless an override is configured, because
// the request carries the host the user reached the UI on — which is the host the
// provider will redirect back to, and therefore the one that has to be
// registered there. Deriving it also means a fresh installation needs no
// configuration for this, and that renaming the tailnet changes the URI without
// an edit.
//
// The provider compares the value sent at the start of the flow with the one
// sent when the code is exchanged, so both calls have to build it the same way.
// They do: the callback request arrives on the same origin as the request that
// started the flow.
func (s *Server) callbackURL(r *http.Request, path string) string {
	if s.baseURL != "" {
		return s.baseURL + path
	}
	return requestOrigin(r) + path
}

// requestOrigin reconstructs scheme and host of the request.
//
// `X-Forwarded-Proto` is honoured because a reverse proxy terminating TLS
// forwards plain HTTP, and a redirect URI with the wrong scheme is rejected by
// the provider rather than corrected. A proxy under a different name needs
// `server.base_url`; the header alone cannot express that.
func requestOrigin(r *http.Request) string {
	scheme := "http"
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		host = forwarded
	}
	return scheme + "://" + host
}

// SetAlerts configures the alert watcher.
// Must be called before the server starts handling requests.
func (s *Server) SetAlerts(w *alerts.Watcher) {
	s.alerts = w
}

// SetWhoop configures the WHOOP integration components.
// Must be called before the server starts handling requests.
func (s *Server) SetWhoop(tm *whoop.TokenManager, syncer *whoop.Syncer) {
	s.whoopTokenMgr = tm
	s.whoopSyncer = syncer
}

// SetWithings configures the Withings integration components.
// Must be called before the server starts handling requests.
func (s *Server) SetWithings(tm *withings.TokenManager, syncer *withings.Syncer) {
	s.withingsTokenMgr = tm
	s.withingsSyncer = syncer
}

// Version is set by main to make it available to handlers.
var Version = "dev"

// BuildSHA is set by main; /healthz reports it.
var BuildSHA = "dev"

// New creates a new Server with all routes configured.
func New(db *storage.DB, healthProvider *health.Provider, alphaProvider *alpha.Provider, log *slog.Logger) *Server {
	s := &Server{
		db:     db,
		health: healthProvider,
		alpha:  alphaProvider,
		log:    log,
		router: chi.NewRouter(),
		users:  db,
	}
	s.routes()
	return s
}

// SetTailscale configures the Tailscale LocalClient for identity resolution.
// Must be called before the server starts handling requests.
// When set, all requests are authenticated via Tailscale identity.
// When nil (default), all requests use user_id=1 (dev mode).
func (s *Server) SetTailscale(lc *local.Client) {
	s.lc = lc
}

// SetMCP mounts an MCP Streamable HTTP server at /mcp.
// The HTTP context function injects the authenticated user ID from the HTTP
// request into the MCP handler context, giving tools automatic user scoping.
// With application login /mcp takes a personal access token with scope mcp; a
// session cookie does not satisfy it.
func (s *Server) SetMCP(mcpSrv *mcpserver.MCPServer) {
	httpServer := mcpserver.NewStreamableHTTPServer(mcpSrv,
		mcpserver.WithHTTPContextFunc(func(ctx context.Context, r *http.Request) context.Context {
			uid, _ := userIDFromContext(r)
			return freerepsmcp.WithUserID(ctx, uid)
		}),
	)
	s.router.Handle("/mcp", s.identityMiddleware(auth.ScopeMCP)(httpServer))
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

// identityMiddleware returns the middleware that authenticates one route
// group. The chain is built on the first request, so SetTailscale and SetAuth
// may be called after New.
//
//   - no auth, tsnet:    Tailscale WhoIs
//   - no auth, no tsnet: user 1 (local development)
//   - auth:              personal access token or session with scope, then the
//     user row; WhoIs as fallback only while tsnet runs. Without tsnet there is
//     no fallback: DevIdentity would bypass the login.
func (s *Server) identityMiddleware(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		var once sync.Once
		var h http.Handler
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			once.Do(func() { h = s.buildIdentity(scope)(next) })
			h.ServeHTTP(w, r)
		})
	}
}

func (s *Server) buildIdentity(scope string) func(http.Handler) http.Handler {
	var whois func(http.Handler) http.Handler
	if s.lc != nil {
		whois = TailscaleIdentity(s.lc, s.db, s.log)
	}
	if s.auth == nil {
		if whois != nil {
			return whois
		}
		return DevIdentity
	}
	opts := []auth.MiddlewareOption{auth.WithScope(scope)}
	if whois != nil {
		opts = append(opts, auth.WithFallback(whois))
	}
	authMW := s.auth.Middleware(opts...)
	fromUser := userFromAuth(s.users, s.log)
	return func(next http.Handler) http.Handler {
		return authMW(fromUser(next))
	}
}

// SetAuth switches on application login: /auth/* serves the login endpoints,
// and the API and /mcp require a session or a personal access token.
// Must be called before the server starts handling requests.
func (s *Server) SetAuth(a *auth.Auth, acc *accounts.Accounts) {
	s.auth = a
	s.accounts = acc
	s.router.Handle("/auth/*", a.Handler())
	s.mountAppLogin(a)
}

func (s *Server) routes() {
	s.router.Use(RequestLogging(s.log))
	s.router.Use(CORS)

	// Public endpoints — no auth required. /healthz is registered so that the
	// SPA fallback does not answer it: the fallback returns index.html with
	// 200 for any path.
	s.router.Get("/healthz", s.handleHealthz)
	s.router.Get("/api/v1/version", s.handleVersion)

	// All routes require identity (Tailscale or dev fallback).
	s.router.Group(func(r chi.Router) {
		r.Use(s.identityMiddleware(auth.ScopeAPI))

		// Ingest endpoints
		r.Route("/api/v1/ingest", func(r chi.Router) {
			r.Post("/", s.handleIngest)
			r.Post("/alpha", s.handleAlphaIngest)
		})
		r.Get("/api/v1/sync-state", s.handleSyncState)

		// Unified import with auto-detection
		r.Post("/api/v1/import", s.handleUnifiedImport)

		// User identity
		r.Get("/api/v1/me", s.handleMe)

		// Own account and user administration (404 without application login)
		r.Get("/api/v1/account/sessions", s.handleListSessions)
		r.Delete("/api/v1/account/sessions/{id}", s.handleRevokeSession)
		r.Get("/api/v1/account/tokens", s.handleListTokens)
		r.Post("/api/v1/account/tokens", s.handleCreateToken)
		r.Delete("/api/v1/account/tokens/{id}", s.handleRevokeToken)
		r.Get("/api/v1/admin/users", s.handleListUsers)
		r.Put("/api/v1/admin/users/{id}", s.handleUpdateUser)

		// Dashboard API endpoints
		r.Get("/api/v1/metrics/latest", s.handleLatestMetrics)
		r.Get("/api/v1/metrics", s.handleQueryMetrics)
		r.Get("/api/v1/sleep", s.handleQuerySleep)
		r.Get("/api/v1/nutrition", s.handleNutrition)
		r.Get("/api/v1/workouts", s.handleQueryWorkouts)
		r.Get("/api/v1/workouts/zones", s.handleWorkoutZones)
		r.Get("/api/v1/workouts/{id}", s.handleGetWorkout)
		r.Get("/api/v1/workouts/{id}/sets", s.handleWorkoutSets)
		r.Get("/api/v1/metrics/stats", s.handleMetricStats)
		r.Get("/api/v1/timeseries", s.handleTimeSeries)
		r.Get("/api/v1/correlation", s.handleCorrelation)
		r.Get("/api/v1/allowlist", s.handleAllowlist)
		r.Get("/api/v1/metrics/available", s.handleAvailableMetrics)
		r.Put("/api/v1/metrics/visibility", s.handleSaveMetricVisibility)
		r.Put("/api/v1/metrics/enabled", s.handleSaveMetricEnabled)
		r.Put("/api/v1/preferences/front-page-heroes", s.handleSaveFrontPageHeroes)
		r.Get("/api/v1/preferences/max-heart-rate", s.handleMaxHeartRate)
		r.Put("/api/v1/preferences/max-heart-rate", s.handleSaveMaxHeartRate)
		r.Get("/api/v1/preferences/units", s.handleUnits)
		r.Put("/api/v1/preferences/units", s.handleSaveUnits)
		r.Get("/api/v1/preferences/nutrition-page", s.handleNutritionPage)
		r.Put("/api/v1/preferences/nutrition-page", s.handleSaveNutritionPage)
		r.Get("/api/v1/preferences/birth-date", s.handleBirthDate)
		r.Put("/api/v1/preferences/birth-date", s.handleSaveBirthDate)

		// Health data endpoints
		r.Get("/api/v1/ecg", s.handleGetECGRecordings)
		r.Get("/api/v1/audiograms", s.handleGetAudiograms)
		r.Get("/api/v1/activity-summaries", s.handleGetActivitySummaries)
		r.Get("/api/v1/medications", s.handleGetMedications)
		r.Get("/api/v1/vision-prescriptions", s.handleGetVisionPrescriptions)
		r.Get("/api/v1/state-of-mind", s.handleGetStateOfMind)
		r.Get("/api/v1/category-samples", s.handleGetCategorySamples)

		// Alert channel — configuration, state and a manual test. One channel
		// serves the whole instance, so these are for admins (instanceAdmin).
		r.Get("/api/v1/alerts", s.handleAlertSettings)
		r.Put("/api/v1/alerts", s.handleSaveAlertSettings)
		r.Post("/api/v1/alerts/test", s.handleTestAlert)

		// Settings / admin endpoints
		r.Post("/api/v1/training-metrics/rebuild", s.handleRebuildTrainingMetrics)
		r.Get("/api/v1/stats", s.handleStats)
		r.Get("/api/v1/import-logs", s.handleImportLogs)

		// Source priority configuration
		r.Route("/api/v1/source-priority", func(r chi.Router) {
			r.Get("/", s.handleGetSourcePriorities)
			r.Put("/", s.handleUpsertSourcePriority)
			r.Delete("/{category}", s.handleDeleteSourcePriority)
		})

		// Oura integration
		r.Route("/api/v1/oura", func(r chi.Router) {
			r.Get("/status", s.handleOuraStatus)
			r.Put("/credentials", s.handleOuraCredentials)
			r.Post("/authorize", s.handleOuraAuthorize)
			r.Post("/sync", s.handleOuraSync)
			r.Delete("/disconnect", s.handleOuraDisconnect)
		})
		r.Get("/oura/callback", s.handleOuraCallback)

		// Withings integration
		r.Route("/api/v1/withings", func(r chi.Router) {
			r.Get("/status", s.handleWithingsStatus)
			r.Put("/credentials", s.handleWithingsCredentials)
			r.Post("/authorize", s.handleWithingsAuthorize)
			r.Post("/sync", s.handleWithingsSync)
			r.Delete("/disconnect", s.handleWithingsDisconnect)
		})
		r.Get("/withings/callback", s.handleWithingsCallback)

		// WHOOP integration
		r.Route("/api/v1/whoop", func(r chi.Router) {
			r.Get("/status", s.handleWhoopStatus)
			r.Put("/credentials", s.handleWhoopCredentials)
			r.Post("/authorize", s.handleWhoopAuthorize)
			r.Post("/sync", s.handleWhoopSync)
			r.Delete("/disconnect", s.handleWhoopDisconnect)
		})
		r.Get("/whoop/callback", s.handleWhoopCallback)

		// Hevy integration
		r.Route("/api/v1/hevy", func(r chi.Router) {
			r.Get("/status", s.handleHevyStatus)
			r.Put("/credentials", s.handleHevyCredentials)
			r.Post("/sync", s.handleHevySync)
			r.Delete("/disconnect", s.handleHevyDisconnect)
		})

		// openGym integration
		r.Route("/api/v1/opengym", func(r chi.Router) {
			r.Get("/status", s.handleOpenGymStatus)
			r.Put("/pair", s.handleOpenGymPair)
			r.Post("/sync", s.handleOpenGymSync)
			r.Delete("/disconnect", s.handleOpenGymDisconnect)
		})
	})
}

// SetFrontend mounts the embedded SPA filesystem.
// Unmatched routes serve index.html for client-side routing.
// Hashed assets get long cache; index.html is never cached.
func (s *Server) SetFrontend(webFS fs.FS) {
	fileServer := http.FileServerFS(webFS)

	s.router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path[1:] // strip leading /

		// API and well-known paths must not fall through to the SPA. Neither
		// must auth/: without application login its 404 is how /login learns
		// that there is nothing to sign in to.
		if strings.HasPrefix(path, "api/") || strings.HasPrefix(path, "auth/") || strings.HasPrefix(path, "app-login/") || strings.HasPrefix(path, ".well-known/") {
			http.NotFound(w, r)
			return
		}

		// Try to serve the exact file first
		f, err := webFS.Open(path)
		if err == nil {
			_ = f.Close()
			// Vite hashed assets (assets/*) are immutable — cache forever.
			// Everything else (index.html) must not be cached.
			if len(path) > 7 && path[:7] == "assets/" {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for SPA routing
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		r.URL.Path = "/"
		fileServer.ServeHTTP(w, r)
	})
}
