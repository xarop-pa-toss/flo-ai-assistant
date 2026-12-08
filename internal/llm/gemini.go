package llm

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"google.golang.org/genai"
)

// defaultTemperature is the sampling temperature Flo's text tool loop has
// always sent. A Request that leaves Temperature at its zero value gets it.
const defaultTemperature = 0.7

// ToolResult is one executed call as fed back to a provider: the model-facing
// payload the tool loop already bounded and enveloped, plus the call identity.
type ToolResult struct {
	ToolCallID string
	Name       string
	Payload    map[string]any
}

// ToolResults is the payload of one RoleTool message: every call answered by
// one assistant turn, in call order. Providers group them into their native
// turn (Gemini: one user content holding one function-response part per call).
type ToolResults []ToolResult

// GeminiProvider adapts Gemini's raw GenerateContent capability to the
// provider-neutral Provider contract. model is the default used when a Request
// carries no model of its own.
type GeminiProvider struct {
	caller gemini.FunctionCaller
	model  string
}

// NewGeminiProvider returns a Provider backed by an existing Gemini
// GenerateContent capability (gemini.FunctionCaller).
func NewGeminiProvider(caller gemini.FunctionCaller, model string) Provider {
	return &GeminiProvider{caller: caller, model: model}
}

// ToollessCompleter is the optional provider capability the tool loop uses for
// its single language-repair re-ask: the same conversation replayed with the
// tool declarations dropped, so the retry cannot start another tool round.
type ToollessCompleter interface {
	CompleteWithoutTools(ctx context.Context, req Request) (Reply, error)
}

// Name implements Provider.
func (p *GeminiProvider) Name() string { return "gemini" }

// Complete runs one generateContent call. The request is encoded exactly like
// the pre-provider tool loop did: text turns become single-part contents,
// RoleTool results become one user content of function responses, and an
// assistant turn keeps the native candidate content it came from via Opaque.
func (p *GeminiProvider) Complete(ctx context.Context, req Request) (Reply, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.model
	}
	resp, err := p.caller.GenerateContent(ctx, model, geminiContents(req.Messages), geminiConfig(req))
	if err != nil {
		return Reply{}, err
	}
	return geminiReply(model, resp), nil
}

// CompleteWithoutTools answers the same request with no tool declarations,
// which is exactly the replay the language repair needs.
func (p *GeminiProvider) CompleteWithoutTools(ctx context.Context, req Request) (Reply, error) {
	req.Tools = nil
	return p.Complete(ctx, req)
}

// geminiContents converts the neutral conversation into Gemini contents.
func geminiContents(messages []Message) []*genai.Content {
	contents := make([]*genai.Content, 0, len(messages))
	for _, msg := range messages {
		if msg.Role == RoleTool {
			if results, ok := msg.Opaque.(ToolResults); ok {
				if content := toolResultsContent(results); content != nil {
					contents = append(contents, content)
				}
			}
			continue
		}
		if msg.Role == RoleAssistant {
			if content, ok := msg.Opaque.(*genai.Content); ok && content != nil {
				contents = append(contents, content)
				continue
			}
			if msg.Content == "" {
				// A tool round whose response carried no candidate content adds
				// no model turn, exactly as the direct SDK loop did.
				continue
			}
			contents = append(contents, genai.NewContentFromText(msg.Content, genai.RoleModel))
			continue
		}
		contents = append(contents, genai.NewContentFromText(msg.Content, genai.RoleUser))
	}
	return contents
}

// toolResultsContent groups one assistant turn's results into the single user
// content Gemini expects, with one function-response part per call.
func toolResultsContent(results ToolResults) *genai.Content {
	if len(results) == 0 {
		return nil
	}
	parts := make([]*genai.Part, 0, len(results))
	for _, result := range results {
		part := genai.NewPartFromFunctionResponse(result.Name, result.Payload)
		if part.FunctionResponse != nil {
			part.FunctionResponse.ID = result.ToolCallID
		}
		parts = append(parts, part)
	}
	return genai.NewContentFromParts(parts, genai.RoleUser)
}

// geminiConfig builds the call config from the neutral request.
func geminiConfig(req Request) *genai.GenerateContentConfig {
	temperature := req.Temperature
	if temperature == 0 {
		temperature = defaultTemperature
	}
	config := &genai.GenerateContentConfig{
		SystemInstruction: genai.NewContentFromText(req.System, genai.Role("system")),
		Temperature:       genai.Ptr(float32(temperature)),
	}
	if len(req.Tools) > 0 {
		decls := make([]*genai.FunctionDeclaration, 0, len(req.Tools))
		for _, spec := range req.Tools {
			decls = append(decls, &genai.FunctionDeclaration{
				Name:        spec.Name,
				Description: spec.Description,
				Parameters:  genaiSchema(spec.Parameters),
			})
		}
		config.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
	}
	return config
}

// geminiReply projects one upstream response onto the neutral Reply, keeping
// the candidate content as the never-inspected Opaque turn.
func geminiReply(model string, resp *genai.GenerateContentResponse) Reply {
	reply := Reply{Model: model}
	if resp == nil {
		return reply
	}
	if resp.UsageMetadata != nil {
		reply.Usage.InputTokens = int(resp.UsageMetadata.PromptTokenCount)
		reply.Usage.OutputTokens = int(resp.UsageMetadata.CandidatesTokenCount)
	}
	reply.Text = strings.TrimSpace(resp.Text())
	for _, call := range resp.FunctionCalls() {
		args := json.RawMessage("{}")
		if len(call.Args) > 0 {
			if encoded, err := json.Marshal(call.Args); err == nil {
				args = encoded
			}
		}
		reply.Calls = append(reply.Calls, ToolCall{ID: call.ID, Name: call.Name, Arguments: args})
	}
	if len(resp.Candidates) > 0 && resp.Candidates[0] != nil && resp.Candidates[0].Content != nil {
		reply.Opaque = resp.Candidates[0].Content
	}
	return reply
}

// genaiSchema converts a JSON Schema object into the SDK type. It mirrors
// internal/tools' schemaToGenai one for one; tools cannot import llm and llm
// cannot import tools, so the conversion is duplicated rather than shared.
func genaiSchema(raw json.RawMessage) *genai.Schema {
	if len(raw) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil
	}
	return genaiSchemaMap(schema)
}

func genaiSchemaMap(schema map[string]any) *genai.Schema {
	if len(schema) == 0 {
		return nil
	}
	out := &genai.Schema{}
	if description, ok := schema["description"].(string); ok {
		out.Description = description
	}
	if format, ok := schema["format"].(string); ok {
		out.Format = format
	}
	if title, ok := schema["title"].(string); ok {
		out.Title = title
	}
	if nullable, ok := schema["nullable"].(bool); ok {
		out.Nullable = &nullable
	}
	if enum, ok := schema["enum"].([]any); ok {
		for _, item := range enum {
			if text, ok := item.(string); ok {
				out.Enum = append(out.Enum, text)
			}
		}
	}
	if minimum, ok := schemaNumeric(schema["minimum"]); ok {
		out.Minimum = &minimum
	}
	if maximum, ok := schemaNumeric(schema["maximum"]); ok {
		out.Maximum = &maximum
	}

	switch strings.ToLower(schemaString(schema["type"])) {
	case "object":
		out.Type = genai.TypeObject
		if required, ok := schema["required"].([]any); ok {
			for _, item := range required {
				if name, ok := item.(string); ok {
					out.Required = append(out.Required, name)
				}
			}
		}
		if properties, ok := schema["properties"].(map[string]any); ok {
			out.Properties = make(map[string]*genai.Schema, len(properties))
			for name, rawProp := range properties {
				prop, ok := rawProp.(map[string]any)
				if !ok {
					continue
				}
				out.Properties[name] = genaiSchemaMap(prop)
			}
		}
	case "array":
		out.Type = genai.TypeArray
		if items, ok := schema["items"].(map[string]any); ok {
			out.Items = genaiSchemaMap(items)
		}
	case "string":
		out.Type = genai.TypeString
	case "number":
		out.Type = genai.TypeNumber
	case "integer":
		out.Type = genai.TypeInteger
	case "boolean":
		out.Type = genai.TypeBoolean
	case "null":
		out.Type = genai.TypeNULL
	}
	return out
}

func schemaNumeric(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func schemaString(value any) string {
	text, _ := value.(string)
	return text
}
