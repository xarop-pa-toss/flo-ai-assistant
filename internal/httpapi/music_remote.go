package httpapi

import (
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
)

// NewMusicRemoteHandler serves GET /api/music/remote/:id by proxying the
// operator's Subsonic server. The browser never sees the server credentials:
// the signed token proves the track, member, and device, and this handler adds
// the password-derived salt/token server-side.
func NewMusicRemoteHandler(client *navidrome.Client, tokenKey []byte) gin.HandlerFunc {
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
		if client == nil || !client.Enabled() {
			writeAPIError(c, http.StatusServiceUnavailable, "music_unavailable", "the music library is not configured")
			return
		}
		resp, err := client.OpenRange(c.Request.Context(), trackID, c.GetHeader("Range"))
		if err != nil {
			writeAPIError(c, http.StatusBadGateway, "upstream_error", "the music library did not answer")
			return
		}
		defer func() { _ = resp.Body.Close() }()
		for _, header := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
			if value := resp.Header.Get(header); value != "" {
				c.Header(header, value)
			}
		}
		// Private: one household's stream must not land in a shared cache.
		c.Header("Cache-Control", "private, max-age=60")
		c.Status(resp.StatusCode)
		if _, err := io.Copy(c.Writer, resp.Body); err != nil && c.Request.Context().Err() == nil {
			// The client disconnected or the upstream stalled mid-stream; the
			// status is already committed, so only the log-worthy cause remains.
			c.Error(err) //nolint:errcheck // gin's collector keeps the cause for the access log
		}
	}
}
