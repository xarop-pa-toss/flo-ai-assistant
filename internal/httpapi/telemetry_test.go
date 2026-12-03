package httpapi_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
)

func seedTelemetryEvent(t *testing.T, db *sql.DB, id, userID, kind, tool string, latencyMS int64, createdAt time.Time) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO usage_events (id, user_id, model, input_tokens, output_tokens, latency_ms, created_at, kind, tool, ok)
		VALUES (?, ?, 'gemini-test', 10, 20, ?, ?, ?, ?, 1)`,
		id, userID, latencyMS, createdAt.UTC().Format(time.RFC3339Nano), kind, nullTool(tool))
	if err != nil {
		t.Fatalf("seed usage event %s: %v", id, err)
	}
}

func nullTool(tool string) any {
	if tool == "" {
		return nil
	}
	return tool
}

func TestTelemetrySummaryRequiresSession(t *testing.T) {
	env := newAuthTestEnv(t)
	rec := env.request(http.MethodGet, "/api/telemetry/summary?days=7", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "unauthenticated" {
		t.Fatalf("error code = %q, want unauthenticated", code)
	}
}

func TestTelemetrySummaryGuestForbidden(t *testing.T) {
	env := newAuthTestEnv(t)
	rec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "guest-device", "mode": "open",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, httpapi.SessionCookieName)

	summary := env.request(http.MethodGet, "/api/telemetry/summary?days=7", nil, cookie, "guest-device")
	if summary.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body = %s", summary.Code, summary.Body.String())
	}
	// RequireMember now rejects the guest before the handler's own
	// guest_forbidden check; the shared middleware code is guest_history_denied.
	if code := decodeAPIError(t, summary).Error.Code; code != "guest_history_denied" {
		t.Fatalf("error code = %q, want guest_history_denied", code)
	}
}

func TestTelemetrySummaryOwnerAggregatesMembersScopeToSelf(t *testing.T) {
	env := newAuthTestEnv(t)
	now := time.Now().UTC()
	seedTelemetryEvent(t, env.store.DB(), "ue_owner_1", "u_owner", "chat", "", 120, now)
	seedTelemetryEvent(t, env.store.DB(), "ue_owner_2", "u_owner", "tool", "search.web", 240, now)
	seedTelemetryEvent(t, env.store.DB(), "ue_wife_1", "u_wife", "chat", "", 360, now)
	seedTelemetryEvent(t, env.store.DB(), "ue_stale", "u_wife", "chat", "", 480, now.AddDate(0, 0, -30))

	ownerCookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	ownerRec := env.request(http.MethodGet, "/api/telemetry/summary?days=15", nil, ownerCookie, "owner-device")
	if ownerRec.Code != http.StatusOK {
		t.Fatalf("owner status = %d, body = %s", ownerRec.Code, ownerRec.Body.String())
	}
	var owner store.TelemetrySummary
	if err := json.Unmarshal(ownerRec.Body.Bytes(), &owner); err != nil {
		t.Fatalf("decode owner summary: %v", err)
	}
	if owner.TotalEvents != 3 || owner.HouseholdEvents != 3 || owner.GuestEvents != 0 {
		t.Fatalf("owner totals = %+v, want 3/3/0 and the 30-day-old row excluded", owner)
	}

	wifeCookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")
	wifeRec := env.request(http.MethodGet, "/api/telemetry/summary?days=15", nil, wifeCookie, "wife-device")
	if wifeRec.Code != http.StatusOK {
		t.Fatalf("wife status = %d, body = %s", wifeRec.Code, wifeRec.Body.String())
	}
	var wife store.TelemetrySummary
	if err := json.Unmarshal(wifeRec.Body.Bytes(), &wife); err != nil {
		t.Fatalf("decode wife summary: %v", err)
	}
	if wife.TotalEvents != 1 {
		t.Fatalf("wife TotalEvents = %d, want only her own row", wife.TotalEvents)
	}

	// Aggregates only: no transcript or message payloads may appear.
	for _, banned := range []string{"\"messages\"", "\"content\"", "\"reply\"", "\"userId\""} {
		if body := ownerRec.Body.String(); strings.Contains(body, banned) {
			t.Fatalf("owner summary leaked raw field %s: %s", banned, body)
		}
	}
}

type usageChatStub struct {
	usage gemini.Usage
}

func (s usageChatStub) GenerateReply(ctx context.Context, model string, messages []gemini.Message) (string, error) {
	return "Hello from the stub.", nil
}

func (s usageChatStub) GenerateReplyWithUsage(ctx context.Context, model string, messages []gemini.Message) (gemini.ReplyResult, error) {
	return gemini.ReplyResult{Text: "Hello from the stub.", Usage: s.usage}, nil
}

func (s usageChatStub) SynthesizeWAV(ctx context.Context, model, voice, text string) ([]byte, error) {
	return nil, errors.New("tts is disabled in tests")
}

func TestChatRecordsUsageEvent(t *testing.T) {
	env := newAuthTestEnv(t)
	recorder := telemetry.NewRecorder(env.store.DB())
	recorder.Start(context.Background())
	t.Cleanup(recorder.Stop)
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    usageChatStub{usage: gemini.Usage{InputTokens: 17, OutputTokens: 29}},
		Telemetry:     recorder,
	})

	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	rec := env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": "hello"}},
		"withAudio": false,
	}, cookie, "owner-device")
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var kind, model string
	var input, output, ok int
	var err error
	// Recording is asynchronous by design, so give the drain goroutine a
	// bounded window to commit the row instead of assuming it already ran.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = env.store.DB().QueryRowContext(context.Background(), `
			SELECT kind, model, input_tokens, output_tokens, ok
			FROM usage_events WHERE kind = 'chat'`).Scan(&kind, &model, &input, &output, &ok)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("read chat usage event: %v", err)
	}
	if input != 17 || output != 29 || ok != 1 {
		t.Fatalf("chat usage = in %d out %d ok %d, want 17/29/1", input, output, ok)
	}
	if kind != "chat" || model == "" {
		t.Fatalf("chat event kind/model = %q/%q, want chat and a model", kind, model)
	}
}

// TestChatRespondsWhenTelemetryQueueIsFull proves the chat reply no longer
// depends on the telemetry writer: with the event queue saturated the handler
// still returns 200 with the model's reply.
func TestChatRespondsWhenTelemetryQueueIsFull(t *testing.T) {
	env := newAuthTestEnv(t)
	recorder := telemetry.NewRecorder(env.store.DB())
	// Never started, so nothing drains and the bounded queue stays full.
	for i := 0; i < 2048; i++ {
		recorder.Enqueue(telemetry.Event{UserID: "u_owner", Kind: telemetry.KindChat, Model: "m"})
	}
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		ChatClient:    usageChatStub{usage: gemini.Usage{InputTokens: 1, OutputTokens: 1}},
		Telemetry:     recorder,
	})

	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")
	start := time.Now()
	rec := env.request(http.MethodPost, "/api/chat", map[string]any{
		"messages":  []map[string]string{{"role": "user", "content": "hello"}},
		"withAudio": false,
	}, cookie, "owner-device")
	elapsed := time.Since(start)

	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d with a full telemetry queue, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode chat response: %v", err)
	}
	if body.Reply == "" {
		t.Fatalf("reply is empty, want the model reply even when telemetry is saturated")
	}
	if elapsed > time.Second {
		t.Fatalf("chat request took %s with a full telemetry queue, want under 1s", elapsed)
	}
}

func TestTelemetrySummaryDaysValidation(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	for _, raw := range []string{"0", "-1", "abc", "1.5"} {
		rec := env.request(http.MethodGet, "/api/telemetry/summary?days="+raw, nil, cookie, "owner-device")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("days=%s status = %d, want 400; body = %s", raw, rec.Code, rec.Body.String())
		}
		if code := decodeAPIError(t, rec).Error.Code; code != "bad_request" {
			t.Fatalf("days=%s code = %q, want bad_request", raw, code)
		}
	}

	for _, raw := range []string{"", "1", "15", "16", "100"} {
		path := "/api/telemetry/summary"
		if raw != "" {
			path += "?days=" + raw
		}
		rec := env.request(http.MethodGet, path, nil, cookie, "owner-device")
		if rec.Code != http.StatusOK {
			t.Fatalf("days=%q status = %d, want 200; body = %s", raw, rec.Code, rec.Body.String())
		}
	}
}
