package httpapi

import (
	"context"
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

// maxHubHealthBodyBytes bounds the probe request. Thirty-two hostnames are a
// few hundred bytes; anything much larger is not a drawer asking.
const maxHubHealthBodyBytes = 8 << 10

// hubHealthBody is the wire shape of POST /api/hub/health: one row per valid
// host, in request order.
type hubHealthBody struct {
	Hosts []hubProbeBody `json:"hosts"`
}

type hubProbeBody struct {
	Host  string `json:"host"`
	Up    bool   `json:"up"`
	Code  int    `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// hubHealthRequest is what the drawer sends: the hosts it is about to draw.
type hubHealthRequest struct {
	Hosts []string `json:"hosts"`
}

// HubHealthCheck is the probe the health route runs. It exists as a parameter so
// the route can be tested without dialling anything, and so a future caller can
// swap in a cached round.
type HubHealthCheck func(ctx context.Context, hosts []string) []hub.Probe

// NewHubHealthHandler answers POST /api/hub/health with a liveness probe per
// host.
//
// The caller sends the list because the display list does not exist server-side:
// captions live in src/hub/services.ts, and discovery only knows the hosts Caddy
// publishes. Probing the union here would mean copying the hand-written list
// into Go and keeping two lists honest. Every entry is revalidated as a bare
// hostname (no IP literal, no port, no scheme), so the endpoint cannot be used
// to make the box dial arbitrary addresses, and the round is capped and bounded
// so a member cannot turn it into a flood.
//
// It answers 200 for every valid request — down hosts are the answer, not an
// error — and only 400 for a body that is not JSON.
func NewHubHealthHandler() gin.HandlerFunc {
	return NewHubHealthHandlerWith(hub.CheckHealth)
}

// NewHubHealthHandlerWith builds the same route around a supplied probe.
func NewHubHealthHandlerWith(check HubHealthCheck) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxHubHealthBodyBytes)
		var body hubHealthRequest
		if err := c.ShouldBindJSON(&body); err != nil {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		probes := check(c.Request.Context(), body.Hosts)
		out := make([]hubProbeBody, 0, len(probes))
		for _, result := range probes {
			out = append(out, hubProbeBody{
				Host:  result.Host,
				Up:    result.Up,
				Code:  result.Code,
				Error: result.Err,
			})
		}
		c.JSON(http.StatusOK, hubHealthBody{Hosts: out})
	}
}
