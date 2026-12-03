package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// TelemetryWindowDays is the maximum look-back the summary serves.
const TelemetryWindowDays = DefaultRetentionDays

// TelemetryQuery selects the summary window and scope.
type TelemetryQuery struct {
	// Days is the look-back window in days (1..TelemetryWindowDays).
	Days int
	// Now anchors the window. Zero means time.Now().UTC().
	Now time.Time
	// UserID limits the summary to one member. Nil means household-wide
	// aggregates; guests are recorded with an empty user id.
	UserID *string
}

// TelemetryDay is one UTC day of usage.
type TelemetryDay struct {
	Day          string `json:"day"`
	Events       int64  `json:"events"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	LatencyP50MS int64  `json:"latencyP50Ms"`
	LatencyP95MS int64  `json:"latencyP95Ms"`
}

// TelemetryModel is one model's totals inside the window.
type TelemetryModel struct {
	Model        string `json:"model"`
	Events       int64  `json:"events"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	LatencyP50MS int64  `json:"latencyP50Ms"`
	LatencyP95MS int64  `json:"latencyP95Ms"`
}

// TelemetryTool is one tool's totals inside the window.
type TelemetryTool struct {
	Tool         string `json:"tool"`
	Events       int64  `json:"events"`
	Failures     int64  `json:"failures"`
	LatencyP50MS int64  `json:"latencyP50Ms"`
	LatencyP95MS int64  `json:"latencyP95Ms"`
}

// TelemetryError counts one error code.
type TelemetryError struct {
	Code   string `json:"code"`
	Events int64  `json:"events"`
}

// TelemetryRetention is the most recent retention_runs row.
type TelemetryRetention struct {
	RanAt                time.Time `json:"ranAt"`
	CutoffAt             time.Time `json:"cutoffAt"`
	MessagesDeleted      int64     `json:"messagesDeleted"`
	ConversationsDeleted int64     `json:"conversationsDeleted"`
	ToolAuditDeleted     int64     `json:"toolAuditDeleted"`
	UsageEventsDeleted   int64     `json:"usageEventsDeleted"`
}

// TelemetrySummary is the local-only usage view. It contains aggregates only,
// never message text or another member's raw rows.
type TelemetrySummary struct {
	GeneratedAt     time.Time           `json:"generatedAt"`
	WindowDays      int                 `json:"windowDays"`
	WindowStart     time.Time           `json:"windowStart"`
	TotalEvents     int64               `json:"totalEvents"`
	HouseholdEvents int64               `json:"householdEvents"`
	GuestEvents     int64               `json:"guestEvents"`
	Days            []TelemetryDay      `json:"days"`
	Models          []TelemetryModel    `json:"models"`
	Tools           []TelemetryTool     `json:"tools"`
	Errors          []TelemetryError    `json:"errors"`
	LastRetention   *TelemetryRetention `json:"lastRetention,omitempty"`
}

type latencyAggregate struct {
	events    int64
	input     int64
	output    int64
	latencies []int64
}

func (a *latencyAggregate) add(input, output int64, latencyMS int64) {
	a.events++
	a.input += input
	a.output += output
	a.latencies = append(a.latencies, latencyMS)
}

func (a *latencyAggregate) percentiles() (int64, int64) {
	sort.Slice(a.latencies, func(i, j int) bool { return a.latencies[i] < a.latencies[j] })
	return nearestRankPercentile(a.latencies, 50), nearestRankPercentile(a.latencies, 95)
}

// nearestRankPercentile returns the p-th percentile using the nearest-rank
// definition: rank = ceil(p/100 * n), converted to a clamped 0-based index.
func nearestRankPercentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(float64(p)*float64(len(sorted))/100.0)) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

// SummarizeTelemetry aggregates usage_events over a bounded calendar window.
// The window is calendar-based, not a rolling duration: windowStart is midnight
// UTC of today-(days-1), so the window spans exactly days calendar days
// including today. A row belongs to the window when its UTC day does,
// independently of the current clock time. The window sits inside the retention
// horizon: SweepRetention deletes usage_events before midnight UTC
// today-retentionDays, so every row this query can return survives the sweep.
// The comparison uses julianday() on both sides because created_at is a text
// timestamp.
func SummarizeTelemetry(ctx context.Context, db *sql.DB, query TelemetryQuery) (TelemetrySummary, error) {
	if db == nil {
		return TelemetrySummary{}, fmt.Errorf("summarize telemetry: nil database")
	}
	days := query.Days
	if days <= 0 || days > TelemetryWindowDays {
		days = TelemetryWindowDays
	}
	now := query.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC().Truncate(time.Second)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	windowStart := today.AddDate(0, 0, -(days - 1))

	summary := TelemetrySummary{
		GeneratedAt: now,
		WindowDays:  days,
		WindowStart: windowStart,
		Days:        []TelemetryDay{},
		Models:      []TelemetryModel{},
		Tools:       []TelemetryTool{},
		Errors:      []TelemetryError{},
	}

	sqlText := `
		SELECT created_at, user_id, model, COALESCE(tool, ''), ok, COALESCE(code, ''),
		       input_tokens, output_tokens, latency_ms
		FROM usage_events
		WHERE julianday(created_at) >= julianday(?)`
	args := []any{windowStart.Format(time.RFC3339Nano)}
	if query.UserID != nil {
		sqlText += ` AND user_id = ?`
		args = append(args, *query.UserID)
	}
	sqlText += ` ORDER BY created_at`

	rows, err := db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return TelemetrySummary{}, fmt.Errorf("query usage_events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	daysAgg := make(map[string]*latencyAggregate)
	modelsAgg := make(map[string]*latencyAggregate)
	toolsAgg := make(map[string]*latencyAggregate)
	toolFailures := make(map[string]int64)
	errorsAgg := make(map[string]int64)

	for rows.Next() {
		var (
			createdAt string
			userID    string
			model     string
			tool      string
			ok        int
			code      string
			input     int64
			output    int64
			latencyMS int64
		)
		if err := rows.Scan(&createdAt, &userID, &model, &tool, &ok, &code, &input, &output, &latencyMS); err != nil {
			return TelemetrySummary{}, fmt.Errorf("scan usage_events: %w", err)
		}
		created, err := parseTime(createdAt)
		if err != nil {
			// Keep the aggregate usable even if one legacy row is malformed.
			continue
		}

		summary.TotalEvents++
		if userID == "" {
			summary.GuestEvents++
		} else {
			summary.HouseholdEvents++
		}

		day := created.UTC().Format("2006-01-02")
		if daysAgg[day] == nil {
			daysAgg[day] = &latencyAggregate{}
		}
		daysAgg[day].add(input, output, latencyMS)

		// Tool rows carry no model; keep them in totals, days, and tools but out
		// of the per-model view so it reflects actual model calls.
		if model != "" {
			if modelsAgg[model] == nil {
				modelsAgg[model] = &latencyAggregate{}
			}
			modelsAgg[model].add(input, output, latencyMS)
		}

		if tool != "" {
			if toolsAgg[tool] == nil {
				toolsAgg[tool] = &latencyAggregate{}
			}
			toolsAgg[tool].add(input, output, latencyMS)
			if ok == 0 {
				toolFailures[tool]++
			}
		}

		if code != "" {
			errorsAgg[code]++
		}
	}
	if err := rows.Err(); err != nil {
		return TelemetrySummary{}, fmt.Errorf("iterate usage_events: %w", err)
	}

	daysList := make([]string, 0, len(daysAgg))
	for day := range daysAgg {
		daysList = append(daysList, day)
	}
	sort.Strings(daysList)
	for _, day := range daysList {
		p50, p95 := daysAgg[day].percentiles()
		summary.Days = append(summary.Days, TelemetryDay{
			Day:          day,
			Events:       daysAgg[day].events,
			InputTokens:  daysAgg[day].input,
			OutputTokens: daysAgg[day].output,
			LatencyP50MS: p50,
			LatencyP95MS: p95,
		})
	}

	modelNames := make([]string, 0, len(modelsAgg))
	for name := range modelsAgg {
		modelNames = append(modelNames, name)
	}
	sort.Slice(modelNames, func(i, j int) bool {
		if modelsAgg[modelNames[i]].events != modelsAgg[modelNames[j]].events {
			return modelsAgg[modelNames[i]].events > modelsAgg[modelNames[j]].events
		}
		return modelNames[i] < modelNames[j]
	})
	for _, name := range modelNames {
		agg := modelsAgg[name]
		p50, p95 := agg.percentiles()
		summary.Models = append(summary.Models, TelemetryModel{
			Model:        name,
			Events:       agg.events,
			InputTokens:  agg.input,
			OutputTokens: agg.output,
			LatencyP50MS: p50,
			LatencyP95MS: p95,
		})
	}

	toolNames := make([]string, 0, len(toolsAgg))
	for name := range toolsAgg {
		toolNames = append(toolNames, name)
	}
	sort.Slice(toolNames, func(i, j int) bool {
		if toolsAgg[toolNames[i]].events != toolsAgg[toolNames[j]].events {
			return toolsAgg[toolNames[i]].events > toolsAgg[toolNames[j]].events
		}
		return toolNames[i] < toolNames[j]
	})
	for _, name := range toolNames {
		agg := toolsAgg[name]
		p50, p95 := agg.percentiles()
		summary.Tools = append(summary.Tools, TelemetryTool{
			Tool:         name,
			Events:       agg.events,
			Failures:     toolFailures[name],
			LatencyP50MS: p50,
			LatencyP95MS: p95,
		})
	}

	errorCodes := make([]string, 0, len(errorsAgg))
	for code := range errorsAgg {
		errorCodes = append(errorCodes, code)
	}
	sort.Slice(errorCodes, func(i, j int) bool {
		if errorsAgg[errorCodes[i]] != errorsAgg[errorCodes[j]] {
			return errorsAgg[errorCodes[i]] > errorsAgg[errorCodes[j]]
		}
		return errorCodes[i] < errorCodes[j]
	})
	for _, code := range errorCodes {
		summary.Errors = append(summary.Errors, TelemetryError{Code: code, Events: errorsAgg[code]})
	}

	lastRun, err := lastRetentionRun(ctx, db)
	if err != nil {
		return TelemetrySummary{}, err
	}
	summary.LastRetention = lastRun
	return summary, nil
}

func lastRetentionRun(ctx context.Context, db *sql.DB) (*TelemetryRetention, error) {
	var (
		ranAt, cutoffAt                           string
		messages, conversations, toolAudit, usage int64
	)
	err := db.QueryRowContext(ctx, `
		SELECT ran_at, cutoff_at, messages_deleted, conversations_deleted,
		       tool_audit_deleted, usage_events_deleted
		FROM retention_runs ORDER BY id DESC LIMIT 1`,
	).Scan(&ranAt, &cutoffAt, &messages, &conversations, &toolAudit, &usage)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query retention_runs: %w", err)
	}

	ran, err := parseTime(ranAt)
	if err != nil {
		return nil, fmt.Errorf("parse retention ran_at: %w", err)
	}
	cutoff, err := parseTime(cutoffAt)
	if err != nil {
		return nil, fmt.Errorf("parse retention cutoff_at: %w", err)
	}
	return &TelemetryRetention{
		RanAt:                ran,
		CutoffAt:             cutoff,
		MessagesDeleted:      messages,
		ConversationsDeleted: conversations,
		ToolAuditDeleted:     toolAudit,
		UsageEventsDeleted:   usage,
	}, nil
}
