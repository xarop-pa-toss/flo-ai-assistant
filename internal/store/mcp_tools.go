package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// MCPTool is one tool advertised by an MCP server at the last successful
// discovery. The schema is raw JSON because it belongs to the server, not to
// Flo; it is sanitized when the tool is registered.
type MCPTool struct {
	Server      string
	Name        string
	Title       string
	Description string
	InputSchema json.RawMessage
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	UpdatedAt   time.Time
}

// MCPTools returns the cached tool list for one server, ordered by name so
// registration and tests are deterministic. ErrNotFound means the server has
// never been discovered successfully.
func (s *Store) MCPTools(ctx context.Context, server string) ([]MCPTool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT server, name, title, description, input_schema,
		       read_only, destructive, idempotent, open_world, updated_at
		FROM mcp_tools WHERE server = ? ORDER BY name`, server)
	if err != nil {
		return nil, fmt.Errorf("list mcp tools: %w", err)
	}
	defer rows.Close()

	var tools []MCPTool
	for rows.Next() {
		var (
			tool      MCPTool
			schema    string
			updatedAt string
		)
		if err := rows.Scan(
			&tool.Server, &tool.Name, &tool.Title, &tool.Description, &schema,
			&tool.ReadOnly, &tool.Destructive, &tool.Idempotent, &tool.OpenWorld,
			&updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan mcp tool: %w", err)
		}
		tool.InputSchema = json.RawMessage(schema)
		tool.UpdatedAt, _ = parseTime(updatedAt)
		tools = append(tools, tool)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mcp tools: %w", err)
	}
	return tools, nil
}

// SaveMCPTools replaces the cached tool list for one server atomically, so a
// partially written list never reaches the registry.
func (s *Store) SaveMCPTools(ctx context.Context, server string, tools []MCPTool) error {
	if server == "" {
		return fmt.Errorf("store: mcp tools require a server")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save mcp tools: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tools WHERE server = ?`, server); err != nil {
		return fmt.Errorf("save mcp tools: %w", err)
	}
	now := formatTime(time.Now().UTC())
	for _, tool := range tools {
		if tool.Name == "" {
			continue
		}
		schema := string(tool.InputSchema)
		if schema == "" {
			schema = "{}"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO mcp_tools (
				server, name, title, description, input_schema,
				read_only, destructive, idempotent, open_world, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			server, tool.Name, tool.Title, tool.Description, schema,
			tool.ReadOnly, tool.Destructive, tool.Idempotent, tool.OpenWorld, now,
		); err != nil {
			return fmt.Errorf("save mcp tool %s: %w", tool.Name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save mcp tools: %w", err)
	}
	return nil
}
