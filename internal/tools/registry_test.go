package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"google.golang.org/genai"
)

type echoInput struct {
	Title string `json:"title"`
}

type echoTool struct{}

func (echoTool) Name() string { return "test.echo" }

func (echoTool) Run(_ context.Context, in echoInput, _ auth.AuthSession) (tools.ToolResult, error) {
	return tools.ToolResult{Spoken: "echo " + in.Title, Detail: json.RawMessage(`{"ok":true}`)}, nil
}

type writeTool struct{ count *int32 }

func (writeTool) Name() string { return "test.write" }

func (w writeTool) Run(_ context.Context, _ struct{}, _ auth.AuthSession) (tools.ToolResult, error) {
	atomic.AddInt32(w.count, 1)
	return tools.ToolResult{Spoken: "wrote", Detail: json.RawMessage(`{}`)}, nil
}

var schema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"title": map[string]any{"type": "string"},
	},
	"required": []any{"title"},
}

func newRegistry(t *testing.T, count *int32) *tools.Registry {
	t.Helper()
	r := tools.NewRegistry()
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.echo", Schema: schema})
	tools.Register(r, writeTool{count: count}, tools.Spec{
		Name:        "test.write",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.member", Schema: schema})
	return r
}

func ownerActor() auth.AuthSession {
	return auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
}

func TestInvokeTypedFailuresNeverPanic(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	ctx := context.Background()

	cases := []struct {
		name     string
		tool     string
		input    string
		actor    auth.AuthSession
		wantCode string
	}{
		{"unknown", "does.not.exist", `{}`, ownerActor(), "unknown_tool"},
		{"bad json", "test.echo", `{`, ownerActor(), "bad_input"},
		{"wrong type", "test.echo", `{"title":7}`, ownerActor(), "bad_input"},
		{"missing required", "test.echo", `{}`, ownerActor(), "bad_input"},
		{"guest denied", "test.member", `{"title":"x"}`, auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}, "guest_tool_denied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := r.Invoke(ctx, tc.tool, json.RawMessage(tc.input), tc.actor)
			if err != nil {
				t.Fatalf("Invoke returned transport error: %v", err)
			}
			if result.Error == nil || result.Error.Code != tc.wantCode {
				t.Fatalf("error = %+v, want code %q", result.Error, tc.wantCode)
			}
			if !strings.HasPrefix(result.RequestID, "req_") || len(result.RequestID) != 20 {
				t.Fatalf("requestId = %q, want req_ + 16 hex", result.RequestID)
			}
			if result.Tool != tc.tool {
				t.Fatalf("tool = %q, want %q", result.Tool, tc.tool)
			}
		})
	}
}

func TestEverySuccessfulResultHasRequestIDAndTool(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	result, err := r.Invoke(context.Background(), "test.echo", json.RawMessage(`{"title":"milk"}`), ownerActor())
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.RequestID == "" || result.Tool == "" {
		t.Fatalf("result missing identity: %+v", result)
	}
}

func TestDestructiveInvokeRequiresConfirmationAndBindsActor(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	ctx := context.Background()
	owner := ownerActor()

	result, err := r.Invoke(ctx, "test.write", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Confirmation == nil {
		t.Fatal("destructive tool ran without confirmation")
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatal("destructive tool executed before approval")
	}
	requestID := result.Confirmation.RequestID

	wife := auth.AuthSession{UserID: "u_wife", Role: auth.RoleWife, DeviceID: "dev_wife"}
	wifeResult, err := r.Manager().Approve(requestID, wife)
	if err != nil {
		t.Fatalf("wife approve: %v", err)
	}
	if wifeResult.Error == nil || wifeResult.Error.Code != "confirmation_not_found" {
		t.Fatalf("wife approve error = %+v, want confirmation_not_found", wifeResult.Error)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatal("wife's approval executed the owner's pending write")
	}

	otherDevice := owner
	otherDevice.DeviceID = "dev_other"
	deviceResult, err := r.Manager().Approve(requestID, otherDevice)
	if err != nil {
		t.Fatalf("other device approve: %v", err)
	}
	if deviceResult.Error == nil || deviceResult.Error.Code != "confirmation_not_found" {
		t.Fatalf("other device error = %+v, want confirmation_not_found", deviceResult.Error)
	}

	approved, err := r.Manager().Approve(requestID, owner)
	if err != nil {
		t.Fatalf("owner approve: %v", err)
	}
	if approved.Error != nil {
		t.Fatalf("owner approve error = %+v", approved.Error)
	}
	if atomic.LoadInt32(&count) != 1 {
		t.Fatalf("count = %d, want 1 after approval", count)
	}
	if approved.RequestID != requestID || approved.Tool != "test.write" {
		t.Fatalf("approved result identity = %+v", approved)
	}

	// A confirmed call is single-use.
	again, err := r.Manager().Approve(requestID, owner)
	if err != nil {
		t.Fatalf("second approve: %v", err)
	}
	if again.Error == nil || again.Error.Code != "confirmation_not_found" {
		t.Fatalf("second approve error = %+v, want confirmation_not_found", again.Error)
	}
	if atomic.LoadInt32(&count) != 1 {
		t.Fatalf("count = %d, want 1 after replayed approval", count)
	}
}

func TestCancelPerformsZeroWrites(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	ctx := context.Background()
	owner := ownerActor()

	pending, err := r.Invoke(ctx, "test.write", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	cancelled := r.Manager().Cancel(pending.Confirmation.RequestID, owner)
	if cancelled.Error != nil {
		t.Fatalf("cancel error = %+v", cancelled.Error)
	}
	after, err := r.Manager().Approve(pending.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve after cancel: %v", err)
	}
	if after.Error == nil || after.Error.Code != "confirmation_not_found" {
		t.Fatalf("approve after cancel error = %+v, want confirmation_not_found", after.Error)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want 0 writes after cancel", count)
	}
}

func TestCancelByAnotherActorDoesNotDropPendingCall(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	owner := ownerActor()
	pending, err := r.Invoke(context.Background(), "test.write", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	wife := auth.AuthSession{UserID: "u_wife", Role: auth.RoleWife, DeviceID: "dev_wife"}
	wifeCancel := r.Manager().Cancel(pending.Confirmation.RequestID, wife)
	if wifeCancel.Error == nil || wifeCancel.Error.Code != "confirmation_not_found" {
		t.Fatalf("wife cancel error = %+v, want confirmation_not_found", wifeCancel.Error)
	}
	if _, ok := r.Manager().Pending(pending.Confirmation.RequestID); !ok {
		t.Fatal("wife's cancel removed the owner's pending call")
	}
}

func TestDeclarationsRespectGuestPolicy(t *testing.T) {
	r := tools.NewRegistry()
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.member", Schema: schema})
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.guest", GuestAllowed: true, Schema: schema})

	names := func(actor auth.AuthSession) []string {
		var out []string
		for _, decl := range r.Declarations(actor) {
			out = append(out, decl.Name)
		}
		return out
	}
	member := names(ownerActor())
	if len(member) != 2 {
		t.Fatalf("member declarations = %v, want 2", member)
	}
	guest := names(auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"})
	if len(guest) != 1 || guest[0] != "test.guest" {
		t.Fatalf("guest declarations = %v, want only test.guest", guest)
	}
}

func TestInvokeRejectsEmptyAndUnknownRoles(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	for _, role := range []string{"", "superadmin", "OWNER"} {
		actor := auth.AuthSession{UserID: "u_x", Role: role, DeviceID: "dev_x"}
		if decls := r.Declarations(actor); len(decls) != 0 {
			t.Fatalf("role %q declarations = %d, want none", role, len(decls))
		}
		for _, tool := range []string{"test.echo", "test.write"} {
			result, err := r.Invoke(context.Background(), tool, json.RawMessage(`{"title":"x"}`), actor)
			if err != nil {
				t.Fatalf("role %q invoke %s: %v", role, tool, err)
			}
			if result.Error == nil || result.Error.Code != "unauthorized" {
				t.Fatalf("role %q tool %s error = %+v, want unauthorized", role, tool, result.Error)
			}
		}
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want no execution for unknown roles", count)
	}
}

func TestInvokeMemberDestructiveRequiresAuthorizedSession(t *testing.T) {
	var count int32
	r := newRegistry(t, &count)
	member := ownerActor()
	if result, err := r.Invoke(context.Background(), "test.write", json.RawMessage(`{}`), member); err != nil || result.Confirmation == nil {
		t.Fatalf("member destructive = %+v, err %v, want confirmation", result, err)
	}

	expired := member
	expired.AuthorizedAt = time.Now().Add(-2 * time.Hour)
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	result, err := r.Invoke(context.Background(), "test.write", json.RawMessage(`{}`), expired)
	if err != nil {
		t.Fatalf("expired invoke: %v", err)
	}
	if result.Error == nil || result.Error.Code != "unauthorized" {
		t.Fatalf("expired destructive error = %+v, want unauthorized", result.Error)
	}
}

func TestInvokeGuestLimitedToGuestAllowedNonDestructiveTools(t *testing.T) {
	r := tools.NewRegistry()
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.member", Schema: schema})
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.guest", GuestAllowed: true, Schema: schema})
	tools.Register(r, echoTool{}, tools.Spec{Name: "test.guest_write", GuestAllowed: true, Destructive: true, Schema: schema})

	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}
	if result, err := r.Invoke(context.Background(), "test.guest_write", json.RawMessage(`{"title":"x"}`), guest); err != nil || result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("guest destructive = %+v, err %v, want guest_tool_denied", result, err)
	}
	if result, err := r.Invoke(context.Background(), "test.member", json.RawMessage(`{"title":"x"}`), guest); err != nil || result.Error == nil || result.Error.Code != "guest_tool_denied" {
		t.Fatalf("guest member tool = %+v, err %v, want guest_tool_denied", result, err)
	}
	if result, err := r.Invoke(context.Background(), "test.guest", json.RawMessage(`{"title":"x"}`), guest); err != nil || result.Error != nil || result.Spoken != "echo x" {
		t.Fatalf("guest allowed = %+v, err %v, want execution", result, err)
	}
}

func TestRegistrySpokenLinesAreBilingual(t *testing.T) {
	r := tools.NewRegistry()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	pt, err := r.Invoke(context.Background(), "nope.missing", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("pt invoke: %v", err)
	}
	if pt.Error == nil || pt.Error.Code != "unknown_tool" {
		t.Fatalf("pt error = %+v, want unknown_tool", pt.Error)
	}
	if want := "Ainda não sei fazer isso."; pt.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", pt.Spoken, want)
	}

	en, err := r.Invoke(lingo.WithLang(context.Background(), lingo.EN), "nope.missing", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("en invoke: %v", err)
	}
	if want := "I don't know how to do that yet."; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}
}

// The fallback confirmation must speak a human label, never the wire tool id;
// the id stays in the structured confirmation payload.
func TestGenericConfirmationPromptUsesHumanLabel(t *testing.T) {
	r := tools.NewRegistry()
	tools.Register(r, writeTool{count: new(int32)}, tools.Spec{
		Name:        "search.web",
		Destructive: true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})

	pt, err := r.Invoke(lingo.WithLang(context.Background(), lingo.PT), "search.web", json.RawMessage(`{}`), ownerActor())
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if pt.Confirmation == nil {
		t.Fatal("destructive tool ran without confirmation")
	}
	if want := "Queres que eu use a pesquisa web?"; pt.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", pt.Spoken, want)
	}
	if strings.Contains(pt.Spoken, "search.web") {
		t.Fatalf("pt spoken leaked the wire id: %q", pt.Spoken)
	}
	if pt.Confirmation.Tool != "search.web" {
		t.Fatalf("confirmation tool = %q, want the wire id", pt.Confirmation.Tool)
	}

	en, err := r.Invoke(lingo.WithLang(context.Background(), lingo.EN), "search.web", json.RawMessage(`{}`), ownerActor())
	if err != nil {
		t.Fatalf("Invoke EN: %v", err)
	}
	if want := "Go ahead with a web search?"; en.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", en.Spoken, want)
	}
}

// TestLiveDeclarationsExcludeGatedTools keeps voice honest: a tool that can
// require approval must never be advertised to a socket with no approval
// surface, or the model would call it and the registry would refuse mid-turn.
// TestLiveDeclarationsExcludeSurfacelessTools: a voice socket cannot show a
// generated image, so the tool must not be advertised there even though it is
// harmless.
func TestLiveDeclarationsExcludeSurfacelessTools(t *testing.T) {
	r := tools.NewRegistry()
	tools.Register(r, echoTool{}, tools.Spec{
		Name:   "images.generate",
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, echoTool{}, tools.Spec{
		Name:   "music.play",
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
	})

	live := r.LiveDeclarations(ownerActor())
	if len(live) != 1 || live[0].Name != "music.play" {
		t.Fatalf("live declarations = %v, want only music.play", live)
	}
	if typed := r.ToolSpecs(ownerActor()); len(typed) != 2 {
		t.Fatalf("typed specs = %v, want both tools", typed)
	}
}

func TestLiveDeclarationsExcludeGatedTools(t *testing.T) {
	r := tools.NewRegistry()
	tools.Register(r, echoTool{}, tools.Spec{
		Name:   "test.read",
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, writeTool{}, tools.Spec{
		Name:          "test.write",
		Destructive:   true,
		GuestAllowed:  true,
		ConfirmPrompt: func(context.Context, json.RawMessage) string { return "Confirm?" },
		Schema:        map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, writeTool{}, tools.Spec{
		Name:              "test.dynamic",
		NeedsConfirmation: func(context.Context, json.RawMessage, auth.AuthSession) (bool, string) { return true, "Confirm?" },
		Schema:            map[string]any{"type": "object", "properties": map[string]any{}},
	})

	owner := auth.AuthSession{UserID: "owner", Role: auth.RoleOwner}
	all := r.Declarations(owner)
	live := r.LiveDeclarations(owner)

	namesOf := func(decls []*genai.FunctionDeclaration) []string {
		out := make([]string, 0, len(decls))
		for _, d := range decls {
			out = append(out, d.Name)
		}
		return out
	}
	if got := namesOf(all); len(got) != 3 {
		t.Fatalf("typed declarations = %v, want all three tools", got)
	}
	if got, want := namesOf(live), []string{"test.read"}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("live declarations = %v, want only test.read", got)
	}

	guest := auth.AuthSession{UserID: "g", Role: auth.RoleGuest}
	guestLive := namesOf(r.LiveDeclarations(guest))
	if len(guestLive) != 0 {
		t.Fatalf("guest live declarations = %v, want none (test.read is not guest-allowed)", guestLive)
	}
}
