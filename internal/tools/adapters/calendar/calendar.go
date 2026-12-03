// Package calendar provides the local SQLite-backed calendar tools.
package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolAdd    = "calendar.add"
	ToolList   = "calendar.list"
	ToolDelete = "calendar.delete"
)

// AddInput is the input for calendar.add.
type AddInput struct {
	Title    string `json:"title"`
	StartsAt string `json:"startsAt"`
	EndsAt   string `json:"endsAt,omitempty"`
}

// IDInput is the input for calendar.delete.
type IDInput struct {
	ID string `json:"id"`
}

// Add creates one calendar event for the actor.
type Add struct {
	Store *store.Store
}

func (Add) Name() string { return ToolAdd }

func (a Add) Run(ctx context.Context, in AddInput, actor auth.AuthSession) (tools.ToolResult, error) {
	if denied(actor) {
		return guestDenied(ToolAdd), nil
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return adaptutil.BadInput(ToolAdd, "title is required"), nil
	}
	if len([]rune(title)) > 500 {
		return adaptutil.BadInput(ToolAdd, "title must be at most 500 characters"), nil
	}
	starts, err := parseTime(in.StartsAt)
	if err != nil {
		return adaptutil.BadInput(ToolAdd, "startsAt must be an RFC3339 timestamp"), nil
	}
	ends := starts
	if strings.TrimSpace(in.EndsAt) != "" {
		ends, err = parseTime(in.EndsAt)
		if err != nil {
			return adaptutil.BadInput(ToolAdd, "endsAt must be an RFC3339 timestamp"), nil
		}
	}
	if ends.Before(starts) {
		return adaptutil.BadInput(ToolAdd, "endsAt must not be before startsAt"), nil
	}
	event, err := a.Store.CreateCalendarEvent(ctx, actor.UserID, title, starts, ends)
	if err != nil {
		return adaptutil.Internal(ToolAdd, "could not create calendar event"), nil
	}
	return adaptutil.Result(ToolAdd, fmt.Sprintf("Added %q to your calendar.", event.Title), map[string]any{"event": event}), nil
}

// List returns the actor's calendar events.
type List struct {
	Store *store.Store
}

func (List) Name() string { return ToolList }

func (l List) Run(ctx context.Context, _ struct{}, actor auth.AuthSession) (tools.ToolResult, error) {
	if denied(actor) {
		return guestDenied(ToolList), nil
	}
	events, err := l.Store.ListCalendarEvents(ctx, actor.UserID)
	if err != nil {
		return adaptutil.Internal(ToolList, "could not list calendar events"), nil
	}
	spoken := "You have no calendar events."
	if len(events) == 1 {
		spoken = "You have 1 calendar event."
	} else if len(events) > 1 {
		spoken = fmt.Sprintf("You have %d calendar events.", len(events))
	}
	return adaptutil.Result(ToolList, spoken, map[string]any{"events": events}), nil
}

// Delete permanently removes one of the actor's calendar events. The registry
// gates this destructive tool behind explicit confirmation.
type Delete struct {
	Store *store.Store
}

func (Delete) Name() string { return ToolDelete }

func (d Delete) Run(ctx context.Context, in IDInput, actor auth.AuthSession) (tools.ToolResult, error) {
	if denied(actor) {
		return guestDenied(ToolDelete), nil
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return adaptutil.BadInput(ToolDelete, "id is required"), nil
	}
	event, err := d.Store.DeleteCalendarEvent(ctx, actor.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return adaptutil.NotFound(ToolDelete, "calendar event"), nil
	}
	if err != nil {
		return adaptutil.Internal(ToolDelete, "could not delete calendar event"), nil
	}
	return adaptutil.Result(ToolDelete, fmt.Sprintf("Deleted %q from your calendar.", event.Title), map[string]any{"event": event}), nil
}

// Register adds all calendar tools to the registry.
func Register(r *tools.Registry, st *store.Store) {
	if r == nil || st == nil {
		return
	}
	tools.Register(r, Add{Store: st}, tools.Spec{
		Name:         ToolAdd,
		Description:  "Add an event to the current user's calendar.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":    map[string]any{"type": "string", "description": "Event title."},
				"startsAt": map[string]any{"type": "string", "description": "RFC3339 start timestamp."},
				"endsAt":   map[string]any{"type": "string", "description": "Optional RFC3339 end timestamp."},
			},
			"required": []any{"title", "startsAt"},
		},
	})
	tools.Register(r, List{Store: st}, tools.Spec{
		Name:         ToolList,
		Description:  "List the current user's calendar events.",
		GuestAllowed: false,
		Schema:       map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, Delete{Store: st}, tools.Spec{
		Name:         ToolDelete,
		Description:  "Permanently delete one of the current user's calendar events.",
		Destructive:  true,
		GuestAllowed: false,
		Schema:       idSchema(),
		ConfirmPrompt: func(raw json.RawMessage) string {
			var in IDInput
			if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.ID) == "" {
				return "Delete a calendar event?"
			}
			return fmt.Sprintf("Delete calendar event %s?", strings.TrimSpace(in.ID))
		},
	})
}

func idSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string", "description": "Calendar event id."},
		},
		"required": []any{"id"},
	}
}

func parseTime(raw string) (time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

func denied(actor auth.AuthSession) bool {
	return strings.TrimSpace(actor.UserID) == "" || actor.Role == auth.RoleGuest
}

func guestDenied(tool string) tools.ToolResult {
	return adaptutil.Error(tool, "guest_tool_denied", "guest is not allowed to use "+tool, "That is only available to household members.")
}
