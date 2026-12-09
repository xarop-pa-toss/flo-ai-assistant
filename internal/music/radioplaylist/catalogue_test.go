package radioplaylist

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

// catalogueJSON builds the radio-browser array shape from display names.
func catalogueJSON(t *testing.T, names ...string) []byte {
	t.Helper()
	rows := make([]station, 0, len(names))
	for _, name := range names {
		rows = append(rows, station{
			Name:        name,
			URL:         "https://stream.example/" + Slug(name) + ".mp3",
			ResolvedURL: "https://stream.example/" + Slug(name) + ".mp3",
		})
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("marshal catalogue: %v", err)
	}
	return raw
}

func defaultAllowlist() []string {
	return []string{"Antena 3", "M80", "Rádio Radar", "Antena 1", "Renascença", "Mega Hits"}
}

func TestSlugShape(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"Antena 3", "antena-3"},
		{"Rádio Radar", "radio-radar"},
		{"RÁDIO RADAR", "radio-radar"},
		{"Renascença", "renascenca"},
		{"Mega Hits!", "mega-hits"},
		{"  M80  ", "m80"},
		{"---", ""},
	} {
		if got := Slug(tc.name); got != tc.want {
			t.Fatalf("Slug(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSourceIDShape(t *testing.T) {
	if got, want := SourceID("Rádio Radar"), "radio-pt-radio-radar"; got != want {
		t.Fatalf("SourceID = %q, want %q", got, want)
	}
	if got, want := SourceID("Antena 3"), "radio-pt-antena-3"; got != want {
		t.Fatalf("SourceID = %q, want %q", got, want)
	}
}

func TestSelectStationsMatchesCaseAndAccents(t *testing.T) {
	catalogue := []station{
		{Name: "ANTENA 3", ResolvedURL: "https://stream.example/antena3.mp3"},
		{Name: "Radio Radar", ResolvedURL: "https://stream.example/radar.mp3"},
	}
	sources := selectStations(catalogue, []string{"Antena 3", "Rádio Radar"}, false)
	if len(sources) != 2 {
		t.Fatalf("sources = %+v, want two matches", sources)
	}
	if sources[0].ID != "radio-pt-antena-3" || sources[0].Label != "Antena 3" {
		t.Fatalf("first source = %+v, want Antena 3 under its display name", sources[0])
	}
	if sources[1].ID != "radio-pt-radio-radar" || sources[1].URL != "https://stream.example/radar.mp3" {
		t.Fatalf("second source = %+v, want Rádio Radar", sources[1])
	}
}

func TestSelectStationsExcludesComercialAndRFM(t *testing.T) {
	catalogue := []station{
		{Name: "Rádio Comercial", ResolvedURL: "https://stream.example/comercial.mp3"},
		{Name: "RFM", ResolvedURL: "https://stream.example/rfm.mp3"},
		{Name: "M80", ResolvedURL: "https://stream.example/m80.mp3"},
		{Name: "Antena 1", ResolvedURL: "https://stream.example/antena1.mp3"},
	}
	sources := selectStations(catalogue, defaultAllowlist(), false)
	if len(sources) != 2 {
		t.Fatalf("sources = %+v, want only M80 and Antena 1", sources)
	}
	for _, source := range sources {
		if strings.Contains(source.ID, "comercial") || strings.Contains(source.ID, "rfm") {
			t.Fatalf("excluded station leaked into the allowlist: %+v", source)
		}
	}
	if sources[0].ID != "radio-pt-m80" || sources[1].ID != "radio-pt-antena-1" {
		t.Fatalf("allowlist order not preserved: %+v", sources)
	}
}

func TestSelectStationsEmptyCatalogue(t *testing.T) {
	if got := selectStations(nil, defaultAllowlist(), false); len(got) != 0 {
		t.Fatalf("sources = %+v, want none", got)
	}
	if got := selectStations(nil, nil, false); len(got) != 0 {
		t.Fatalf("sources = %+v, want none", got)
	}
}

func TestSelectStationsSkipsMissingAndPlainHTTP(t *testing.T) {
	catalogue := []station{
		{Name: "M80", URL: "http://stream.example/m80.mp3"},
		{Name: "Antena 3", ResolvedURL: "https://stream.example/antena3.mp3"},
	}
	sources := selectStations(catalogue, []string{"M80", "Renascença", "Antena 3"}, false)
	if len(sources) != 1 || sources[0].ID != "radio-pt-antena-3" {
		t.Fatalf("sources = %+v, want only the https Antena 3", sources)
	}
	sources = selectStations(catalogue, []string{"M80"}, true)
	if len(sources) != 1 || sources[0].URL != "http://stream.example/m80.mp3" {
		t.Fatalf("sources with AllowHTTP = %+v, want the plain-http M80", sources)
	}
}

func TestRefreshFailureKeepsPreviousSnapshot(t *testing.T) {
	raw := catalogueJSON(t, "Antena 3", "M80")
	fetchErr := false
	catalogue := New(Config{
		Enabled:   true,
		Stations:  defaultAllowlist(),
		CachePath: filepath.Join(t.TempDir(), "radio.json"),
		Fetch: func(context.Context) ([]byte, error) {
			if fetchErr {
				return nil, errors.New("upstream down")
			}
			return raw, nil
		},
	})
	if err := catalogue.Refresh(context.Background()); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	before := catalogue.Sources()
	if len(before) != 2 {
		t.Fatalf("sources after first refresh = %+v, want two", before)
	}
	fetchErr = true
	if err := catalogue.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh after upstream failure returned nil")
	}
	after := catalogue.Sources()
	if len(after) != 2 || after[0].ID != before[0].ID || after[1].ID != before[1].ID {
		t.Fatalf("sources after failed refresh = %+v, want the previous snapshot", after)
	}
}

func TestRefreshEmptyCatalogueKeepsPrevious(t *testing.T) {
	raw := catalogueJSON(t, "Antena 3")
	empty := false
	catalogue := New(Config{
		Enabled:  true,
		Stations: defaultAllowlist(),
		Fetch: func(context.Context) ([]byte, error) {
			if empty {
				return []byte("[]"), nil
			}
			return raw, nil
		},
	})
	if err := catalogue.Refresh(context.Background()); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	empty = true
	if err := catalogue.Refresh(context.Background()); err == nil {
		t.Fatal("empty catalogue refresh returned nil")
	}
	if got := catalogue.Len(); got != 1 {
		t.Fatalf("Len after empty refresh = %d, want the previous 1", got)
	}
}

func TestCacheIsServedBeforeAnyRefresh(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "radio-pt.json")
	if err := os.WriteFile(cachePath, catalogueJSON(t, "Antena 3", "M80"), 0o644); err != nil {
		t.Fatalf("write cache: %v", err)
	}
	fetched := false
	catalogue := New(Config{
		Enabled:   true,
		Stations:  defaultAllowlist(),
		CachePath: cachePath,
		Fetch: func(context.Context) ([]byte, error) {
			fetched = true
			return catalogueJSON(t, "Antena 1"), nil
		},
	})
	if fetched {
		t.Fatal("New performed network I/O")
	}
	if got := catalogue.Sources(); len(got) != 2 || got[0].ID != "radio-pt-antena-3" {
		t.Fatalf("cached sources = %+v, want Antena 3 and M80", got)
	}
}

func TestSourcesFollowConfiguredAllowlist(t *testing.T) {
	catalogue := New(Config{
		Enabled:  true,
		Stations: []string{"Rádio Radar"},
		Fetch: func(context.Context) ([]byte, error) {
			return catalogueJSON(t, "Antena 3", "Rádio Comercial", "Rádio Radar", "RFM"), nil
		},
	})
	if err := catalogue.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	sources := catalogue.Sources()
	if len(sources) != 1 || sources[0].ID != "radio-pt-radio-radar" {
		t.Fatalf("sources = %+v, want only Rádio Radar", sources)
	}
}

func TestDisabledCatalogueServesNothing(t *testing.T) {
	catalogue := New(Config{
		Enabled:  false,
		Stations: []string{"Antena 3"},
		Fetch: func(context.Context) ([]byte, error) {
			return catalogueJSON(t, "Antena 3"), nil
		},
	})
	if err := catalogue.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := catalogue.Sources(); len(got) != 0 {
		t.Fatalf("sources = %+v, want none when disabled", got)
	}
}

func TestSourcesUseDefaults(t *testing.T) {
	cfg := normalizeConfig(Config{})
	if cfg.URL != DefaultURL || cfg.Refresh != defaultRefresh || cfg.Client == nil {
		t.Fatalf("normalized config = %+v, want defaults", cfg)
	}
	if got, want := CachePath("/data/flo.sqlite"), "/data/"+cacheFileName; got != want {
		t.Fatalf("CachePath = %q, want %q", got, want)
	}
	if got := CachePath(":memory:"); got != "" {
		t.Fatalf("CachePath(:memory:) = %q, want empty", got)
	}
}

func TestDefaultStationsAreCurated(t *testing.T) {
	got := config.DefaultRadioPTStations
	for _, want := range []string{"Antena 3", "M80", "Rádio Radar", "Antena 1", "Renascença", "Mega Hits"} {
		if !strings.Contains(got, want) {
			t.Fatalf("DefaultRadioPTStations = %q, want %q", got, want)
		}
	}
	if strings.Contains(got, "Comercial") || strings.Contains(got, "RFM") {
		t.Fatalf("DefaultRadioPTStations = %q, must not contain Comercial or RFM", got)
	}
}

// The real catalogue is community built, so the same station arrives under a
// leading space, a dash variant and a bare acronym.
func TestSelectStationsMatchesMessyCatalogueNames(t *testing.T) {
	catalogue := []station{
		{Name: " M80 Rádio – 60s", ResolvedURL: "https://example.test/m80-60s"},
		{Name: "Antena 1 - Main", ResolvedURL: "https://example.test/a1-main"},
		{Name: "Antena 1 (Portugal)", ResolvedURL: "https://example.test/a1-pt"},
		{Name: "RÁDIO RADAR", ResolvedURL: "https://example.test/radar"},
		{Name: "Renascenca", ResolvedURL: "https://example.test/rr"},
		{Name: "Mega Hits", ResolvedURL: "https://example.test/mega"},
		{Name: "Antena 3", ResolvedURL: "https://example.test/a3"},
	}
	allowlist := []string{"Antena 3", "M80", "Rádio Radar", "Antena 1", "Renascença", "Mega Hits"}

	sources := selectStations(catalogue, allowlist, false)

	if len(sources) != len(allowlist) {
		t.Fatalf("sources = %+v, want one per allowlisted name", sources)
	}
	for _, source := range sources {
		if source.URL == "" {
			t.Fatalf("source %q has no stream", source.ID)
		}
	}
	// Antena 1 appears twice; the plain-then-variant ordering must not matter
	// as long as exactly one stream is chosen.
	if sources[3].ID != "radio-pt-antena-1" {
		t.Fatalf("sources[3] = %q, want radio-pt-antena-1", sources[3].ID)
	}
}

// A plain name beats its own dated variant.
func TestSelectStationsPrefersPlainNameOverVariant(t *testing.T) {
	catalogue := []station{
		{Name: " M80 Rádio – 60s", ResolvedURL: "https://example.test/m80-60s"},
		{Name: "M80", ResolvedURL: "https://example.test/m80"},
	}

	sources := selectStations(catalogue, []string{"M80"}, false)

	if len(sources) != 1 || sources[0].URL != "https://example.test/m80" {
		t.Fatalf("sources = %+v, want the plain M80 stream", sources)
	}
}

// The excluded broadcasters must stay out even when a variant would match.
func TestSelectStationsNeverMatchesExcludedBroadcasters(t *testing.T) {
	catalogue := []station{
		{Name: "Rádio Comercial", ResolvedURL: "https://example.test/rc"},
		{Name: "Comercial 80s", ResolvedURL: "https://example.test/rc80"},
		{Name: "RFM", ResolvedURL: "https://example.test/rfm"},
		{Name: "80's RFM", ResolvedURL: "https://example.test/rfm80"},
	}

	if sources := selectStations(catalogue, []string{"Rádio Comercial", "RFM"}, false); len(sources) != 0 {
		t.Fatalf("sources = %+v, want the excluded broadcasters absent", sources)
	}
}

// A station whose only streams are plain http is reported, not silently
// missing, so the operator can flip FLO_MUSIC_ALLOW_HTTP and get it back.
func TestSelectStationsReportsHttpOnlyMatches(t *testing.T) {
	catalogue := []station{
		{Name: "Radar", URL: "http://example.test/radar_aac"},
		{Name: "Antena 3", ResolvedURL: "https://example.test/a3"},
	}

	sources, skipped := selectStationsWithSkipped(catalogue, []string{"Rádio Radar", "Antena 3"}, false)

	if len(sources) != 1 || sources[0].ID != "radio-pt-antena-3" {
		t.Fatalf("sources = %+v, want only Antena 3", sources)
	}
	if len(skipped) != 1 || skipped[0] != "Rádio Radar" {
		t.Fatalf("skipped = %+v, want Rádio Radar reported", skipped)
	}

	sources, skipped = selectStationsWithSkipped(catalogue, []string{"Rádio Radar"}, true)
	if len(sources) != 1 || sources[0].URL != "http://example.test/radar_aac" {
		t.Fatalf("sources = %+v, want the http stream with the opt-in", sources)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %+v, want nothing skipped with the opt-in", skipped)
	}
}
