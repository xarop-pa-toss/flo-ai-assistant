// Package adaptutil holds small, dependency-free helpers shared by the tool
// adapters. It deliberately does not import any adapter package.
package adaptutil

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// MaxInputRunes bounds free-text tool inputs. It matches the 500-rune title
// cap the todo/calendar adapters already enforced and keeps queries far below
// the /api/chat content limit.
const MaxInputRunes = 500

// MaxIDRunes bounds opaque ids before they reach SQLite.
const MaxIDRunes = 64

// ClampString trims a free-text value and reports a field-relative problem.
// An empty problem string means the value is usable.
func ClampString(value string, maxRunes int) (string, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", "is required"
	}
	if maxRunes > 0 && utf8.RuneCountInString(trimmed) > maxRunes {
		return "", fmt.Sprintf("must be at most %d characters", maxRunes)
	}
	return trimmed, ""
}

// ClampID validates a generated id of the form "<prefix>_<32 hex>".
func ClampID(prefix, value string) (string, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", "is required"
	}
	if len(trimmed) > MaxIDRunes || !strings.HasPrefix(trimmed, prefix+"_") {
		return "", "is invalid"
	}
	hex := trimmed[len(prefix)+1:]
	if len(hex) != 32 {
		return "", "is invalid"
	}
	for _, r := range hex {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return "", "is invalid"
		}
	}
	return trimmed, ""
}

// RequireFuture rejects a timestamp that is not strictly in the future.
func RequireFuture(value, now time.Time) error {
	if !value.After(now) {
		return fmt.Errorf("must be in the future")
	}
	return nil
}

// Result builds a successful tool result. Detail is marshaled to JSON; a nil
// or unencodable detail becomes {}.
func Result(tool, spoken string, detail any) tools.ToolResult {
	raw := json.RawMessage("{}")
	if detail != nil {
		if encoded, err := json.Marshal(detail); err == nil {
			raw = encoded
		}
	}
	return tools.ToolResult{Tool: tool, Spoken: spoken, Detail: raw}
}

// Error builds a typed tool failure with a spoken fallback.
func Error(tool, code, message, spoken string) tools.ToolResult {
	return tools.ToolResult{
		Tool:   tool,
		Spoken: spoken,
		Detail: json.RawMessage("{}"),
		Error:  &tools.ToolError{Code: code, Message: message},
	}
}

// BadInput is the standard typed validation failure. The spoken line follows
// the turn language carried on ctx by the caller.
func BadInput(lang lingo.Lang, tool, message string) tools.ToolResult {
	return Error(tool, "bad_input", message,
		lingo.T(lang, "Não consegui perceber os detalhes disso.", "I couldn't understand the details for that."))
}

// NotFound is the standard typed missing-row failure.
func NotFound(lang lingo.Lang, tool, what string) tools.ToolResult {
	return Error(tool, "not_found", what+" was not found",
		lingo.T(lang, "Não encontrei isso.", "I couldn't find that."))
}

// Internal is the standard typed store/internal failure. The message must not
// contain credentials or raw user data.
func Internal(lang lingo.Lang, tool, message string) tools.ToolResult {
	return Error(tool, "internal_error", message,
		lingo.T(lang, "Algo correu mal enquanto fazia isso.", "Something went wrong while I was doing that."))
}
