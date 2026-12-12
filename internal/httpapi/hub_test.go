package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
)

type hubBody struct {
	Enabled   bool     `json:"enabled"`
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
	if !body.Enabled {
		t.Errorf("enabled = false; want true when FLO_HUB_SERVICES_URL is set")
	}
}

func TestHubServicesWithoutDiscoveryIsMarkedDisabled(t *testing.T) {
	// The drawer hides its refresh button when no exporter is configured, so
	// the flag has to be truthful rather than inferred from an empty list.
	env := newAuthTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "device-hub-6", "open")

	var body hubBody
	rec := env.request(http.MethodGet, "/api/hub/services", nil, cookie, "device-hub-6")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Enabled {
		t.Fatalf("enabled = true; want false without a discoverer")
	}
}

func TestHubRefreshFetchesOnDemand(t *testing.T) {
	payload := `["docs.home"]`
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
	cookie, _ := env.login("u_wife", "7392", "device-hub-5", "open")

	// A site added after startup appears without waiting for the 6-hour tick.
	payload = `["docs.home","photos.home"]`
	rec := env.request(http.MethodPost, "/api/hub/refresh", nil, cookie, "device-hub-5")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hubBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Hosts) != 2 || body.Hosts[1] != "photos.home" {
		t.Fatalf("hosts = %v; want the freshly published pair", body.Hosts)
	}
	if body.Error != "" {
		t.Fatalf("error = %q; want empty", body.Error)
	}
}

func TestHubRefreshReportsAFailedFetchWithoutLosingTheList(t *testing.T) {
	status := http.StatusOK
	env, discoverer := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`["docs.home"]`))
	})
	if err := discoverer.Refresh(context.Background()); err != nil {
		t.Fatalf("initial refresh: %v", err)
	}
	status = http.StatusBadGateway
	cookie, _ := env.login("u_wife", "7392", "device-hub-7", "open")

	rec := env.request(http.MethodPost, "/api/hub/refresh", nil, cookie, "device-hub-7")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200 with the failure in the body", rec.Code)
	}
	var body hubBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Error == "" {
		t.Error("error is empty; want the failed refresh reported")
	}
	if len(body.Hosts) != 1 || body.Hosts[0] != "docs.home" {
		t.Fatalf("hosts = %v; want the previous list kept", body.Hosts)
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
	if body.Enabled {
		t.Fatalf("enabled = true; want false without a discoverer")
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

// hubHealthBody mirrors the probe route's payload.
type hubHealthBody struct {
	Hosts []struct {
		Host  string `json:"host"`
		Up    bool   `json:"up"`
		Code  int    `json:"code"`
		Error string `json:"error"`
	} `json:"hosts"`
}

// The drawer sends the hosts it is about to draw, so the route is a second
// place where an untrusted list reaches the network. Only bare hostnames may
// survive, and an unreachable host is an answer rather than an error.
func TestHubHealthProbesOnlyValidHosts(t *testing.T) {
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`["photos.home"]`))
	})
	cookie, _ := env.login("u_wife", "7392", "device-hub-2", "open")

	rec := env.request(http.MethodPost, "/api/hub/health", map[string]any{
		"hosts": []string{"probe.invalid", "10.10.10.5", "https://docs.home", "bad host"},
	}, cookie, "device-hub-2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hubHealthBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Hosts) != 1 {
		t.Fatalf("hosts = %+v; want exactly the one valid host", body.Hosts)
	}
	if body.Hosts[0].Host != "probe.invalid" {
		t.Fatalf("host = %q; want probe.invalid", body.Hosts[0].Host)
	}
	if body.Hosts[0].Up {
		t.Fatalf("a reserved TLD reported up: %+v", body.Hosts[0])
	}
}

func TestHubHealthRequiresMembership(t *testing.T) {
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	guestLogin := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": "device-hub-3", "mode": auth.ModeOpen,
	}, nil, "")
	if guestLogin.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", guestLogin.Code, guestLogin.Body.String())
	}
	guest := findCookie(t, guestLogin, httpapi.SessionCookieName)
	rec := env.request(http.MethodPost, "/api/hub/health", map[string]any{
		"hosts": []string{"probe.invalid"},
	}, guest, "device-hub-3")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("guest status = %d; want 403", rec.Code)
	}
}

func TestHubHealthRejectsMalformedBody(t *testing.T) {
	env, _ := hubEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	cookie, _ := env.login("u_wife", "7392", "device-hub-4", "open")
	rec := env.request(http.MethodPost, "/api/hub/health", map[string]any{
		"hosts": "photos.home",
	}, cookie, "device-hub-4")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s; want 400", rec.Code, rec.Body.String())
	}
}
