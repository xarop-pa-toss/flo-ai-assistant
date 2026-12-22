// Package navidrome is a small Subsonic client for the household music
// server. It keeps the account credentials server-side: Flo's browser only
// ever sees a signed /api/music/remote/:id URL.
package navidrome

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/artistmatch"
)

const (
	// apiVersion and clientName identify Flo to the Subsonic server. The
	// version is the oldest one that supports search3 and stream ranges.
	apiVersion = "1.16.1"
	clientName = "Flo"
	// maxSearchLimit bounds songCount so one call cannot flood the model.
	maxSearchLimit = 100
	// artistsTTL keeps the artist index warm: it is scanned on every missed
	// search and a music household changes it rarely.
	artistsTTL = 10 * time.Minute
)

// Config carries the Subsonic endpoint and the owner's account. All three
// fields are required; a deployment without an account has no remote library.
type Config struct {
	URL      string
	User     string
	Password string
}

// Song is the subset of a Subsonic song Flo plays and names.
type Song struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
}

// Album is the subset of a Subsonic album Flo plays: its songs in the server's
// track order, so a whole album can be queued in one lookup.
type Album struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Songs  []Song `json:"song"`
}

// Client calls the Subsonic API with per-request salt and token. It is safe
// for concurrent use.
type Client struct {
	base     string
	user     string
	password string
	http     *http.Client
	salt     func() string

	artistsMu sync.Mutex
	artists   []string
	artistsAt time.Time
}

// New validates the configuration and returns a client. Missing credentials
// are an error; callers gate on config.NavidromeEnabled first.
func New(cfg Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" {
		return nil, errors.New("navidrome: the Subsonic URL is empty")
	}
	if strings.TrimSpace(cfg.User) == "" || cfg.Password == "" {
		return nil, errors.New("navidrome: the Subsonic account is incomplete")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("navidrome: the Subsonic URL must be absolute http(s)")
	}
	return &Client{
		base:     base,
		user:     strings.TrimSpace(cfg.User),
		password: cfg.Password,
		http: &http.Client{
			// A redirect would leave Flo's proxy without the bytes it promised;
			// the browser gets the upstream answer instead.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		salt: randomSalt,
	}, nil
}

// Search returns the songs matching query. An empty query is refused: the
// server would otherwise stream its whole catalogue.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Song, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("navidrome: the search query is empty")
	}
	if limit <= 0 || limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	values := c.authValues()
	values.Set("query", query)
	values.Set("songCount", strconv.Itoa(limit))
	values.Set("artistCount", "0")
	values.Set("albumCount", "0")

	body, err := c.get(ctx, "/search3", values, "")
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Response struct {
			Status        string `json:"status"`
			Error         *code  `json:"error"`
			SearchResult3 struct {
				Songs []Song `json:"song"`
			} `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("navidrome: undecodable search response: %w", err)
	}
	if err := envelopeError(envelope.Response.Status, envelope.Response.Error); err != nil {
		return nil, err
	}
	return envelope.Response.SearchResult3.Songs, nil
}

// Artists returns the names of every artist in the household library. The
// list is cached for a few minutes; a failed refresh falls back to the last
// good list so a search correction still works while the server hiccups.
func (c *Client) Artists(ctx context.Context) ([]string, error) {
	c.artistsMu.Lock()
	defer c.artistsMu.Unlock()
	if len(c.artists) > 0 && time.Since(c.artistsAt) < artistsTTL {
		return c.artists, nil
	}
	return c.refreshArtistsLocked(ctx)
}

// CorrectArtist rewrites a mistyped artist search to the household artist it
// most likely meant, refreshing the stale index once before giving up.
func (c *Client) CorrectArtist(ctx context.Context, query string) (string, bool) {
	artists, err := c.Artists(ctx)
	if err == nil {
		if corrected, ok := artistmatch.Correct(query, artists); ok {
			return corrected, true
		}
	}
	c.artistsMu.Lock()
	defer c.artistsMu.Unlock()
	fresh, refreshErr := c.refreshArtistsLocked(ctx)
	if refreshErr != nil || len(fresh) == 0 {
		return query, false
	}
	return artistmatch.Correct(query, fresh)
}

func (c *Client) refreshArtistsLocked(ctx context.Context) ([]string, error) {
	values := c.authValues()
	body, err := c.get(ctx, "/getArtists", values, "")
	if err != nil {
		if len(c.artists) > 0 {
			return c.artists, nil
		}
		return nil, err
	}
	var envelope struct {
		Response struct {
			Status  string `json:"status"`
			Error   *code  `json:"error"`
			Artists struct {
				Index []struct {
					Artists []struct {
						Name string `json:"name"`
					} `json:"artist"`
				} `json:"index"`
			} `json:"artists"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		if len(c.artists) > 0 {
			return c.artists, nil
		}
		return nil, fmt.Errorf("navidrome: undecodable artists response: %w", err)
	}
	if err := envelopeError(envelope.Response.Status, envelope.Response.Error); err != nil {
		if len(c.artists) > 0 {
			return c.artists, nil
		}
		return nil, err
	}
	artists := make([]string, 0, 64)
	for _, index := range envelope.Response.Artists.Index {
		for _, artist := range index.Artists {
			name := strings.TrimSpace(artist.Name)
			if name != "" {
				artists = append(artists, name)
			}
		}
	}
	c.artists = artists
	c.artistsAt = time.Now()
	return artists, nil
}

// ErrNotFound says the server answered the request but has no such song. It
// lets callers tell "unknown id" apart from "server unreachable".
var ErrNotFound = errors.New("navidrome: not found")

// GetSong returns one song by its Subsonic id, so a track a search tool
// already identified can be played without searching for it again.
func (c *Client) GetSong(ctx context.Context, id string) (Song, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Song{}, errors.New("navidrome: the song id is empty")
	}
	values := c.authValues()
	values.Set("id", id)
	body, err := c.get(ctx, "/getSong", values, "")
	if err != nil {
		return Song{}, err
	}
	var envelope struct {
		Response struct {
			Status string `json:"status"`
			Error  *code  `json:"error"`
			Song   *Song  `json:"song"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Song{}, fmt.Errorf("navidrome: undecodable song response: %w", err)
	}
	if failure := envelope.Response.Error; failure != nil && failure.Code == 70 {
		return Song{}, fmt.Errorf("%w: song %q", ErrNotFound, id)
	}
	if err := envelopeError(envelope.Response.Status, envelope.Response.Error); err != nil {
		return Song{}, err
	}
	if envelope.Response.Song == nil {
		return Song{}, fmt.Errorf("%w: song %q", ErrNotFound, id)
	}
	return *envelope.Response.Song, nil
}

// GetAlbum returns one album with its songs in track order, so music.play can
// queue a whole album from the id a Soulbeet lookup returned.
func (c *Client) GetAlbum(ctx context.Context, id string) (Album, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Album{}, errors.New("navidrome: the album id is empty")
	}
	values := c.authValues()
	values.Set("id", id)
	body, err := c.get(ctx, "/getAlbum", values, "")
	if err != nil {
		return Album{}, err
	}
	var envelope struct {
		Response struct {
			Status string `json:"status"`
			Error  *code  `json:"error"`
			Album  *Album `json:"album"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Album{}, fmt.Errorf("navidrome: undecodable album response: %w", err)
	}
	if failure := envelope.Response.Error; failure != nil && failure.Code == 70 {
		return Album{}, fmt.Errorf("%w: album %q", ErrNotFound, id)
	}
	if err := envelopeError(envelope.Response.Status, envelope.Response.Error); err != nil {
		return Album{}, err
	}
	if envelope.Response.Album == nil {
		return Album{}, fmt.Errorf("%w: album %q", ErrNotFound, id)
	}
	return *envelope.Response.Album, nil
}

// Stream opens the upstream byte stream for one song, forwarding the Range
// header. The caller owns the body and must close it.
func (c *Client) Stream(ctx context.Context, id, rangeHeader string) (*http.Response, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("navidrome: the song id is empty")
	}
	values := c.authValues()
	values.Set("id", id)

	endpoint := c.base + "/stream?" + values.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("navidrome: build stream request: %w", err)
	}
	if rangeHeader != "" {
		request.Header.Set("Range", rangeHeader)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("navidrome: stream: %w", err)
	}
	return response, nil
}

func (c *Client) get(ctx context.Context, path string, values url.Values, rangeHeader string) ([]byte, error) {
	endpoint := c.base + path + "?" + values.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("navidrome: build request: %w", err)
	}
	if rangeHeader != "" {
		request.Header.Set("Range", rangeHeader)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("navidrome: request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("navidrome: %s answered %d", path, response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 4<<20))
}

// authValues renders the Subsonic authentication parameters. The token is
// md5(password+salt), so the password itself never travels on the wire.
func (c *Client) authValues() url.Values {
	salt := c.salt()
	sum := md5.Sum([]byte(c.password + salt))
	values := url.Values{}
	values.Set("u", c.user)
	values.Set("s", salt)
	values.Set("t", hex.EncodeToString(sum[:]))
	values.Set("v", apiVersion)
	values.Set("c", clientName)
	values.Set("f", "json")
	return values
}

type code struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func envelopeError(status string, failure *code) error {
	if failure != nil {
		if failure.Message != "" {
			return fmt.Errorf("navidrome: %s (code %d)", failure.Message, failure.Code)
		}
		return fmt.Errorf("navidrome: upstream error code %d", failure.Code)
	}
	if status != "" && status != "ok" {
		return fmt.Errorf("navidrome: upstream status %q", status)
	}
	return nil
}

func randomSalt() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		// rand.Read failing means the process cannot make a token; a fixed
		// salt would weaken auth silently, so panic instead.
		panic("navidrome: could not generate a salt: " + err.Error())
	}
	return hex.EncodeToString(buffer)
}
