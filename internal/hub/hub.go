// Package hub learns which *.home hostnames the Caddy box publishes.
//
// The house's list is hand-written in the frontend (src/hub/services.ts)
// because a caption cannot be derived from a hostname. This package answers the
// narrower question the frontend cannot: which hostnames exist right now. It
// reads a flat JSON array of hostnames, keeps the last good answer in memory
// and on disk, and never fails a request — a broken fetch leaves the previous
// list in place, an empty list simply lets the static one speak, and a broken
// response is reported in the payload rather than as an HTTP error.
package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultRefresh matches how often a service is added: rarely. Four checks
	// a day catch a new site by evening without polling the Caddy box; the
	// drawer's refresh button covers "I just added one".
	DefaultRefresh = 6 * time.Hour
	// DefaultTimeout keeps a dead Caddy box from holding a goroutine for long.
	DefaultTimeout = 5 * time.Second
	// maxHosts caps what a malformed or hostile response can push into the UI.
	maxHosts = 500
	// maxBody caps the response read; the expected payload is a few hundred
	// bytes.
	maxBody = 64 << 10

	cacheFileName = "hub-services.cache.json"
)

// Config configures the discoverer. An empty URL disables it entirely.
type Config struct {
	URL       string
	CachePath string
	Refresh   time.Duration
	Timeout   time.Duration
	HTTP      *http.Client
	Now       func() time.Time
}

// Status is a copy of the last known list, safe to hand to a handler.
type Status struct {
	Hosts     []string
	FetchedAt time.Time
	Err       error
}

// Discoverer owns the fetched list. The zero value is not usable; call New.
type Discoverer struct {
	url       string
	cachePath string
	refresh   time.Duration
	client    *http.Client
	now       func() time.Time

	mu        sync.RWMutex
	hosts     []string
	fetchedAt time.Time
	lastErr   error
}

// New builds a discoverer. It performs no network calls: Start does that once
// the server is about to listen.
func New(cfg Config) *Discoverer {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	client := cfg.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	refresh := cfg.Refresh
	if refresh == 0 {
		refresh = DefaultRefresh
	}
	return &Discoverer{
		url:       strings.TrimSpace(cfg.URL),
		cachePath: cfg.CachePath,
		refresh:   refresh,
		client:    client,
		now:       now,
	}
}

// Enabled reports whether a services endpoint is configured.
func (d *Discoverer) Enabled() bool {
	return d != nil && d.url != ""
}

// CachePath derives the cache location from the SQLite path, matching the
// radio catalogues. An in-memory database has no cache directory.
func CachePath(dbPath string) string {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") {
		return ""
	}
	dir := filepath.Dir(dbPath)
	if dir == "" || dir == "." {
		return ""
	}
	return filepath.Join(dir, cacheFileName)
}

// Start loads the cached list and launches the refresh loop. The first network
// refresh runs in the background so an offline Caddy box cannot delay startup;
// Refresh <= 0 does the startup refresh only.
func (d *Discoverer) Start(ctx context.Context) {
	if !d.Enabled() {
		return
	}
	d.load()
	go func() {
		if err := d.Refresh(ctx); err != nil {
			d.logFailure(err)
		}
		if d.refresh <= 0 {
			return
		}
		ticker := time.NewTicker(d.refresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := d.Refresh(ctx); err != nil {
					d.logFailure(err)
				}
			}
		}
	}()
}

// Refresh fetches the list and replaces the cached one on success. Failures are
// recorded and returned; the previous list stays visible.
func (d *Discoverer) Refresh(ctx context.Context) error {
	if !d.Enabled() {
		return nil
	}
	raw, err := d.fetch(ctx)
	if err != nil {
		d.setError(err)
		return err
	}
	hosts, err := parseHosts(raw)
	if err != nil {
		d.setError(err)
		return err
	}
	d.mu.Lock()
	d.hosts = hosts
	d.fetchedAt = d.now()
	d.lastErr = nil
	d.mu.Unlock()
	d.writeCache(raw)
	return nil
}

// Snapshot returns the last good list with its fetch time and last error.
func (d *Discoverer) Snapshot() Status {
	if d == nil {
		return Status{Hosts: []string{}}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	hosts := make([]string, len(d.hosts))
	copy(hosts, d.hosts)
	return Status{Hosts: hosts, FetchedAt: d.fetchedAt, Err: d.lastErr}
}

func (d *Discoverer) setError(err error) {
	d.mu.Lock()
	d.lastErr = err
	d.mu.Unlock()
}

func (d *Discoverer) logFailure(err error) {
	log.Printf("hub: keeping the previous service list: %v", err)
}

func (d *Discoverer) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return nil, fmt.Errorf("hub: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("hub: fetch %s: %w", d.url, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hub: %s answered %d", d.url, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("hub: read %s: %w", d.url, err)
	}
	return raw, nil
}

func (d *Discoverer) load() {
	if d.cachePath == "" {
		return
	}
	raw, err := os.ReadFile(d.cachePath)
	if err != nil {
		return
	}
	hosts, err := parseHosts(raw)
	if err != nil {
		log.Printf("hub: ignoring unreadable cache %s", d.cachePath)
		return
	}
	fetchedAt := d.now()
	if info, err := os.Stat(d.cachePath); err == nil {
		fetchedAt = info.ModTime()
	}
	d.mu.Lock()
	d.hosts = hosts
	d.fetchedAt = fetchedAt
	d.mu.Unlock()
}

func (d *Discoverer) writeCache(raw []byte) {
	if d.cachePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(d.cachePath), 0o755); err != nil {
		log.Printf("hub: cannot create cache directory: %v", err)
		return
	}
	if err := os.WriteFile(d.cachePath, raw, 0o600); err != nil {
		log.Printf("hub: cannot write cache %s: %v", d.cachePath, err)
	}
}

// hostPattern accepts a bare hostname: no scheme, port, path or wildcard.
var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// ValidHost reports whether the string is a bare lowercase hostname. An IP
// literal is rejected on purpose: the hub opens names, and a probe endpoint that
// dialled addresses would be an SSRF helper for any household member.
func ValidHost(host string) bool {
	if host == "" || len(host) > 253 || strings.Contains(host, "..") {
		return false
	}
	// A single label is not a site: the hub opens names like music.home, and a
	// bare "caddy" would resolve through the container's search domains.
	if !strings.Contains(host, ".") {
		return false
	}
	if net.ParseIP(host) != nil {
		return false
	}
	return hostPattern.MatchString(host)
}

// NormalizeHosts keeps the valid bare hostnames — trimmed, lowercased,
// deduped, in request order — and drops everything else. limit <= 0 means no
// cap. It is the lenient twin of parseHosts: a probe round is a list to draw,
// so one bad entry must not discard the rest.
func NormalizeHosts(hosts []string, limit int) []string {
	seen := make(map[string]struct{}, len(hosts))
	out := make([]string, 0, len(hosts))
	for _, entry := range hosts {
		host := strings.ToLower(strings.TrimSpace(entry))
		if !ValidHost(host) {
			continue
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

// parseHosts reads a JSON array of hostnames, normalises, sorts and dedupes
// them. Anything else is an error, so a mangled export never half-populates the
// drawer.
func parseHosts(raw []byte) ([]string, error) {
	var entries []string
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("hub: services list must be a JSON array of hostnames: %w", err)
	}
	seen := make(map[string]struct{}, len(entries))
	hosts := make([]string, 0, len(entries))
	for _, entry := range entries {
		host := strings.ToLower(strings.TrimSpace(entry))
		if host == "" {
			continue
		}
		if !ValidHost(host) {
			return nil, fmt.Errorf("hub: %q is not a bare hostname", entry)
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	if len(hosts) > maxHosts {
		hosts = hosts[:maxHosts]
	}
	return hosts, nil
}
