package images_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/images"
	"google.golang.org/genai"
)

type fakeGenerator struct {
	resp  *genai.GenerateContentResponse
	err   error
	calls int
}

func (f *fakeGenerator) GenerateContent(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	f.calls++
	return f.resp, f.err
}

func imageResponse(mime string, data []byte) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: genai.NewContentFromParts([]*genai.Part{
			{InlineData: &genai.Blob{MIMEType: mime, Data: data}},
		}, genai.RoleModel),
	}}}
}

func TestImagesGenerateTable(t *testing.T) {
	ctx := context.Background()
	actor := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	payload := []byte("fake-png-bytes")

	cases := []struct {
		name     string
		tool     *images.Tool
		input    string
		wantCode string
		wantMime string
	}{
		{
			name:     "success",
			tool:     images.NewWithGenerator(&fakeGenerator{resp: imageResponse("image/png", payload)}, "test-model"),
			input:    `{"prompt":"a monochrome cat"}`,
			wantMime: "image/png",
		},
		{
			name:     "oversize prompt",
			tool:     images.NewWithGenerator(&fakeGenerator{}, "test-model"),
			input:    `{"prompt":"` + strings.Repeat("a", 501) + `"}`,
			wantCode: "bad_input",
		},
		{
			name:     "empty prompt",
			tool:     images.NewWithGenerator(&fakeGenerator{}, "test-model"),
			input:    `{"prompt":" "}`,
			wantCode: "bad_input",
		},
		{
			name:     "no api key",
			tool:     images.New("", "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "tool_not_configured",
		},
		{
			name:     "upstream failure",
			tool:     images.NewWithGenerator(&fakeGenerator{err: errors.New("boom")}, "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "upstream_error",
		},
		{
			name:     "retired model",
			tool:     images.NewWithGenerator(&fakeGenerator{err: genai.APIError{Code: 404, Message: "model not found"}}, "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "model_retired",
		},
		{
			name:     "no inline image",
			tool:     images.NewWithGenerator(&fakeGenerator{resp: &genai.GenerateContentResponse{}}, "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "tool_failed",
		},
		{
			name:     "non image inline data",
			tool:     images.NewWithGenerator(&fakeGenerator{resp: imageResponse("text/plain", []byte("nope"))}, "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "tool_failed",
		},
		{
			name:     "oversize image",
			tool:     images.NewWithGenerator(&fakeGenerator{resp: imageResponse("image/png", make([]byte, 8<<20+1))}, "test-model"),
			input:    `{"prompt":"cat"}`,
			wantCode: "result_too_large",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tools.NewRegistry()
			images.Register(r, tc.tool)
			result, err := r.Invoke(ctx, "images.generate", json.RawMessage(tc.input), actor)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if tc.wantCode != "" {
				if result.Error == nil || result.Error.Code != tc.wantCode {
					t.Fatalf("error = %+v, want %q", result.Error, tc.wantCode)
				}
				return
			}
			if result.Error != nil {
				t.Fatalf("unexpected error: %+v", result.Error)
			}
			var detail struct {
				MimeType   string `json:"mimeType"`
				DataBase64 string `json:"dataBase64"`
			}
			if err := json.Unmarshal(result.Detail, &detail); err != nil {
				t.Fatalf("decode detail: %v", err)
			}
			if detail.MimeType != tc.wantMime {
				t.Fatalf("mimeType = %q, want %q", detail.MimeType, tc.wantMime)
			}
			decoded, err := base64.StdEncoding.DecodeString(detail.DataBase64)
			if err != nil {
				t.Fatalf("decode base64: %v", err)
			}
			if string(decoded) != string(payload) {
				t.Fatalf("decoded payload = %q, want %q", decoded, payload)
			}
			if strings.TrimSpace(result.Spoken) == "" {
				t.Fatal("successful image result has no spoken summary")
			}
		})
	}
}

func TestImagesSpokenLinesFollowTurnLanguage(t *testing.T) {
	actor := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	enCtx := lingo.WithLang(context.Background(), lingo.EN)

	// Unconfigured.
	r := tools.NewRegistry()
	images.Register(r, images.New("", "test-model"))
	pt, err := r.Invoke(context.Background(), images.ToolName, json.RawMessage(`{"prompt":"um gato"}`), actor)
	if err != nil {
		t.Fatalf("pt invoke: %v", err)
	}
	if pt.Error == nil || pt.Error.Code != "tool_not_configured" {
		t.Fatalf("pt error = %+v, want tool_not_configured", pt.Error)
	}
	if want := "A geração de imagens não está configurada."; pt.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", pt.Spoken, want)
	}
	en, err := r.Invoke(enCtx, images.ToolName, json.RawMessage(`{"prompt":"a cat"}`), actor)
	if err != nil {
		t.Fatalf("en invoke: %v", err)
	}
	if want := "Image generation is not configured."; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}

	// Success line.
	ok := tools.NewRegistry()
	images.Register(ok, images.NewWithGenerator(&fakeGenerator{resp: imageResponse("image/png", []byte("png"))}, "test-model"))
	ptOK, err := ok.Invoke(context.Background(), images.ToolName, json.RawMessage(`{"prompt":"um gato"}`), actor)
	if err != nil {
		t.Fatalf("pt success invoke: %v", err)
	}
	if ptOK.Error != nil {
		t.Fatalf("pt success error = %+v", ptOK.Error)
	}
	if want := "Aqui está a imagem que pediste."; ptOK.Spoken != want {
		t.Fatalf("pt success spoken = %q, want %q", ptOK.Spoken, want)
	}
	enOK, err := ok.Invoke(enCtx, images.ToolName, json.RawMessage(`{"prompt":"a cat"}`), actor)
	if err != nil {
		t.Fatalf("en success invoke: %v", err)
	}
	if want := "Here is the image you asked for."; enOK.Spoken != want {
		t.Fatalf("en success spoken = %q, want %q", enOK.Spoken, want)
	}
}
