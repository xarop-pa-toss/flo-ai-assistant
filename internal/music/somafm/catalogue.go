// Package somafm turns SomaFM's public channel catalogue into Flo music
// sources, a small intent matcher, and a now-playing lookup. The catalogue is
// embedded so startup never waits on the network: a snapshot is served at once
// and refreshed in the background, with the last successful fetch cached next
// to the SQLite file.
package somafm

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

const (
	// ChannelsURL is the live catalogue.
	ChannelsURL = "https://somafm.com/channels.json"
	// SongsURLTemplate resolves one channel's recently played tracks.
	SongsURLTemplate = "https://somafm.com/songs/%s.json"

	// BrowserUserAgent is REQUIRED for compatibility: SomaFM's ice servers
	// (and the JSON endpoints) reject requests without a browser-like
	// User-Agent with 403. Verified with curl: no UA -> 403, this UA -> 206
	// audio/mpeg for ice5/ice6. Keep it in one place so every outbound call
	// uses the same value.
	BrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	// fetchTimeout bounds one catalogue refresh.
	fetchTimeout = 15 * time.Second
	// probeTimeout bounds the ice-host election.
	probeTimeout = 5 * time.Second
	// cacheFileName lives beside the SQLite file, never on a second volume.
	cacheFileName = "somafm-channels.cache.json"
)

// formatSuffix maps a configured format to SomaFM's stream suffix. Every
// channel serves mp3/aac/aac-32 at 128/64/32 kbps; aac-64 lacks one channel
// (see channelOverrides).
var formatSuffix = map[string]string{
	"mp3":    "128-mp3",
	"aac":    "128-aac",
	"aac-64": "64-aac",
	"aac-32": "32-aac",
}

// channelOverrides bakes the verified exceptions to formatSuffix. Verified
// with curl -A (Chrome UA, Range 0-1023, HTTP 206): reggae-64-aac returns 404,
// so aac-64 falls back to the 128 kbps AAC stream. Every other channel id and
// format returns 206.
var channelOverrides = map[string]map[string]string{
	"reggae": {"aac-64": "128-aac"},
}

// channelIDPattern matches a SomaFM channel id.
var channelIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

//go:embed somafm_snapshot.json
var snapshotJSON []byte

// Channel is one SomaFM station as it appears in channels.json.
type Channel struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Genre       string `json:"genre"`
	Description string `json:"description"`
	Listeners   string `json:"listeners"`
}

type channelFile struct {
	Channels []Channel `json:"channels"`
}

// Config configures a Catalogue. Zero values fall back to the documented
// defaults, so New(Config{}) is a usable, enabled catalogue.
type Config struct {
	Enabled      bool
	Format       string
	Host         string
	FallbackHost string
	Refresh      time.Duration
	// CachePath is the last-good catalogue cache. Empty disables caching.
	CachePath string
	// Client is the HTTP client for refreshes; nil uses a default one. The
	// per-fetch context carries the timeout.
	Client *http.Client
	// Fetch overrides the network fetch. Tests always set it; production
	// leaves it nil. When set, host probing is also skipped so tests never
	// touch the network.
	Fetch func(context.Context) ([]byte, error)
	// ProbeHost overrides the ice-host reachability probe.
	ProbeHost func(context.Context, string) bool
	// SongsFetch overrides the now-playing fetch. Tests set it; production
	// leaves it nil and uses SongsURLTemplate.
	SongsFetch func(context.Context, string) ([]byte, error)
}

// Catalogue is the current channel set plus the sources derived from it. It is
// safe for concurrent use; readers never block on a refresh.
type Catalogue struct {
	cfg Config

	mu       sync.RWMutex
	channels []Channel
	index    []indexedChannel
	sources  []config.MusicSource
	host     string

	failureOnce sync.Once

	nowMu    sync.Mutex
	nowCache map[string]nowEntry
}

// New loads the embedded snapshot (or the cache, when present) and returns a
// ready catalogue. It never performs network I/O.
func New(cfg Config) *Catalogue {
	c := &Catalogue{cfg: normalizeConfig(cfg), host: normalizeConfig(cfg).Host}
	c.load()
	return c
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.Format) == "" {
		cfg.Format = "mp3"
	}
	if _, ok := formatSuffix[cfg.Format]; !ok {
		cfg.Format = "mp3"
	}
	if strings.TrimSpace(cfg.Host) == "" {
		cfg.Host = "ice5.somafm.com"
	}
	if strings.TrimSpace(cfg.FallbackHost) == "" {
		cfg.FallbackHost = "ice6.somafm.com"
	}
	if cfg.Refresh == 0 {
		cfg.Refresh = config.DefaultSomaFMRefresh
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	return cfg
}

// CachePath derives the cache location from the SQLite path. An in-memory
// database has no cache directory, so caching is disabled.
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

func (c *Catalogue) load() {
	if raw, err := os.ReadFile(c.cfg.CachePath); err == nil {
		if channels, err := parseChannels(raw); err == nil {
			c.setChannels(channels)
			return
		}
		log.Printf("somafm: ignoring unreadable cache %s", c.cfg.CachePath)
	}
	channels, err := parseChannels(snapshotJSON)
	if err != nil {
		// The embedded snapshot is a build-time constant; this can only fire
		// after a bad edit, and an empty catalogue still lets Flo start.
		log.Printf("somafm: embedded snapshot is invalid: %v", err)
		return
	}
	c.setChannels(channels)
}

// Start launches the background refresh loop. The first refresh runs
// immediately, then every cfg.Refresh until ctx is canceled; a zero interval
// disables the repeating refresh but still does the startup one.
func (c *Catalogue) Start(ctx context.Context) {
	if c == nil || !c.cfg.Enabled {
		return
	}
	go func() {
		if err := c.Refresh(ctx); err != nil {
			c.logFailure(err)
		}
		if c.cfg.Refresh <= 0 {
			return
		}
		ticker := time.NewTicker(c.cfg.Refresh)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.Refresh(ctx); err != nil {
					c.logFailure(err)
				}
			}
		}
	}()
}

// logFailure logs only the first refresh failure; a flaky network must not
// fill the household logs every twelve hours.
func (c *Catalogue) logFailure(err error) {
	c.failureOnce.Do(func() {
		log.Printf("somafm: catalogue refresh failed, keeping the previous data: %v", err)
	})
}

// Refresh fetches the live catalogue, replaces the in-memory set, and writes
// the cache. On any failure the previous data stays in place.
func (c *Catalogue) Refresh(ctx context.Context) error {
	if c == nil || !c.cfg.Enabled {
		return nil
	}
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	var (
		raw []byte
		err error
	)
	if c.cfg.Fetch != nil {
		raw, err = c.cfg.Fetch(fetchCtx)
	} else {
		raw, err = c.fetch(fetchCtx)
	}
	if err != nil {
		return err
	}
	channels, err := parseChannels(raw)
	if err != nil {
		return err
	}
	c.setChannels(channels)
	if c.cfg.Fetch == nil || c.cfg.ProbeHost != nil {
		c.electHost(fetchCtx)
	}
	c.writeCache(raw)
	return nil
}

func (c *Catalogue) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ChannelsURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", BrowserUserAgent)
	resp, err := c.cfg.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch somafm catalogue: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch somafm catalogue: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read somafm catalogue: %w", err)
	}
	return body, nil
}

func (c *Catalogue) writeCache(raw []byte) {
	if c.cfg.CachePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.cfg.CachePath), 0o755); err != nil {
		log.Printf("somafm: could not create cache directory: %v", err)
		return
	}
	tmp := c.cfg.CachePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		log.Printf("somafm: could not write cache: %v", err)
		return
	}
	if err := os.Rename(tmp, c.cfg.CachePath); err != nil {
		log.Printf("somafm: could not replace cache: %v", err)
	}
}

// electHost keeps the configured ice host unless a one-byte Range probe shows
// it unreachable, in which case the fallback host is used. Both failing leaves
// the primary configured host in place; playback errors stay browser-side.
func (c *Catalogue) electHost(ctx context.Context) {
	probe := c.cfg.ProbeHost
	if probe == nil {
		probe = probeIceHost(c.cfg.Client)
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if probe(probeCtx, c.cfg.Host) {
		c.setHost(c.cfg.Host)
		return
	}
	if probe(probeCtx, c.cfg.FallbackHost) {
		c.setHost(c.cfg.FallbackHost)
		return
	}
	c.setHost(c.cfg.Host)
}

func probeIceHost(client *http.Client) func(context.Context, string) bool {
	return func(ctx context.Context, host string) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/groovesalad-128-mp3", nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", BrowserUserAgent)
		req.Header.Set("Range", "bytes=0-1")
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent
	}
}

// parseChannels validates the catalogue shape. Malformed entries and duplicate
// ids reject the whole payload so a broken refresh cannot half-replace the
// channel set.
func parseChannels(raw []byte) ([]Channel, error) {
	var file channelFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("decode somafm catalogue: %w", err)
	}
	if len(file.Channels) == 0 {
		return nil, errors.New("somafm catalogue has no channels")
	}
	seen := make(map[string]struct{}, len(file.Channels))
	out := make([]Channel, 0, len(file.Channels))
	for i, channel := range file.Channels {
		channel.ID = strings.TrimSpace(channel.ID)
		channel.Title = strings.TrimSpace(channel.Title)
		channel.Genre = strings.TrimSpace(channel.Genre)
		channel.Description = strings.TrimSpace(channel.Description)
		channel.Listeners = strings.TrimSpace(channel.Listeners)
		if !channelIDPattern.MatchString(channel.ID) {
			return nil, fmt.Errorf("somafm catalogue[%d] has invalid id %q", i, channel.ID)
		}
		if channel.Title == "" {
			return nil, fmt.Errorf("somafm catalogue[%d] (%s) has no title", i, channel.ID)
		}
		if _, duplicate := seen[channel.ID]; duplicate {
			return nil, fmt.Errorf("somafm catalogue has duplicate id %q", channel.ID)
		}
		seen[channel.ID] = struct{}{}
		out = append(out, channel)
	}
	// A stable id order makes every derived list reproducible.
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (c *Catalogue) setChannels(channels []Channel) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.channels = channels
	c.index = buildIndex(channels)
	c.sources = c.buildSources(channels)
}

func (c *Catalogue) setHost(host string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.host == host {
		return
	}
	c.host = host
	c.sources = c.buildSources(c.channels)
}

func (c *Catalogue) buildSources(channels []Channel) []config.MusicSource {
	if !c.cfg.Enabled {
		return nil
	}
	host := c.host
	if host == "" {
		host = c.cfg.Host
	}
	sources := make([]config.MusicSource, 0, len(channels))
	for _, channel := range channels {
		sources = append(sources, config.MusicSource{
			ID:    SourceID(channel.ID),
			Label: channel.Title + " — SomaFM",
			URL:   StreamURL(host, channel.ID, c.cfg.Format),
		})
	}
	return sources
}

// SourceID is the config-valid source id for a SomaFM channel.
func SourceID(channelID string) string { return "somafm-" + channelID }

// ChannelID strips the somafm- prefix; an unprefixed id is returned unchanged.
func ChannelID(sourceID string) string {
	return strings.TrimPrefix(strings.TrimSpace(sourceID), "somafm-")
}

// StreamURL builds one ice URL. host is a bare hostname, format one of
// mp3|aac|aac-64|aac-32 (unknown formats fall back to mp3), and the verified
// per-channel override table applies last.
func StreamURL(host, channelID, format string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "ice5.somafm.com"
	}
	suffix, ok := formatSuffix[format]
	if !ok {
		suffix = formatSuffix["mp3"]
	}
	if override, ok := channelOverrides[channelID][format]; ok {
		suffix = override
	}
	return "https://" + host + "/" + channelID + "-" + suffix
}

// Len reports how many channels are loaded.
func (c *Catalogue) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.channels)
}

// Channels returns a copy of the current channel set in id order.
func (c *Catalogue) Channels() []Channel {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Channel, len(c.channels))
	copy(out, c.channels)
	return out
}

// Sources returns the derived music sources in id order.
func (c *Catalogue) Sources() []config.MusicSource {
	if c == nil {
		return nil
	}
	if !c.cfg.Enabled {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]config.MusicSource, len(c.sources))
	copy(out, c.sources)
	return out
}

// Enabled reports whether SomaFM is configured on. A disabled catalogue loads
// its cache but must never answer lookups or fetch upstream: the operator
// turned the integration off, not just the startup log line.
func (c *Catalogue) Enabled() bool {
	if c == nil {
		return false
	}
	return c.cfg.Enabled
}

// Source resolves a source id (somafm-<channel>) to its configured source.
func (c *Catalogue) Source(sourceID string) (config.MusicSource, bool) {
	if c == nil || !c.cfg.Enabled {
		return config.MusicSource{}, false
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(sourceID)), "somafm-") {
		return config.MusicSource{}, false
	}
	channelID := ChannelID(sourceID)
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, source := range c.sources {
		if source.ID == SourceID(channelID) {
			return source, true
		}
	}
	return config.MusicSource{}, false
}

// Channel resolves a channel id, with or without the somafm- prefix.
func (c *Catalogue) Channel(id string) (Channel, bool) {
	channelID := ChannelID(id)
	if c == nil || !c.cfg.Enabled || channelID == "" {
		return Channel{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, channel := range c.channels {
		if channel.ID == channelID {
			return channel, true
		}
	}
	return Channel{}, false
}
