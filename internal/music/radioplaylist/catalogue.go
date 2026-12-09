// Package radioplaylist turns radio-browser.info's Portuguese station
// catalogue into Flo music sources. The visible list is an operator-curated
// allowlist, never the whole country: each allowlisted display name is matched
// case- and accent-insensitively against the catalogue, and stations missing
// from the catalogue are simply absent. Startup serves the last-good cache at
// once and refreshes in the background, so a slow or offline uplink never
// delays the listener.
package radioplaylist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

const (
	// DefaultURL lists Portuguese stations ordered by popularity. It is
	// keyless; radio-browser asks only for a descriptive User-Agent.
	DefaultURL = "https://de1.api.radio-browser.info/json/stations/search?countrycode=PT&hidebroken=true&order=clickcount&reverse=true"

	// SourcePrefix namespaces every catalogue source id.
	SourcePrefix = "radio-pt-"
	// cacheFileName lives beside the SQLite file, never on a second volume.
	cacheFileName = "radio-pt-stations.cache.json"

	// fetchTimeout bounds one catalogue refresh.
	fetchTimeout = 15 * time.Second
	// userAgent identifies Flo to radio-browser; the service blocks empty UAs.
	userAgent = "flo-ai-assistant/1.0 (+https://github.com/xarop-pa-toss/flo-ai-assistant)"
	// defaultRefresh matches the SomaFM cadence.
	defaultRefresh = 12 * time.Hour
)

// station is one catalogue row, reduced to the fields Flo uses.
type station struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	ResolvedURL string `json:"url_resolved"`
}

// Config configures a Catalogue. Zero values fall back to the documented
// defaults so New(Config{Stations: ...}) is usable.
type Config struct {
	Enabled bool
	// URL is the radio-browser search endpoint.
	URL string
	// Stations is the curated allowlist in display order.
	Stations []string
	Refresh  time.Duration
	// AllowHTTP mirrors FLO_MUSIC_ALLOW_HTTP: a plain-http stream is skipped
	// unless the operator opted in.
	AllowHTTP bool
	// CachePath is the last-good catalogue cache. Empty disables caching.
	CachePath string
	// Client is the HTTP client for refreshes; nil uses a default one.
	Client *http.Client
	// Fetch overrides the network fetch. Tests set it; production leaves it
	// nil.
	Fetch func(context.Context) ([]byte, error)
}

// Catalogue is the current selected station set. It is safe for concurrent
// use; readers never block on a refresh.
type Catalogue struct {
	cfg Config

	mu      sync.RWMutex
	sources []config.MusicSource

	failureOnce sync.Once
}

// New loads the last-good cache (when present) and returns a ready catalogue.
// It never performs network I/O.
func New(cfg Config) *Catalogue {
	c := &Catalogue{cfg: normalizeConfig(cfg)}
	c.load()
	return c
}

func normalizeConfig(cfg Config) Config {
	if strings.TrimSpace(cfg.URL) == "" {
		cfg.URL = DefaultURL
	}
	if cfg.Refresh == 0 {
		cfg.Refresh = defaultRefresh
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
	if c.cfg.CachePath == "" {
		return
	}
	raw, err := os.ReadFile(c.cfg.CachePath)
	if err != nil {
		return
	}
	stations, err := parseCatalogue(raw)
	if err != nil {
		log.Printf("radioplaylist: ignoring unreadable cache %s", c.cfg.CachePath)
		return
	}
	c.setSources(selectStations(stations, c.cfg.Stations, c.cfg.AllowHTTP))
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

// logFailure logs only the first refresh failure; a flaky uplink must not fill
// the household logs every twelve hours.
func (c *Catalogue) logFailure(err error) {
	c.failureOnce.Do(func() {
		log.Printf("radioplaylist: catalogue refresh failed, keeping the previous data: %v", err)
	})
}

// Refresh fetches the live catalogue, reselects the allowlist, and writes the
// cache. On any failure the previous data stays in place.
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
	stations, err := parseCatalogue(raw)
	if err != nil {
		return err
	}
	if len(stations) == 0 {
		// An empty upstream body is a broken response, not an operator choice:
		// keep the previous snapshot instead of wiping the household's radio.
		return errors.New("radio-browser catalogue has no stations")
	}
	c.setSources(selectStations(stations, c.cfg.Stations, c.cfg.AllowHTTP))
	c.writeCache(raw)
	return nil
}

func (c *Catalogue) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.cfg.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch radio-browser catalogue: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch radio-browser catalogue: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read radio-browser catalogue: %w", err)
	}
	return body, nil
}

func (c *Catalogue) writeCache(raw []byte) {
	if c.cfg.CachePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.cfg.CachePath), 0o755); err != nil {
		log.Printf("radioplaylist: could not create cache directory: %v", err)
		return
	}
	tmp := c.cfg.CachePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		log.Printf("radioplaylist: could not write cache: %v", err)
		return
	}
	if err := os.Rename(tmp, c.cfg.CachePath); err != nil {
		log.Printf("radioplaylist: could not replace cache: %v", err)
	}
}

// parseCatalogue validates the radio-browser array shape. Unknown fields are
// ignored so a catalogue addition cannot break the refresh.
func parseCatalogue(raw []byte) ([]station, error) {
	var stations []station
	if err := json.Unmarshal(raw, &stations); err != nil {
		return nil, fmt.Errorf("decode radio-browser catalogue: %w", err)
	}
	for i := range stations {
		stations[i].Name = strings.TrimSpace(stations[i].Name)
		stations[i].URL = strings.TrimSpace(stations[i].URL)
		stations[i].ResolvedURL = strings.TrimSpace(stations[i].ResolvedURL)
	}
	return stations, nil
}

// stationAliases maps a folded allowlist name to the catalogue names that
// legitimately mean the same station, best first. The catalogue is community
// built, so the same station appears as " M80 Rádio – 60s", "M80 Rádio" and
// "M80"; exact string equality would find almost none of them.
var stationAliases = map[string][]string{
	"antena 3":    {"antena 3"},
	"m80":         {"m80", "m80 radio"},
	"radio radar": {"radio radar", "radar"},
	"antena 1":    {"antena 1", "a1"},
	"renascenca":  {"renascenca", "radio renascenca"},
	"mega hits":   {"mega hits", "megahits"},
}

// excludedStations are the broadcasters the household does not want, even if
// someone pins them in the allowlist. The operator asked for Portuguese radio
// without Rádio Comercial and RFM.
var excludedStations = []string{"comercial", "radio comercial", "rfm"}

// isExcludedStation reports whether a catalogue name is a denylisted station or
// one of its channel variants ("Comercial 80s", "RFM Dance").
func isExcludedStation(name string) bool {
	full := Fold(name)
	base := baseStationName(name)
	for _, excluded := range excludedStations {
		if full == excluded || base == excluded {
			return true
		}
		if strings.HasPrefix(full, excluded+" ") || strings.HasPrefix(base, excluded+" ") {
			return true
		}
	}
	return false
}

// variantSeparators end the station's own name and start a channel variant
// ("M80 Rádio – 60s", "Antena 1 - Main", "Antena 1 (Portugal)").
var variantSeparators = []string{" – ", " — ", " - ", " | ", "(", "["}

// baseStationName drops a trailing variant suffix: " M80 Rádio – 60s" becomes
// "m80 radio", "Antena 1 - Main" becomes "antena 1".
func baseStationName(name string) string {
	base := Fold(name)
	for _, sep := range variantSeparators {
		if index := strings.Index(base, Fold(sep)); index > 0 {
			base = base[:index]
		}
	}
	return strings.TrimSpace(base)
}

// matchScore rates how well one catalogue name answers an allowlist entry.
// A primary alias that equals the whole name beats one that only equals the
// base, so the plain "M80" wins over "M80 Rádio – 60s".
func matchScore(catalogueName string, targets []string) int {
	if isExcludedStation(catalogueName) {
		return 0
	}
	full := Fold(catalogueName)
	base := baseStationName(catalogueName)
	best := 0
	for index, target := range targets {
		weight := len(targets) - index
		switch {
		case full == target:
			best = max(best, 2*weight)
		case base == target:
			best = max(best, 2*weight-1)
		}
	}
	return best
}

// aliasesFor returns the candidate names for one allowlist entry, primary
// first: the configured display name, then the curated aliases for it.
func aliasesFor(display string) []string {
	primary := Fold(display)
	targets := []string{primary}
	for _, alias := range stationAliases[primary] {
		if alias != primary {
			targets = append(targets, alias)
		}
	}
	return targets
}

// selectStations resolves the allowlist against the catalogue in allowlist
// order. A name with no usable match is skipped, never an error. The best
// scoring row with a usable stream wins, and an equal score keeps the earlier
// row, so the upstream popularity order decides which mirror is used.
func selectStations(catalogue []station, allowlist []string, allowHTTP bool) []config.MusicSource {
	sources, skipped := selectStationsWithSkipped(catalogue, allowlist, allowHTTP)
	if len(skipped) > 0 {
		log.Printf("radioplaylist: %s only offer plain http streams; set FLO_MUSIC_ALLOW_HTTP=true to include them",
			strings.Join(skipped, ", "))
	}
	return sources
}

// selectStationsWithSkipped is selectStations plus the names whose best
// catalogue match was dropped for being a plain-http stream. The caller logs
// them once per refresh so an absent station is explainable rather than a
// mystery.
func selectStationsWithSkipped(catalogue []station, allowlist []string, allowHTTP bool) ([]config.MusicSource, []string) {
	out := make([]config.MusicSource, 0, len(allowlist))
	skipped := make([]string, 0)
	seen := make(map[string]struct{}, len(allowlist))
	for _, display := range allowlist {
		name := strings.TrimSpace(display)
		if name == "" {
			continue
		}
		id := SourceID(name)
		if id == SourcePrefix {
			// A name made only of punctuation has no usable slug.
			continue
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		targets := aliasesFor(name)
		bestAny, bestStreamScore := 0, 0
		var bestStream string
		for _, entry := range catalogue {
			score := matchScore(entry.Name, targets)
			if score > bestAny {
				bestAny = score
			}
			if score == 0 || score <= bestStreamScore {
				continue
			}
			stream, ok := usableStreamURL(entry.ResolvedURL, entry.URL, allowHTTP)
			if !ok {
				continue
			}
			bestStreamScore, bestStream = score, stream
		}
		if bestStreamScore == 0 {
			// Matched the name but no playable stream under the current policy.
			if bestAny > 0 {
				skipped = append(skipped, name)
			}
			continue
		}
		out = append(out, config.MusicSource{ID: id, Label: name, URL: bestStream})
		seen[id] = struct{}{}
	}
	return out, skipped
}

// usableStreamURL picks url_resolved then url, rejecting anything that is not
// an absolute http(s) URL. Plain http is skipped without the explicit opt-in.
func usableStreamURL(resolved, raw string, allowHTTP bool) (string, bool) {
	for _, candidate := range []string{resolved, raw} {
		parsed, err := url.Parse(strings.TrimSpace(candidate))
		if err != nil || parsed.Host == "" {
			continue
		}
		switch parsed.Scheme {
		case "https":
			return parsed.String(), true
		case "http":
			if allowHTTP {
				return parsed.String(), true
			}
		}
	}
	return "", false
}

func (c *Catalogue) setSources(sources []config.MusicSource) {
	c.mu.Lock()
	c.sources = sources
	c.mu.Unlock()
}

// Sources returns the selected sources in allowlist order.
func (c *Catalogue) Sources() []config.MusicSource {
	if c == nil || !c.cfg.Enabled {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]config.MusicSource, len(c.sources))
	copy(out, c.sources)
	return out
}

// Len reports how many allowlisted stations are currently resolved.
func (c *Catalogue) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.sources)
}

// Enabled reports whether the catalogue is configured on.
func (c *Catalogue) Enabled() bool {
	if c == nil {
		return false
	}
	return c.cfg.Enabled
}

// Source resolves a source id (radio-pt-<slug>) to its configured source.
func (c *Catalogue) Source(sourceID string) (config.MusicSource, bool) {
	if c == nil || !c.cfg.Enabled {
		return config.MusicSource{}, false
	}
	id := strings.TrimSpace(sourceID)
	if !strings.HasPrefix(strings.ToLower(id), SourcePrefix) {
		return config.MusicSource{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, source := range c.sources {
		if strings.EqualFold(source.ID, id) {
			return source, true
		}
	}
	return config.MusicSource{}, false
}

// SourceID is the config-valid source id for a station display name.
func SourceID(name string) string { return SourcePrefix + Slug(name) }

// Slug lowercases, strips accents, and collapses every non-alphanumeric run to
// one dash: "Rádio Radar" becomes "radio-radar".
func Slug(name string) string {
	folded := Fold(name)
	var b strings.Builder
	dash := false
	for _, r := range folded {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// Fold lowercases and strips the Latin accents Portuguese station names use,
// so "RÁDIO RADAR" and "Radio Radar" compare equal.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
			return 'a'
		case 'ç', 'ć', 'č':
			return 'c'
		case 'é', 'è', 'ê', 'ë', 'ē', 'ė', 'ę', 'ě':
			return 'e'
		case 'í', 'ì', 'î', 'ï', 'ī', 'į', 'ı':
			return 'i'
		case 'ñ', 'ń', 'ň':
			return 'n'
		case 'ó', 'ò', 'ô', 'õ', 'ö', 'ø', 'ō', 'ő':
			return 'o'
		case 'ú', 'ù', 'û', 'ü', 'ū', 'ų':
			return 'u'
		case 'ý', 'ÿ':
			return 'y'
		case 'š', 'ś':
			return 's'
		case 'ž', 'ź', 'ż':
			return 'z'
		case 'ğ':
			return 'g'
		case 'ł':
			return 'l'
		}
		return r
	}, s)
}
