// Package navidrome is a minimal Subsonic client for the operator's music
// server. It reads: search, one song, and the authenticated stream URL. It
// deliberately implements nothing that writes, so a compromised token can
// never change the collection.
package navidrome

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	apiVersion = "1.16.1"
	clientName = "flo"
	// DefaultTimeout bounds one metadata call. Streaming is handled by the
	// handler's own copy with the request context, not by this client.
	DefaultTimeout = 15 * time.Second
)

// Track is the subset of a Subsonic song Flo needs.
type Track struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
}

// Label renders the spoken/readable name of a track.
func (t Track) Label() string {
	if t.Artist == "" {
		return t.Title
	}
	return t.Title + " — " + t.Artist
}

// Client authenticates with the Subsonic token scheme (salt + md5) instead of
// sending the password on every request. BaseURL must end at the API root,
// e.g. https://music.home/api/navidrome-proxy/rest.
type Client struct {
	BaseURL  string
	User     string
	Password string
	HTTP     *http.Client
	// Now and Rand are seams; production leaves them nil.
	Now  func() time.Time
	Rand io.Reader
}

// Enabled reports whether the client has somewhere to talk to.
func (c *Client) Enabled() bool {
	return c != nil && strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.User) != ""
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: DefaultTimeout}
}

func (c *Client) endpoint(view string, params url.Values) string {
	salt := strconv.FormatInt(c.now().UnixNano(), 36)
	sum := md5.Sum([]byte(c.Password + salt))
	params.Set("u", c.User)
	params.Set("t", hex.EncodeToString(sum[:]))
	params.Set("s", salt)
	params.Set("v", apiVersion)
	params.Set("c", clientName)
	params.Set("f", "json")
	base := strings.TrimRight(c.BaseURL, "/")
	return base + "/" + view + ".view?" + params.Encode()
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type envelope struct {
	Subsonic struct {
		Status string `json:"status"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Search3 struct {
			Songs []Track `json:"song"`
		} `json:"search3"`
		Song struct {
			Songs []Track `json:"song"`
		} `json:"song"`
	} `json:"subsonic-response"`
}

func (c *Client) get(ctx context.Context, view string, params url.Values, dst *envelope) error {
	if !c.Enabled() {
		return fmt.Errorf("navidrome: not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(view, params), nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("navidrome: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("navidrome: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(dst); err != nil {
		return fmt.Errorf("navidrome: decode: %w", err)
	}
	if dst.Subsonic.Status != "ok" {
		if dst.Subsonic.Error != nil {
			return fmt.Errorf("navidrome: %s (%d)", dst.Subsonic.Error.Message, dst.Subsonic.Error.Code)
		}
		return fmt.Errorf("navidrome: server returned %q", dst.Subsonic.Status)
	}
	return nil
}

// Search returns up to limit songs matching a free query.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	params := url.Values{}
	params.Set("query", query)
	params.Set("songCount", strconv.Itoa(limit))
	params.Set("songOffset", "0")
	var env envelope
	if err := c.get(ctx, "search3", params, &env); err != nil {
		return nil, err
	}
	return env.Subsonic.Search3.Songs, nil
}

// Song fetches one track by id; an unknown id is an error so the caller can
// answer not_found instead of streaming nothing.
func (c *Client) Song(ctx context.Context, id string) (Track, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Track{}, fmt.Errorf("navidrome: empty song id")
	}
	params := url.Values{}
	params.Set("id", id)
	var env envelope
	if err := c.get(ctx, "getSong", params, &env); err != nil {
		return Track{}, err
	}
	if len(env.Subsonic.Song.Songs) == 0 {
		return Track{}, fmt.Errorf("navidrome: song %q not found", id)
	}
	return env.Subsonic.Song.Songs[0], nil
}

// StreamURL returns the redirectable stream endpoint for a song. It carries a
// fresh salt/token each call; signed playback URLs never embed it so the
// password-derived token never reaches the browser.
func (c *Client) StreamURL(id string) string {
	params := url.Values{}
	params.Set("id", strings.TrimSpace(id))
	return c.endpoint("stream", params)
}

// Open starts a stream. The caller owns the body.
func (c *Client) Open(ctx context.Context, id string) (*http.Response, error) {
	return c.OpenRange(ctx, id, "")
}

// OpenRange forwards a browser Range header so seeking works without the
// server downloading the whole track first.
func (c *Client) OpenRange(ctx context.Context, id, rangeHeader string) (*http.Response, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("navidrome: not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.StreamURL(id), nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rangeHeader) != "" {
		req.Header.Set("Range", strings.TrimSpace(rangeHeader))
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("navidrome: %w", err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("navidrome: stream status %d", resp.StatusCode)
	}
	return resp, nil
}
