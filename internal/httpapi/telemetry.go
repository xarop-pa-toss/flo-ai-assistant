package httpapi

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// NewTelemetrySummaryHandler returns the GET /api/telemetry/summary handler.
// It serves aggregates only: guests are denied, the owner sees the whole
// household, and every other member sees only their own user_id.
func NewTelemetrySummaryHandler(deps RouterDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a session is required")
			return
		}
		if actor.Role == auth.RoleGuest || actor.UserID == "" {
			writeAPIError(c, http.StatusForbidden, "guest_forbidden", "guests cannot read household telemetry")
			return
		}
		if deps.Store == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "store_unavailable", "telemetry storage is not configured")
			return
		}

		var scope *string
		if actor.Role != auth.RoleOwner {
			userID := actor.UserID
			scope = &userID
		}
		days, err := parseTelemetryDays(c.Query("days"))
		if err != nil {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "days must be a positive integer")
			return
		}
		summary, err := store.SummarizeTelemetry(c.Request.Context(), deps.Store.DB(), store.TelemetryQuery{
			Days:   days,
			Now:    time.Now(),
			UserID: scope,
		})
		if err != nil {
			log.Printf("telemetry summary warning: %v", err)
			writeAPIError(c, http.StatusInternalServerError, "telemetry_failed", "telemetry is unavailable")
			return
		}
		c.JSON(http.StatusOK, summary)
	}
}

// parseTelemetryDays reads ?days=N. An absent value defaults to the full
// 15-day window, values above it clamp, and unparsable/non-positive values are
// rejected instead of silently meaning 15.
func parseTelemetryDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return store.TelemetryWindowDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days <= 0 {
		return 0, fmt.Errorf("invalid days %q", raw)
	}
	if days > store.TelemetryWindowDays {
		return store.TelemetryWindowDays, nil
	}
	return days, nil
}

// recordChatEvent queues one chat model call. Telemetry is best-effort and
// non-blocking, so the handler cannot stall on a slow SQLite writer.
func recordChatEvent(recorder *telemetry.Recorder, actor auth.AuthSession, model string, usage gemini.Usage, latency time.Duration, code string) {
	if recorder == nil {
		return
	}
	recorder.Enqueue(telemetry.Event{
		UserID:       actor.UserID,
		Kind:         telemetry.KindChat,
		Model:        model,
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
		LatencyMS:    latency.Milliseconds(),
		OK:           code == "",
		Code:         code,
	})
}

// recordToolEvent queues one tool invocation, including the confirmation-gated
// path. A nil recorder never changes the tool result.
func recordToolEvent(recorder *telemetry.Recorder, actor auth.AuthSession, name string, result tools.ToolResult, invokeErr error, latency time.Duration) {
	if recorder == nil {
		return
	}
	code := ""
	ok := invokeErr == nil
	if result.Error != nil {
		ok = false
		code = result.Error.Code
	} else if invokeErr != nil {
		code = "tool_failed"
	}
	toolName := result.Tool
	if toolName == "" {
		toolName = name
	}
	recorder.Enqueue(telemetry.Event{
		UserID:    actor.UserID,
		Kind:      telemetry.KindTool,
		Tool:      toolName,
		LatencyMS: latency.Milliseconds(),
		OK:        ok,
		Code:      code,
	})
}
