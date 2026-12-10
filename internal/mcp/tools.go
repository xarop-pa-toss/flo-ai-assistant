package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// SyncTools lists the server's tools with one actor's token and caches the
// result. Discovery happens when a member connects, not at boot: a cold Flo
// still registers the cached set, and a server that is down at boot does not
// erase it.
func (m *Manager) SyncTools(ctx context.Context, server, userID string) ([]Tool, error) {
	tools, err := m.Tools(ctx, server, userID)
	if err != nil {
		return nil, err
	}
	cached := make([]store.MCPTool, 0, len(tools))
	for _, tool := range tools {
		cached = append(cached, store.MCPTool{
			Server:      server,
			Name:        tool.Name,
			Title:       tool.Title,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
			ReadOnly:    tool.ReadOnly,
			Destructive: tool.Destructive,
			Idempotent:  tool.Idempotent,
			OpenWorld:   tool.OpenWorld,
		})
	}
	if err := m.Store.SaveMCPTools(ctx, server, cached); err != nil {
		return nil, err
	}
	return tools, nil
}

// CachedTools returns the last successfully discovered tool list for a server,
// so boot-time registration never needs a token.
func (m *Manager) CachedTools(ctx context.Context, server string) ([]Tool, error) {
	if m == nil || m.Store == nil {
		return nil, nil
	}
	cached, err := m.Store.MCPTools(ctx, server)
	if err != nil {
		return nil, err
	}
	tools := make([]Tool, 0, len(cached))
	for _, tool := range cached {
		tools = append(tools, Tool{
			Name:        tool.Name,
			Title:       tool.Title,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
			ReadOnly:    tool.ReadOnly,
			Destructive: tool.Destructive,
			Idempotent:  tool.Idempotent,
			OpenWorld:   tool.OpenWorld,
		})
	}
	return tools, nil
}

// Register configures a server's endpoint at runtime. It exists for tests and
// for a settings change that adds a server without a restart.
func (m *Manager) Register(server, url string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Servers == nil {
		m.Servers = make(map[string]string)
	}
	url = normalizeURL(url)
	m.Servers[server] = url
	if client, ok := m.clients[server]; ok {
		client.URL = url
	}
}

func decodeSchema(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("mcp: decode input schema: %w", err)
	}
	return schema, nil
}
