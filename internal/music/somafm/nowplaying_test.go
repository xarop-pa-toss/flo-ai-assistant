package somafm

import (
	"context"
	"errors"
	"testing"
)

const goldenSongs = `{"id":"sonicuniverse","songs":[
 {"title":"Story Time","artist":"Marilyn Mazur","album":"All The Birds","albumArt":"","date":"1796380995"},
 {"title":"Solar","artist":"Nils Frahm","album":"Spaces","albumArt":"","date":"1796380730"},
 {"title":"Blue in Green","artist":"Miles Davis","album":"Kind of Blue","albumArt":"","date":"1796380400"},
 {"title":"Nightfall","artist":"Deaf Center","album":"Pale Ravine","albumArt":"","date":"1796380100"},
 {"title":"Spiral","artist":"Pendulum","album":"","albumArt":"","date":"1796379800"},
 {"title":"Sixth","artist":"Hania Rani","album":"Esja","albumArt":"","date":"1796379500"},
 {"title":"Seventh","artist":"Eberhard Weber","album":"Colours","albumArt":"","date":"1796379200"}
]}`

func TestParseSongsNowAndRecent(t *testing.T) {
	playing, err := parseSongs([]byte(goldenSongs))
	if err != nil {
		t.Fatalf("parseSongs: %v", err)
	}
	if playing.Now.Title != "Story Time" || playing.Now.Artist != "Marilyn Mazur" || playing.Now.Album != "All The Birds" {
		t.Fatalf("now = %+v", playing.Now)
	}
	if len(playing.Recent) != 5 {
		t.Fatalf("recent = %d, want 5", len(playing.Recent))
	}
	if playing.Recent[0].Title != "Solar" || playing.Recent[4].Title != "Sixth" {
		t.Fatalf("recent order = %+v", playing.Recent)
	}
	if playing.Now.Date != "1796380995" {
		t.Fatalf("date = %q", playing.Now.Date)
	}
}

func TestParseSongsRejectsEmpty(t *testing.T) {
	if _, err := parseSongs([]byte(`{"id":"x","songs":[]}`)); err == nil {
		t.Fatal("empty feed accepted")
	}
	if _, err := parseSongs([]byte(`not json`)); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestNowPlayingUsesCacheAndTypedError(t *testing.T) {
	calls := 0
	c := New(Config{
		Enabled: true,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			calls++
			return []byte(goldenSongs), nil
		},
	})
	first, err := c.NowPlaying(context.Background(), "somafm-sonicuniverse")
	if err != nil {
		t.Fatalf("NowPlaying: %v", err)
	}
	if first.Channel != "sonicuniverse" || first.Now.Title != "Story Time" {
		t.Fatalf("payload = %+v", first)
	}
	if _, err := c.NowPlaying(context.Background(), "sonicuniverse"); err != nil {
		t.Fatalf("second NowPlaying: %v", err)
	}
	if calls != 1 {
		t.Fatalf("fetch calls = %d, want 1 (60s cache)", calls)
	}

	failing := New(Config{
		Enabled: true,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			return nil, errors.New("boom")
		},
	})
	if _, err := failing.NowPlaying(context.Background(), "groovesalad"); !errors.Is(err, ErrUpstreamUnavailable) {
		t.Fatalf("err = %v, want ErrUpstreamUnavailable", err)
	}
	if _, err := failing.NowPlaying(context.Background(), "nope"); !errors.Is(err, ErrUpstreamUnavailable) {
		t.Fatalf("unknown channel err = %v, want ErrUpstreamUnavailable", err)
	}
}
