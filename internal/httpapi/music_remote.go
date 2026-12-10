package httpapi

import (
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
)

// remoteTrackPathPrefix streams bytes from the household music server. Like
// the local track route it must not be buffered or forced no-store.
const remoteTrackPathPrefix = "/api/music/remote/"

// remoteResponseHeaders are the upstream headers the browser needs to play and
// seek. Anything else (notably Set-Cookie and Location) stays upstream.
var remoteResponseHeaders = []string{
	"Content-Type",
	"Content-Length",
	"Content-Range",
	"Accept-Ranges",
	"Last-Modified",
	"ETag",
}

// NewRemoteTrackHandler proxies one Navidrome stream. The signed query token
// is the device proof (the browser cannot attach X-Flo-Device to audio.src),
// and the upstream request forwards Range so seeking works.
func NewRemoteTrackHandler(client *navidrome.Client, tokenKey []byte) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if client == nil {
			writeAPIError(c, http.StatusServiceUnavailable, "remote_unavailable", "the remote library is not configured")
			return
		}
		trackID := c.Param("id")
		if err := musiclib.VerifyTrackToken(tokenKey, c.Query("t"), trackID, sess.UserID, sess.DeviceID, time.Now()); err != nil {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		songID, ok := musiclib.ParseRemoteTrackID(trackID)
		if !ok {
			writeAPIError(c, http.StatusNotFound, "not_found", "track not found")
			return
		}
		upstream, err := client.Stream(c.Request.Context(), songID, c.GetHeader("Range"))
		if err != nil {
			writeAPIError(c, http.StatusBadGateway, "upstream_error", "the music server did not answer")
			return
		}
		defer upstream.Body.Close()
		if upstream.StatusCode != http.StatusOK && upstream.StatusCode != http.StatusPartialContent {
			writeAPIError(c, http.StatusBadGateway, "upstream_error", "the music server refused the stream")
			return
		}
		for _, header := range remoteResponseHeaders {
			if value := upstream.Header.Get(header); value != "" {
				c.Header(header, value)
			}
		}
		// Private: one household's stream must not land in a shared cache.
		c.Header("Cache-Control", "private, no-store")
		c.Status(upstream.StatusCode)
		_, _ = io.Copy(c.Writer, upstream.Body)
	}
}
