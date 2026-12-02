package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthcheckURL(t *testing.T) {
	tests := []struct {
		addr    string
		want    string
		wantErr bool
	}{
		{addr: ":3000", want: "http://127.0.0.1:3000/healthz"},
		{addr: "0.0.0.0:3000", want: "http://127.0.0.1:3000/healthz"},
		{addr: "[::]:3000", want: "http://127.0.0.1:3000/healthz"},
		{addr: "127.0.0.1:4545", want: "http://127.0.0.1:4545/healthz"},
		{addr: "192.168.1.20:3000", want: "http://192.168.1.20:3000/healthz"},
		{addr: "bad-addr", wantErr: true},
	}

	for _, tc := range tests {
		got, err := healthcheckURL(tc.addr)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("healthcheckURL(%q) expected error, got %q", tc.addr, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("healthcheckURL(%q) unexpected error: %v", tc.addr, err)
		}
		if got != tc.want {
			t.Fatalf("healthcheckURL(%q) = %q, want %q", tc.addr, got, tc.want)
		}
	}
}

func TestRunHealthcheckWithoutDataKey(t *testing.T) {
	t.Setenv("FLO_DATA_KEY", "")

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	addr := strings.TrimPrefix(okSrv.URL, "http://")
	if err := runHealthcheck(addr); err != nil {
		t.Fatalf("runHealthcheck(%q) failed: %v", addr, err)
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	failAddr := strings.TrimPrefix(failSrv.URL, "http://")
	if err := runHealthcheck(failAddr); err == nil {
		t.Fatalf("runHealthcheck(%q) expected error for 503", failAddr)
	}
}
