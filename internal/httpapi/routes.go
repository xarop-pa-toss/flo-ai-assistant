package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters"
)

// NewRouter assembles the HTTP transport routes for Flo with the real Gemini client.
func NewRouter(cfg config.Config) *gin.Engine {
	return NewRouterWithDeps(cfg, RouterDeps{ChatClient: gemini.NewClient(cfg.GeminiAPIKey)})
}

// NewRouterWithDeps assembles the HTTP transport routes with injectable dependencies.
func NewRouterWithDeps(cfg config.Config, deps RouterDeps) *gin.Engine {
	if deps.ChatClient == nil {
		deps.ChatClient = gemini.NewClient(cfg.GeminiAPIKey)
	}
	if deps.LiveDialer == nil && strings.TrimSpace(cfg.GeminiAPIKey) != "" {
		deps.LiveDialer = gemini.NewFloLiveDialer(cfg.GeminiAPIKey)
	}
	if deps.Store == nil {
		db, err := store.Open(context.Background(), cfg.DBPath)
		if err != nil {
			log.Printf("WARNING: session store unavailable: %v", err)
		} else {
			deps.Store = store.New(db)
		}
	}
	if deps.Conversations == nil && deps.Store != nil {
		deps.Conversations = conversation.New(deps.Store)
	}
	if deps.Auth == nil && deps.Store != nil {
		deps.Auth = NewAuthHandlersWithConversations(cfg, deps.Store, deps.Conversations)
	}
	if deps.Navidrome == nil && cfg.NavidromeEnabled() {
		client, err := navidrome.New(navidrome.Config{URL: cfg.NavidromeURL, User: cfg.NavidromeUser, Password: cfg.NavidromePassword})
		if err != nil {
			log.Printf("WARNING: remote music library unavailable: %v", err)
		} else {
			deps.Navidrome = client
		}
	}
	if deps.Soulbeet == nil && cfg.SoulbeetMCPURL != "" && deps.Store != nil {
		svc, err := mcp.NewService(cfg.SoulbeetMCPURL, deps.Store, cfg.DataKey)
		if err != nil {
			log.Printf("WARNING: Soulbeet integration unavailable: %v", err)
		} else {
			deps.Soulbeet = svc
		}
	}
	if deps.ProviderSettings == nil && deps.Store != nil {
		deps.ProviderSettings = provider.NewSettings(deps.Store, cfg.DataKey, cfg)
	}
	if deps.Tools == nil && deps.Store != nil {
		toolCfg := adapters.Config{
			GeminiAPIKey:     cfg.GeminiAPIKey,
			SearchModel:      cfg.SearchModel,
			ImageModel:       cfg.ImageModel,
			MusicLibrary:     deps.MusicLibrary,
			MusicSources:     cfg.MusicSources,
			DefaultMusicGain: cfg.MusicDefaultGain,
			DataKey:          cfg.DataKey,
		}
		if deps.Soulbeet.Enabled() {
			toolCfg.Soulbeet = deps.Soulbeet
		}
		toolCfg.Navidrome = deps.Navidrome
		if deps.ProviderSettings != nil {
			toolCfg.FunctionModel = deps.ProviderSettings.FunctionModel
		}
		deps.Tools = adapters.NewRegistry(toolCfg, deps.Store)
	}
	if deps.Telemetry == nil && deps.Store != nil {
		deps.Telemetry = telemetry.NewRecorder(deps.Store.DB())
	}
	r := gin.New()
	if err := r.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		log.Printf("WARNING: invalid FLO_TRUSTED_PROXIES, trusting no proxy: %v", err)
		_ = r.SetTrustedProxies(nil)
	}
	if len(cfg.TrustedProxies) == 0 && cfg.SecureCookies {
		log.Printf("WARNING: FLO_TRUSTED_PROXIES is empty while FLO_SECURE_COOKIES=true; a TLS-terminating proxy is in front, so every request appears to come from the proxy's IP until FLO_TRUSTED_PROXIES lists it (the 20-failure per-IP PIN bucket will be household-global)")
	}
	// Response buffering must be installed before recovery: a panic unwinds
	// through Recovery's AbortWithStatus, and the buffer's deferred flush is
	// what publishes the recorded status (500) to the real writer.
	installResponseMiddleware(r)

	r.GET("/healthz", func(c *gin.Context) {
		if deps.Auth == nil || deps.Tools == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status": "degraded",
				"reason": "session store unavailable",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// POST /api/chat is registered as a concrete route. Gin cannot mix a
	// concrete /api/chat route with an /api/*path catch-all (it panics with
	// "catch-all conflicts"), so every other /api/* request is answered with
	// the same typed JSON 404 from NoRoute below.
	if deps.Auth != nil {
		r.GET("/api/auth/config", deps.Auth.Config)
		r.POST("/api/auth/pin", deps.Auth.PIN)
		r.POST("/api/auth/guest", deps.Auth.Guest)
		r.GET("/api/auth/session", deps.Auth.RequireSession(), deps.Auth.Session)
		r.POST("/api/auth/lock", deps.Auth.RequireSession(), deps.Auth.Lock)
		r.GET("/api/history", deps.Auth.RequireSession(), RequireMember(), deps.Auth.History)
		r.GET("/api/hub/services", deps.Auth.RequireSession(), RequireMember(), NewHubServicesHandler(deps.Hub))
		r.POST("/api/hub/refresh", deps.Auth.RequireSession(), RequireMember(), NewHubRefreshHandler(deps.Hub))
		r.POST("/api/hub/health", deps.Auth.RequireSession(), RequireMember(), NewHubHealthHandler())
		r.GET("/api/telemetry/summary", deps.Auth.RequireSession(), RequireMember(), NewTelemetrySummaryHandler(deps))
		r.POST("/api/chat", deps.Auth.RequireSession(), NewChatHandler(cfg, deps))
		r.GET("/api/music/sources", deps.Auth.RequireSession(), requireMusicMember(), NewMusicSourcesHandler(cfg.MusicSources, deps.MusicRadio, deps.Navidrome != nil))
		mcpElevate := requireElevationAt(cfg.AdminElevationTTL, mcpClock(deps.AdminNow))
		r.GET("/api/mcp/status", deps.Auth.RequireSession(), RequireOwner(), NewMCPStatusHandler(deps))
		r.POST("/api/mcp/connect", deps.Auth.RequireSession(), RequireOwner(), mcpElevate, NewMCPConnectHandler(cfg, deps))
		r.POST("/api/mcp/disconnect", deps.Auth.RequireSession(), RequireOwner(), mcpElevate, NewMCPDisconnectHandler(deps))
		r.POST("/api/music/gain", deps.Auth.RequireSession(), requireMusicMember(), NewMusicGainHandler(deps.Store))
		r.GET("/api/music/track/:id", requireTrackSession(deps.Store), requireMusicMember(), NewMusicTrackHandler(deps.MusicLibrary, musiclib.TrackTokenKey(cfg.DataKey)))
		r.GET("/api/music/remote/:id", requireTrackSession(deps.Store), requireMusicMember(), NewRemoteTrackHandler(deps.Navidrome, musiclib.TrackTokenKey(cfg.DataKey)))
		r.GET("/api/music/library", deps.Auth.RequireSession(), requireMusicMember(), NewMusicLibraryHandler(deps.MusicLibrary, cfg.MusicUploadMaxBytes))
		r.POST("/api/music/library", deps.Auth.RequireSession(), requireMusicMember(), RequireOwner(), NewMusicLibraryUploadHandler(deps.MusicLibrary, cfg.MusicUploadMaxBytes))
		r.DELETE("/api/music/library/:id", deps.Auth.RequireSession(), requireMusicMember(), RequireOwner(), NewMusicLibraryDeleteHandler(deps.MusicLibrary))
		r.GET("/api/music/favourites", deps.Auth.RequireSession(), requireMusicMember(), NewMusicFavouritesHandler(deps.Store, cfg.MusicSources))
		r.POST("/api/music/favourites", deps.Auth.RequireSession(), requireMusicMember(), NewMusicFavouriteAddHandler(deps.Store, cfg.MusicSources))
		r.DELETE("/api/music/favourites/:source", deps.Auth.RequireSession(), requireMusicMember(), NewMusicFavouriteRemoveHandler(deps.Store))
		r.POST("/api/tools", deps.Auth.RequireSession(), NewToolsHandler(deps.Tools, deps.Telemetry))
		r.POST("/api/tools/confirm", deps.Auth.RequireSession(), NewToolConfirmHandler(deps.Tools, deps.Telemetry))

		registerAdminRoutes(r, deps)
	} else {
		r.POST("/api/chat", func(c *gin.Context) {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		})
		r.POST("/api/tools", func(c *gin.Context) {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		})
		r.POST("/api/tools/confirm", func(c *gin.Context) {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		})
		r.GET("/api/telemetry/summary", func(c *gin.Context) {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		})
		registerAdminRoutes(r, deps)
	}

	liveAuth := deps.LiveAuth
	if liveAuth == nil && deps.Auth != nil {
		liveAuth = deps.Auth.LiveAuth
	}
	r.GET("/live", UpgradeLiveHandlerWithContext(cfg, deps.LiveDialer, liveAuth, deps.Telemetry, deps.Store, deps.Tools))

	apiNotFound := func(c *gin.Context) {
		writeAPIError(c, http.StatusNotFound, "not_found", "api endpoint not found")
	}

	serveStatic := newStaticHandler(cfg.WebDir)
	// The OAuth callback is the one MCP route without a Flo session: the
	// browser arrives here from the music server's own consent page. It is
	// still guarded by the single-use, PKCE-bound state stored server-side.
	r.GET(mcpCallbackPath, NewMCPOAuthCallbackHandler(deps))

	r.NoRoute(func(c *gin.Context) {
		if isAPIPath(c.Request.URL.Path) {
			apiNotFound(c)
			return
		}
		serveStatic(c)
	})
	return r
}

// isAPIPath reports whether p addresses the JSON API namespace. It is
// case-insensitive so /API/... cannot fall through to the SPA handler.
func isAPIPath(p string) bool {
	p = strings.ToLower(p)
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// mcpClock picks the admin console clock when a test injects one, so the
// elevation gate and the rest of the admin surface agree on "now".
func mcpClock(override func() time.Time) func() time.Time {
	if override != nil {
		return override
	}
	return time.Now
}

// registerAdminRoutes wires the admin console foundation. A router built
// without auth or a store still owns these paths, answering a typed 503 rather
// than falling through to the generic 404: an operator must be able to tell
// "not configured" from "route missing".
func registerAdminRoutes(r *gin.Engine, deps RouterDeps) {
	paths := adminRoutePaths()
	if deps.Auth == nil || deps.Store == nil {
		for _, route := range paths {
			path := route
			r.Handle(path.method, path.path, func(c *gin.Context) {
				writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
			})
		}
		return
	}

	handlers := NewAdminHandlers(deps.Store, nil, nil, deps.AdminNow)
	requireSession := deps.Auth.RequireSession()

	r.POST("/api/admin/elevate", requireSession, RequireAdmin(), handlers.Elevate)
	r.GET("/api/admin/state", requireSession, RequireAdmin(), handlers.State)
	r.POST("/api/admin/lock", requireSession, RequireAdmin(), handlers.Lock)
	r.GET("/api/admin/config", requireSession, RequireAdmin(), handlers.Config)
	r.PATCH("/api/admin/settings", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), handlers.PatchSettings)
	r.POST("/api/admin/settings/:key/reset", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), handlers.ResetSetting)
	r.GET("/api/admin/audit", requireSession, RequireAdmin(), handlers.Audit)

	// The former /api/settings surface, absorbed under the admin prefix. The
	// handlers are unchanged; only the gate and the paths moved.
	if deps.ProviderSettings != nil {
		settings := NewProviderSettingsHandlers(config.Config{AdminElevationTTL: auth.AdminElevationTTL}, deps.Store, deps.ProviderSettings)
		r.GET("/api/admin/provider", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), settings.GetProvider)
		r.PUT("/api/admin/provider/key", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), settings.SetProviderKey)
		r.PATCH("/api/admin/provider", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), settings.PatchProvider)
		r.GET("/api/admin/usage", requireSession, RequireAdmin(), handlers.RequireAdminElevation(), settings.GetUsage)
	} else {
		for _, route := range adminProviderFallbacks() {
			route(r)
		}
	}
}

type adminRoute struct{ method, path string }

func adminRoutePaths() []adminRoute {
	return []adminRoute{
		{http.MethodPost, "/api/admin/elevate"},
		{http.MethodGet, "/api/admin/state"},
		{http.MethodPost, "/api/admin/lock"},
		{http.MethodGet, "/api/admin/config"},
		{http.MethodPatch, "/api/admin/settings"},
		{http.MethodPost, "/api/admin/settings/:key/reset"},
		{http.MethodGet, "/api/admin/audit"},
		{http.MethodGet, "/api/admin/provider"},
		{http.MethodPut, "/api/admin/provider/key"},
		{http.MethodPatch, "/api/admin/provider"},
		{http.MethodGet, "/api/admin/usage"},
	}
}

// adminProviderFallbacks keeps the provider paths typed when provider wiring is
// absent.
func adminProviderFallbacks() []func(*gin.Engine) {
	paths := []adminRoute{
		{http.MethodGet, "/api/admin/provider"},
		{http.MethodPut, "/api/admin/provider/key"},
		{http.MethodPatch, "/api/admin/provider"},
		{http.MethodGet, "/api/admin/usage"},
	}
	routes := make([]func(*gin.Engine), 0, len(paths))
	for _, path := range paths {
		route := path
		routes = append(routes, func(r *gin.Engine) {
			r.Handle(route.method, route.path, providerUnavailable)
		})
	}
	return routes
}

// installResponseMiddleware wires response buffering ahead of panic recovery so
// both a normal handler and a recovering panic publish a typed JSON body.
func installResponseMiddleware(r *gin.Engine) {
	r.Use(apiResponseHeaders())
	r.Use(gin.CustomRecovery(func(c *gin.Context, recovered any) {
		log.Printf("panic recovered on %s %s: %v", c.Request.Method, c.Request.URL.Path, recovered)
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "internal server error")
	}))
}

// apiResponseHeaders marks JSON API responses non-cacheable and mirrors the
// body's requestId into X-Request-Id. It buffers only API responses so it can
// read the id the handler wrote without changing the wire body. Track streaming
// is exempt: buffering an audio file would hold it in memory and no-store would
// defeat Range caching.
func apiResponseHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isAPIPath(c.Request.URL.Path) || isMusicTrackPath(c.Request.URL.Path) || streamsChatResponse(c.Request) {
			c.Next()
			return
		}
		c.Header("Cache-Control", "no-store")
		buffer := &bufferedResponseWriter{ResponseWriter: c.Writer, status: http.StatusOK}
		c.Writer = buffer
		// The flush is deferred because a panic unwinds through c.Next(): the
		// buffered status and body must still reach the real writer, otherwise
		// the recovery response would be an empty 200.
		defer func() {
			if id := responseRequestID(buffer.body.Bytes()); id != "" {
				c.Header("X-Request-Id", id)
			}
			c.Writer = buffer.ResponseWriter
			buffer.ResponseWriter.WriteHeader(buffer.status)
			if buffer.body.Len() > 0 {
				_, _ = buffer.ResponseWriter.Write(buffer.body.Bytes())
			}
		}()
		c.Next()
	}
}

// streamsChatResponse reports a chat turn that asked for the NDJSON body.
// Buffering it would hold the reply until TTS finished, which is exactly the
// wait the streamed contract exists to remove.
func streamsChatResponse(r *http.Request) bool {
	return r.URL.Path == "/api/chat" && AcceptsNDJSON(r.Header.Get("Accept"))
}

// bufferedResponseWriter captures an API handler's status and body so the
// middleware can add headers before anything reaches the client.
type bufferedResponseWriter struct {
	gin.ResponseWriter
	status  int
	written bool
	body    bytes.Buffer
}

func (w *bufferedResponseWriter) WriteHeader(code int) {
	w.status = code
	w.written = true
}

// WriteHeaderNow records the implicit 200 instead of flushing the embedded
// writer, which would publish the status before the buffer is released.
func (w *bufferedResponseWriter) WriteHeaderNow() {
	w.written = true
}

func (w *bufferedResponseWriter) Write(data []byte) (int, error) {
	w.written = true
	return w.body.Write(data)
}

func (w *bufferedResponseWriter) WriteString(s string) (int, error) {
	w.written = true
	return w.body.WriteString(s)
}

func (w *bufferedResponseWriter) Status() int { return w.status }

func (w *bufferedResponseWriter) Size() int { return w.body.Len() }

func (w *bufferedResponseWriter) Written() bool { return w.written }

// responseRequestID extracts the body requestId, accepting both the top-level
// tool result shape and the nested API error envelope.
func responseRequestID(body []byte) string {
	var probe struct {
		RequestID string `json:"requestId"`
		Error     struct {
			RequestID string `json:"requestId"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	if probe.RequestID != "" {
		return probe.RequestID
	}
	return probe.Error.RequestID
}
