package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

// NewRouter assembles the HTTP transport routes for Flo.
func NewRouter(cfg config.Config) *gin.Engine {
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	apiNotFound := func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"code":    "not_found",
				"message": "api endpoint not found",
			},
		})
	}
	r.Any("/api", apiNotFound)
	r.Any("/api/*path", apiNotFound)

	r.NoRoute(newStaticHandler(cfg.WebDir))
	return r
}
