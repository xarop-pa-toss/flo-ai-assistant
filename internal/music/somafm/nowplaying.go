package somafm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	nowPlayingTimeout = 8 * time.Second
	nowPlayingTTL     = 60 * time.Second
)

// ErrUpstreamAvailable reports that SomaFM could not be asked right now. The
// adapter turns it into an honest spoken line instead of guessing a track.
var ErrUpstreamUnavailable = errors.New("somafm: upstream unavailable")

// ErrDisabled reports a lookup against a catalogue the operator turned off.
// Callers treat it as not-found: no channel exists when the integration is
// disabled, and nothing may reach somafm.com in that state.
var ErrDisabled = errors.New("somafm: disabled")

// Song is one entry from a channel's recently-played feed.
type Song struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	// Date is the upstream epoch-seconds string, kept verbatim.
	Date string `json:"date,omitempty"`
}

// NowPlaying is the now-playing payload for one channel.
type NowPlaying struct {
	Channel string `json:"channel"`
	Now     Song   `json:"now"`
	// Recent holds up to five previously played tracks, newest first and
	// excluding Now.
	Recent []Song `json:"recent"`
}

type nowEntry struct {
	data      NowPlaying
	fetchedAt time.Time
}

type songsFile struct {
	ID    string `json:"id"`
	Songs []Song `json:"songs"`
}

// NowPlaying returns the current track for a channel id, using a 60 second
// cache so a chatty household does not hammer somafm.com.
func (c *Catalogue) NowPlaying(ctx context.Context, channelID string) (NowPlaying, error) {
	channelID = ChannelID(channelID)
	if c == nil || !c.cfg.Enabled {
		return NowPlaying{}, ErrDisabled
	}
	if channelID == "" {
		return NowPlaying{}, fmt.Errorf("%w: missing channel", ErrUpstreamUnavailable)
	}
	if _, ok := c.Channel(channelID); !ok {
		return NowPlaying{}, fmt.Errorf("%w: unknown channel %q", ErrUpstreamUnavailable, channelID)
	}

	c.nowMu.Lock()
	if entry, ok := c.nowCache[channelID]; ok && time.Since(entry.fetchedAt) < nowPlayingTTL {
		data := entry.data
		c.nowMu.Unlock()
		return data, nil
	}
	c.nowMu.Unlock()

	fetchCtx, cancel := context.WithTimeout(ctx, nowPlayingTimeout)
	defer cancel()
	var raw []byte
	var err error
	if c.cfg.SongsFetch != nil {
		raw, err = c.cfg.SongsFetch(fetchCtx, channelID)
	} else {
		raw, err = c.fetchSongs(fetchCtx, channelID)
	}
	if err != nil {
		return NowPlaying{}, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}
	data, err := parseSongs(raw)
	if err != nil {
		return NowPlaying{}, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}
	data.Channel = channelID

	c.nowMu.Lock()
	if c.nowCache == nil {
		c.nowCache = make(map[string]nowEntry)
	}
	c.nowCache[channelID] = nowEntry{data: data, fetchedAt: time.Now()}
	c.nowMu.Unlock()
	return data, nil
}

func (c *Catalogue) fetchSongs(ctx context.Context, channelID string) ([]byte, error) {
	url := fmt.Sprintf(SongsURLTemplate, channelID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", BrowserUserAgent)
	resp, err := c.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return body, nil
}

// parseSongs validates the smallest useful shape: at least one song with a
// title or artist. Unknown fields are ignored so upstream additions are safe.
func parseSongs(raw []byte) (NowPlaying, error) {
	var file songsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return NowPlaying{}, fmt.Errorf("decode songs: %w", err)
	}
	if len(file.Songs) == 0 {
		return NowPlaying{}, errors.New("songs feed is empty")
	}
	songs := make([]Song, 0, len(file.Songs))
	for _, song := range file.Songs {
		song.Title = strings.TrimSpace(song.Title)
		song.Artist = strings.TrimSpace(song.Artist)
		song.Album = strings.TrimSpace(song.Album)
		if song.Title == "" && song.Artist == "" {
			continue
		}
		if song.Date != "" {
			if _, err := strconv.ParseInt(song.Date, 10, 64); err != nil {
				song.Date = ""
			}
		}
		songs = append(songs, song)
	}
	if len(songs) == 0 {
		return NowPlaying{}, errors.New("songs feed has no usable entries")
	}
	recent := make([]Song, 0, 5)
	for _, song := range songs[1:] {
		if len(recent) == 5 {
			break
		}
		recent = append(recent, song)
	}
	return NowPlaying{Now: songs[0], Recent: recent}, nil
}
