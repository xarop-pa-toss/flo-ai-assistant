package calendar_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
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
	calendar.RegisterWithClock(r, repo, func() time.Time {
		return time.Date(2030, 7, 1, 9, 0, 0, 0, time.UTC)
	})
	return repo, r
}

func actor(id, role, device string) auth.AuthSession {
	return auth.AuthSession{UserID: id, Role: role, DeviceID: device}
}

type listDetail struct {
	Events []store.CalendarEvent `json:"events"`
}

func TestCalendarTable(t *testing.T) {
	// The fixture clock is pinned to 2030-07-01, so the 2030-08 timestamps
	// below stay in the future no matter when the suite runs.
	_, r := fixture(t)
	ctx := context.Background()
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")

	cases := []struct {
		name     string
		tool     string
		input    string
		actor    auth.AuthSession
		wantCode string
	}{
		{"owner add", "calendar.add", `{"title":"lunch","startsAt":"2030-08-02T12:00:00Z"}`, owner, ""},
		{"bad startsAt", "calendar.add", `{"title":"lunch","startsAt":"tomorrow"}`, owner, "bad_input"},
		{"ends before starts", "calendar.add", `{"title":"x","startsAt":"2030-08-02T12:00:00Z","endsAt":"2030-08-02T11:00:00Z"}`, owner, "bad_input"},
		{"missing title", "calendar.add", `{"startsAt":"2030-08-02T12:00:00Z"}`, owner, "bad_input"},
		{"past startsAt", "calendar.add", `{"title":"old","startsAt":"2020-08-02T12:00:00Z"}`, owner, "bad_input"},
		{"owner list", "calendar.list", `{}`, owner, ""},
		{"wife list is empty", "calendar.list", `{}`, actor("u_wife", auth.RoleWife, "dev_wife"), ""},
		{"guest cannot add", "calendar.add", `{"title":"x","startsAt":"2030-08-02T12:00:00Z"}`, actor("", auth.RoleGuest, "dev_guest"), "guest_tool_denied"},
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
}

// TestCalendarOwnerScoping covers delete scoping and confirmation cancel. It
// owns its fixture so that running a single TestCalendarTable subtest with
// -run does not depend on another subtest having created an event.
func TestCalendarOwnerScoping(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	starts := time.Date(2030, 8, 1, 10, 0, 0, 0, time.UTC)
	seed, err := repo.CreateCalendarEvent(ctx, "u_owner", "dentist", starts, starts.Add(time.Hour))
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := repo.CreateCalendarEvent(ctx, "u_owner", "lunch", starts.Add(2*time.Hour), starts.Add(3*time.Hour)); err != nil {
		t.Fatalf("seed second: %v", err)
	}

	// The owner sees both seeded events; the wife cannot delete one even with
	// her own confirmation, because the store filters by user id.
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

func TestCalendarDeleteRejectsMalformedID(t *testing.T) {
	_, r := fixture(t)
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	pending, err := r.Invoke(context.Background(), "calendar.delete", json.RawMessage(`{"id":"cal_missing"}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if pending.Confirmation == nil {
		t.Fatal("calendar.delete did not require confirmation")
	}
	approved, err := r.Manager().Approve(pending.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.Error == nil || approved.Error.Code != "bad_input" {
		t.Fatalf("approved error = %+v, want bad_input", approved.Error)
	}
}

func TestCalendarSpokenLinesAreBilingual(t *testing.T) {
	repo, r := fixture(t)
	owner := actor("u_owner", auth.RoleOwner, "dev_owner")
	enCtx := lingo.WithLang(context.Background(), lingo.EN)
	addInput := json.RawMessage(`{"title":"Dentista","startsAt":"2030-07-02T09:00:00Z","endsAt":"2030-07-02T10:00:00Z"}`)

	ptAdd, err := r.Invoke(context.Background(), calendar.ToolAdd, addInput, owner)
	if err != nil {
		t.Fatalf("pt add: %v", err)
	}
	if want := `Adicionei "Dentista" ao teu calendário.`; ptAdd.Spoken != want {
		t.Fatalf("pt add spoken = %q, want %q", ptAdd.Spoken, want)
	}
	enAdd, err := r.Invoke(enCtx, calendar.ToolAdd, addInput, owner)
	if err != nil {
		t.Fatalf("en add: %v", err)
	}
	if want := `Added "Dentista" to your calendar.`; enAdd.Spoken != want {
		t.Fatalf("en add spoken = %q, want %q", enAdd.Spoken, want)
	}

	ptList, err := r.Invoke(context.Background(), calendar.ToolList, json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("pt list: %v", err)
	}
	if want := "Tens 2 eventos no calendário."; ptList.Spoken != want {
		t.Fatalf("pt list spoken = %q, want %q", ptList.Spoken, want)
	}
	enList, err := r.Invoke(enCtx, calendar.ToolList, json.RawMessage(`{}`), owner)
	if err != nil {
		t.Fatalf("en list: %v", err)
	}
	if want := "You have 2 calendar events."; enList.Spoken != want {
		t.Fatalf("en list spoken = %q, want %q", enList.Spoken, want)
	}

	var listed listDetail
	if err := json.Unmarshal(ptList.Detail, &listed); err != nil {
		t.Fatalf("decode calendar detail: %v", err)
	}
	events := listed.Events
	if len(events) == 0 {
		t.Fatalf("pt list returned no events")
	}
	delInput, _ := json.Marshal(map[string]string{"id": events[0].ID})
	ptDelete, err := r.Invoke(context.Background(), calendar.ToolDelete, delInput, owner)
	if err != nil {
		t.Fatalf("pt delete: %v", err)
	}
	if ptDelete.Confirmation == nil {
		t.Fatalf("pt delete was not gated behind confirmation")
	}
	if want := "Apagar o evento " + events[0].ID + " do calendário?"; ptDelete.Confirmation.Prompt != want {
		t.Fatalf("pt confirm prompt = %q, want %q", ptDelete.Confirmation.Prompt, want)
	}
	enDelete, err := r.Invoke(enCtx, calendar.ToolDelete, delInput, owner)
	if err != nil {
		t.Fatalf("en delete: %v", err)
	}
	if want := "Delete calendar event " + events[0].ID + "?"; enDelete.Confirmation.Prompt != want {
		t.Fatalf("en confirm prompt = %q, want %q", enDelete.Confirmation.Prompt, want)
	}

	approved, err := r.Manager().Approve(ptDelete.Confirmation.RequestID, owner)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if want := `Apaguei "Dentista" do teu calendário.`; approved.Spoken != want {
		t.Fatalf("pt delete spoken = %q, want %q", approved.Spoken, want)
	}
	_ = repo
}
