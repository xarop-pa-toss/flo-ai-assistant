package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/llm"
	"google.golang.org/genai"
)

// capturingCaller records the exact SDK arguments and replays a fixed response.
type capturingCaller struct {
	response *genai.GenerateContentResponse
	err      error

	called bool
	model  string
	cont   []*genai.Content
	config *genai.GenerateContentConfig
}

func (c *capturingCaller) GenerateContent(_ context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	c.called = true
	c.model = model
	c.cont = contents
	c.config = config
	return c.response, c.err
}

func textResponse(text string) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: genai.NewContentFromText(text, genai.RoleModel),
	}}}
}

func TestGeminiCompleteEncodesTheRequest(t *testing.T) {
	caller := &capturingCaller{response: &genai.GenerateContentResponse{
		Candidates: []*genai.Candidate{{
			Content: genai.NewContentFromText("Olá!", genai.RoleModel),
		}},
		UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
			PromptTokenCount:     11,
			CandidatesTokenCount: 4,
		},
	}}
	provider := llm.NewGeminiProvider(caller, "provider-default")

	spec := llm.ToolSpec{
		Name:        "music.play",
		Description: "Toca música.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"source":{"type":"string"}},"required":["source"]}`),
	}
	reply, err := provider.Complete(context.Background(), llm.Request{
		Model:  "gemini-2.5-flash",
		System: "Fala português.",
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "toca música"},
			{Role: llm.RoleAssistant, Content: "A tocar."},
		},
		Tools: []llm.ToolSpec{spec},
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}

	if caller.model != "gemini-2.5-flash" {
		t.Fatalf("model = %q, want the request model", caller.model)
	}
	if len(caller.cont) != 2 {
		t.Fatalf("contents = %d, want 2", len(caller.cont))
	}
	if caller.cont[0].Role != genai.RoleUser || caller.cont[0].Parts[0].Text != "toca música" {
		t.Fatalf("first content = %+v, want the user turn", caller.cont[0])
	}
	if caller.cont[1].Role != genai.RoleModel || caller.cont[1].Parts[0].Text != "A tocar." {
		t.Fatalf("second content = %+v, want the model turn", caller.cont[1])
	}
	if caller.config.SystemInstruction == nil || caller.config.SystemInstruction.Parts[0].Text != "Fala português." {
		t.Fatalf("system instruction missing: %+v", caller.config.SystemInstruction)
	}
	if caller.config.Temperature == nil || *caller.config.Temperature != 0.7 {
		t.Fatalf("temperature = %v, want the 0.7 default", caller.config.Temperature)
	}
	if len(caller.config.Tools) != 1 || len(caller.config.Tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("tools = %+v, want one declaration", caller.config.Tools)
	}
	decl := caller.config.Tools[0].FunctionDeclarations[0]
	if decl.Name != "music.play" || decl.Description != "Toca música." {
		t.Fatalf("declaration = %+v", decl)
	}
	if decl.Parameters == nil || decl.Parameters.Type != genai.TypeObject {
		t.Fatalf("parameters = %+v, want an object schema", decl.Parameters)
	}
	if len(decl.Parameters.Required) != 1 || decl.Parameters.Required[0] != "source" {
		t.Fatalf("required = %v, want [source]", decl.Parameters.Required)
	}

	if reply.Text != "Olá!" || reply.Model != "gemini-2.5-flash" {
		t.Fatalf("reply = %+v", reply)
	}
	if reply.Usage.InputTokens != 11 || reply.Usage.OutputTokens != 4 {
		t.Fatalf("usage = %+v, want 11/4", reply.Usage)
	}
	if reply.Opaque == nil {
		t.Fatalf("Opaque turn was not preserved")
	}
}

func TestGeminiCompleteFallsBackToProviderModel(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "provider-default")

	if _, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if caller.model != "provider-default" {
		t.Fatalf("model = %q, want the provider default", caller.model)
	}
}

func TestGeminiCompletePropagatesUpstreamError(t *testing.T) {
	boom := errors.New("upstream down")
	caller := &capturingCaller{err: boom}
	provider := llm.NewGeminiProvider(caller, "m")

	if _, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the upstream error", err)
	}
}

func TestGeminiCompleteWithoutToolsDropsDeclarations(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider, ok := llm.NewGeminiProvider(caller, "m").(llm.ToollessCompleter)
	if !ok {
		t.Fatalf("gemini provider does not implement ToollessCompleter")
	}

	_, err := provider.CompleteWithoutTools(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
		Tools:    []llm.ToolSpec{{Name: "music.play", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if len(caller.config.Tools) != 0 {
		t.Fatalf("tools = %+v, want none on the repair replay", caller.config.Tools)
	}
}

func TestGeminiGroupsToolResultsIntoOneUserContent(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	results := llm.ToolResults{
		{ToolCallID: "call-1", Name: "todo.add", Payload: map[string]any{"ok": true}},
		{ToolCallID: "call-2", Name: "music.play", Payload: map[string]any{"ok": false}},
	}
	_, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "faz duas coisas"},
		{Role: llm.RoleTool, Opaque: results},
	}})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if len(caller.cont) != 2 {
		t.Fatalf("contents = %d, want user + one grouped tool content", len(caller.cont))
	}
	group := caller.cont[1]
	if group.Role != genai.RoleUser || len(group.Parts) != 2 {
		t.Fatalf("tool content = %+v, want one user content with two parts", group)
	}
	first := group.Parts[0].FunctionResponse
	if first == nil || first.ID != "call-1" || first.Name != "todo.add" {
		t.Fatalf("first response = %+v", first)
	}
	if first.Response["ok"] != true {
		t.Fatalf("payload lost: %+v", first.Response)
	}
}

func TestGeminiSkipsToolMessagesWithoutResults(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	_, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "hi"},
		{Role: llm.RoleTool, Opaque: "not tool results"},
		{Role: llm.RoleTool, Opaque: llm.ToolResults{}},
	}})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if len(caller.cont) != 1 {
		t.Fatalf("contents = %+v, want only the user turn", caller.cont)
	}
}

func TestGeminiReplaysOpaqueAssistantTurn(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	native := genai.NewContentFromParts([]*genai.Part{{
		FunctionCall: &genai.FunctionCall{ID: "call-1", Name: "todo.add", Args: map[string]any{"title": "pão"}},
	}}, genai.RoleModel)

	_, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "adiciona pão"},
		{Role: llm.RoleAssistant, Opaque: native},
		{Role: llm.RoleAssistant, Content: ""},
	}})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if len(caller.cont) != 2 {
		t.Fatalf("contents = %d, want the native turn only (empty text turn skipped)", len(caller.cont))
	}
	if caller.cont[1] != native {
		t.Fatalf("native assistant turn was not replayed verbatim")
	}
}

func TestGeminiReplyProjectsFunctionCalls(t *testing.T) {
	caller := &capturingCaller{response: &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: genai.NewContentFromParts([]*genai.Part{{
			FunctionCall: &genai.FunctionCall{ID: "call-9", Name: "maps.search", Args: map[string]any{"q": "padaria"}},
		}}, genai.RoleModel),
	}}}}
	provider := llm.NewGeminiProvider(caller, "m")

	reply, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "onde fica a padaria"}}})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if len(reply.Calls) != 1 {
		t.Fatalf("calls = %+v, want one", reply.Calls)
	}
	call := reply.Calls[0]
	if call.ID != "call-9" || call.Name != "maps.search" {
		t.Fatalf("call = %+v", call)
	}
	var args map[string]any
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		t.Fatalf("arguments %q are not JSON: %v", call.Arguments, err)
	}
	if args["q"] != "padaria" {
		t.Fatalf("arguments = %v", args)
	}
	if reply.Text != "" {
		t.Fatalf("text = %q, want empty on a pure call turn", reply.Text)
	}
}

func TestGeminiReplyHandlesNilResponse(t *testing.T) {
	caller := &capturingCaller{response: nil}
	provider := llm.NewGeminiProvider(caller, "m")

	reply, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if reply.Text != "" || len(reply.Calls) != 0 || reply.Opaque != nil {
		t.Fatalf("reply = %+v, want the zero reply", reply)
	}
	if reply.Model != "m" {
		t.Fatalf("model = %q, want the resolved model", reply.Model)
	}
}

func TestGenaiSchemaConversion(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	params := json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "what to find"},
			"limit": {"type": "integer", "minimum": 1, "maximum": 10},
			"kind": {"type": "string", "enum": ["any", "open"]},
			"tags": {"type": "array", "items": {"type": "string"}}
		},
		"required": ["query"]
	}`)
	_, err := provider.Complete(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
		Tools:    []llm.ToolSpec{{Name: "search.web", Parameters: params}},
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}

	schema := caller.config.Tools[0].FunctionDeclarations[0].Parameters
	if schema == nil {
		t.Fatalf("schema missing")
	}
	query := schema.Properties["query"]
	if query == nil || query.Type != genai.TypeString || query.Description != "what to find" {
		t.Fatalf("query schema = %+v", query)
	}
	limit := schema.Properties["limit"]
	if limit == nil || limit.Type != genai.TypeInteger || limit.Minimum == nil || *limit.Minimum != 1 || limit.Maximum == nil || *limit.Maximum != 10 {
		t.Fatalf("limit schema = %+v", limit)
	}
	kind := schema.Properties["kind"]
	if kind == nil || len(kind.Enum) != 2 || kind.Enum[0] != "any" {
		t.Fatalf("enum schema = %+v", kind)
	}
	tags := schema.Properties["tags"]
	if tags == nil || tags.Type != genai.TypeArray || tags.Items == nil || tags.Items.Type != genai.TypeString {
		t.Fatalf("array schema = %+v", tags)
	}
}

func TestGenaiSchemaToleratesInvalidJSON(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	_, err := provider.Complete(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
		Tools:    []llm.ToolSpec{{Name: "broken", Parameters: json.RawMessage(`{not json`)}},
	})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if decl := caller.config.Tools[0].FunctionDeclarations[0]; decl.Parameters != nil {
		t.Fatalf("parameters = %+v, want nil for unparsable schema", decl.Parameters)
	}
}

func TestGeminiTemperatureZeroUsesDefault(t *testing.T) {
	caller := &capturingCaller{response: textResponse("ok")}
	provider := llm.NewGeminiProvider(caller, "m")

	if _, err := provider.Complete(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}, Temperature: 0.2}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if caller.config.Temperature == nil || *caller.config.Temperature != 0.2 {
		t.Fatalf("temperature = %v, want 0.2", caller.config.Temperature)
	}
}

func TestGeminiProviderName(t *testing.T) {
	if got := llm.NewGeminiProvider(&capturingCaller{}, "m").Name(); !strings.EqualFold(got, "gemini") {
		t.Fatalf("name = %q, want gemini", got)
	}
}
