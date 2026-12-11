package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseHostsNormalisesSortsAndDedupes(t *testing.T) {
	got, err := parseHosts([]byte(`["Photos.home","docs.home","docs.home","","  " ]`))
	if err != nil {
		t.Fatalf("parseHosts: %v", err)
	}
	want := []string{"docs.home", "photos.home"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts = %v; want %v", got, want)
	}
}

func TestParseHostsRejectsAnythingButBareHostnames(t *testing.T) {
	cases := map[string]string{
		"object envelope": `{"hosts":["docs.home"]}`,
		"scheme":          `["https://docs.home"]`,
		"path":            `["docs.home/app"]`,
		"wildcard":        `["*.home"]`,
		"space":           `["docs home"]`,
		"port":            `["docs.home:8443"]`,
		"not json":        `docs.home`,
	}
	for name, raw := range cases {
		if _, err := parseHosts([]byte(raw)); err == nil {
			t.Errorf("%s: parseHosts(%q) succeeded; want an error", name, raw)
		}
	}
}

func TestParseHostsAcceptsAnEmptyList(t *testing.T) {
	got, err := parseHosts([]byte(`[]`))
	if err != nil {
		t.Fatalf("parseHosts: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("hosts = %v; want none", got)
	}
}

func newExporter(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestRefreshWritesTheCacheAndStartReadsItBack(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "hub-services.cache.json")
	server := newExporter(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`["docs.home","photos.home"]`))
	})
	discoverer := New(Config{URL: server.URL, CachePath: cachePath})
	if err := discoverer.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if status := discoverer.Snapshot(); len(status.Hosts) != 2 || status.FetchedAt.IsZero() {
		t.Fatalf("status after refresh = %+v; want two hosts and a fetch time", status)
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	if string(raw) != `["docs.home","photos.home"]` {
		t.Fatalf("cache = %s; want the upstream payload verbatim", raw)
	}

	// A restart with the exporter down still knows the house.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	restarted := New(Config{URL: "http://127.0.0.1:1/services.json", CachePath: cachePath})
	restarted.Start(canceled)
	status := restarted.Snapshot()
	if len(status.Hosts) != 2 || status.Hosts[0] != "docs.home" {
		t.Fatalf("hosts after restart = %v; want the cached list", status.Hosts)
	}
}

func TestRefreshKeepsThePreviousListWhenTheExportBreaks(t *testing.T) {
	payload := `["docs.home"]`
	server := newExporter(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	})
	discoverer := New(Config{URL: server.URL})
	if err := discoverer.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	for _, broken := range []string{`{"hosts":["docs.home"]}`, `["https://docs.home"]`, `not json`} {
		payload = broken
		if err := discoverer.Refresh(context.Background()); err == nil {
			t.Fatalf("refresh(%q) succeeded; want an error", broken)
		}
		status := discoverer.Snapshot()
		if len(status.Hosts) != 1 || status.Hosts[0] != "docs.home" {
			t.Fatalf("hosts after %q = %v; want the last good list", broken, status.Hosts)
		}
		if status.Err == nil {
			t.Fatalf("status after %q has no error; want the failure recorded", broken)
		}
	}
}

func TestRefreshReportsAnUnreachableExporter(t *testing.T) {
	discoverer := New(Config{URL: "http://127.0.0.1:1/services.json"})
	if err := discoverer.Refresh(context.Background()); err == nil {
		t.Fatal("refresh succeeded against a closed port; want an error")
	}
	if status := discoverer.Snapshot(); len(status.Hosts) != 0 {
		t.Fatalf("hosts = %v; want none", status.Hosts)
	}
}

func TestSnapshotHandsOutACopy(t *testing.T) {
	discoverer := New(Config{URL: "http://127.0.0.1:1/services.json"})
	discoverer.hosts = []string{"docs.home"}
	got := discoverer.Snapshot().Hosts
	got[0] = "tampered"
	if status := discoverer.Snapshot(); status.Hosts[0] != "docs.home" {
		t.Fatalf("snapshot aliases internal state: %v", status.Hosts)
	}
}

func TestDisabledDiscovererDoesNothing(t *testing.T) {
	discoverer := New(Config{})
	if discoverer.Enabled() {
		t.Fatal("Enabled() = true without a URL")
	}
	if err := discoverer.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh on a disabled discoverer = %v; want nil", err)
	}
	var missing *Discoverer
	if status := missing.Snapshot(); len(status.Hosts) != 0 {
		t.Fatalf("nil Snapshot hosts = %v; want an empty list", status.Hosts)
	}
}

func TestCachePathSkipsInMemoryDatabases(t *testing.T) {
	if got := CachePath(":memory:"); got != "" {
		t.Fatalf("CachePath(:memory:) = %q; want empty", got)
	}
	if got := CachePath(""); got != "" {
		t.Fatalf("CachePath(\"\") = %q; want empty", got)
	}
	if got := CachePath("/data/flo.sqlite"); got != "/data/"+cacheFileName {
		t.Fatalf("CachePath(/data/flo.sqlite) = %q; want /data/%s", got, cacheFileName)
	}
}
