// Package todo provides the local SQLite-backed to-do tools.
package todo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolAdd      = "todo.add"
	ToolList     = "todo.list"
	ToolComplete = "todo.complete"
	ToolDelete   = "todo.delete"
)

// AddInput is the input for todo.add.
type AddInput struct {
	Title string `json:"title"`
}

// IDInput is the input for todo.complete and todo.delete.
type IDInput struct {
	ID string `json:"id"`
}

// Add creates one to-do for the actor.
type Add struct {
	Store *store.Store
}

func (Add) Name() string { return ToolAdd }

func (a Add) Run(ctx context.Context, in AddInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if denied(actor) {
		return guestDenied(lang, ToolAdd), nil
	}
	title, problem := adaptutil.ClampString(in.Title, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, ToolAdd, "title "+problem), nil
	}
	item, err := a.Store.CreateTodo(ctx, actor.UserID, title)
	if err != nil {
		return adaptutil.Internal(lang, ToolAdd, "could not create todo"), nil
	}
	return adaptutil.Result(ToolAdd,
		lingo.T(lang, fmt.Sprintf("Adicionei %q à tua lista.", item.Title), fmt.Sprintf("Added %q to your list.", item.Title)),
		map[string]any{"item": item}), nil
}

// List returns the actor's to-dos.
type List struct {
	Store *store.Store
}

func (List) Name() string { return ToolList }

func (l List) Run(ctx context.Context, _ struct{}, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if denied(actor) {
		return guestDenied(lang, ToolList), nil
	}
	items, err := l.Store.ListTodos(ctx, actor.UserID)
	if err != nil {
		return adaptutil.Internal(lang, ToolList, "could not list todos"), nil
	}
	spoken := lingo.T(lang, "Não tens nada na tua lista.", "You have nothing on your list.")
	if len(items) == 1 {
		spoken = lingo.T(lang, "Tens 1 item na tua lista.", "You have 1 item on your list.")
	} else if len(items) > 1 {
		spoken = lingo.T(lang,
			fmt.Sprintf("Tens %d itens na tua lista.", len(items)),
			fmt.Sprintf("You have %d items on your list.", len(items)))
	}
	return adaptutil.Result(ToolList, spoken, map[string]any{"items": items}), nil
}

// Complete marks one of the actor's to-dos done.
type Complete struct {
	Store *store.Store
}

func (Complete) Name() string { return ToolComplete }

func (c Complete) Run(ctx context.Context, in IDInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if denied(actor) {
		return guestDenied(lang, ToolComplete), nil
	}
	id, problem := adaptutil.ClampID("todo", in.ID)
	if problem != "" {
		return adaptutil.BadInput(lang, ToolComplete, "id "+problem), nil
	}
	item, err := c.Store.CompleteTodo(ctx, actor.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return adaptutil.NotFound(lang, ToolComplete, "todo"), nil
	}
	if err != nil {
		return adaptutil.Internal(lang, ToolComplete, "could not complete todo"), nil
	}
	return adaptutil.Result(ToolComplete,
		lingo.T(lang, fmt.Sprintf("Marquei %q como feito.", item.Title), fmt.Sprintf("Marked %q done.", item.Title)),
		map[string]any{"item": item}), nil
}

// Delete permanently removes one of the actor's to-dos. The registry gates this
// destructive tool behind explicit confirmation.
type Delete struct {
	Store *store.Store
}

func (Delete) Name() string { return ToolDelete }

func (d Delete) Run(ctx context.Context, in IDInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if denied(actor) {
		return guestDenied(lang, ToolDelete), nil
	}
	id, problem := adaptutil.ClampID("todo", in.ID)
	if problem != "" {
		return adaptutil.BadInput(lang, ToolDelete, "id "+problem), nil
	}
	item, err := d.Store.DeleteTodo(ctx, actor.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return adaptutil.NotFound(lang, ToolDelete, "todo"), nil
	}
	if err != nil {
		return adaptutil.Internal(lang, ToolDelete, "could not delete todo"), nil
	}
	return adaptutil.Result(ToolDelete,
		lingo.T(lang, fmt.Sprintf("Apaguei %q da tua lista.", item.Title), fmt.Sprintf("Deleted %q from your list.", item.Title)),
		map[string]any{"item": item}), nil
}

// Register adds all to-do tools to the registry.
func Register(r *tools.Registry, st *store.Store) {
	if r == nil || st == nil {
		return
	}
	tools.Register(r, Add{Store: st}, tools.Spec{
		Name:         ToolAdd,
		Description:  "Add an item to the current user's to-do list.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{"type": "string", "description": "Short to-do title."},
			},
			"required": []any{"title"},
		},
	})
	tools.Register(r, List{Store: st}, tools.Spec{
		Name:         ToolList,
		Description:  "List the current user's to-do items.",
		GuestAllowed: false,
		Schema:       map[string]any{"type": "object", "properties": map[string]any{}},
	})
	tools.Register(r, Complete{Store: st}, tools.Spec{
		Name:         ToolComplete,
		Description:  "Mark one of the current user's to-do items as done.",
		GuestAllowed: false,
		Schema:       idSchema(),
	})
	tools.Register(r, Delete{Store: st}, tools.Spec{
		Name:         ToolDelete,
		Description:  "Permanently delete one of the current user's to-do items.",
		Destructive:  true,
		GuestAllowed: false,
		Schema:       idSchema(),
		ConfirmPrompt: func(ctx context.Context, raw json.RawMessage) string {
			lang := lingo.FromContext(ctx)
			var in IDInput
			if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.ID) == "" {
				return lingo.T(lang, "Apagar um item da lista?", "Delete a to-do item?")
			}
			return lingo.T(lang,
				fmt.Sprintf("Apagar o item %s da lista?", strings.TrimSpace(in.ID)),
				fmt.Sprintf("Delete to-do item %s?", strings.TrimSpace(in.ID)))
		},
	})
}

func idSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string", "description": "To-do item id."},
		},
		"required": []any{"id"},
	}
}

func denied(actor auth.AuthSession) bool {
	return strings.TrimSpace(actor.UserID) == "" || actor.Role == auth.RoleGuest
}

func guestDenied(lang lingo.Lang, tool string) tools.ToolResult {
	return adaptutil.Error(tool, "guest_tool_denied", "guest is not allowed to use "+tool,
		lingo.T(lang, "Isso só está disponível para os membros da casa.", "That is only available to household members."))
}
