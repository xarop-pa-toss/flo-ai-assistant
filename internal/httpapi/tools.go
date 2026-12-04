package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const maxToolBodyBytes = 1 << 20

// requestLang resolves the language of one REST tool call from the
// Accept-Language header: a primary tag whose language prefix is "en" mirrors
// English (so "en", "en-GB" and "en-US" all match), while any other tag, an
// empty header, or a malformed one falls back to European Portuguese, the same
// default the chat path uses.
func requestLang(c *gin.Context) lingo.Lang {
	if c == nil {
		return lingo.PT
	}
	tag := c.GetHeader("Accept-Language")
	if i := strings.IndexByte(tag, ','); i >= 0 {
		tag = tag[:i]
	}
	if i := strings.IndexByte(tag, ';'); i >= 0 {
		tag = tag[:i]
	}
	tag = strings.TrimSpace(tag)
	if len(tag) >= 2 && strings.EqualFold(tag[:2], "en") {
		return lingo.EN
	}
	return lingo.PT
}

type toolInvokeRequest struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
}

type toolConfirmRequest struct {
	RequestID string `json:"requestId"`
	Approve   bool   `json:"approve"`
}

// NewToolsHandler handles POST /api/tools. An optional recorder records one
// telemetry event per invocation.
func NewToolsHandler(registry *tools.Registry, recorders ...*telemetry.Recorder) gin.HandlerFunc {
	var recorder *telemetry.Recorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	return func(c *gin.Context) {
		if registry == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "tools_unavailable", "tool runtime is not configured")
			return
		}
		actor, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a session is required")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxToolBodyBytes)
		var body toolInvokeRequest
		if err := c.ShouldBindJSON(&body); err != nil {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		start := time.Now()
		// REST callers have no decoded turn, so the language comes from the
		// request header: an English client must not queue a PT confirmation.
		ctx := lingo.WithLang(c.Request.Context(), requestLang(c))
		name := strings.TrimSpace(body.Tool)
		if name == "" {
			// Only the documented "tool" field is accepted; the old "name"
			// alias is gone so a stale client fails loudly instead of silently.
			writeAPIError(c, http.StatusBadRequest, "bad_request", "tool is required")
			return
		}
		result, err := registry.Invoke(ctx, name, body.Input, actor)
		recordToolEvent(recorder, actor, name, result, err, time.Since(start))
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "tool_failed", "the tool could not be invoked")
			return
		}
		// A guest hitting a member-only tool is an authorization failure, not
		// a successful invocation: answer 403 so REST callers and the browser
		// surface it as forbidden instead of a normal tool result.
		if result.Error != nil && result.Error.Code == "guest_tool_denied" {
			writeAPIError(c, http.StatusForbidden, result.Error.Code, result.Error.Message)
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": result})
	}
}

// NewToolConfirmHandler handles POST /api/tools/confirm.
func NewToolConfirmHandler(registry *tools.Registry, recorders ...*telemetry.Recorder) gin.HandlerFunc {
	var recorder *telemetry.Recorder
	if len(recorders) > 0 {
		recorder = recorders[0]
	}
	return func(c *gin.Context) {
		if registry == nil || registry.Manager() == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "tools_unavailable", "tool runtime is not configured")
			return
		}
		actor, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a session is required")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxToolBodyBytes)
		var body toolConfirmRequest
		if err := c.ShouldBindJSON(&body); err != nil {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		var (
			result tools.ToolResult
			err    error
		)
		start := time.Now()
		if body.Approve {
			result, err = registry.Manager().Approve(body.RequestID, actor)
		} else {
			result = registry.Manager().Cancel(body.RequestID, actor)
		}
		recordToolEvent(recorder, actor, "", result, err, time.Since(start))
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "tool_failed", "the confirmed action could not be executed")
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": result})
	}
}
