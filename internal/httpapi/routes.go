package httpapi

import (
	"context"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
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
	if deps.Tools == nil && deps.Store != nil {
		deps.Tools = adapters.NewRegistry(adapters.Config{
			GeminiAPIKey: cfg.GeminiAPIKey,
			SearchModel:  cfg.SearchModel,
			ImageModel:   cfg.ImageModel,
		}, deps.Store)
	}
	if deps.Telemetry == nil && deps.Store != nil {
		deps.Telemetry = telemetry.NewRecorder(deps.Store.DB())
	}

	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery())

	r.GET("/healthz", func(c *gin.Context) {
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
		r.POST("/api/auth/lock", deps.Auth.Lock)
		r.GET("/api/history", deps.Auth.RequireSession(), RequireMember(), deps.Auth.History)
		r.GET("/api/telemetry/summary", deps.Auth.RequireSession(), NewTelemetrySummaryHandler(deps))
		r.POST("/api/chat", deps.Auth.RequireSession(), NewChatHandler(cfg, deps))
		r.POST("/api/tools", deps.Auth.RequireSession(), NewToolsHandler(deps.Tools, deps.Telemetry))
		r.POST("/api/tools/confirm", deps.Auth.RequireSession(), NewToolConfirmHandler(deps.Tools, deps.Telemetry))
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
	}

	liveAuth := deps.LiveAuth
	if liveAuth == nil && deps.Auth != nil {
		liveAuth = deps.Auth.LiveAuth
	}
	r.GET("/live", UpgradeLiveHandlerWithTelemetry(cfg, deps.LiveDialer, liveAuth, deps.Telemetry, deps.Tools))

	apiNotFound := func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"code":    "not_found",
				"message": "api endpoint not found",
			},
		})
	}

	serveStatic := newStaticHandler(cfg.WebDir)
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
