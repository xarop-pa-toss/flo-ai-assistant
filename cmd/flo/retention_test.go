package main

import (
	"strings"
	"testing"
	"time"
)

func TestRetentionIntervalFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr string
	}{
		{name: "default", raw: "", want: 24 * time.Hour},
		{name: "explicit duration", raw: "6h30m", want: 6*time.Hour + 30*time.Minute},
		{name: "zero disables", raw: "0", want: 0},
		{name: "zero seconds disables", raw: "0s", want: 0},
		{name: "negative fails", raw: "-1h", wantErr: "FLO_RETENTION_INTERVAL"},
		{name: "garbage fails", raw: "daily", wantErr: "FLO_RETENTION_INTERVAL"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FLO_RETENTION_INTERVAL", tc.raw)
			got, err := retentionIntervalFromEnv()
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("error = nil, want one naming %s", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want it to name %s", err, tc.wantErr)
				}
				if !strings.Contains(err.Error(), "24h") {
					t.Fatalf("error = %q, want it to state the accepted format", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if got != tc.want {
				t.Fatalf("interval = %s, want %s", got, tc.want)
			}
		})
	}
}
