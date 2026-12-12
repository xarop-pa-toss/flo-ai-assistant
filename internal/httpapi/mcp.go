package httpapi

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
)

// mcpCallbackPath is where the music server returns the operator after
// consent. It must match the redirect URI registered through DCR, so it is a
// fixed path rather than a configurable one.
const mcpCallbackPath = "/api/mcp/oauth/callback"

// NewMCPStatusHandler reports the owner's link state. A disabled integration
// answers configured:false instead of an error, so the settings card can
// simply hide itself.
func NewMCPStatusHandler(deps RouterDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if deps.Soulbeet == nil {
			c.JSON(http.StatusOK, gin.H{"mcp": mcp.Status{}})
			return
		}
		status, err := deps.Soulbeet.Status(c.Request.Context(), sess.UserID)
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not read the Soulbeet link")
			return
		}
		c.JSON(http.StatusOK, gin.H{"mcp": status})
	}
}

// NewMCPConnectHandler starts a consent flight and returns the URL the browser
// must visit. The operator finishes the flow on the music server's own login
// page; Flo never sees the password.
func NewMCPConnectHandler(cfg config.Config, deps RouterDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if deps.Soulbeet == nil || !deps.Soulbeet.Enabled() {
			writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "the Soulbeet integration is not configured")
			return
		}
		url, err := deps.Soulbeet.StartConnect(c.Request.Context(), sess.UserID, mcpRedirectURI(cfg, c))
		switch {
		case errors.Is(err, mcp.ErrDisabled):
			writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "the Soulbeet integration is not configured")
			return
		case err != nil:
			log.Printf("mcp: connect failed: %v", err)
			// The owner is the only caller and needs the cause, not a shrug:
			// discovery, registration and redirect checks all fail here.
			writeAPIError(c, http.StatusBadGateway, "mcp_unreachable", "the music server did not accept the connection: "+strings.TrimPrefix(err.Error(), "mcp: "))
			return
		}
		c.JSON(http.StatusOK, gin.H{"authorizationUrl": url})
	}
}

// NewMCPDisconnectHandler drops the grant. It is idempotent so a repeated
// click or a stale tab still ends with an unlinked state.
func NewMCPDisconnectHandler(deps RouterDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if deps.Soulbeet == nil || !deps.Soulbeet.Enabled() {
			writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "the Soulbeet integration is not configured")
			return
		}
		if err := deps.Soulbeet.Disconnect(c.Request.Context(), sess.UserID); err != nil && !errors.Is(err, mcp.ErrDisabled) {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not disconnect Soulbeet")
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// NewMCPOAuthCallbackHandler completes a consent flight. It needs no Flo
// session: the single-use state in the URL is what binds the callback to the
// user who started it, so a session expiry during the Soulbeet login does not
// strand the grant. The browser is sent back into the app with the outcome in
// the query string; the settings card reads it (and the status route) later.
func NewMCPOAuthCallbackHandler(deps RouterDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if deps.Soulbeet == nil || !deps.Soulbeet.Enabled() {
			writeAPIError(c, http.StatusServiceUnavailable, "mcp_unavailable", "the Soulbeet integration is not configured")
			return
		}
		if denied := strings.TrimSpace(c.Query("error")); denied != "" {
			log.Printf("mcp: consent returned %q", denied)
			mcpRedirect(c, "error")
			return
		}
		state := strings.TrimSpace(c.Query("state"))
		code := strings.TrimSpace(c.Query("code"))
		if state == "" || code == "" {
			log.Print("mcp: callback without state or code")
			mcpRedirect(c, "error")
			return
		}
		userID, err := deps.Soulbeet.FinishConnect(c.Request.Context(), state, code)
		if err != nil {
			log.Printf("mcp: callback failed: %v", err)
			mcpRedirect(c, "error")
			return
		}
		log.Printf("mcp: linked Soulbeet for %s", userID)
		mcpRedirect(c, "connected")
	}
}

// mcpRedirect sends the consent tab back into the app. The outcome is a coarse
// marker; the settings card gets the detail from the status route, which never
// carries a token.
func mcpRedirect(c *gin.Context, outcome string) {
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, "/?mcp="+url.QueryEscape(outcome))
}

// mcpRedirectURI is the address the browser will reach Flo at. The music
// server registers it verbatim, so it must be https (or loopback) and stable.
func mcpRedirectURI(cfg config.Config, c *gin.Context) string {
	scheme := "http"
	if cfg.SecureCookies || c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host + mcpCallbackPath
}
