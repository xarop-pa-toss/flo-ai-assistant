// Package images provides Gemini image generation as a tool.
package images

import (
	"context"
	"encoding/base64"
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

const (
	ToolName      = "images.generate"
	DefaultModel  = "gemini-3.1-flash-lite-image"
	maxImageBytes = 8 << 20
)

// Generator is the SDK subset used by this adapter.
type Generator = geminigen.Generator

// Input is the input for images.generate.
type Input struct {
	Prompt string `json:"prompt"`
}

// Tool generates one image from a text prompt.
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
	if strings.TrimSpace(model) == "" {
		model = DefaultModel
	}
	return &Tool{gen: geminigen.New(apiKey), model: model, configured: strings.TrimSpace(apiKey) != ""}
}

// NewWithGenerator returns a tool backed by an injected generator, for tests.
func NewWithGenerator(gen Generator, model string) *Tool {
	if strings.TrimSpace(model) == "" {
		model = DefaultModel
	}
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
	prompt, problem := adaptutil.ClampString(in.Prompt, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, ToolName, "prompt "+problem), nil
	}
	if !t.configured || t.gen == nil {
		return adaptutil.Error(ToolName, "tool_not_configured", "Gemini is not configured",
			lingo.T(lang, "A geração de imagens não está configurada.", "Image generation is not configured.")), nil
	}
	resp, err := t.gen.GenerateContent(ctx, t.modelFor(ctx),
		[]*genai.Content{genai.NewContentFromText(prompt, genai.RoleUser)},
		&genai.GenerateContentConfig{
			ResponseModalities: []string{"TEXT", "IMAGE"},
			Temperature:        ptrFloat(0.4),
		},
	)
	if err != nil {
		if errors.Is(err, geminigen.ErrMissingAPIKey) {
			return adaptutil.Error(ToolName, "tool_not_configured", "Gemini is not configured",
				lingo.T(lang, "A geração de imagens não está configurada.", "Image generation is not configured.")), nil
		}
		code, msg := gemini.ClassifyUpstreamError(err)
		return adaptutil.Error(ToolName, code, msg,
			lingo.T(lang, "Não consegui criar essa imagem agora.", "I couldn't make that image right now.")), nil
	}
	blob := firstImage(resp)
	if blob == nil || len(blob.Data) == 0 {
		return adaptutil.Error(ToolName, "tool_failed", "image response contained no inline image",
			lingo.T(lang, "Não consegui criar essa imagem agora.", "I couldn't make that image right now.")), nil
	}
	if len(blob.Data) > maxImageBytes {
		return adaptutil.Error(ToolName, "result_too_large", "image exceeds 8 MiB",
			lingo.T(lang, "Essa imagem é demasiado grande para mostrar.", "That image is too large to show.")), nil
	}
	return adaptutil.Result(ToolName,
		lingo.T(lang, "Aqui está a imagem que pediste.", "Here is the image you asked for."),
		map[string]any{
			"mimeType":   blob.MIMEType,
			"dataBase64": base64.StdEncoding.EncodeToString(blob.Data),
		}), nil
}

func firstImage(resp *genai.GenerateContentResponse) *genai.Blob {
	if resp == nil {
		return nil
	}
	for _, candidate := range resp.Candidates {
		if candidate == nil || candidate.Content == nil {
			continue
		}
		for _, part := range candidate.Content.Parts {
			if part == nil || part.InlineData == nil {
				continue
			}
			if strings.HasPrefix(strings.ToLower(part.InlineData.MIMEType), "image/") {
				return part.InlineData
			}
		}
	}
	return nil
}

func ptrFloat(v float32) *float32 { return &v }

// Register adds images.generate to the registry.
func Register(r *tools.Registry, t *Tool) {
	if r == nil || t == nil {
		return
	}
	tools.Register(r, t, tools.Spec{
		Name:         ToolName,
		Description:  "Generate an image from a text prompt.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{"type": "string", "description": "What the image should show."},
			},
			"required": []any{"prompt"},
		},
	})
}
