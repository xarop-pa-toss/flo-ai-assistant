package calendar_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/calendar"
)

func fixture(t *testing.T) (*store.Store, *tools.Registry) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "calendar.sqlite"))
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
	calendar.Register(r, repo)
	return repo, r
}

func actor(id, role, device string) auth.AuthSession {
	return auth.AuthSession{UserID: id, Role: role, DeviceID: device}
}

type listDetail struct {
	Events []store.CalendarEvent `json:"events"`
}

func TestCalendarTable(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	starts := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	seed, err := repo.CreateCalendarEvent(ctx, "u_owner", "dentist", starts, starts.Add(time.Hour))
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
		{"owner add", "calendar.add", `{"title":"lunch","startsAt":"2026-08-02T12:00:00Z"}`, owner, ""},
		{"bad startsAt", "calendar.add", `{"title":"lunch","startsAt":"tomorrow"}`, owner, "bad_input"},
		{"ends before starts", "calendar.add", `{"title":"x","startsAt":"2026-08-02T12:00:00Z","endsAt":"2026-08-02T11:00:00Z"}`, owner, "bad_input"},
		{"missing title", "calendar.add", `{"startsAt":"2026-08-02T12:00:00Z"}`, owner, "bad_input"},
		{"owner list", "calendar.list", `{}`, owner, ""},
		{"wife list is empty", "calendar.list", `{}`, actor("u_wife", auth.RoleWife, "dev_wife"), ""},
		{"guest cannot add", "calendar.add", `{"title":"x","startsAt":"2026-08-02T12:00:00Z"}`, actor("", auth.RoleGuest, "dev_guest"), "guest_tool_denied"},
		{"guest cannot list", "calendar.list", `{}`, actor("", auth.RoleGuest, "dev_guest"), "guest_tool_denied"},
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
			if tc.tool == "calendar.list" && tc.actor.Role == auth.RoleWife {
				var detail listDetail
				if err := json.Unmarshal(result.Detail, &detail); err != nil {
					t.Fatalf("decode detail: %v", err)
				}
				if len(detail.Events) != 0 {
					t.Fatalf("wife saw %d events, want 0", len(detail.Events))
				}
			}
		})
	}

	// The owner sees the seeded event; the wife cannot delete it even with her
	// own confirmation, because the store filters by user id.
	list, err := r.Invoke(ctx, "calendar.list", json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("owner list: %v", err)
	}
	var detail listDetail
	if err := json.Unmarshal(list.Detail, &detail); err != nil {
		t.Fatalf("decode owner list: %v", err)
	}
	if len(detail.Events) != 2 {
		t.Fatalf("owner events = %d, want 2", len(detail.Events))
	}

	wife := actor("u_wife", auth.RoleWife, "dev_wife")
	pending, err := r.Invoke(ctx, "calendar.delete", json.RawMessage(`{"id":"`+seed.ID+`"}`), wife)
	if err != nil {
		t.Fatalf("wife delete: %v", err)
	}
	approved, err := r.Manager().Approve(pending.Confirmation.RequestID, wife)
	if err != nil {
		t.Fatalf("wife approve: %v", err)
	}
	if approved.Error == nil || approved.Error.Code != "not_found" {
		t.Fatalf("wife approve error = %+v, want not_found", approved.Error)
	}

	ownerDelete, err := r.Invoke(ctx, "calendar.delete", json.RawMessage(`{"id":"`+seed.ID+`"}`), owner)
	if err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if ownerDelete.Confirmation == nil {
		t.Fatal("calendar.delete did not require confirmation")
	}
	cancelled := r.Manager().Cancel(ownerDelete.Confirmation.RequestID, owner)
	if cancelled.Error != nil {
		t.Fatalf("cancel: %+v", cancelled.Error)
	}
	if events, err := repo.ListCalendarEvents(ctx, "u_owner"); err != nil || len(events) != 2 {
		t.Fatalf("events after cancel = %d, err=%v; want 2", len(events), err)
	}
}
