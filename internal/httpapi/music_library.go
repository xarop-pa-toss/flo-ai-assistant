package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// musicLibraryDefaultLimit and musicLibraryMaxLimit bound one library listing.
const (
	musicLibraryDefaultLimit = 50
	musicLibraryMaxLimit     = 500
)

// musicTrackView is the panel's read shape: no absolute path ever leaves the
// server, and sizeBytes is enough to render a row without a HEAD request.
type musicTrackView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	SizeBytes int64  `json:"sizeBytes"`
}

func musicTrackViewOf(track musiclib.Track) musicTrackView {
	return musicTrackView{
		ID:        track.ID,
		Title:     track.Title,
		Artist:    track.Artist,
		SizeBytes: track.Size,
	}
}

// NewMusicLibraryHandler serves GET /api/music/library. Access is member-only;
// canManage tells the UI whether to draw the owner upload/delete controls.
func NewMusicLibraryHandler(library *musiclib.Index, uploadMaxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := musicLibraryDefaultLimit
		if raw, ok := c.GetQuery("limit"); ok && strings.TrimSpace(raw) != "" {
			parsed, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || parsed <= 0 || parsed > musicLibraryMaxLimit {
				writeAPIError(c, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 500")
				return
			}
			limit = parsed
		}

		snapshot := library.Snapshot()
		tracks := snapshot.Tracks()
		if query := strings.TrimSpace(c.Query("q")); query != "" {
			tracks = snapshot.Search(query)
		}
		if len(tracks) > limit {
			tracks = tracks[:limit]
		}
		views := make([]musicTrackView, 0, len(tracks))
		for _, track := range tracks {
			views = append(views, musicTrackViewOf(track))
		}

		sess, _ := SessionFrom(c)
		c.JSON(http.StatusOK, gin.H{
			"tracks":         views,
			"count":          len(views),
			"total":          snapshot.Len(),
			"uploadMaxBytes": uploadMaxBytes,
			"canManage":      sess.Role == auth.RoleOwner,
		})
	}
}

// NewMusicLibraryUploadHandler serves POST /api/music/library. Uploads are
// owner-only and disabled entirely when the configured cap is zero.
func NewMusicLibraryUploadHandler(library *musiclib.Index, uploadMaxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if uploadMaxBytes <= 0 {
			writeAPIError(c, http.StatusServiceUnavailable, "uploads_disabled", "music uploads are disabled")
			return
		}
		// The multipart envelope adds a few hundred bytes over the file itself;
		// the extra KiB lets AddFile be the authority on the file size.
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, uploadMaxBytes+1024)
		header, err := c.FormFile("file")
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeAPIError(c, http.StatusRequestEntityTooLarge, "file_too_large", "the uploaded file is too large")
				return
			}
			writeAPIError(c, http.StatusBadRequest, "invalid_upload", "a multipart field named file is required")
			return
		}
		file, err := header.Open()
		if err != nil {
			writeAPIError(c, http.StatusBadRequest, "invalid_upload", "the uploaded file could not be read")
			return
		}
		defer func() { _ = file.Close() }()

		track, err := library.AddFile(header.Filename, file, uploadMaxBytes)
		switch {
		case err == nil:
			c.JSON(http.StatusCreated, gin.H{"track": musicTrackViewOf(track)})
		case errors.Is(err, musiclib.ErrBadExtension):
			writeAPIError(c, http.StatusBadRequest, "unsupported_type", "that file type is not supported")
		case errors.Is(err, musiclib.ErrTooLarge):
			writeAPIError(c, http.StatusRequestEntityTooLarge, "file_too_large", "the uploaded file is too large")
		case errors.Is(err, musiclib.ErrUploadsDisabled):
			writeAPIError(c, http.StatusServiceUnavailable, "uploads_disabled", "music uploads are disabled")
		case errors.Is(err, musiclib.ErrOutsideRoot):
			writeAPIError(c, http.StatusBadRequest, "invalid_upload", "the uploaded file name is not valid")
		default:
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not save the uploaded file")
		}
	}
}

// NewMusicLibraryDeleteHandler serves DELETE /api/music/library/:id. Unknown
// and outside-root ids answer the same 404 so a path never leaks.
func NewMusicLibraryDeleteHandler(library *musiclib.Index) gin.HandlerFunc {
	return func(c *gin.Context) {
		err := library.DeleteFile(c.Param("id"))
		switch {
		case err == nil:
			c.Status(http.StatusNoContent)
		case errors.Is(err, musiclib.ErrNotFound), errors.Is(err, musiclib.ErrOutsideRoot):
			writeAPIError(c, http.StatusNotFound, "not_found", "track not found")
		default:
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not delete the track")
		}
	}
}

// musicSourceLookup resolves a configured id case-insensitively.
func musicSourceLookup(sources []config.MusicSource, id string) (config.MusicSource, bool) {
	id = strings.TrimSpace(id)
	for _, source := range sources {
		if strings.EqualFold(strings.TrimSpace(source.ID), id) {
			return source, true
		}
	}
	return config.MusicSource{}, false
}

// NewMusicFavouritesHandler serves GET /api/music/favourites. A saved id that
// is no longer configured keeps its row with the id as the label.
func NewMusicFavouritesHandler(st *store.Store, sources []config.MusicSource) gin.HandlerFunc {
	type favouriteView struct {
		Source string `json:"source"`
		Label  string `json:"label"`
	}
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
		saved, err := st.ListMusicFavourites(c.Request.Context(), sess.UserID)
		if err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not read the favourites")
			return
		}
		out := make([]favouriteView, 0, len(saved))
		for _, favourite := range saved {
			label := favourite.SourceID
			if source, ok := musicSourceLookup(sources, favourite.SourceID); ok && strings.TrimSpace(source.Label) != "" {
				label = source.Label
			}
			out = append(out, favouriteView{Source: favourite.SourceID, Label: label})
		}
		c.JSON(http.StatusOK, gin.H{"favourites": out})
	}
}

// NewMusicFavouriteAddHandler serves POST /api/music/favourites. Adding the
// same source twice stays a 201: the store upsert is idempotent.
func NewMusicFavouriteAddHandler(st *store.Store, sources []config.MusicSource) gin.HandlerFunc {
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
			Source string `json:"source"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			writeAPIError(c, http.StatusBadRequest, "unknown_source", "source must name a configured station")
			return
		}
		source, ok := musicSourceLookup(sources, body.Source)
		if !ok {
			writeAPIError(c, http.StatusBadRequest, "unknown_source", "source must name a configured station")
			return
		}
		if _, err := st.AddMusicFavourite(c.Request.Context(), sess.UserID, source.ID); err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not save the favourite")
			return
		}
		c.JSON(http.StatusCreated, gin.H{"source": source.ID, "label": source.Label, "saved": true})
	}
}

// NewMusicFavouriteRemoveHandler serves DELETE /api/music/favourites/:source.
// Removing a row that is already gone still answers 204.
func NewMusicFavouriteRemoveHandler(st *store.Store) gin.HandlerFunc {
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
		if _, err := st.RemoveMusicFavourite(c.Request.Context(), sess.UserID, c.Param("source")); err != nil {
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not remove the favourite")
			return
		}
		c.Status(http.StatusNoContent)
	}
}
