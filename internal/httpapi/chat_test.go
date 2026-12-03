package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
	"google.golang.org/genai"
)

type chatErrorPayload struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"requestId"`
	Spoken    string `json:"spoken"`
}

type chatErrorEnvelope struct {
	Error chatErrorPayload `json:"error"`
}

type chatTestRouter struct {
	*gin.Engine
	cookie *http.Cookie
	device string
}

func newChatRouter(t *testing.T, client gemini.ChatClient, resolver httpapi.ActorResolver, mutate func(*config.Config)) *chatTestRouter {
	t.Helper()
	cfg := testutil.TestConfig(t.TempDir())
	if mutate != nil {
		mutate(&cfg)
	}
	return newChatFixture(t, cfg, httpapi.RouterDeps{ChatClient: client, ActorResolver: resolver})
}

func newChatFixture(t *testing.T, cfg config.Config, deps httpapi.RouterDeps) *chatTestRouter {
	t.Helper()
	db, err := store.Open(context.Background(), cfg.DBPath)
	if err != nil {
		t.Fatalf("open chat test store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	if err := repo.CreateUser(context.Background(), store.User{ID: "u_test", DisplayName: "Tester", Role: auth.RoleOwner, PINHash: "unused"}); err != nil {
		t.Fatalf("create chat test user: %v", err)
	}
	now := time.Now().UTC()
	sess := store.Session{
		ID: "sess_chat_test", UserID: "u_test", DeviceID: "dev-chat", Mode: auth.ModeDialogue,
		ExpiresAt: now.Add(time.Hour), AuthorizedAt: now, CreatedAt: now,
	}
	if err := repo.CreateSession(context.Background(), sess); err != nil {
		t.Fatalf("create chat test session: %v", err)
	}
	deps.Store = repo
	deps.Conversations = conversation.New(repo)
	engine := httpapi.NewRouterWithDeps(cfg, deps)
	return &chatTestRouter{
		Engine: engine,
		cookie: &http.Cookie{Name: httpapi.SessionCookieName, Value: sess.ID},
		device: "dev-chat",
	}
}

func postChat(t *testing.T, router *chatTestRouter, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if router.cookie != nil {
		req.AddCookie(router.cookie)
	}
	if router.device != "" {
		req.Header.Set(httpapi.DeviceHeader, router.device)
	}
	router.ServeHTTP(rec, req)
	return rec
}

func userTurnBody(withAudio string) string {
	if withAudio == "" {
		return `{"messages":[{"role":"user","content":"hi"}]}`
	}
	return `{"messages":[{"role":"user","content":"hi"}],"withAudio":` + withAudio + `}`
}

func decodeChatError(t *testing.T, rec *httptest.ResponseRecorder) chatErrorEnvelope {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json", ct)
	}
	var env chatErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	if env.Error.RequestID == "" {
		t.Fatalf("error requestId is empty")
	}
	if env.Error.Code == "" {
		t.Fatalf("error code is empty")
	}
	if env.Error.Message == "" || env.Error.Spoken == "" {
		t.Fatalf("error message/spoken empty: %+v", env.Error)
	}
	return env
}

func TestChatSuccessWithAudioDefaultsToTrue(t *testing.T) {
	wav := []byte("RIFF\x00\x00\x00\x00WAVEfake")
	fake := &testutil.FakeChatClient{Reply: "Hello there.", WAV: wav}
	cfg := testutil.TestConfig(t.TempDir())
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody(""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Reply != "Hello there." {
		t.Fatalf("reply = %q, want %q", resp.Reply, "Hello there.")
	}
	if resp.RequestID == "" {
		t.Fatalf("requestId is empty")
	}
	if resp.Model != cfg.ChatModel {
		t.Fatalf("model = %q, want %q", resp.Model, cfg.ChatModel)
	}
	if resp.AudioWavBase64 != base64.StdEncoding.EncodeToString(wav) {
		t.Fatalf("audioWavBase64 = %q, want base64 WAV", resp.AudioWavBase64)
	}
	if !fake.TTSCalled() {
		t.Fatalf("TTS was not called although withAudio was omitted (must default true)")
	}
	ttsCall, ok := fake.LastTTSCall()
	if !ok {
		t.Fatalf("no TTS call recorded")
	}
	if ttsCall.Model != cfg.TTSModel || ttsCall.Voice != cfg.TTSVoice || ttsCall.Text != "Hello there." {
		t.Fatalf("TTS call = %+v, want model=%q voice=%q text=%q", ttsCall, cfg.TTSModel, cfg.TTSVoice, "Hello there.")
	}
}

func TestChatSuccessWithAudioExplicitTrue(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "Voice on.", WAV: []byte("wav-bytes")}
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody("true"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.AudioWavBase64 == "" {
		t.Fatalf("audioWavBase64 empty although withAudio=true")
	}
	if fake.TTSCallCount() != 1 {
		t.Fatalf("TTS call count = %d, want 1", fake.TTSCallCount())
	}
}

func TestChatSuccessWithAudioFalseSkipsTTS(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "Text only.", WAV: []byte("wav-bytes")}
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody("false"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Reply != "Text only." || resp.RequestID == "" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.AudioWavBase64 != "" {
		t.Fatalf("audioWavBase64 = %q, want empty", resp.AudioWavBase64)
	}
	if fake.TTSCalled() {
		t.Fatalf("TTS was called although withAudio=false")
	}
}

func TestChatSkipsTTSWhenDisabled(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "No speech.", WAV: []byte("wav-bytes")}
	router := newChatRouter(t, fake, nil, func(cfg *config.Config) { cfg.TTSEnabled = false })

	rec := postChat(t, router, userTurnBody(""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Reply != "No speech." || resp.AudioWavBase64 != "" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if fake.TTSCalled() {
		t.Fatalf("TTS was called although TTSEnabled=false")
	}
}

func TestChatModelSelectionByRole(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.ChatModel = "owner-model"
	cfg.GuestModel = "guest-model"

	tests := []struct {
		name string
		role string
		want string
	}{
		{name: "owner", role: auth.RoleOwner, want: "owner-model"},
		{name: "wife", role: auth.RoleWife, want: "owner-model"},
		{name: "guest", role: auth.RoleGuest, want: "guest-model"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &testutil.FakeChatClient{Reply: "ok"}
			role := tc.role
			router := newChatFixture(t, cfg, httpapi.RouterDeps{
				ChatClient: fake,
				ActorResolver: func(*gin.Context) auth.AuthSession {
					userID := "u_test"
					if role == auth.RoleGuest {
						userID = ""
					}
					return auth.AuthSession{UserID: userID, Role: role, Mode: auth.ModeDialogue}
				},
			})

			rec := postChat(t, router, userTurnBody("false"))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			var resp httpapi.ChatResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if resp.Model != tc.want {
				t.Fatalf("model = %q, want %q", resp.Model, tc.want)
			}
			call, ok := fake.LastChatCall()
			if !ok || call.Model != tc.want {
				t.Fatalf("chat call = %+v (ok=%v), want model %q", call, ok, tc.want)
			}
		})
	}
}

func TestChatTTSErrorStillReturns200WithoutAudio(t *testing.T) {
	fake := &testutil.FakeChatClient{
		Reply:  "Spoken text unavailable.",
		TTSErr: errors.New("tts unavailable"),
	}
	cfg := testutil.TestConfig(t.TempDir())
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody("true"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Reply != "Spoken text unavailable." {
		t.Fatalf("reply = %q", resp.Reply)
	}
	if resp.RequestID == "" || resp.Model != cfg.ChatModel {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.AudioWavBase64 != "" {
		t.Fatalf("audioWavBase64 = %q, want empty on TTS error", resp.AudioWavBase64)
	}
	if fake.TTSCallCount() != 1 {
		t.Fatalf("TTS call count = %d, want 1", fake.TTSCallCount())
	}
}

func TestChatMissingAPIKeyReturns503(t *testing.T) {
	router := newChatRouter(t, gemini.NewClient(""), nil, nil)

	rec := postChat(t, router, userTurnBody(""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != "api_key_missing" {
		t.Fatalf("code = %q, want api_key_missing", env.Error.Code)
	}
	if strings.Contains(env.Error.Message, "GEMINI_API_KEY") || strings.Contains(env.Error.Message, "FLO_DATA_KEY") {
		t.Fatalf("error message leaked secret name: %q", env.Error.Message)
	}
}

func TestChatUpstreamErrorReturns502WithoutLeakingSecrets(t *testing.T) {
	const secret = "sekret-api-key-value"
	fake := &testutil.FakeChatClient{
		ReplyErr: errors.New("upstream failed with key " + secret),
	}
	router := newChatRouter(t, fake, nil, func(cfg *config.Config) { cfg.GeminiAPIKey = secret })

	rec := postChat(t, router, userTurnBody(""))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != "upstream_error" {
		t.Fatalf("code = %q, want upstream_error", env.Error.Code)
	}
	if env.Error.Spoken != gemini.MessageUpstreamError {
		t.Fatalf("spoken = %q, want %q", env.Error.Spoken, gemini.MessageUpstreamError)
	}
	if env.Error.Message != gemini.MessageUpstreamError {
		t.Fatalf("message = %q, want %q", env.Error.Message, gemini.MessageUpstreamError)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("response leaked API key: %s", rec.Body.String())
	}
	if strings.Contains(env.Error.Message, "GEMINI_API_KEY") || strings.Contains(env.Error.Message, "FLO_DATA_KEY") {
		t.Fatalf("error message leaked secret name: %q", env.Error.Message)
	}
}

func TestChatUpstreamTimeoutReturns504(t *testing.T) {
	original := httpapi.ChatTimeout
	httpapi.ChatTimeout = 100 * time.Millisecond
	defer func() { httpapi.ChatTimeout = original }()

	router := newChatRouter(t, blockingChatClient{}, nil, nil)

	start := time.Now()
	rec := postChat(t, router, userTurnBody(""))
	elapsed := time.Since(start)

	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != gemini.CodeTimeout {
		t.Fatalf("code = %q, want timeout", env.Error.Code)
	}
	if env.Error.Spoken != gemini.MessageTimeout {
		t.Fatalf("spoken = %q, want %q", env.Error.Spoken, gemini.MessageTimeout)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timed-out upstream returned after %s, want < 2s", elapsed)
	}
}

// blockingChatClient blocks GenerateReply until the request context is done.
type blockingChatClient struct{}

func (blockingChatClient) GenerateReply(ctx context.Context, _ string, _ []gemini.Message) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func (blockingChatClient) SynthesizeWAV(context.Context, string, string, string) ([]byte, error) {
	return nil, errors.New("unused")
}

func TestChatValidationErrors(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{
			name:   "empty_messages",
			body:   `{"messages":[]}`,
			status: http.StatusBadRequest,
			code:   "empty_messages",
		},
		{
			name:   "invalid_role",
			body:   `{"messages":[{"role":"system","content":"hi"}]}`,
			status: http.StatusBadRequest,
			code:   "invalid_role",
		},
		{
			name:   "empty_content",
			body:   `{"messages":[{"role":"user","content":"   "}]}`,
			status: http.StatusBadRequest,
			code:   "empty_content",
		},
		{
			name:   "invalid_json",
			body:   `{"messages":`,
			status: http.StatusBadRequest,
			code:   "invalid_json",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &testutil.FakeChatClient{Reply: "unused"}
			router := newChatRouter(t, fake, nil, nil)

			rec := postChat(t, router, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body.String())
			}
			env := decodeChatError(t, rec)
			if env.Error.Code != tc.code {
				t.Fatalf("code = %q, want %q", env.Error.Code, tc.code)
			}
			if fake.ChatCallCount() != 0 {
				t.Fatalf("Gemini was called for an invalid request")
			}
		})
	}
}

func TestChatOversizedBodyReturns413(t *testing.T) {
	router := newChatRouter(t, &testutil.FakeChatClient{Reply: "unused"}, nil, nil)

	huge := strings.Repeat("x", (1<<20)+1024)
	body := `{"messages":[{"role":"user","content":"` + huge + `"}]}`
	rec := postChat(t, router, body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body %s)", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != "body_too_large" {
		t.Fatalf("code = %q, want body_too_large", env.Error.Code)
	}
}

func TestChatRouteRegisteredBeforeAPINotFound(t *testing.T) {
	webDir := testutil.NewTempWebDir(t, map[string]string{
		"index.html": "<html><body>flo-spa</body></html>",
	})
	cfg := testutil.TestConfig(webDir)
	fake := &testutil.FakeChatClient{Reply: "matched"}
	router := newChatFixture(t, cfg, httpapi.RouterDeps{ChatClient: fake})

	rec := postChat(t, router, userTurnBody("false"))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/chat status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if fake.ChatCallCount() != 1 {
		t.Fatalf("chat handler did not run: call count = %d", fake.ChatCallCount())
	}

	// Non-chat /api methods and paths still return the typed JSON 404.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/chat"},
		{http.MethodGet, "/api/unknown"},
		{http.MethodPost, "/api/unknown"},
		{http.MethodPost, "/api"},
		{http.MethodPost, "/API/unknown"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404", tc.method, tc.path, rec.Code)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s %s content-type = %q, want application/json", tc.method, tc.path, rec.Header().Get("Content-Type"))
		}
		if strings.Contains(rec.Body.String(), "flo-spa") {
			t.Fatalf("%s %s fell back to index.html", tc.method, tc.path)
		}
	}
}

func TestChatRejectsTooManyMessages(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "unused"}
	router := newChatRouter(t, fake, nil, nil)

	messages := make([]map[string]string, 51)
	for i := range messages {
		messages[i] = map[string]string{"role": "user", "content": "hi"}
	}
	body, err := json.Marshal(map[string]any{"messages": messages, "withAudio": false})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}

	rec := postChat(t, router, string(body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != "bad_request" {
		t.Fatalf("code = %q, want bad_request", env.Error.Code)
	}
	if fake.ChatCallCount() != 0 {
		t.Fatal("Gemini was called for an over-count payload")
	}
}

func TestChatRejectsOversizedMessageContent(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "unused"}
	router := newChatRouter(t, fake, nil, nil)

	body, err := json.Marshal(map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": strings.Repeat("a", 8001)}},
		"withAudio": false,
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}

	rec := postChat(t, router, string(body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != "bad_request" {
		t.Fatalf("code = %q, want bad_request", env.Error.Code)
	}
	if fake.ChatCallCount() != 0 {
		t.Fatal("Gemini was called for an oversized message")
	}
}

func TestChatModelRetiredReturnsTypedCode(t *testing.T) {
	fake := &testutil.FakeChatClient{
		ReplyErr: fmt.Errorf("gemini: %w", genai.APIError{Code: 404, Message: "model is no longer available"}),
	}
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody("false"))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
	env := decodeChatError(t, rec)
	if env.Error.Code != gemini.CodeModelRetired {
		t.Fatalf("code = %q, want %q", env.Error.Code, gemini.CodeModelRetired)
	}
	if env.Error.Message != gemini.MessageModelRetired {
		t.Fatalf("message = %q, want %q", env.Error.Message, gemini.MessageModelRetired)
	}
	if env.Error.Spoken != gemini.MessageModelRetired {
		t.Fatalf("spoken = %q, want %q", env.Error.Spoken, gemini.MessageModelRetired)
	}
}

func TestClassifyUpstreamError(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		want    string
		wantMsg string
	}{
		{
			name:    "http 404",
			err:     genai.APIError{Code: 404, Message: "model not found"},
			want:    gemini.CodeModelRetired,
			wantMsg: gemini.MessageModelRetired,
		},
		{
			name:    "no longer available string",
			err:     errors.New("models/gemini-2.5-flash-lite is no longer available to new users"),
			want:    gemini.CodeModelRetired,
			wantMsg: gemini.MessageModelRetired,
		},
		{
			name:    "http 402",
			err:     genai.APIError{Code: 402, Message: "prepayment credits are depleted"},
			want:    gemini.CodeQuotaExceeded,
			wantMsg: gemini.MessageQuotaExceeded,
		},
		{
			name:    "prepayment credits string",
			err:     errors.New("Prepayment credits are depleted for this project"),
			want:    gemini.CodeQuotaExceeded,
			wantMsg: gemini.MessageQuotaExceeded,
		},
		{
			name:    "http 429",
			err:     genai.APIError{Code: 429, Message: "resource exhausted"},
			want:    gemini.CodeRateLimited,
			wantMsg: gemini.MessageRateLimited,
		},
		{
			name:    "generic",
			err:     errors.New("boom"),
			want:    gemini.CodeUpstreamError,
			wantMsg: gemini.MessageUpstreamError,
		},
		{
			name:    "wrapped 404",
			err:     fmt.Errorf("connect gemini live: %w", genai.APIError{Code: 404, Message: "not found"}),
			want:    gemini.CodeModelRetired,
			wantMsg: gemini.MessageModelRetired,
		},
		{
			name: "nil",
			err:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, msg := gemini.ClassifyUpstreamError(tc.err)
			if code != tc.want {
				t.Fatalf("code = %q, want %q", code, tc.want)
			}
			if msg != tc.wantMsg {
				t.Fatalf("message = %q, want %q", msg, tc.wantMsg)
			}
		})
	}
}

func TestChatMirrorsTheTurnLanguageForErrors(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "portuguese",
			body: `{"messages":[{"role":"user","content":"Olá Flo, podes pôr leite na lista?"},{"role":"system","content":"hi"}]}`,
			want: "Não consegui perceber quem estava a falar. Podes tentar outra vez?",
		},
		{
			name: "english",
			body: `{"messages":[{"role":"user","content":"Hey Flo, can you add milk to the list?"},{"role":"system","content":"hi"}]}`,
			want: "I couldn't tell who was speaking. Could you try again?",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &testutil.FakeChatClient{Reply: "unused"}
			router := newChatRouter(t, fake, nil, nil)
			env := decodeChatError(t, postChat(t, router, tc.body))
			if env.Error.Code != "invalid_role" {
				t.Fatalf("code = %q, want invalid_role", env.Error.Code)
			}
			if env.Error.Spoken != tc.want {
				t.Fatalf("spoken = %q, want %q", env.Error.Spoken, tc.want)
			}
		})
	}
}

// langCapturingClient records the turn language and configured speech language
// carried on the request context.
type langCapturingClient struct {
	lang   lingo.Lang
	speech string
	calls  int
}

func (c *langCapturingClient) GenerateReply(ctx context.Context, _ string, _ []gemini.Message) (string, error) {
	c.lang = lingo.FromContext(ctx)
	c.speech = lingo.SpeechLanguage(ctx)
	c.calls++
	return "Olá!", nil
}

func (c *langCapturingClient) SynthesizeWAV(context.Context, string, string, string) ([]byte, error) {
	return nil, nil
}

func TestChatPassesTurnAndTTSLanguage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want lingo.Lang
	}{
		{
			name: "portuguese default",
			body: `{"messages":[{"role":"user","content":"Olá Flo, podes pôr leite na lista?"}]}`,
			want: lingo.PT,
		},
		{
			name: "english mirrors",
			body: `{"messages":[{"role":"user","content":"Hey Flo, can you add milk to the list?"}]}`,
			want: lingo.EN,
		},
		{
			name: "ambiguous defaults to pt",
			body: `{"messages":[{"role":"user","content":"ok"}]}`,
			want: lingo.PT,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := &langCapturingClient{}
			router := newChatRouter(t, capture, nil, func(cfg *config.Config) {
				cfg.TTSLanguage = "pt-PT"
				cfg.TTSEnabled = false
			})
			rec := postChat(t, router, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (body %s)", rec.Code, rec.Body.String())
			}
			if capture.calls != 1 {
				t.Fatalf("GenerateReply calls = %d, want 1", capture.calls)
			}
			if capture.lang != tc.want {
				t.Fatalf("turn language = %q, want %q", capture.lang, tc.want)
			}
			if capture.speech != "pt-PT" {
				t.Fatalf("speech language = %q, want pt-PT", capture.speech)
			}
		})
	}
}
