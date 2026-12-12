package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// authority turns a test server URL into the host[:port] a probe dials. The
// production path always passes a bare hostname; the port is what lets these
// tests reach httptest without DNS.
func authority(t *testing.T, serverURL string) string {
	t.Helper()
	rest := strings.TrimPrefix(serverURL, "https://")
	if rest == serverURL {
		t.Fatalf("unexpected scheme in %q", serverURL)
	}
	return rest
}

func TestProbeHealthySite(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	result := probe(context.Background(), healthClient, authority(t, server.URL))
	if !result.Up || result.Code != http.StatusOK {
		t.Fatalf("probe = %+v; want up with 200", result)
	}
}

// Caddy answers 502 itself when the service behind it is dead, so a 5xx is the
// one status that means "the site is listed but nothing answers".
func TestProbeReadsGatewayErrorsAsDown(t *testing.T) {
	for _, code := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
		}))
		result := probe(context.Background(), healthClient, authority(t, server.URL))
		server.Close()
		if result.Up {
			t.Fatalf("%d reported up", code)
		}
		if result.Code != code {
			t.Fatalf("code = %d; want %d", result.Code, code)
		}
		if result.Err == "" {
			t.Fatalf("%d reported down without a reason", code)
		}
	}
}

// A login page or a missing path is still a running site: only 5xx is down.
func TestProbeTreatsClientErrorsAsUp(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	result := probe(context.Background(), healthClient, authority(t, server.URL))
	if !result.Up || result.Code != http.StatusNotFound {
		t.Fatalf("probe = %+v; want up with 404", result)
	}
}

// Most of these sites are https-only, so a redirect to the login page is a live
// answer and following it would probe a host nobody asked about.
func TestProbeDoesNotFollowRedirects(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/auth/login", http.StatusFound)
	}))
	t.Cleanup(server.Close)

	result := probe(context.Background(), healthClient, authority(t, server.URL))
	if !result.Up || result.Code != http.StatusFound {
		t.Fatalf("probe = %+v; want up with 302", result)
	}
}

func TestProbeReportsUnreachableHost(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	host := authority(t, server.URL)
	server.Close()

	result := probe(context.Background(), healthClient, host)
	if result.Up {
		t.Fatalf("probe = %+v; want down after the server closed", result)
	}
	if result.Err == "" {
		t.Fatal("an unreachable host must say why")
	}
}

// The route takes its list from the browser, so this is the only thing between
// "household member" and "make Flo dial whatever address I type".
func TestCheckHealthDropsInvalidHosts(t *testing.T) {
	probes := CheckHealth(context.Background(), []string{
		"Music.Home",
		"music.home",
		"10.10.10.5",
		"192.168.1.1:8443",
		"https://docs.home",
		"docs.home",
		"docs.home/path",
		"*.wild.home",
		"",
		"  bad host  ",
	})
	if len(probes) != 2 {
		t.Fatalf("probes = %+v; want only music.home and docs.home", probes)
	}
	if probes[0].Host != "music.home" || probes[1].Host != "docs.home" {
		t.Fatalf("order = %q,%q; want request order", probes[0].Host, probes[1].Host)
	}
}

func TestCheckHealthCapsTheRound(t *testing.T) {
	hosts := make([]string, 0, MaxHealthHosts+8)
	for i := 0; i < MaxHealthHosts+8; i++ {
		hosts = append(hosts, "site"+string(rune('a'+i%26))+"-"+string(rune('a'+i/26))+".home")
	}
	probes := checkHealth(context.Background(), hosts, healthClient)
	if len(probes) != MaxHealthHosts {
		t.Fatalf("probes = %d; want %d", len(probes), MaxHealthHosts)
	}
}

func TestValidHost(t *testing.T) {
	valid := []string{"music.home", "flo.home", "a.b.c.home", "x1-y2.home"}
	invalid := []string{"", "home", ".home", "music.home.", "music_home", "music.home:443",
		"10.10.10.10", "https://music.home", "music.home/x", "*.home", "MUSIC.HOME"}
	for _, host := range valid {
		if !ValidHost(host) {
			t.Errorf("ValidHost(%q) = false; want true", host)
		}
	}
	for _, host := range invalid {
		if ValidHost(host) {
			t.Errorf("ValidHost(%q) = true; want false", host)
		}
	}
}
