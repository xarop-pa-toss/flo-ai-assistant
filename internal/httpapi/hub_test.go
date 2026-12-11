package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
)

type hubBody struct {
	Hosts     []string `json:"hosts"`
	FetchedAt string   `json:"fetchedAt"`
	Error     string   `json:"error"`
}

// hubEnv extends the auth fixture with a discoverer pointed at an exporter.
func hubEnv(t *testing.T, upstream http.HandlerFunc) (*authTestEnv, *hub.Discoverer) {
	t.Helper()
	env := newAuthTestEnv(t)
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	discoverer := hub.New(hub.Config{URL: server.URL + "/hub/services.json"})
	if err := discoverer.Refresh(context.Background()); err != nil && upstream != nil {
		// A failing upstream is one of the cases under test; the caller asserts
		// on the body, so the error is not fatal here.
		t.Logf("refresh: %v", err)
	}
	env.router = httpapi.NewRouterWithDeps(env.cfg, httpapi.RouterDeps{
		Store:         env.store,
		Conversations: env.conv,
		Hub:           discoverer,
	})
	return env, discoverer
}

func TestHubServicesReturnsDiscoveredHosts(t *testing.T) {
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`["photos.home","docs.home"]`))
	})
	cookie, _ := env.login("u_wife", "7392", "device-hub-1", "open")

	rec := env.request(http.MethodGet, "/api/hub/services", nil, cookie, "device-hub-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hubBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Hosts) != 2 || body.Hosts[0] != "docs.home" || body.Hosts[1] != "photos.home" {
		t.Fatalf("hosts = %v; want the two published hosts, sorted", body.Hosts)
	}
	if body.FetchedAt == "" {
		t.Errorf("fetchedAt is empty; want the time of the successful fetch")
	}
	if body.Error != "" {
		t.Errorf("error = %q; want empty", body.Error)
	}
}

func TestHubServicesWithoutDiscovererIsEmptyNotBroken(t *testing.T) {
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "device-hub-2", "open")

	rec := env.request(http.MethodGet, "/api/hub/services", nil, cookie, "device-hub-2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hubBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Hosts) != 0 {
		t.Fatalf("hosts = %v; want an empty list", body.Hosts)
	}
}

func TestHubServicesHidesFromGuests(t *testing.T) {
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`["docs.home"]`))
	})
	rec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "device-hub-3", "mode": auth.ModeOpen,
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, httpapi.SessionCookieName)

	rec = env.request(http.MethodGet, "/api/hub/services", nil, cookie, "device-hub-3")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest status = %d, body = %s; want 403", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "docs.home") {
		t.Fatalf("guest body leaked a hostname: %s", rec.Body.String())
	}
}

func TestHubServicesKeepsServingWhileTheExporterIsDown(t *testing.T) {
	status := http.StatusOK
	env, discoverer := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`["docs.home"]`))
	})
	status = http.StatusInternalServerError
	if err := discoverer.Refresh(context.Background()); err == nil {
		t.Fatal("refresh succeeded against a 500; want an error")
	}
	cookie, _ := env.login("u_wife", "7392", "device-hub-4", "open")

	rec := env.request(http.MethodGet, "/api/hub/services", nil, cookie, "device-hub-4")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hubBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Hosts) != 1 || body.Hosts[0] != "docs.home" {
		t.Fatalf("hosts = %v; want the last good list", body.Hosts)
	}
	if body.Error == "" {
		t.Error("error is empty; want the upstream failure reported")
	}
}
