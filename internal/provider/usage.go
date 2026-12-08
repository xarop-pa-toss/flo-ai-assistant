package provider

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

// Allowance window limits, as percent of the plan's monthly allowance.
const (
	FiveHourLimit = 20.0
	WeekLimit     = 50.0
	MonthLimit    = 100.0
)

const (
	// fiveHourWindow is the rolling allowance window. The provider's CSV is
	// day-granular, so this window is computed from Flo's own per-turn rows.
	fiveHourWindow = 5 * time.Hour
	// usageRowDays is the daily spend table span.
	usageRowDays = 30
)

// monthlyUSDGo is the published Go plan price. Only "go" is known; unknown
// tiers report 0 and the allowance percentages never use this value.
const monthlyUSDGo = 10.0

// UsageWindow is one gauge: used and limit are percent of the monthly allowance.
type UsageWindow struct {
	Used  float64 `json:"used"`
	Limit float64 `json:"limit"`
}

// UsageWindows holds the three allowance gauges.
type UsageWindows struct {
	FiveHour UsageWindow `json:"fiveHour"`
	Week     UsageWindow `json:"week"`
	Month    UsageWindow `json:"month"`
}

// UsageSpend is list-price spend in USD, not percent.
type UsageSpend struct {
	Month    float64 `json:"month"`
	Week     float64 `json:"week"`
	FiveHour float64 `json:"fiveHour"`
}

// UsageRow is one day/model spend row.
type UsageRow struct {
	Day       string  `json:"day"`
	Model     string  `json:"model"`
	Requests  int     `json:"requests"`
	Input     int     `json:"input"`
	Output    int     `json:"output"`
	CacheRead int     `json:"cacheRead"`
	CostUSD   float64 `json:"costUsd"`
}

// UsageTotals sums the returned rows.
type UsageTotals struct {
	Requests  int     `json:"requests"`
	Input     int     `json:"input"`
	Output    int     `json:"output"`
	CacheRead int     `json:"cacheRead"`
	CostUSD   float64 `json:"costUsd"`
}

// UsageReport is the GET /api/settings/usage body. Every used/limit pair is a
// percentage of the plan's monthly allowance.
type UsageReport struct {
	AsOf        time.Time    `json:"asOf"`
	Plan        string       `json:"plan"`
	MonthlyUSD  float64      `json:"monthlyUsd"`
	MonthApprox bool         `json:"monthApprox"`
	Spent       UsageSpend   `json:"spent"`
	Windows     UsageWindows `json:"windows"`
	Rows        []UsageRow   `json:"rows"`
	Totals      UsageTotals  `json:"totals"`
}

// Usage aggregates the provider's day-granular CSV and Flo's own 5-hour
// per-turn records into allowance gauges. The CSV cannot describe a 5-hour
// window, hence the local table.
func (s *Settings) Usage(ctx context.Context, days int) (UsageReport, error) {
	now := s.now().UTC()
	plan, err := s.plan(ctx)
	if err != nil {
		return UsageReport{}, err
	}
	report := UsageReport{
		AsOf:        now,
		Plan:        plan,
		MonthlyUSD:  planMonthlyUSD(plan),
		MonthApprox: true,
		Windows: UsageWindows{
			FiveHour: UsageWindow{Limit: FiveHourLimit},
			Week:     UsageWindow{Limit: WeekLimit},
			Month:    UsageWindow{Limit: MonthLimit},
		},
		Rows: []UsageRow{},
	}

	key, err := s.Key(ctx)
	if err != nil {
		return report, err
	}
	if key == "" {
		// No key: there is no CSV to fetch, but the local 5-hour window still
		// has whatever the last turns recorded.
		return s.fillFiveHour(ctx, report, nil, plan, now)
	}

	rows, err := s.NewClient(key).UsageExport(ctx, exportDays(days))
	if err != nil {
		return report, fmt.Errorf("provider: usage export: %w", err)
	}
	models, _, err := s.catalog(ctx, false)
	if err != nil {
		return report, err
	}

	today := now.Format("2006-01-02")
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	weekStart := utcMidnight(now).AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
	rowStart := utcMidnight(now).AddDate(0, 0, -(usageRowDays - 1))

	monthPercent, weekPercent := 0.0, 0.0
	for _, row := range rows {
		if row.Day == "" {
			continue
		}
		percent := allowancePercent(models, plan, row.Model, row.CostUSD)
		if row.Day >= monthStart.Format("2006-01-02") && row.Day <= today {
			monthPercent += percent
			report.Spent.Month += row.CostUSD
		}
		if row.Day >= weekStart.Format("2006-01-02") && row.Day <= today {
			weekPercent += percent
			report.Spent.Week += row.CostUSD
		}
		if row.Day >= rowStart.Format("2006-01-02") && row.Day <= today {
			report.Rows = append(report.Rows, UsageRow{
				Day:       row.Day,
				Model:     row.Model,
				Requests:  row.Requests,
				Input:     row.InputTokens,
				Output:    row.OutputTokens,
				CacheRead: row.CacheRead,
				CostUSD:   row.CostUSD,
			})
			report.Totals.Requests += row.Requests
			report.Totals.Input += row.InputTokens
			report.Totals.Output += row.OutputTokens
			report.Totals.CacheRead += row.CacheRead
			report.Totals.CostUSD += row.CostUSD
		}
	}
	report.Windows.Month.Used = round2(monthPercent)
	report.Windows.Week.Used = round2(weekPercent)
	report.Totals.CostUSD = round2(report.Totals.CostUSD)
	report.Spent.Month = round2(report.Spent.Month)
	report.Spent.Week = round2(report.Spent.Week)

	return s.fillFiveHour(ctx, report, models, plan, now)
}

// fillFiveHour completes the report from Flo's per-turn allowance records.
func (s *Settings) fillFiveHour(ctx context.Context, report UsageReport, models []opencode.Model, plan string, now time.Time) (UsageReport, error) {
	turns, err := s.st.ProviderUsageSince(ctx, now.Add(-fiveHourWindow))
	if err != nil {
		return report, err
	}
	used := 0.0
	for _, turn := range turns {
		used += allowancePercent(models, plan, turn.Model, turn.CostUSD)
		report.Spent.FiveHour += turn.CostUSD
	}
	report.Windows.FiveHour.Used = round2(used)
	report.Spent.FiveHour = round2(report.Spent.FiveHour)
	return report, nil
}

// RecordTurn stores one completion's allowance consumption. It is the write
// side of the 5-hour window and is called by the chat path.
func (s *Settings) RecordTurn(ctx context.Context, model string, allowance, listCost float64) error {
	return s.st.RecordProviderUsage(ctx, s.now().UTC(), strings.TrimSpace(model), allowance, listCost)
}

// allowancePercent converts list cost to percent of the monthly allowance:
// cost_usd / monthly_usage(plan, model), the identity proved in the provider
// contract. Free models report monthly_usage 0 and contribute nothing.
func allowancePercent(models []opencode.Model, plan, modelID string, listCost float64) float64 {
	model, ok := findModel(models, modelID)
	if !ok {
		return 0
	}
	monthly := model.MonthlyUsage[plan]
	if monthly <= 0 || listCost <= 0 {
		return 0
	}
	return round2(listCost / monthly * 100)
}

func planMonthlyUSD(plan string) float64 {
	if plan == "go" {
		return monthlyUSDGo
	}
	return 0
}

// exportDays maps a requested window to the CSV ranges the console supports.
func exportDays(days int) int {
	switch {
	case days <= 0:
		return 30
	case days <= 7:
		return 7
	case days <= 30:
		return 30
	default:
		return 90
	}
}

func utcMidnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
