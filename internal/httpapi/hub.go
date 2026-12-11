package httpapi

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
)

// NewHubServicesHandler answers GET /api/hub/services with the hostnames the
// Caddy box publishes.
//
// The drawer's captions stay in src/hub/services.ts; this endpoint only adds
// hostnames that file does not know about yet. It always answers 200 — an
// unconfigured or unreachable exporter is not an error, it just means the
// hand-written list is the whole hub — so the frontend never needs a fallback
// branch beyond "hosts is empty".
func NewHubServicesHandler(discoverer *hub.Discoverer) gin.HandlerFunc {
	return func(c *gin.Context) {
		status := discoverer.Snapshot()
		fetchedAt := ""
		if !status.FetchedAt.IsZero() {
			fetchedAt = status.FetchedAt.UTC().Format(time.RFC3339)
		}
		errText := ""
		if status.Err != nil {
			errText = status.Err.Error()
		}
		c.JSON(http.StatusOK, gin.H{
			"hosts":     status.Hosts,
			"fetchedAt": fetchedAt,
			"error":     errText,
		})
	}
}
