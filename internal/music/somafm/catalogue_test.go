package somafm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedSnapshotHasFiftyOneChannels(t *testing.T) {
	channels, err := parseChannels(snapshotJSON)
	if err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	if len(channels) != 51 {
		t.Fatalf("snapshot has %d channels, want 51", len(channels))
	}
	for i := 1; i < len(channels); i++ {
		if channels[i-1].ID >= channels[i].ID {
			t.Fatalf("channels are not sorted: %s then %s", channels[i-1].ID, channels[i].ID)
		}
	}
}

func TestStreamURLPerFormatAndOverride(t *testing.T) {
	cases := []struct {
		host, id, format, want string
	}{
		{"ice5.somafm.com", "groovesalad", "mp3", "https://ice5.somafm.com/groovesalad-128-mp3"},
		{"ice5.somafm.com", "groovesalad", "aac", "https://ice5.somafm.com/groovesalad-128-aac"},
		{"ice5.somafm.com", "groovesalad", "aac-64", "https://ice5.somafm.com/groovesalad-64-aac"},
		{"ice5.somafm.com", "groovesalad", "aac-32", "https://ice5.somafm.com/groovesalad-32-aac"},
		{"ice6.somafm.com", "sonicuniverse", "mp3", "https://ice6.somafm.com/sonicuniverse-128-mp3"},
		{"ice5.somafm.com", "reggae", "aac-64", "https://ice5.somafm.com/reggae-128-aac"},
		{"ice5.somafm.com", "groovesalad", "bogus", "https://ice5.somafm.com/groovesalad-128-mp3"},
		{"", "groovesalad", "mp3", "https://ice5.somafm.com/groovesalad-128-mp3"},
	}
	for _, tc := range cases {
		if got := StreamURL(tc.host, tc.id, tc.format); got != tc.want {
			t.Errorf("StreamURL(%q,%q,%q) = %q, want %q", tc.host, tc.id, tc.format, got, tc.want)
		}
	}
}

func TestSourcesUseSomaFMIDsAndLabels(t *testing.T) {
	c := New(Config{Enabled: true, Format: "mp3", Host: "ice5.somafm.com"})
	sources := c.Sources()
	if len(sources) != 51 {
		t.Fatalf("sources = %d, want 51", len(sources))
	}
	source, ok := c.Source("somafm-groovesalad")
	if !ok {
		t.Fatal("somafm-groovesalad not found")
	}
	if source.Label != "Groove Salad — SomaFM" {
		t.Errorf("label = %q", source.Label)
	}
	if source.URL != "https://ice5.somafm.com/groovesalad-128-mp3" {
		t.Errorf("url = %q", source.URL)
	}
	if _, ok := c.Source("groovesalad"); ok {
		t.Error("unprefixed id must not resolve as a source")
	}
}

func TestDisabledCatalogueHasNoSources(t *testing.T) {
	c := New(Config{Enabled: false})
	if got := len(c.Sources()); got != 0 {
		t.Fatalf("sources = %d, want 0", got)
	}
}

func TestRefreshFailureKeepsPreviousData(t *testing.T) {
	c := New(Config{
		Enabled: true,
		Fetch: func(context.Context) ([]byte, error) {
			return nil, errors.New("network down")
		},
	})
	before := c.Sources()
	if err := c.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh returned nil, want the fetch error")
	}
	after := c.Sources()
	if len(after) != len(before) || len(after) != 51 {
		t.Fatalf("sources after failure = %d, want %d", len(after), len(before))
	}
	if after[0] != before[0] {
		t.Errorf("first source changed after failure: %+v -> %+v", before[0], after[0])
	}
}

func TestRefreshSuccessReplacesAndCaches(t *testing.T) {
	cache := filepath.Join(t.TempDir(), cacheFileName)
	payload := []byte(`{"channels":[{"id":"testsignal","title":"Test Signal","genre":"ambient|test","description":"A test channel.","listeners":"1"}]}`)
	c := New(Config{
		Enabled:   true,
		CachePath: cache,
		Fetch: func(context.Context) ([]byte, error) {
			return payload, nil
		},
	})
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if c.Len() != 1 {
		t.Fatalf("channels = %d, want 1", c.Len())
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	cached := New(Config{Enabled: true, CachePath: cache})
	if cached.Len() != 1 || cached.Channels()[0].ID != "testsignal" {
		t.Fatalf("cache not loaded: %+v", cached.Channels())
	}

	// A later failure keeps the refreshed set, not the snapshot.
	c.cfg.Fetch = func(context.Context) ([]byte, error) { return nil, errors.New("later failure") }
	if err := c.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh returned nil, want error")
	}
	if c.Len() != 1 {
		t.Fatalf("channels after later failure = %d, want 1", c.Len())
	}
}

func TestParseChannelsRejectsDuplicatesAndBadIDs(t *testing.T) {
	duplicate := []byte(`{"channels":[{"id":"a","title":"A"},{"id":"a","title":"A again"}]}`)
	if _, err := parseChannels(duplicate); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate err = %v", err)
	}
	bad := []byte(`{"channels":[{"id":"Bad ID","title":"Bad"}]}`)
	if _, err := parseChannels(bad); err == nil {
		t.Fatal("bad id accepted")
	}
}

func TestCachePathMovesWithTheDatabase(t *testing.T) {
	if got := CachePath("/data/flo.sqlite"); got != "/data/"+cacheFileName {
		t.Errorf("CachePath = %q", got)
	}
	if got := CachePath(""); got != "" {
		t.Errorf("CachePath(\"\") = %q, want empty", got)
	}
	if got := CachePath(":memory:"); got != "" {
		t.Errorf("CachePath(:memory:) = %q, want empty", got)
	}
}

func TestStartWithoutRefreshDoesNotBlock(t *testing.T) {
	c := New(Config{
		Enabled: true,
		Fetch:   func(context.Context) ([]byte, error) { return nil, errors.New("offline") },
		Refresh: 0,
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Start(ctx)
	if c.Len() != 51 {
		t.Fatalf("snapshot lost: %d", c.Len())
	}
}
