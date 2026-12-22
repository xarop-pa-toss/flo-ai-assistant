package navidrome_test

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
)

func newClient(t *testing.T, base string) *navidrome.Client {
	t.Helper()
	client, err := navidrome.New(navidrome.Config{URL: base, User: "owner", Password: "hunter2"})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client
}

func TestNewRefusesIncompleteConfiguration(t *testing.T) {
	cases := []navidrome.Config{
		{},
		{URL: "https://music.home/rest", User: "owner"},
		{URL: "https://music.home/rest", Password: "x"},
		{URL: "music.home/rest", User: "owner", Password: "x"},
	}
	for _, cfg := range cases {
		if _, err := navidrome.New(cfg); err == nil {
			t.Fatalf("New(%+v) = nil error; want a refusal", cfg)
		}
	}
}

func TestSearchSignsTheRequestAndDecodesSongs(t *testing.T) {
	var sawAuth bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/search3" {
			t.Fatalf("path = %q; want /rest/search3", r.URL.Path)
		}
		query := r.URL.Query()
		salt := query.Get("s")
		sum := md5.Sum([]byte("hunter2" + salt))
		if query.Get("u") != "owner" || query.Get("t") != hex.EncodeToString(sum[:]) {
			t.Fatalf("auth params = u=%q t=%q s=%q; want the salted token", query.Get("u"), query.Get("t"), salt)
		}
		if query.Get("query") != "once in a lifetime" || query.Get("songCount") != "5" || query.Get("f") != "json" {
			t.Fatalf("query params = %v; want the search terms", query)
		}
		sawAuth = true
		w.Write([]byte(`{"subsonic-response":{"status":"ok","searchResult3":{"song":[{"id":"s1","title":"Once in a Lifetime","artist":"Talking Heads","album":"Remain in Light","duration":263}]}}}`))
	}))
	defer server.Close()

	songs, err := newClient(t, server.URL+"/rest").Search(context.Background(), "  once in a lifetime ", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if !sawAuth {
		t.Fatal("the server never saw the signed request")
	}
	if len(songs) != 1 || songs[0].ID != "s1" || songs[0].Artist != "Talking Heads" || songs[0].Duration != 263 {
		t.Fatalf("songs = %+v; want the decoded track", songs)
	}
}

func TestSearchSurfacesTheUpstreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"subsonic-response":{"status":"failed","error":{"code":40,"message":"Wrong username or password"}}}`))
	}))
	defer server.Close()

	_, err := newClient(t, server.URL+"/rest").Search(context.Background(), "x", 5)
	if err == nil || !strings.Contains(err.Error(), "Wrong username or password") {
		t.Fatalf("search error = %v; want the upstream message", err)
	}
}

func TestStreamForwardsTheRangeAndDoesNotFollowRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/stream" || r.URL.Query().Get("id") != "s1" {
			t.Fatalf("request = %s?id=%s; want the song stream", r.URL.Path, r.URL.Query().Get("id"))
		}
		if got := r.Header.Get("Range"); got != "bytes=1024-" {
			t.Fatalf("Range = %q; want the forwarded range", got)
		}
		http.Redirect(w, r, "https://cdn.example.com/s1", http.StatusFound)
	}))
	defer server.Close()

	response, err := newClient(t, server.URL+"/rest").Stream(context.Background(), "s1", "bytes=1024-")
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("status = %d; want the unfollowed redirect", response.StatusCode)
	}
}

func TestStreamRefusesAnEmptyID(t *testing.T) {
	client := newClient(t, "https://music.home/rest")
	if _, err := client.Stream(context.Background(), "  ", ""); err == nil {
		t.Fatal("Stream with an empty id = nil error; want a refusal")
	}
}

func TestGetAlbumDecodesSongsInOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/getAlbum" || r.URL.Query().Get("id") != "4ReYICbLpetFsgHPymqOlL" {
			t.Fatalf("request = %s?id=%s; want the album lookup", r.URL.Path, r.URL.Query().Get("id"))
		}
		w.Write([]byte(`{"subsonic-response":{"status":"ok","album":{"id":"4ReYICbLpetFsgHPymqOlL","name":"Static Traveller","artist":"C-Mon & Kypski","song":[{"id":"t1","title":"Intro","artist":"C-Mon & Kypski","album":"Static Traveller","duration":90},{"id":"t2","title":"Shalom","artist":"C-Mon & Kypski","album":"Static Traveller","duration":200}]}}}`))
	}))
	defer server.Close()

	album, err := newClient(t, server.URL+"/rest").GetAlbum(context.Background(), "4ReYICbLpetFsgHPymqOlL")
	if err != nil {
		t.Fatalf("get album: %v", err)
	}
	if album.Name != "Static Traveller" || album.Artist != "C-Mon & Kypski" {
		t.Fatalf("album = %+v; want the decoded metadata", album)
	}
	if len(album.Songs) != 2 || album.Songs[0].ID != "t1" || album.Songs[1].ID != "t2" {
		t.Fatalf("songs = %+v; want both tracks in order", album.Songs)
	}
}

func TestGetAlbumMapsANotFoundCodeToErrNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"subsonic-response":{"status":"failed","error":{"code":70,"message":"Album not found"}}}`))
	}))
	defer server.Close()

	_, err := newClient(t, server.URL+"/rest").GetAlbum(context.Background(), "missing")
	if !errors.Is(err, navidrome.ErrNotFound) {
		t.Fatalf("get album error = %v; want ErrNotFound", err)
	}
}

func TestArtistsParsesTheIndexAndCachesIt(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/getArtists" {
			t.Errorf("path = %q; want /getArtists", r.URL.Path)
		}
		calls++
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","artists":{"index":[
			{"name":"C","artist":[{"name":"C-Mon & Kypski"},{"name":" "}]},
			{"name":"Z","artist":[{"name":"Zé Roberto"}]}
		]}}}`))
	}))
	defer server.Close()
	client := newClient(t, server.URL)

	first, err := client.Artists(context.Background())
	if err != nil {
		t.Fatalf("artists: %v", err)
	}
	if len(first) != 2 || first[0] != "C-Mon & Kypski" || first[1] != "Zé Roberto" {
		t.Fatalf("artists = %v; want the two named artists", first)
	}
	if _, err := client.Artists(context.Background()); err != nil {
		t.Fatalf("second artists: %v", err)
	}
	if calls != 1 {
		t.Fatalf("getArtists calls = %d; want the index cached", calls)
	}
}

func TestCorrectArtistRewritesTypoAndRefreshFailureKeepsCache(t *testing.T) {
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","artists":{"index":[{"name":"C","artist":[{"name":"C-Mon & Kypski"}]}]}}}`))
	}))
	defer server.Close()
	client := newClient(t, server.URL)

	corrected, ok := client.CorrectArtist(context.Background(), "C'Mon & Kipsky")
	if !ok || corrected != "C-Mon & Kypski" {
		t.Fatalf("CorrectArtist = %q, %v; want the household spelling", corrected, ok)
	}
	fail = true
	if _, err := client.Artists(context.Background()); err != nil {
		t.Fatalf("stale cache should survive a failed refresh: %v", err)
	}
}
