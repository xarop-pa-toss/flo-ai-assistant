// Package search provides a Gemini-grounded web search tool.
package search

import (
	"context"
	"errors"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/geminigen"
	"google.golang.org/genai"
)

const ToolName = "search.web"

// Generator is the SDK subset used by this adapter.
type Generator = geminigen.Generator

// Input is the input for search.web.
type Input struct {
	Query string `json:"query"`
}

// Tool answers a query with Gemini's Google Search grounding.
type Tool struct {
	gen        Generator
	model      string
	modelFunc  func(context.Context) string
	configured bool
}

// ModelFunc overrides the model per call, so the operator's per-function
// choice applies to the next turn without rebuilding the registry. Nil keeps
// the constructor's model.
type ModelFunc func(context.Context) string

func (t *Tool) modelFor(ctx context.Context) string {
	if t.modelFunc != nil {
		if model := strings.TrimSpace(t.modelFunc(ctx)); model != "" {
			return model
		}
	}
	return t.model
}

// New returns a production tool. An empty apiKey leaves the tool configured
// false so Run returns the typed tool_not_configured error.
func New(apiKey, model string) *Tool {
	return &Tool{gen: geminigen.New(apiKey), model: model, configured: strings.TrimSpace(apiKey) != ""}
}

// NewWithGenerator returns a tool backed by an injected generator, for tests.
func NewWithGenerator(gen Generator, model string) *Tool {
	return &Tool{gen: gen, model: model, configured: gen != nil}
}

// WithModelFunc returns a copy of the tool that resolves its model per call.
func (t *Tool) WithModelFunc(fn ModelFunc) *Tool {
	t.modelFunc = fn
	return t
}

func (*Tool) Name() string { return ToolName }

func (t *Tool) Run(ctx context.Context, in Input, _ auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	query, problem := adaptutil.ClampString(in.Query, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, ToolName, "query "+problem), nil
	}
	if !t.configured || t.gen == nil {
		return adaptutil.Error(ToolName, "tool_not_configured", "Gemini is not configured",
			lingo.T(lang, "A pesquisa web não está configurada.", "Web search is not configured.")), nil
	}
	resp, err := t.gen.GenerateContent(ctx, t.modelFor(ctx),
		[]*genai.Content{genai.NewContentFromText(query, genai.RoleUser)},
		&genai.GenerateContentConfig{
			SystemInstruction: genai.NewContentFromText(lingo.T(lang,
				"Responde à pergunta do utilizador com um resumo curto e factual, numa a três frases.",
				"Answer the user's question with a short, factual summary in one to three sentences."), genai.Role("system")),
			Tools:       []*genai.Tool{{GoogleSearch: &genai.GoogleSearch{}}},
			Temperature: ptrFloat(0.2),
		},
	)
	if err != nil {
		if errors.Is(err, geminigen.ErrMissingAPIKey) {
			return adaptutil.Error(ToolName, "tool_not_configured", "Gemini is not configured",
				lingo.T(lang, "A pesquisa web não está configurada.", "Web search is not configured.")), nil
		}
		code, msg := gemini.ClassifyUpstreamError(err)
		return adaptutil.Error(ToolName, code, msg,
			lingo.T(lang, "Não consegui pesquisar na web agora.", "I couldn't search the web right now.")), nil
	}
	answer := strings.TrimSpace(resp.Text())
	if answer == "" {
		return adaptutil.Error(ToolName, "tool_failed", "search returned no answer",
			lingo.T(lang, "Não encontrei uma resposta agora.", "I couldn't find an answer right now.")), nil
	}
	return adaptutil.Result(ToolName, answer, map[string]any{
		"answer":  answer,
		"queries": groundingQueries(resp, false),
	}), nil
}

func groundingQueries(resp *genai.GenerateContentResponse, maps bool) []string {
	if resp == nil || len(resp.Candidates) == 0 || resp.Candidates[0] == nil || resp.Candidates[0].GroundingMetadata == nil {
		return []string{}
	}
	meta := resp.Candidates[0].GroundingMetadata
	queries := meta.WebSearchQueries
	if maps && len(meta.RetrievalQueries) > 0 {
		queries = meta.RetrievalQueries
	}
	if queries == nil {
		return []string{}
	}
	return queries
}

func ptrFloat(v float32) *float32 { return &v }

// Register adds search.web to the registry.
func Register(r *tools.Registry, t *Tool) {
	if r == nil || t == nil {
		return
	}
	tools.Register(r, t, tools.Spec{
		Name:         ToolName,
		Description:  "Search the web with Gemini grounding and answer a question.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "The question to search for."},
			},
			"required": []any{"query"},
		},
	})
}
