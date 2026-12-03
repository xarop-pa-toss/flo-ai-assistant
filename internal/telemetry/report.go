package telemetry

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// WriteReport renders a TelemetrySummary as a plain text table. It is shared by
// the -telemetry-report CLI flag so the printed artifact matches the JSON
// served at /api/telemetry/summary.
func WriteReport(w io.Writer, summary store.TelemetrySummary) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	fmt.Fprintf(tw, "Flo telemetry — last %d day(s) from %s (generated %s)\n",
		summary.WindowDays,
		summary.WindowStart.UTC().Format(time.RFC3339),
		summary.GeneratedAt.UTC().Format(time.RFC3339),
	)
	fmt.Fprintf(tw, "Total events: %d   household: %d   guest: %d\n\n",
		summary.TotalEvents, summary.HouseholdEvents, summary.GuestEvents)

	fmt.Fprintln(tw, "DAY\tEVENTS\tINPUT\tOUTPUT\tP50ms\tP95ms")
	if len(summary.Days) == 0 {
		fmt.Fprintln(tw, "(none)\t0\t0\t0\t0\t0")
	}
	for _, day := range summary.Days {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\n",
			day.Day, day.Events, day.InputTokens, day.OutputTokens, day.LatencyP50MS, day.LatencyP95MS)
	}

	fmt.Fprintln(tw, "\nMODEL\tEVENTS\tINPUT\tOUTPUT\tP50ms\tP95ms")
	if len(summary.Models) == 0 {
		fmt.Fprintln(tw, "(none)\t0\t0\t0\t0\t0")
	}
	for _, model := range summary.Models {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\n",
			model.Model, model.Events, model.InputTokens, model.OutputTokens, model.LatencyP50MS, model.LatencyP95MS)
	}

	fmt.Fprintln(tw, "\nTOOL\tEVENTS\tFAILURES\tP50ms\tP95ms")
	if len(summary.Tools) == 0 {
		fmt.Fprintln(tw, "(none)\t0\t0\t0\t0")
	}
	for _, tool := range summary.Tools {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\n",
			tool.Tool, tool.Events, tool.Failures, tool.LatencyP50MS, tool.LatencyP95MS)
	}

	fmt.Fprintln(tw, "\nERROR CODE\tEVENTS")
	if len(summary.Errors) == 0 {
		fmt.Fprintln(tw, "(none)\t0")
	}
	for _, code := range summary.Errors {
		fmt.Fprintf(tw, "%s\t%d\n", code.Code, code.Events)
	}

	fmt.Fprintln(tw)
	if summary.LastRetention == nil {
		fmt.Fprintln(tw, "LAST RETENTION\tnone")
	} else {
		fmt.Fprintf(tw, "LAST RETENTION\tran %s cutoff %s messages %d conversations %d tool_audit %d usage_events %d\n",
			summary.LastRetention.RanAt.UTC().Format(time.RFC3339),
			summary.LastRetention.CutoffAt.UTC().Format(time.RFC3339),
			summary.LastRetention.MessagesDeleted,
			summary.LastRetention.ConversationsDeleted,
			summary.LastRetention.ToolAuditDeleted,
			summary.LastRetention.UsageEventsDeleted,
		)
	}
	return tw.Flush()
}
