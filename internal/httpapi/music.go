package httpapi

import (
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/radioplaylist"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// musicTrackPathPrefix is the only API path that streams bytes; the response
// middleware must not buffer it or force no-store on it.
const musicTrackPathPrefix = "/api/music/track/"

// isMusicTrackPath reports whether p addresses a streamed track, local or
// remote.
func isMusicTrackPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasPrefix(lower, musicTrackPathPrefix) || strings.HasPrefix(lower, remoteTrackPathPrefix)
}

// requireMusicMember rejects guests from the member-only music endpoints.
// The generic RequireMember speaks about history, so music has its own code.
func requireMusicMember() gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok || sess.Role == auth.RoleGuest {
			writeAPIError(c, http.StatusForbidden, "guest_forbidden", "guests cannot read the music library")
			return
		}
		c.Next()
	}
}

// musicSourceView is the browser's station shape: no URL ever leaves the
// server before music.play returns the one stream it may play.
type musicSourceView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// musicSourceGroup is one labelled block in the panel's station list. Groups
// with no sources are still returned so the frontend can draw the heading.
type musicSourceGroup struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	Sources []musicSourceView `json:"sources"`
}

// NewMusicSourcesHandler serves GET /api/music/sources. Configured streams and
// the live Portuguese catalogue form the RÁDIO PT group, SomaFM gets its own,
// and the local library group stays empty because tracks are served by the
// library endpoint. Live catalogue sources win over the startup copy so a
// background refresh appears without a restart.
func NewMusicSourcesHandler(sources []config.MusicSource, radio *radioplaylist.Catalogue, remote bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		merged := make([]config.MusicSource, 0, len(sources)+radio.Len())
		merged = append(merged, sources...)
		seen := make(map[string]int, len(merged))
		for _, source := range merged {
			seen[strings.ToLower(source.ID)] = len(merged) - 1
		}
		for _, source := range radio.Sources() {
			key := strings.ToLower(source.ID)
			if index, ok := seen[key]; ok {
				merged[index] = source
				continue
			}
			seen[key] = len(merged)
			merged = append(merged, source)
		}

		radioPT := make([]musicSourceView, 0, len(merged))
		somaFM := make([]musicSourceView, 0, len(merged))
		for _, source := range merged {
			view := musicSourceView{ID: source.ID, Label: source.Label}
			if strings.HasPrefix(strings.ToLower(source.ID), somafmSourcePrefix) {
				somaFM = append(somaFM, view)
				continue
			}
			radioPT = append(radioPT, view)
		}

		var remoteSource *musicSourceView
		if remote {
			// The household library is listed like any source, never with a
			// URL: its bytes arrive through Flo's signed proxy.
			remoteSource = &musicSourceView{ID: "navidrome", Label: "BIBLIOTECA DE CASA"}
		}
		c.JSON(http.StatusOK, gin.H{
			"remote": remoteSource,
			"groups": []musicSourceGroup{
				{ID: "radio-pt", Label: "RÁDIO PT", Sources: radioPT},
				{ID: "somafm", Label: "SOMA FM", Sources: somaFM},
				{ID: "library", Label: "BIBLIOTECA", Sources: []musicSourceView{}},
			},
		})
	}
}

// somafmSourcePrefix namespaces the SomaFM catalogue ids.
const somafmSourcePrefix = "somafm-"

// NewMusicGainHandler serves POST /api/music/gain. The server is the single
// source of truth for a member's playback level, so the player UI and voice
// commands read and write the same percent. Out-of-range or non-finite gains
// are rejected rather than clamped: a bad client should not silently become a
// valid volume.
func NewMusicGainHandler(st *store.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		if st == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
			return
		}
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		var body struct {
			Gain *float64 `json:"gain"`
		}
		if err := c.ShouldBindJSON(&body); err != nil || body.Gain == nil ||
			math.IsNaN(*body.Gain) || math.IsInf(*body.Gain, 0) ||
			*body.Gain < 0 || *body.Gain > 1 {
			writeAPIError(c, http.StatusBadRequest, "invalid_gain", "gain must be a number from 0 to 1")
			return
		}
		percent := int(math.Round(*body.Gain * 100))
		if err := st.SetMusicGain(c.Request.Context(), sess.UserID, percent); err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not save the music gain")
			return
		}
		c.JSON(http.StatusOK, gin.H{"gain": float64(percent) / 100, "percent": percent})
	}
}

// requireTrackSession validates the flo_session cookie and its TTL but not the
// X-Flo-Device header: the browser cannot add headers when it assigns
// audio.src. The signed query token is the device proof for this one route.
func requireTrackSession(st *store.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		if st == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
			return
		}
		sess, err := loadCookieSession(c, st, time.Now)
		if err != nil {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		c.Set(authSessionContextKey, sess)
		c.Next()
	}
}

// NewMusicTrackHandler serves GET /api/music/track/:id with Range support. It
// requires the signed token minted by music.play: the token binds the track,
// user, and device and expires after musiclib.TrackTokenTTL.
func NewMusicTrackHandler(library *musiclib.Index, tokenKey []byte) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		trackID := c.Param("id")
		if err := musiclib.VerifyTrackToken(tokenKey, c.Query("t"), trackID, sess.UserID, sess.DeviceID, time.Now()); err != nil {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		snapshot := library.Snapshot()
		track, ok := snapshot.Resolve(trackID)
		if !ok {
			writeAPIError(c, http.StatusNotFound, "not_found", "track not found")
			return
		}
		// Private: one household's copy must not land in a shared cache.
		c.Header("Cache-Control", "private, max-age=60")
		c.Header("Accept-Ranges", "bytes")
		snapshot.Serve(c.Writer, c.Request, track)
	}
}
