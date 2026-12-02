package httpapi

import (
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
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
	r.POST("/api/chat", NewChatHandler(cfg, deps))

	liveAuth := deps.LiveAuth
	if liveAuth == nil {
		liveAuth = phase5PlaceholderAuthenticator
		log.Printf("WARNING: /live is using the Phase 5 placeholder authenticator; devices are bound as guests until session/PIN validation is implemented")
	}
	r.GET("/live", UpgradeLiveHandler(cfg, deps.LiveDialer, liveAuth))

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
