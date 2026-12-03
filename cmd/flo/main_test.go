package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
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

func TestSecurityWarningsForInsecureCookies(t *testing.T) {
	if warnings := securityWarnings(config.Config{SecureCookies: true}); len(warnings) != 0 {
		t.Fatalf("warnings with secure cookies = %v, want none", warnings)
	}
	warnings := securityWarnings(config.Config{SecureCookies: false})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "FLO_SECURE_COOKIES=false") {
		t.Fatalf("warnings = %v, want one FLO_SECURE_COOKIES warning", warnings)
	}
}

func TestNewHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer(":0", http.NewServeMux())
	if srv.ReadHeaderTimeout == 0 || srv.IdleTimeout == 0 {
		t.Fatalf("timeouts = read-header %s idle %s, want both set", srv.ReadHeaderTimeout, srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes <= 0 {
		t.Fatalf("MaxHeaderBytes = %d, want a positive cap", srv.MaxHeaderBytes)
	}
}
