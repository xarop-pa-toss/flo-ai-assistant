package opencode_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

const usageCSV = `day,user_type,user_id,user_name,provider,model,requests,input_tokens,output_tokens,cache_read_tokens,cache_write_5m_tokens,cache_write_1h_tokens,cost_micro_cents,cost_usd
2026-12-07,member,u1,ana,opencode,claude-haiku-5-5,3,1200,340,100,0,0,120,0.0120
2026-12-06,member,u1,ana,opencode,claude-haiku-5-5,2,800,210,50,0,0,80,0.0080
`

func TestUsageExportRanges(t *testing.T) {
	tests := []struct {
		days     int
		wantQry  string
		wantRows int
	}{
		{days: 7, wantQry: "7d", wantRows: 2},
		{days: 30, wantQry: "30d", wantRows: 2},
		{days: 90, wantQry: "90d", wantRows: 2},
	}

	for _, tt := range tests {
		t.Run(tt.wantQry, func(t *testing.T) {
			var gotPath, gotRange, gotAuth string
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotRange = r.URL.Query().Get("range")
				gotAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "text/csv")
				_, _ = w.Write([]byte(usageCSV))
			})

			rows, err := client.UsageExport(context.Background(), tt.days)
			if err != nil {
				t.Fatalf("UsageExport(%d) error: %v", tt.days, err)
			}
			if gotPath != "/console/api/v2/usage/export" {
				t.Errorf("path = %q", gotPath)
			}
			if gotRange != tt.wantQry {
				t.Errorf("range = %q, want %q", gotRange, tt.wantQry)
			}
			if gotAuth != "Bearer "+testAPIKey {
				t.Errorf("Authorization = %q", gotAuth)
			}
			if len(rows) != tt.wantRows {
				t.Fatalf("len(rows) = %d, want %d", len(rows), tt.wantRows)
			}
		})
	}
}

func TestUsageExportParsesRowsAndTotals(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(usageCSV))
	})

	rows, err := client.UsageExport(context.Background(), 30)
	if err != nil {
		t.Fatalf("UsageExport error: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}

	first := rows[0]
	if first.Day != "2026-12-07" || first.Provider != "opencode" || first.Model != "claude-haiku-5-5" {
		t.Errorf("first row identity = %+v", first)
	}
	if first.Requests != 3 || first.InputTokens != 1200 || first.OutputTokens != 340 || first.CacheRead != 100 {
		t.Errorf("first row counters = %+v", first)
	}
	if first.CostUSD != 0.012 {
		t.Errorf("first row CostUSD = %v, want 0.012", first.CostUSD)
	}

	second := rows[1]
	if second.Day != "2026-12-06" {
		t.Errorf("second row Day = %q, want 2026-12-06 (newest first)", second.Day)
	}

	var requests, input, output, cache int
	var cost float64
	for _, row := range rows {
		requests += row.Requests
		input += row.InputTokens
		output += row.OutputTokens
		cache += row.CacheRead
		cost += row.CostUSD
	}
	if requests != 5 || input != 2000 || output != 550 || cache != 150 {
		t.Errorf("totals requests/input/output/cache = %d/%d/%d/%d, want 5/2000/550/150",
			requests, input, output, cache)
	}
	if cost < 0.0199 || cost > 0.0201 {
		t.Errorf("total cost = %v, want ~0.02", cost)
	}
}

func TestUsageExportRejectsUnsupportedDaysBeforeHTTP(t *testing.T) {
	for _, days := range []int{-1, 0, 1, 5, 31, 365} {
		t.Run("days", func(t *testing.T) {
			var calls int32
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&calls, 1)
				_, _ = w.Write([]byte(usageCSV))
			})

			_, err := client.UsageExport(context.Background(), days)
			if err == nil {
				t.Fatalf("UsageExport(%d) succeeded, want error", days)
			}
			if got := atomic.LoadInt32(&calls); got != 0 {
				t.Errorf("HTTP calls = %d, want 0", got)
			}
			if code, _ := opencode.ClassifyError(err); code != "upstream_error" {
				t.Errorf("ClassifyError = %q, want upstream_error", code)
			}
		})
	}
}

func TestUsageExportWithoutAPIKey(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()

	client := opencode.New(opencode.Config{BaseURL: srv.URL, ConsoleURL: srv.URL})
	_, err := client.UsageExport(context.Background(), 7)
	if err == nil {
		t.Fatal("UsageExport succeeded without a key")
	}
	if code, _ := opencode.ClassifyError(err); code != "unauthorized" {
		t.Errorf("ClassifyError = %q, want unauthorized", code)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("HTTP calls = %d, want 0", got)
	}
}
