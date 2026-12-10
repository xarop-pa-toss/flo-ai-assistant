// Package soulbeet exposes the household music server as Flo tools. It calls
// the remote MCP endpoint the owner linked; it never talks to slskd or
// Navidrome directly.
package soulbeet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

// Tool names. They mirror the server names the design allowlisted, prefixed
// so a spoken "soulbeet" cannot collide with a local music tool.
const (
	StatusTool    = "soulbeet.status"
	SearchTool    = "soulbeet.search"
	PlaylistsTool = "soulbeet.playlists"
)

// Caller is the MCP service subset this package needs. A nil Caller leaves the
// tools unregistered.
type Caller interface {
	Call(ctx context.Context, userID, tool string, args map[string]any) (json.RawMessage, error)
}

// Register adds the read-only Soulbeet tools for the owner.
func Register(r *tools.Registry, caller Caller) {
	if r == nil || caller == nil {
		return
	}
	status := &statusTool{caller: caller}
	tools.Register(r, status, tools.Spec{
		Name:        StatusTool,
		Description: "Report the health of the household Soulbeet music server: the download backend, Navidrome link, importer issues and running batches.",
		OwnerOnly:   true,
		Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
	})
	search := &searchTool{caller: caller}
	tools.Register(r, search, tools.Spec{
		Name:        SearchTool,
		Description: "Search the household music library for songs, albums or artists. Returns matches with their ids for later playlist work.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type":     "object",
			"required": []any{"query"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string"},
				"kind":  map[string]any{"type": "string", "enum": []any{"songs", "albums", "artists"}},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			},
		},
	})
	registerLibraryReads(r, caller)
	playlists := &playlistsTool{caller: caller}
	tools.Register(r, playlists, tools.Spec{
		Name:        PlaylistsTool,
		Description: "List the household playlists in Soulbeet, including the owner's private ones and public ones.",
		OwnerOnly:   true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			},
		},
	})
	registerWrites(r, caller)
}

type statusTool struct{ caller Caller }

func (*statusTool) Name() string { return StatusTool }

func (t *statusTool) Run(ctx context.Context, _ struct{}, actor auth.AuthSession) (tools.ToolResult, error) {
	return run(ctx, t.caller, StatusTool, "get_status", map[string]any{}, actor, speakStatus)
}

type searchTool struct{ caller Caller }

func (*searchTool) Name() string { return SearchTool }

// SearchInput is the typed input for soulbeet.search.
type SearchInput struct {
	Query string `json:"query"`
	Kind  string `json:"kind"`
	Limit int    `json:"limit"`
}

func (t *searchTool) Run(ctx context.Context, in SearchInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	query, problem := adaptutil.ClampString(in.Query, adaptutil.MaxInputRunes)
	if problem != "" {
		return adaptutil.BadInput(lang, SearchTool, "query "+problem), nil
	}
	kind := strings.TrimSpace(in.Kind)
	switch kind {
	case "":
		kind = "songs"
	case "songs", "albums", "artists":
	default:
		return adaptutil.BadInput(lang, SearchTool, "kind must be songs, albums or artists"), nil
	}
	args := map[string]any{"query": query, "kind": kind}
	if in.Limit > 0 {
		args["limit"] = in.Limit
	}
	return run(ctx, t.caller, SearchTool, "search_library", args, actor, func(lang lingo.Lang, doc map[string]any) string {
		return speakSearch(lang, query, kind, doc)
	})
}

type playlistsTool struct{ caller Caller }

func (*playlistsTool) Name() string { return PlaylistsTool }

// PlaylistsInput is the typed input for soulbeet.playlists.
type PlaylistsInput struct {
	Limit int `json:"limit"`
}

func (t *playlistsTool) Run(ctx context.Context, in PlaylistsInput, actor auth.AuthSession) (tools.ToolResult, error) {
	args := map[string]any{}
	if in.Limit > 0 {
		args["limit"] = in.Limit
	}
	return run(ctx, t.caller, PlaylistsTool, "list_playlists", args, actor, speakPlaylists)
}

// run calls the server and maps the document envelope onto Flo's tool result:
// a JSON document with ok:false becomes a typed failure that keeps the
// server's fields for the UI, while ok:true is a normal result.
func run(ctx context.Context, caller Caller, tool, serverTool string, args map[string]any, actor auth.AuthSession,
	spoken func(lingo.Lang, map[string]any) string) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	raw, err := caller.Call(ctx, actor.UserID, serverTool, args)
	if err != nil {
		return failure(lang, tool, err), nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return adaptutil.Error(tool, "soulbeet_invalid_response", "the server returned an unreadable document",
			lingo.T(lang, "O servidor de música respondeu de forma estranha.", "The music server answered oddly.")), nil
	}
	if ok, present := doc["ok"].(bool); present && !ok {
		message := serverFailureMessage(doc)
		return tools.ToolResult{
			Tool:   tool,
			Spoken: lingo.T(lang, "O Soulbeet não conseguiu fazer isso.", "Soulbeet could not do that."),
			Detail: capDetail(raw),
			Error:  &tools.ToolError{Code: serverFailureCode(doc), Message: message},
		}, nil
	}
	return tools.ToolResult{Tool: tool, Spoken: spoken(lang, doc), Detail: capDetail(raw)}, nil
}

// serverFailureCode keeps Soulbeet's own error code when it sent one, so the
// UI and telemetry can distinguish "downloader offline" from "not authorized".
func serverFailureCode(doc map[string]any) string {
	envelope, _ := doc["error"].(map[string]any)
	code, _ := envelope["code"].(string)
	code = strings.TrimSpace(code)
	if code == "" {
		return "soulbeet_tool_error"
	}
	return code
}

// maxDetailBytes bounds what one call may carry into the conversation. A search
// with a high limit can return a large document; the spoken summary still
// counts the whole result, but the UI payload stops here.
const maxDetailBytes = 8 << 10

// capDetail keeps Detail parseable. Truncating raw JSON would hand the frontend
// an invalid document, so an oversized result is replaced by a marker that
// still says how many bytes the server sent.
func capDetail(raw json.RawMessage) json.RawMessage {
	if len(raw) <= maxDetailBytes {
		return raw
	}
	marker, err := json.Marshal(map[string]any{"truncated": true, "bytes": len(raw)})
	if err != nil {
		return json.RawMessage(`{"truncated":true}`)
	}
	return marker
}

// failure maps transport and authorization failures to typed tool errors. The
// spoken line tells the operator what to do next, not which HTTP status
// appeared.
func failure(lang lingo.Lang, tool string, err error) tools.ToolResult {
	switch {
	case errors.Is(err, mcp.ErrNotConnected), errors.Is(err, mcp.ErrDisabled):
		return adaptutil.Error(tool, "soulbeet_not_connected", "Soulbeet is not linked",
			lingo.T(lang, "O Soulbeet ainda não está ligado a esta casa.", "Soulbeet is not linked to this home yet."))
	case errors.Is(err, mcp.ErrUnusable):
		return adaptutil.Error(tool, "mcp_reauth_required", "Soulbeet must be linked again",
			lingo.T(lang, "Preciso que voltes a ligar o Soulbeet nas definições.", "Please link Soulbeet again in the settings."))
	default:
		return adaptutil.Error(tool, "soulbeet_unavailable", err.Error(),
			lingo.T(lang, "O servidor de música não respondeu.", "The music server did not answer."))
	}
}

func serverFailureMessage(doc map[string]any) string {
	code := ""
	message := ""
	if failure, ok := doc["error"].(map[string]any); ok {
		code, _ = failure["code"].(string)
		message, _ = failure["message"].(string)
	}
	switch {
	case message != "" && code != "":
		return code + ": " + message
	case message != "":
		return message
	case code != "":
		return code
	default:
		return "the server reported a failed call"
	}
}

func speakStatus(lang lingo.Lang, doc map[string]any) string {
	downloadsOnline := false
	if backend, ok := doc["download_backend"].(map[string]any); ok {
		downloadsOnline, _ = backend["online"].(bool)
	}
	navidromeOnline := false
	if navidrome, ok := doc["navidrome"].(map[string]any); ok {
		navidromeOnline, _ = navidrome["connected"].(bool)
	}
	downloads := lingo.T(lang, "os downloads estão online", "downloads are online")
	if !downloadsOnline {
		downloads = lingo.T(lang, "os downloads estão offline", "downloads are offline")
	}
	library := lingo.T(lang, "o Navidrome está ligado", "Navidrome is linked")
	if !navidromeOnline {
		library = lingo.T(lang, "o Navidrome não responde", "Navidrome is not answering")
	}
	return lingo.T(lang, "O Soulbeet está ligado: ", "Soulbeet is linked: ") + downloads + ", " + library + "."
}

func speakSearch(lang lingo.Lang, query, kind string, doc map[string]any) string {
	items, _ := doc[kind].([]any)
	count := len(items)
	switch {
	case count == 0:
		return fmt.Sprintf(lingo.T(lang, "Não encontrei nada para «%s».", "I found nothing for \"%s\"."), query)
	case count == 1:
		return fmt.Sprintf(lingo.T(lang, "Encontrei 1 resultado para «%s».", "I found 1 result for \"%s\"."), query)
	default:
		return fmt.Sprintf(lingo.T(lang, "Encontrei %d resultados para «%s».", "I found %d results for \"%s\"."), count, query)
	}
}

func speakPlaylists(lang lingo.Lang, doc map[string]any) string {
	items, _ := doc["playlists"].([]any)
	switch len(items) {
	case 0:
		return lingo.T(lang, "Não tens playlists no Soulbeet.", "You have no playlists in Soulbeet.")
	case 1:
		return lingo.T(lang, "Tens 1 playlist no Soulbeet.", "You have 1 playlist in Soulbeet.")
	default:
		return fmt.Sprintf(lingo.T(lang, "Tens %d playlists no Soulbeet.", "You have %d playlists in Soulbeet."), len(items))
	}
}
