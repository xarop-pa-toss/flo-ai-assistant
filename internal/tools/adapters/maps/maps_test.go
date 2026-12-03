package maps_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/geminigen"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/maps"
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

func answerResponse(answer string, queries []string) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content:           genai.NewContentFromText(answer, genai.RoleModel),
		GroundingMetadata: &genai.GroundingMetadata{RetrievalQueries: queries},
	}}}
}

func TestMapsSearchTable(t *testing.T) {
	ctx := context.Background()
	actor := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	cases := []struct {
		name     string
		tool     *maps.Tool
		input    string
		wantCode string
		wantAns  string
		wantQ    []string
	}{
		{
			name:    "success",
			tool:    maps.NewWithGenerator(&fakeGenerator{resp: answerResponse("It is two blocks away.", []string{"nearest pharmacy"})}, "test-model"),
			input:   `{"query":"pharmacy"}`,
			wantAns: "It is two blocks away.",
			wantQ:   []string{"nearest pharmacy"},
		},
		{
			name:     "oversize query",
			tool:     maps.NewWithGenerator(&fakeGenerator{}, "test-model"),
			input:    `{"query":"` + strings.Repeat("a", 501) + `"}`,
			wantCode: "bad_input",
		},
		{
			name:     "empty query",
			tool:     maps.NewWithGenerator(&fakeGenerator{}, "test-model"),
			input:    `{"query":""}`,
			wantCode: "bad_input",
		},
		{
			name:     "no api key",
			tool:     maps.New("", "test-model"),
			input:    `{"query":"pharmacy"}`,
			wantCode: "tool_not_configured",
		},
		{
			name:     "sdk missing key",
			tool:     maps.NewWithGenerator(&fakeGenerator{err: geminigen.ErrMissingAPIKey}, "test-model"),
			input:    `{"query":"pharmacy"}`,
			wantCode: "tool_not_configured",
		},
		{
			name:     "upstream failure",
			tool:     maps.NewWithGenerator(&fakeGenerator{err: errors.New("boom")}, "test-model"),
			input:    `{"query":"pharmacy"}`,
			wantCode: "upstream_error",
		},
		{
			name:     "retired model",
			tool:     maps.NewWithGenerator(&fakeGenerator{err: genai.APIError{Code: 404, Message: "model not found"}}, "test-model"),
			input:    `{"query":"pharmacy"}`,
			wantCode: "model_retired",
		},
		{
			name:     "empty answer",
			tool:     maps.NewWithGenerator(&fakeGenerator{resp: &genai.GenerateContentResponse{}}, "test-model"),
			input:    `{"query":"pharmacy"}`,
			wantCode: "tool_failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := tools.NewRegistry()
			maps.Register(r, tc.tool)
			result, err := r.Invoke(ctx, "maps.search", json.RawMessage(tc.input), actor)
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
				Answer  string   `json:"answer"`
				Queries []string `json:"queries"`
			}
			if err := json.Unmarshal(result.Detail, &detail); err != nil {
				t.Fatalf("decode detail: %v", err)
			}
			if detail.Answer != tc.wantAns {
				t.Fatalf("answer = %q, want %q", detail.Answer, tc.wantAns)
			}
			if strings.Join(detail.Queries, "|") != strings.Join(tc.wantQ, "|") {
				t.Fatalf("queries = %v, want %v", detail.Queries, tc.wantQ)
			}
		})
	}
}

func TestMapsSpokenLineFollowsTurnLanguage(t *testing.T) {
	actor := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	r := tools.NewRegistry()
	maps.Register(r, maps.New("", "test-model"))

	pt, err := r.Invoke(context.Background(), maps.ToolName, json.RawMessage(`{"query":"farmácia"}`), actor)
	if err != nil {
		t.Fatalf("pt invoke: %v", err)
	}
	if pt.Error == nil || pt.Error.Code != "tool_not_configured" {
		t.Fatalf("pt error = %+v, want tool_not_configured", pt.Error)
	}
	if want := "A pesquisa de mapas não está configurada."; pt.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", pt.Spoken, want)
	}

	en, err := r.Invoke(lingo.WithLang(context.Background(), lingo.EN), maps.ToolName, json.RawMessage(`{"query":"pharmacy"}`), actor)
	if err != nil {
		t.Fatalf("en invoke: %v", err)
	}
	if want := "Maps search is not configured."; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}
}
