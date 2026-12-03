package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters"
	"google.golang.org/genai"
)

type scriptedChatClient struct {
	responses []*genai.GenerateContentResponse
	calls     int
}

func (s *scriptedChatClient) GenerateReply(context.Context, string, []gemini.Message) (string, error) {
	return "", errors.New("GenerateReply should not be used when function calling is enabled")
}

func (s *scriptedChatClient) SynthesizeWAV(context.Context, string, string, string) ([]byte, error) {
	return nil, nil
}

func (s *scriptedChatClient) GenerateContent(_ context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	if s.calls >= len(s.responses) {
		return &genai.GenerateContentResponse{}, nil
	}
	resp := s.responses[s.calls]
	s.calls++
	return resp, nil
}

func functionCallResponse(name string, args map[string]any) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: genai.NewContentFromParts([]*genai.Part{{
			FunctionCall: &genai.FunctionCall{Name: name, Args: args},
		}}, genai.RoleModel),
	}}}
}

func textResponse(text string) *genai.GenerateContentResponse {
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: genai.NewContentFromText(text, genai.RoleModel),
	}}}
}

func chatWithTools(t *testing.T, env *toolsEnv, client gemini.ChatClient) *ginEngine {
	t.Helper()
	registry := adapters.NewRegistry(adapters.Config{SearchModel: "test", ImageModel: "test"}, env.repo)
	router := httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:      env.repo,
		ChatClient: client,
		Tools:      registry,
	})
	return &ginEngine{router: router}
}

type ginEngine struct {
	router http.Handler
}

func (g *ginEngine) post(t *testing.T, sessionID, device, path string, body any) (int, map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Flo-Device", device)
	if sessionID != "" {
		req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: sessionID})
	}
	w := httptest.NewRecorder()
	g.router.ServeHTTP(w, req)
	var payload map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, payload
}

func TestChatRunsToolRoundTripAndReturnsToolResults(t *testing.T) {
	env := newToolsEnv(t)
	env.session(t, "sess_owner", "u_owner", "dev_owner", false)
	client := &scriptedChatClient{responses: []*genai.GenerateContentResponse{
		functionCallResponse("todo.add", map[string]any{"title": "milk"}),
		textResponse("Added milk to your list."),
	}}
	router := chatWithTools(t, env, client)

	status, payload := router.post(t, "sess_owner", "dev_owner", "/api/chat", map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": "add milk"}},
		"withAudio": false,
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, payload)
	}
	if payload["reply"] != "Added milk to your list." {
		t.Fatalf("reply = %v", payload["reply"])
	}
	results, ok := payload["toolResults"].([]any)
	if !ok || len(results) != 1 {
		t.Fatalf("toolResults = %v, want one entry", payload["toolResults"])
	}
	result := results[0].(map[string]any)
	if result["tool"] != "todo.add" || result["requestId"] == "" || result["error"] != nil {
		t.Fatalf("tool result = %v", result)
	}
	items, err := env.repo.ListTodos(context.Background(), "u_owner")
	if err != nil {
		t.Fatalf("list todos: %v", err)
	}
	if len(items) != 1 || items[0].Title != "milk" {
		t.Fatalf("todos = %+v, want one milk item", items)
	}
}

func TestChatStopsForDestructiveConfirmation(t *testing.T) {
	env := newToolsEnv(t)
	env.session(t, "sess_owner", "u_owner", "dev_owner", false)
	item, err := env.repo.CreateTodo(context.Background(), "u_owner", "keep me")
	if err != nil {
		t.Fatalf("seed todo: %v", err)
	}
	client := &scriptedChatClient{responses: []*genai.GenerateContentResponse{
		functionCallResponse("todo.delete", map[string]any{"id": item.ID}),
		textResponse("I should not reach this response."),
	}}
	router := chatWithTools(t, env, client)

	status, payload := router.post(t, "sess_owner", "dev_owner", "/api/chat", map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": "delete that"}},
		"withAudio": false,
	})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, payload)
	}
	results, ok := payload["toolResults"].([]any)
	if !ok || len(results) != 1 {
		t.Fatalf("toolResults = %v, want one entry", payload["toolResults"])
	}
	result := results[0].(map[string]any)
	confirmation, ok := result["confirmation"].(map[string]any)
	if !ok {
		t.Fatalf("result has no confirmation: %v", result)
	}
	requestID, _ := confirmation["requestId"].(string)
	if requestID == "" {
		t.Fatal("confirmation has no requestId")
	}
	if client.calls != 1 {
		t.Fatalf("model calls = %d, want 1 (stop after confirmation)", client.calls)
	}
	items, err := env.repo.ListTodos(context.Background(), "u_owner")
	if err != nil {
		t.Fatalf("list todos: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("todo was deleted before confirmation: %+v", items)
	}
	cancelStatus, cancelPayload := router.post(t, "sess_owner", "dev_owner", "/api/tools/confirm", map[string]any{
		"requestId": requestID, "approve": false,
	})
	if cancelStatus != http.StatusOK {
		t.Fatalf("cancel status = %d body=%v", cancelStatus, cancelPayload)
	}
	cancelResult := resultOf(t, cancelPayload)
	if code := errorCode(t, cancelResult); code != "" {
		t.Fatalf("cancel error code = %q", code)
	}
}
