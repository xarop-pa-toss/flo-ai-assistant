package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func newScopedStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "scoping.sqlite"))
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
			t.Fatalf("create user %s: %v", u.id, err)
		}
	}
	return repo
}

func TestTodoQueriesAreUserScoped(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()

	item, err := repo.CreateTodo(ctx, "u_owner", "milk")
	if err != nil {
		t.Fatalf("create todo: %v", err)
	}

	wifeItems, err := repo.ListTodos(ctx, "u_wife")
	if err != nil {
		t.Fatalf("wife list: %v", err)
	}
	if len(wifeItems) != 0 {
		t.Fatalf("wife saw %d owner items, want 0", len(wifeItems))
	}

	if _, err := repo.CompleteTodo(ctx, "u_wife", item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wife complete err = %v, want ErrNotFound", err)
	}
	if _, err := repo.DeleteTodo(ctx, "u_wife", item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wife delete err = %v, want ErrNotFound", err)
	}

	ownerItems, err := repo.ListTodos(ctx, "u_owner")
	if err != nil {
		t.Fatalf("owner list: %v", err)
	}
	if len(ownerItems) != 1 || ownerItems[0].Done {
		t.Fatalf("owner items = %+v, want one unfinished item", ownerItems)
	}
}

func TestCalendarQueriesAreUserScoped(t *testing.T) {
	repo := newScopedStore(t)
	ctx := context.Background()
	starts := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

	event, err := repo.CreateCalendarEvent(ctx, "u_owner", "dentist", starts, starts.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("create event: %v", err)
	}

	wifeEvents, err := repo.ListCalendarEvents(ctx, "u_wife")
	if err != nil {
		t.Fatalf("wife list: %v", err)
	}
	if len(wifeEvents) != 0 {
		t.Fatalf("wife saw %d owner events, want 0", len(wifeEvents))
	}
	if _, err := repo.DeleteCalendarEvent(ctx, "u_wife", event.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("wife delete err = %v, want ErrNotFound", err)
	}

	ownerEvents, err := repo.ListCalendarEvents(ctx, "u_owner")
	if err != nil {
		t.Fatalf("owner list: %v", err)
	}
	if len(ownerEvents) != 1 {
		t.Fatalf("owner events = %+v, want 1", ownerEvents)
	}
}
