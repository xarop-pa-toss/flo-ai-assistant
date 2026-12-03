// Package adaptutil holds small, dependency-free helpers shared by the tool
// adapters. It deliberately does not import any adapter package.
package adaptutil

import (
	"encoding/json"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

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

// BadInput is the standard typed validation failure.
func BadInput(tool, message string) tools.ToolResult {
	return Error(tool, "bad_input", message, "I couldn't understand the details for that.")
}

// NotFound is the standard typed missing-row failure.
func NotFound(tool, what string) tools.ToolResult {
	return Error(tool, "not_found", what+" was not found", "I couldn't find that.")
}

// Internal is the standard typed store/internal failure. The message must not
// contain credentials or raw user data.
func Internal(tool, message string) tools.ToolResult {
	return Error(tool, "internal_error", message, "Something went wrong while I was doing that.")
}
