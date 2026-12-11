package httpapi

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
)

// hubServicesBody is the wire shape shared by the read and the refresh routes.
// `enabled` lets the drawer hide the refresh button on a box that never
// configured an exporter, where the hand-written list is all there is.
type hubServicesBody struct {
	Enabled   bool     `json:"enabled"`
	Hosts     []string `json:"hosts"`
	FetchedAt string   `json:"fetchedAt"`
	Error     string   `json:"error"`
}

func hubServicesResponse(discoverer *hub.Discoverer) hubServicesBody {
	status := discoverer.Snapshot()
	body := hubServicesBody{Enabled: discoverer.Enabled(), Hosts: status.Hosts}
	if !status.FetchedAt.IsZero() {
		body.FetchedAt = status.FetchedAt.UTC().Format(time.RFC3339)
	}
	if status.Err != nil {
		body.Error = status.Err.Error()
	}
	return body
}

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
		c.JSON(http.StatusOK, hubServicesResponse(discoverer))
	}
}

// NewHubRefreshHandler answers POST /api/hub/refresh: one fetch right now, for
// the moment after the operator adds a site. It mirrors the read route's
// contract — 200 with the outcome in the body — so a household member sees
// "the Caddy box did not answer" instead of a bare failed request, and the
// previous list stays on screen.
func NewHubRefreshHandler(discoverer *hub.Discoverer) gin.HandlerFunc {
	return func(c *gin.Context) {
		if discoverer.Enabled() {
			// The request context bounds the fetch: closing the drawer must not
			// leave a goroutine waiting on the other LXC.
			_ = discoverer.Refresh(c.Request.Context())
		}
		c.JSON(http.StatusOK, hubServicesResponse(discoverer))
	}
}
