package hub

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// MaxHealthHosts caps one probe round. The list is a house's sites, so
	// this is generous; it exists so a member cannot turn one request into a
	// thousand outbound connections.
	MaxHealthHosts = 32
	// healthWorkers bounds how many probes run at once. The whole round is
	// two timeouts deep at worst (32 hosts / 8 workers), not two per host.
	healthWorkers = 8
	// healthTimeout is per host: a Caddy site that cannot answer in two
	// seconds is down as far as the drawer is concerned.
	healthTimeout = 2 * time.Second
	// healthRedirects is how many redirects a probe follows. None: a 301 is
	// already a live answer, and following one would let the probe land on a
	// site the member never asked about.
	healthRedirects = 0
)

// Probe is one host's answer. Up means something served the request; Code is
// the status that arrived, and Err explains the ones that never answered.
type Probe struct {
	Host string
	Up   bool
	Code int
	Err  string
}

// healthClient probes over https without verifying the certificate, and the
// skip is deliberate: these sites sit behind the house's Caddy with an internal
// CA, so verification would report every single one as down. The question here
// is liveness, not identity — no body is read and nothing is sent, so the worst
// a spoofed answer buys is a dot in a drawer.
var healthClient = &http.Client{
	Timeout: healthTimeout,
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		// One dial per probe; a keep-alive pool for hosts that are checked
		// every few hours is just sockets waiting to be reaped.
		DisableKeepAlives: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// CheckHealth probes hosts and reports what answered. Invalid entries are
// skipped rather than failed: the caller draws a list, not an error page.
//
// A probe is a plain GET of the site root with redirects disabled. Caddy
// answers 502/503/504 itself when the service behind it is down, so a 5xx is
// read as down while 2xx/3xx/4xx mean the site is there — a login page or a
// 404 is still a running site. The order of the result follows the request.
func CheckHealth(ctx context.Context, hosts []string) []Probe {
	return checkHealth(ctx, hosts, healthClient)
}

func checkHealth(ctx context.Context, hosts []string, client *http.Client) []Probe {
	valid := NormalizeHosts(hosts, MaxHealthHosts)
	probes := make([]Probe, len(valid))
	slots := make(chan struct{}, healthWorkers)
	var wg sync.WaitGroup
	for i, host := range valid {
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			probes[i] = probe(ctx, client, host)
		}(i, host)
	}
	wg.Wait()
	return probes
}

func probe(ctx context.Context, client *http.Client, host string) Probe {
	url := "https://" + host + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Probe{Host: host, Err: "bad_request"}
	}
	req.Header.Set("User-Agent", "flo-hub-health/1")
	resp, err := client.Do(req)
	if err != nil {
		return Probe{Host: host, Err: shortError(err)}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 500 {
		return Probe{Host: host, Code: resp.StatusCode, Err: fmt.Sprintf("http_%d", resp.StatusCode)}
	}
	return Probe{Host: host, Up: true, Code: resp.StatusCode}
}

// shortError keeps a probe failure to the part worth showing: timeouts and
// connection refusals are useful, a full dial trace is not.
func shortError(err error) string {
	var netErr net.Error
	if ok := asNetError(err, &netErr); ok && netErr.Timeout() {
		return "timeout"
	}
	text := err.Error()
	if i := strings.LastIndex(text, ": "); i >= 0 && i+2 < len(text) {
		text = text[i+2:]
	}
	if len(text) > 120 {
		text = text[:120]
	}
	return text
}

func asNetError(err error, target *net.Error) bool {
	for err != nil {
		if netErr, ok := err.(net.Error); ok {
			*target = netErr
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}
