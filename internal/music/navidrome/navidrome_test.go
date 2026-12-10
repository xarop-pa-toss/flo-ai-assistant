package navidrome

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSearchSignsRequestsWithSaltAndToken(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"ok","search3":{"song":[{"id":"s1","title":"Nightcall","artist":"Kavinsky","album":"OutRun","duration":258}]}}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, User: "flo", Password: "hunter2", Now: func() time.Time { return time.Unix(0, 123456789) }}
	tracks, err := c.Search(context.Background(), "nightcall", 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(tracks) != 1 || tracks[0].ID != "s1" || tracks[0].Duration != 258 {
		t.Fatalf("tracks = %+v", tracks)
	}
	if got.Get("u") != "flo" || got.Get("v") != apiVersion || got.Get("c") != clientName {
		t.Fatalf("auth params = %v", got)
	}
	salt := got.Get("s")
	sum := md5.Sum([]byte("hunter2" + salt))
	if got.Get("t") != hex.EncodeToString(sum[:]) {
		t.Fatalf("token does not match md5(password+salt)")
	}
	if got.Get("query") != "nightcall" || got.Get("songCount") != "5" {
		t.Fatalf("query params = %v", got)
	}
}

func TestSongReportsServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"subsonic-response":{"status":"failed","error":{"code":70,"message":"not found"}}}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, User: "flo", Password: "x"}
	if _, err := c.Song(context.Background(), "missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenCopiesAudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stream.view" || r.URL.Query().Get("id") != "s1" {
			t.Errorf("stream request = %s", r.URL)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fake"))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, User: "flo", Password: "x"}
	resp, err := c.Open(context.Background(), "s1")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ID3fake" {
		t.Fatalf("body = %q", body)
	}
	if resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("content type = %q", resp.Header.Get("Content-Type"))
	}
}

func TestDisabledClientFailsClosed(t *testing.T) {
	c := &Client{}
	if c.Enabled() {
		t.Fatal("empty client reports enabled")
	}
	if _, err := c.Search(context.Background(), "x", 1); err == nil {
		t.Fatal("disabled search succeeded")
	}
	if _, err := c.Open(context.Background(), "s1"); err == nil {
		t.Fatal("disabled stream succeeded")
	}
}
