package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

// adapter turns one MCP tool into a Flo tool. It never sees a token: the
// manager resolves the grant and refreshes it when needed.
type adapter struct {
	manager *Manager
	server  string
	desc    Tool
	wire    string
}

// Name implements tools.Tool.
func (a *adapter) Name() string { return a.wire }

// Run implements tools.Tool.
func (a *adapter) Run(ctx context.Context, args json.RawMessage, actor auth.AuthSession) (tools.ToolResult, error) {
	result, err := a.manager.Call(ctx, a.server, actor.UserID, a.desc.Name, args)
	if err != nil {
		return transportFailure(ctx, a.wire, a.server, err), nil
	}
	detail := result.Document
	if len(detail) == 0 {
		encoded, _ := json.Marshal(map[string]any{"text": result.Text})
		detail = encoded
	}
	envelope, err := json.Marshal(map[string]any{
		"server":  a.server,
		"tool":    a.desc.Name,
		"isError": result.IsError,
		"content": json.RawMessage(detail),
	})
	if err != nil {
		envelope = json.RawMessage(`{}`)
	}
	if result.IsError {
		message := strings.TrimSpace(result.Text)
		if message == "" {
			message = "the MCP server reported a tool error"
		}
		return tools.ToolResult{
			Tool:   a.wire,
			Spoken: lingo.T(lingo.FromContext(ctx), "Não consegui fazer isso agora.", "I couldn't do that just now."),
			Detail: envelope,
			Error:  &tools.ToolError{Code: "mcp_tool_error", Message: message},
		}, nil
	}
	return tools.ToolResult{
		Tool:   a.wire,
		Spoken: spokenText(result.Text),
		Detail: envelope,
	}, nil
}

func transportFailure(ctx context.Context, wire, server string, err error) tools.ToolResult {
	lang := lingo.FromContext(ctx)
	switch {
	case err == nil:
		return tools.ToolResult{Tool: wire, Detail: json.RawMessage(`{}`)}
	case isReauth(err):
		return tools.ToolResult{
			Tool:   wire,
			Spoken: lingo.T(lang, "A ligação ao Soulbeet precisa de ser renovada nas definições.", "The Soulbeet connection needs to be renewed in settings."),
			Detail: json.RawMessage(`{}`),
			Error:  &tools.ToolError{Code: "mcp_reauth_required", Message: server + " needs to be connected again"},
		}
	case isNoGrant(err):
		return tools.ToolResult{
			Tool:   wire,
			Spoken: lingo.T(lang, "Ainda não está ligado ao Soulbeet.", "It isn't connected to Soulbeet yet."),
			Detail: json.RawMessage(`{}`),
			Error:  &tools.ToolError{Code: "mcp_not_connected", Message: server + " has no stored grant for this user"},
		}
	default:
		return tools.ToolResult{
			Tool:   wire,
			Spoken: lingo.T(lang, "Não estou a conseguir falar com o Soulbeet agora.", "I can't reach Soulbeet right now."),
			Detail: json.RawMessage(`{}`),
			Error:  &tools.ToolError{Code: "mcp_unavailable", Message: err.Error()},
		}
	}
}

func isReauth(err error) bool  { return errors.Is(err, ErrReauthRequired) }
func isNoGrant(err error) bool { return errors.Is(err, ErrNoGrant) }

// spokenText trims a machine-readable payload down to something a speaker can
// say. It never pretends to summarize JSON: it caps the text and lets the UI
// carry the detail.
func spokenText(text string) string {
	compact := strings.Join(strings.Fields(text), " ")
	if compact == "" {
		return "Done."
	}
	const limit = 240
	if len(compact) <= limit {
		return compact
	}
	cut := compact[:limit]
	if index := strings.LastIndex(cut, " "); index > limit/2 {
		cut = cut[:index]
	}
	return cut + "…"
}

// allowance is one entry in the v1 allowlist. Nothing outside this table is
// registered, so a Soulbeet update that grows its destructive surface cannot
// grow Flo's: unknown remote tools are simply invisible.
type allowance struct {
	flo    string // Flo's tool name, stable across Soulbeet releases
	remote string // Soulbeet tool name
	voice  bool
	// confirm marks a tool that starts real-world work (downloads) or removes
	// something. It is independent of Soulbeet's annotations: the server may
	// mark a tool read-only while it still queues a download.
	confirm  bool
	fallback string
}

// mcpAllowlist is deliberately a literal table, not configuration.
var mcpAllowlist = []allowance{
	{"soulbeet.status", "get_status", true, false, "Report whether the Soulbeet server is healthy"},
	{"soulbeet.stats", "get_library_stats", true, false, "Count the songs, albums and artists in the library"},
	{"soulbeet.search", "search_library", true, false, "Search the music library by song, album, artist or free text"},
	{"soulbeet.find", "find_in_library", true, false, "Find a specific artist, album or song in the library"},
	{"soulbeet.album", "get_library_album", true, false, "Read one album with its track list"},
	{"soulbeet.browse", "browse_library", true, false, "Browse the library by artist and album"},
	{"soulbeet.playlists", "list_playlists", true, false, "List the playlists in the library"},
	{"soulbeet.playlist", "get_playlist", true, false, "Read one playlist and its tracks"},
	{"soulbeet.starred", "list_starred", true, false, "List the songs, albums and artists marked as favourites"},
	{"soulbeet.history", "get_listening_history", true, false, "Read the recent listening history"},
	{"soulbeet.acquire", "ensure_in_library", false, true, "Download and import an album or track that is not in the library yet"},
	{"soulbeet.playlist.create", "create_playlist", false, false, "Create a new playlist"},
	{"soulbeet.playlist.add", "add_playlist_tracks", false, false, "Add tracks to an existing playlist"},
}

// RegisterCached registers the allowlisted tools from the last successful
// discovery of one server. A server with no cache registers nothing and is not
// an error.
func RegisterCached(ctx context.Context, reg *tools.Registry, manager *Manager, server ServerConfig) (int, error) {
	cached, err := manager.CachedTools(ctx, server.Name)
	if err != nil {
		return 0, err
	}
	return applyTools(reg, manager, server, cached), nil
}

// RegisterAllCached registers the cached tools of every configured server and
// reports per-server failures instead of failing boot: a music server that is
// down must not keep Flo from answering.
func RegisterAllCached(ctx context.Context, reg *tools.Registry, manager *Manager, servers []ServerConfig) []error {
	var failures []error
	for _, server := range servers {
		if _, err := RegisterCached(ctx, reg, manager, server); err != nil {
			failures = append(failures, fmt.Errorf("mcp: register %s: %w", server.Name, err))
		}
	}
	return failures
}

// Apply registers freshly discovered tools and returns how many landed.
func Apply(reg *tools.Registry, manager *Manager, server ServerConfig, discovered []Tool) int {
	return applyTools(reg, manager, server, discovered)
}

func applyTools(reg *tools.Registry, manager *Manager, server ServerConfig, discovered []Tool) int {
	if reg == nil {
		return 0
	}
	byRemote := make(map[string]Tool, len(discovered))
	for _, desc := range discovered {
		byRemote[desc.Name] = desc
	}
	registered := 0
	for _, allowed := range mcpAllowlist {
		if !strings.HasPrefix(allowed.flo, server.Name+".") {
			// The allowlist names Flo tools after the server, so a second server
			// needs its own table rather than silently reusing these names.
			continue
		}
		desc, ok := byRemote[allowed.remote]
		if !ok {
			continue
		}
		schema := sanitizeSchema(decodeJSONMap(desc.InputSchema))
		spec := tools.Spec{
			Name:         allowed.flo,
			Description:  describe(server.Name, desc, allowed.fallback),
			Destructive:  allowed.confirm,
			GuestAllowed: false,
			// Voice is an explicit allowlist decision: read-only JSON tools are
			// still poor speech, and the MCP result has no spoken projection.
			VoiceUnsafe: !allowed.voice,
			Schema:      schema,
			ConfirmPrompt: func(ctx context.Context, raw json.RawMessage) string {
				if !allowed.confirm {
					return ""
				}
				return confirmPrompt(ctx, server.Name, desc.Title, desc.Name, raw)
			},
		}
		tools.Register(reg, &adapter{manager: manager, server: server.Name, desc: desc, wire: allowed.flo}, spec)
		registered++
	}
	return registered
}

func describe(server string, desc Tool, fallback string) string {
	description := strings.TrimSpace(desc.Description)
	if description == "" {
		description = fallback
	}
	return fmt.Sprintf("%s via %s", description, server)
}

func confirmPrompt(ctx context.Context, server, title, tool string, raw json.RawMessage) string {
	name := title
	if name == "" {
		name = tool
	}
	detail := strings.TrimSpace(string(raw))
	if detail == "" || detail == "{}" {
		return lingo.T(ctxLang(ctx),
			"Queres que eu use "+name+" no "+server+"?",
			"Go ahead with "+name+" on "+server+"?")
	}
	if len(detail) > 160 {
		detail = detail[:160] + "…"
	}
	return lingo.T(ctxLang(ctx),
		"Queres que eu use "+name+" no "+server+" com estes dados: "+detail+"?",
		"Go ahead with "+name+" on "+server+" with these details: "+detail+"?")
}

func ctxLang(ctx context.Context) lingo.Lang { return lingo.FromContext(ctx) }

func decodeJSONMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil
	}
	return schema
}

// sanitizeSchema projects an MCP input schema onto the subset Flo validates and
// Gemini declares: object properties, required keys, arrays, primitives, enums
// and numeric bounds. Anything else ($ref, anyOf, additionalProperties) is
// dropped rather than guessed at, which keeps the declaration honest.
func sanitizeSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	out := sanitizeSchemaValue(schema, 0)
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeSchemaValue(schema map[string]any, depth int) map[string]any {
	if schema == nil || depth > 24 {
		return nil
	}
	out := map[string]any{}
	for _, key := range []string{"description", "title"} {
		if text, ok := schema[key].(string); ok && text != "" {
			out[key] = text
		}
	}
	kind := schemaType(schema["type"])
	if kind == "" {
		if _, ok := schema["properties"].(map[string]any); ok {
			kind = "object"
		} else if _, ok := schema["items"].(map[string]any); ok {
			kind = "array"
		}
	}
	switch kind {
	case "object":
		out["type"] = "object"
		if required := stringList(schema["required"]); len(required) > 0 {
			out["required"] = required
		}
		if properties, ok := schema["properties"].(map[string]any); ok {
			clean := make(map[string]any, len(properties))
			for name, rawProp := range properties {
				prop, ok := rawProp.(map[string]any)
				if !ok {
					continue
				}
				if sanitized := sanitizeSchemaValue(prop, depth+1); len(sanitized) > 0 {
					clean[name] = sanitized
				}
			}
			if len(clean) > 0 {
				out["properties"] = clean
			}
		}
	case "array":
		out["type"] = "array"
		if items, ok := schema["items"].(map[string]any); ok {
			if sanitized := sanitizeSchemaValue(items, depth+1); len(sanitized) > 0 {
				out["items"] = sanitized
			}
		}
	case "string", "number", "integer", "boolean":
		out["type"] = kind
		if enum := stringOnlyEnum(schema["enum"]); len(enum) > 0 {
			out["enum"] = enum
		}
		for _, bound := range []string{"minimum", "maximum"} {
			if number, ok := numericValue(schema[bound]); ok {
				out[bound] = number
			}
		}
	default:
		return nil
	}
	return out
}

func schemaType(value any) string {
	switch typed := value.(type) {
	case string:
		switch typed {
		case "object", "array", "string", "number", "integer", "boolean":
			return typed
		}
	case []any:
		// MCP servers sometimes declare ["string","null"]; the subset has no
		// unions, so the first concrete type wins.
		for _, item := range typed {
			if text, ok := item.(string); ok && text != "null" {
				return schemaType(text)
			}
		}
	}
	return ""
}

func stringList(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok && text != "" {
			out = append(out, text)
		}
	}
	return out
}

func stringOnlyEnum(value any) []any {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil
		}
		out = append(out, text)
	}
	return out
}

func numericValue(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case int:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	}
	return 0, false
}
