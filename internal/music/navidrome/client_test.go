package navidrome_test

import (
	"context"
	"crypto/md5"
	"encoding/hex"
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
