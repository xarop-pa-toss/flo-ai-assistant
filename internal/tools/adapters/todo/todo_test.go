package todo_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/todo"
)

func fixture(t *testing.T) (*store.Store, *tools.Registry) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "todo.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	for _, u := range []struct{ id, role string }{
		{"u_owner", auth.RoleOwner},
		{"u_wife", auth.RoleWife},
	} {
		if err := repo.CreateUser(context.Background(), store.User{
			ID: u.id, DisplayName: u.id, Role: u.role, PINHash: "unused",
		}); err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	r := tools.NewRegistry()
	todo.Register(r, repo)
	return repo, r
}

func actor(id, role, device string) auth.AuthSession {
	return auth.AuthSession{UserID: id, Role: role, DeviceID: device}
}

func decodeDetail[T any](t *testing.T, result tools.ToolResult) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(result.Detail, &out); err != nil {
		t.Fatalf("decode detail %s: %v", result.Detail, err)
	}
	return out
}

func TestTodoTable(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	seed, err := repo.CreateTodo(ctx, "u_owner", "milk")
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	cases := []struct {
		name     string
		tool     string
		input    string
		actor    auth.AuthSession
		wantCode string
	}{
		{"owner add", "todo.add", `{"title":"bread"}`, owner, ""},
		{"empty title", "todo.add", `{"title":"  "}`, owner, "bad_input"},
		{"missing title", "todo.add", `{}`, owner, "bad_input"},
		{"owner list", "todo.list", `{}`, owner, ""},
		{"owner complete", "todo.complete", `{"id":"` + seed.ID + `"}`, owner, ""},
		{"owner complete malformed", "todo.complete", `{"id":"todo_missing"}`, owner, "bad_input"},
		{"owner complete unknown", "todo.complete", `{"id":"todo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, owner, "not_found"},
		{"wife list is empty", "todo.list", `{}`, actor("u_wife", auth.RoleWife, "dev_wife"), ""},
		{"wife cannot complete owner item", "todo.complete", `{"id":"` + seed.ID + `"}`, actor("u_wife", auth.RoleWife, "dev_wife"), "not_found"},
		{"guest cannot add", "todo.add", `{"title":"x"}`, actor("", auth.RoleGuest, "dev_guest"), "guest_tool_denied"},
		{"guest cannot list", "todo.list", `{}`, actor("", auth.RoleGuest, "dev_guest"), "guest_tool_denied"},
		{"owner delete asks", "todo.delete", `{"id":"` + seed.ID + `"}`, owner, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := r.Invoke(ctx, tc.tool, json.RawMessage(tc.input), tc.actor)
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
			if result.RequestID == "" || result.Tool != tc.tool {
				t.Fatalf("result identity = %+v", result)
			}
			if tc.tool == "todo.list" && strings.HasPrefix(tc.name, "wife") {
				detail := decodeDetail[struct {
					Items []store.TodoItem `json:"items"`
				}](t, result)
				if len(detail.Items) != 0 {
					t.Fatalf("wife saw %d items, want 0", len(detail.Items))
				}
			}
		})
	}
}

func TestWifeCannotDeleteOwnerItemEvenAfterConfirmation(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	item, err := repo.CreateTodo(ctx, "u_owner", "owner only")
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	wife := actor("u_wife", auth.RoleWife, "dev_wife")
	pending, err := r.Invoke(ctx, "todo.delete", json.RawMessage(`{"id":"`+item.ID+`"}`), wife)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatal("expected a confirmation for the wife's own pending call")
	}
	result, err := r.Manager().Approve(pending.Confirmation.RequestID, wife)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if result.Error == nil || result.Error.Code != "not_found" {
		t.Fatalf("approve error = %+v, want not_found", result.Error)
	}
	items, err := repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("owner items = %d, want 1", len(items))
	}
}

func TestTodoDeleteConfirmationCancelWritesNothing(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	item, err := repo.CreateTodo(ctx, "u_owner", "keep me")
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list before: %v", err)
	}

	pending, err := r.Invoke(ctx, "todo.delete", json.RawMessage(`{"id":"`+item.ID+`"}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatal("todo.delete did not require confirmation")
	}
	if !strings.Contains(pending.Confirmation.Prompt, item.ID) {
		t.Fatalf("prompt = %q, want it to name the item", pending.Confirmation.Prompt)
	}
	cancelled := r.Manager().Cancel(pending.Confirmation.RequestID, owner)
	if cancelled.Error != nil {
		t.Fatalf("cancel: %+v", cancelled.Error)
	}
	after, err := repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("list after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("row count changed after cancel: before=%d after=%d", len(before), len(after))
	}
	approved, err := r.Manager().Approve(pending.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve after cancel: %v", err)
	}
	if approved.Error == nil || approved.Error.Code != "confirmation_not_found" {
		t.Fatalf("approve after cancel error = %+v", approved.Error)
	}
}
