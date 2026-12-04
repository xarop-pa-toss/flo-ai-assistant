package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

type toolsEnv struct {
	router *gin.Engine
	repo   *store.Store
	cfg    config.Config
}

func newToolsEnv(t *testing.T) *toolsEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dbPath := filepath.Join(t.TempDir(), "tools-http.sqlite")
	db, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	for _, u := range []struct{ id, name, role string }{
		{"u_owner", "Owner", auth.RoleOwner},
		{"u_wife", "Wife", auth.RoleWife},
	} {
		if err := repo.CreateUser(context.Background(), store.User{
			ID: u.id, DisplayName: u.name, Role: u.role, PINHash: "unused",
		}); err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	cfg := config.Config{
		DBPath:         dbPath,
		WebDir:         t.TempDir(),
		AuthTTL:        time.Hour,
		ChatModel:      "test-chat",
		GuestModel:     "test-guest",
		LiveModel:      "test-live",
		GuestLiveModel: "test-live",
		DataKey:        bytes.Repeat([]byte{0x42}, auth.DataKeyLength),
	}
	router := httpapi.NewRouterWithDeps(cfg, httpapi.RouterDeps{Store: repo})
	return &toolsEnv{router: router, repo: repo, cfg: cfg}
}

func (e *toolsEnv) session(t *testing.T, id, userID, device string, guest bool) {
	t.Helper()
	now := time.Now().UTC()
	sess := store.Session{
		ID:        id,
		UserID:    userID,
		DeviceID:  device,
		Mode:      auth.ModeDialogue,
		ExpiresAt: now.Add(time.Hour),
		CreatedAt: now,
	}
	if !guest {
		sess.AuthorizedAt = now
	}
	if err := e.repo.CreateSession(context.Background(), sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
}

func (e *toolsEnv) post(t *testing.T, sessionID, device, path string, body any) (int, map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Flo-Device", device)
	if sessionID != "" {
		req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: sessionID})
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	var payload map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, payload
}

func resultOf(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	result, ok := payload["result"].(map[string]any)
	if !ok {
		t.Fatalf("payload has no result object: %v", payload)
	}
	return result
}

func errorCode(t *testing.T, result map[string]any) string {
	t.Helper()
	if result["error"] == nil {
		return ""
	}
	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatalf("result error is not an object: %v", result["error"])
	}
	return errObj["code"].(string)
}

func TestToolsHTTPCrossAccountGuestAndConfirmBinding(t *testing.T) {
	env := newToolsEnv(t)
	env.session(t, "sess_owner", "u_owner", "dev_owner", false)
	env.session(t, "sess_owner2", "u_owner", "dev_owner2", false)
	env.session(t, "sess_wife", "u_wife", "dev_wife", false)
	env.session(t, "sess_guest", "", "dev_guest", true)
	ctx := context.Background()

	status, payload := env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.add", "input": map[string]any{"title": "milk"}})
	if status != http.StatusOK {
		t.Fatalf("add status = %d body=%v", status, payload)
	}
	added := resultOf(t, payload)
	if added["error"] != nil {
		t.Fatalf("add error = %v", added["error"])
	}
	if requestID, _ := added["requestId"].(string); !strings.HasPrefix(requestID, "req_") {
		t.Fatalf("add requestId = %v", added["requestId"])
	}
	if added["tool"] != "todo.add" {
		t.Fatalf("add tool = %v", added["tool"])
	}

	// The owner lists the item.
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.list", "input": map[string]any{}})
	listed := resultOf(t, payload)
	detail := listed["detail"].(map[string]any)
	items := detail["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("owner items = %d, want 1", len(items))
	}
	todoID := items[0].(map[string]any)["id"].(string)

	// The wife sees an empty list and cannot complete the owner's item.
	_, payload = env.post(t, "sess_wife", "dev_wife", "/api/tools",
		map[string]any{"tool": "todo.list", "input": map[string]any{}})
	wifeDetail := resultOf(t, payload)["detail"].(map[string]any)
	if got := len(wifeDetail["items"].([]any)); got != 0 {
		t.Fatalf("wife items = %d, want 0", got)
	}
	_, payload = env.post(t, "sess_wife", "dev_wife", "/api/tools",
		map[string]any{"tool": "todo.complete", "input": map[string]any{"id": todoID}})
	if code := errorCode(t, resultOf(t, payload)); code != "not_found" {
		t.Fatalf("wife complete code = %q, want not_found", code)
	}

	// Guests are denied at the registry and the REST layer answers 403.
	status, payload = env.post(t, "sess_guest", "dev_guest", "/api/tools",
		map[string]any{"tool": "todo.add", "input": map[string]any{"title": "x"}})
	if status != http.StatusForbidden {
		t.Fatalf("guest add status = %d, want 403 (%v)", status, payload)
	}
	if code := errorCode(t, payload); code != "guest_tool_denied" {
		t.Fatalf("guest add code = %q, want guest_tool_denied", code)
	}
	_, payload = env.post(t, "sess_guest", "dev_guest", "/api/tools",
		map[string]any{"tool": "music.set_gain", "input": map[string]any{"gain": 0.5}})
	if code := errorCode(t, resultOf(t, payload)); code != "" {
		t.Fatalf("guest music code = %q, want allowed", code)
	}

	// Unknown tools and bad input are typed, never panics.
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "nope", "input": map[string]any{}})
	if code := errorCode(t, resultOf(t, payload)); code != "unknown_tool" {
		t.Fatalf("unknown tool code = %q", code)
	}
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.add", "input": map[string]any{"title": 7}})
	if code := errorCode(t, resultOf(t, payload)); code != "bad_input" {
		t.Fatalf("bad input code = %q", code)
	}

	// Destructive delete asks first; cancel leaves the row untouched.
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.delete", "input": map[string]any{"id": todoID}})
	deleteResult := resultOf(t, payload)
	confirmation, ok := deleteResult["confirmation"].(map[string]any)
	if !ok {
		t.Fatalf("delete did not return a confirmation: %v", deleteResult)
	}
	requestID := confirmation["requestId"].(string)
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools/confirm",
		map[string]any{"requestId": requestID, "approve": false})
	cancelled := resultOf(t, payload)
	if code := errorCode(t, cancelled); code != "" {
		t.Fatalf("cancel code = %q, want success", code)
	}
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools/confirm",
		map[string]any{"requestId": requestID, "approve": true})
	if code := errorCode(t, resultOf(t, payload)); code != "confirmation_not_found" {
		t.Fatalf("approve after cancel code = %q, want confirmation_not_found", code)
	}
	ownerItems, err := env.repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list after cancel: %v", err)
	}
	if len(ownerItems) != 1 {
		t.Fatalf("row count after cancel = %d, want 1", len(ownerItems))
	}

	// A wife cannot approve the owner's pending call, and an owner on another
	// device cannot either.
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.delete", "input": map[string]any{"id": todoID}})
	requestID = resultOf(t, payload)["confirmation"].(map[string]any)["requestId"].(string)
	_, payload = env.post(t, "sess_wife", "dev_wife", "/api/tools/confirm",
		map[string]any{"requestId": requestID, "approve": true})
	if code := errorCode(t, resultOf(t, payload)); code != "confirmation_not_found" {
		t.Fatalf("wife approve code = %q, want confirmation_not_found", code)
	}
	_, payload = env.post(t, "sess_owner2", "dev_owner2", "/api/tools/confirm",
		map[string]any{"requestId": requestID, "approve": true})
	if code := errorCode(t, resultOf(t, payload)); code != "confirmation_not_found" {
		t.Fatalf("other device approve code = %q, want confirmation_not_found", code)
	}
	ownerItems, err = env.repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list after denied confirms: %v", err)
	}
	if len(ownerItems) != 1 {
		t.Fatalf("row count after denied confirms = %d, want 1", len(ownerItems))
	}

	// The owner on the issuing device approves and the row is deleted.
	_, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools/confirm",
		map[string]any{"requestId": requestID, "approve": true})
	approved := resultOf(t, payload)
	if code := errorCode(t, approved); code != "" {
		t.Fatalf("owner approve code = %q", code)
	}
	if approved["requestId"] != requestID || approved["tool"] != "todo.delete" {
		t.Fatalf("approved result identity = %v", approved)
	}
	ownerItems, err = env.repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list after approve: %v", err)
	}
	if len(ownerItems) != 0 {
		t.Fatalf("row count after approve = %d, want 0", len(ownerItems))
	}
}

func TestToolsRequireSession(t *testing.T) {
	env := newToolsEnv(t)
	status, payload := env.post(t, "", "", "/api/tools",
		map[string]any{"tool": "todo.list", "input": map[string]any{}})
	if status != http.StatusUnauthorized {
		t.Fatalf("status = %d body=%v, want 401", status, payload)
	}
}

// REST tool callers have no decoded chat turn, so Accept-Language decides the
// spoken language instead of the pt-PT default.
func TestToolsHTTPAcceptLanguageSelectsSpokenLanguage(t *testing.T) {
	env := newToolsEnv(t)
	env.session(t, "sess_owner", "u_owner", "dev_owner", false)

	spoken := func(accept string) string {
		t.Helper()
		body, err := json.Marshal(map[string]any{"tool": "todo.list", "input": map[string]any{}})
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/tools", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Flo-Device", "dev_owner")
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		req.AddCookie(&http.Cookie{Name: httpapi.SessionCookieName, Value: "sess_owner"})
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		var payload map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
		got, _ := resultOf(t, payload)["spoken"].(string)
		return got
	}

	cases := []struct{ accept, want string }{
		{"en", "You have nothing on your list."},
		{"en-GB,en;q=0.9", "You have nothing on your list."},
		{"pt-PT", "Não tens nada na tua lista."},
		{"", "Não tens nada na tua lista."},
	}
	for _, tc := range cases {
		if got := spoken(tc.accept); got != tc.want {
			t.Errorf("Accept-Language %q: spoken = %q, want %q", tc.accept, got, tc.want)
		}
	}
}

func TestToolsHTTPRejectsLegacyNameField(t *testing.T) {
	env := newToolsEnv(t)
	env.session(t, "sess_owner", "u_owner", "dev_owner", false)

	status, payload := env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"name": "todo.list", "input": map[string]any{}})
	if status != http.StatusBadRequest {
		t.Fatalf("name-only status = %d, want 400; body = %v", status, payload)
	}
	errObj, _ := payload["error"].(map[string]any)
	if errObj["code"] != "bad_request" {
		t.Fatalf("name-only error = %v, want bad_request", payload["error"])
	}

	status, payload = env.post(t, "sess_owner", "dev_owner", "/api/tools",
		map[string]any{"tool": "todo.list", "input": map[string]any{}})
	if status != http.StatusOK {
		t.Fatalf("tool field status = %d, want 200; body = %v", status, payload)
	}
	if result := resultOf(t, payload); result["error"] != nil {
		t.Fatalf("tool field result error = %v", result["error"])
	}
}
