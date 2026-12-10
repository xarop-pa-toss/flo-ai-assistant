package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// MCPHandlers wires the Soulbeet OAuth connect flow. Tokens never leave the
// server: the browser only sees a consent URL and a connected/not-connected
// status.
type MCPHandlers struct {
	Manager  *mcp.Manager
	Registry *tools.Registry
	TTL      time.Duration
	Now      func() time.Time
	// RedirectURI overrides the callback derived from the request. Production
	// leaves it empty so Caddy's forwarded headers decide.
	RedirectURI string
}

func (h *MCPHandlers) now() time.Time {
	if h != nil && h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *MCPHandlers) requireElevation() gin.HandlerFunc {
	return requireElevationAt(h.TTL, h.now)
}

type mcpConnectRequest struct {
	Server string `json:"server"`
}

// Connect handles POST /api/mcp/connect: discovery, registration, PKCE, and a
// consent URL. It writes nothing when the server is not configured.
func (h *MCPHandlers) Connect(c *gin.Context) {
	if h.Manager == nil {
		writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "MCP is not configured")
		return
	}
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	var req mcpConnectRequest
	if err := decodeOptionalJSON(c, &req); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	server := strings.TrimSpace(req.Server)
	if server == "" {
		server = "soulbeet"
	}
	redirect := mcp.RedirectURI(c.Request, h.RedirectURI)
	authorizeURL, err := h.Manager.BeginConnect(c.Request.Context(), server, sess.UserID, redirect)
	if err != nil {
		writeAPIError(c, http.StatusBadGateway, "mcp_connect_failed", err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"authorizeUrl": authorizeURL, "server": server})
}

// Callback handles GET /api/mcp/oauth/callback. It is intentionally outside
// the session middleware: the signed state identifies the actor, and the
// browser arrives here from Soulbeet's consent page.
func (h *MCPHandlers) Callback(c *gin.Context) {
	if h.Manager == nil {
		c.Redirect(http.StatusFound, "/?mcp=unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	server, userID, err := h.Manager.CompleteConnect(ctx, c.Query("state"), c.Query("code"))
	if err != nil {
		c.Redirect(http.StatusFound, "/?mcp=error")
		return
	}
	discovered, err := h.Manager.SyncTools(ctx, server, userID)
	if err != nil {
		// The grant is valid; discovery can retry on the next chat turn.
		c.Redirect(http.StatusFound, "/?mcp=connected&tools=stale")
		return
	}
	if h.Registry != nil {
		mcp.Apply(h.Registry, h.Manager, mcp.ServerConfig{Name: server}, discovered)
	}
	c.Redirect(http.StatusFound, "/?mcp=connected")
}

// Status handles GET /api/mcp/status.
func (h *MCPHandlers) Status(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	servers := []gin.H{}
	if h.Manager != nil {
		info, err := h.Manager.Status(c.Request.Context(), "soulbeet", sess.UserID)
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not read the MCP grant")
			return
		}
		toolCount := 0
		if cached, err := h.Manager.CachedTools(c.Request.Context(), "soulbeet"); err == nil {
			toolCount = len(cached)
		}
		servers = append(servers, gin.H{
			"server":    info.Server,
			"connected": info.Connected,
			"needsAuth": info.NeedsAuth,
			"scope":     info.Scope,
			"expiresAt": info.ExpiresAt,
			"toolCount": toolCount,
		})
	}
	c.JSON(http.StatusOK, gin.H{"servers": servers})
}

// Disconnect handles POST /api/mcp/disconnect and removes the actor's grant.
func (h *MCPHandlers) Disconnect(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	if h.Manager == nil {
		writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "MCP is not configured")
		return
	}
	if err := h.Manager.Disconnect(c.Request.Context(), "soulbeet", sess.UserID); err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not disconnect the MCP server")
		return
	}
	c.JSON(http.StatusOK, gin.H{"disconnected": true})
}

// mcpAvailable reports whether the handlers can answer. Used by the route
// table to register fallbacks instead of 500s when MCP is not configured.
func (h *MCPHandlers) available() bool { return h != nil && h.Manager != nil }

func decodeOptionalJSON(c *gin.Context, target any) error {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return nil
	}
	return c.ShouldBindJSON(target)
}
