package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"google.golang.org/genai"
)

const maxToolRounds = 3

// runToolChat performs up to maxToolRounds Gemini function-call round trips.
// A destructive call stops immediately and is returned as a pending
// confirmation so the UI can ask the user. Usage is aggregated across every
// round trip and every tool call is recorded as one telemetry event.
func runToolChat(
	ctx context.Context,
	caller gemini.FunctionCaller,
	model string,
	messages []gemini.Message,
	decls []*genai.FunctionDeclaration,
	registry *tools.Registry,
	actor auth.AuthSession,
	recorder *telemetry.Recorder,
) (string, []tools.ToolResult, gemini.Usage, error) {
	contents := make([]*genai.Content, 0, len(messages)+maxToolRounds*2)
	for _, msg := range messages {
		var role genai.Role = genai.RoleUser
		if strings.EqualFold(msg.Role, "assistant") {
			role = genai.RoleModel
		}
		contents = append(contents, genai.NewContentFromText(msg.Content, role))
	}
	config := &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(gemini.FloSystemInstruction, genai.Role("system")),
		Temperature:       floatPtr(0.7),
		Tools:             []*genai.Tool{{FunctionDeclarations: decls}},
	}

	results := make([]tools.ToolResult, 0, maxToolRounds)
	var usage gemini.Usage
	for round := 0; round < maxToolRounds; round++ {
		resp, err := caller.GenerateContent(ctx, model, contents, config)
		if err != nil {
			return "", results, usage, err
		}
		addGenerateContentUsage(&usage, resp)
		calls := resp.FunctionCalls()
		if len(calls) == 0 {
			return strings.TrimSpace(resp.Text()), results, usage, nil
		}
		if len(resp.Candidates) > 0 && resp.Candidates[0] != nil && resp.Candidates[0].Content != nil {
			contents = append(contents, resp.Candidates[0].Content)
		}

		responseParts := make([]*genai.Part, 0, len(calls))
		for _, call := range calls {
			args := json.RawMessage("{}")
			if len(call.Args) > 0 {
				if encoded, err := json.Marshal(call.Args); err == nil {
					args = encoded
				}
			}
			callStart := time.Now()
			result, err := registry.Invoke(ctx, call.Name, args, actor)
			if err != nil {
				result = toolTransportFailure(call.Name)
			}
			recordToolEvent(recorder, actor, call.Name, result, err, time.Since(callStart))
			results = append(results, result)
			if result.Confirmation != nil {
				return result.Spoken, results, usage, nil
			}
			payload := map[string]any{
				"ok":     result.Error == nil,
				"spoken": result.Spoken,
				"detail": result.Detail,
			}
			if result.Error != nil {
				payload["error"] = map[string]any{"code": result.Error.Code, "message": result.Error.Message}
			}
			part := genai.NewPartFromFunctionResponse(call.Name, payload)
			if part.FunctionResponse != nil {
				part.FunctionResponse.ID = call.ID
			}
			responseParts = append(responseParts, part)
		}
		contents = append(contents, genai.NewContentFromParts(responseParts, genai.RoleUser))
	}

	// Tool budget exhausted: ask for a final text answer without tools.
	finalConfig := &genai.GenerateContentConfig{
		SystemInstruction: config.SystemInstruction,
		Temperature:       config.Temperature,
	}
	resp, err := caller.GenerateContent(ctx, model, contents, finalConfig)
	if err != nil {
		return "", results, usage, err
	}
	addGenerateContentUsage(&usage, resp)
	reply := strings.TrimSpace(resp.Text())
	if reply == "" {
		reply = "I finished the tool calls, but I don't have anything to add."
	}
	return reply, results, usage, nil
}

// addGenerateContentUsage accumulates token counts across function-call rounds.
func addGenerateContentUsage(total *gemini.Usage, resp *genai.GenerateContentResponse) {
	if resp == nil || resp.UsageMetadata == nil {
		return
	}
	total.InputTokens += int(resp.UsageMetadata.PromptTokenCount)
	total.OutputTokens += int(resp.UsageMetadata.CandidatesTokenCount)
}

func toolTransportFailure(name string) tools.ToolResult {
	return tools.ToolResult{
		Tool:   name,
		Spoken: "Something went wrong while I was doing that.",
		Detail: json.RawMessage("{}"),
		Error:  &tools.ToolError{Code: "tool_failed", Message: fmt.Sprintf("tool %s failed to execute", name)},
	}
}

func floatPtr(v float32) *float32 { return &v }
