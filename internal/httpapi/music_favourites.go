package httpapi

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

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
