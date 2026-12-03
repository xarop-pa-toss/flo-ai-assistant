package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const maxToolBodyBytes = 1 << 20

type toolInvokeRequest struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
}

type toolConfirmRequest struct {
	RequestID string `json:"requestId"`
	Approve   bool   `json:"approve"`
}

// NewToolsHandler handles POST /api/tools.
func NewToolsHandler(registry *tools.Registry) gin.HandlerFunc {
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
		result, err := registry.Invoke(c.Request.Context(), body.Tool, body.Input, actor)
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "tool_failed", "the tool could not be invoked")
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": result})
	}
}

// NewToolConfirmHandler handles POST /api/tools/confirm.
func NewToolConfirmHandler(registry *tools.Registry) gin.HandlerFunc {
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
		if body.Approve {
			result, err = registry.Manager().Approve(body.RequestID, actor)
		} else {
			result = registry.Manager().Cancel(body.RequestID, actor)
		}
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "tool_failed", "the confirmed action could not be executed")
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": result})
	}
}
