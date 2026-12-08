package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// ProviderSettingsHandlers owns the owner-only provider settings surface:
// elevation, provider/key/plan reads and writes, and usage aggregation.
type ProviderSettingsHandlers struct {
	Settings *provider.Settings
	Store    *store.Store
	TTL      time.Duration
	// Now is the clock seam for elevation and usage windows. Nil means time.Now.
	Now     func() time.Time
	limiter *pinLimiter
}

// NewProviderSettingsHandlers builds the settings handlers from validated config.
func NewProviderSettingsHandlers(cfg config.Config, st *store.Store, settings *provider.Settings) *ProviderSettingsHandlers {
	return &ProviderSettingsHandlers{
		Settings: settings,
		Store:    st,
		TTL:      cfg.AdminElevationTTL,
		Now:      time.Now,
		limiter:  newPINLimiter(pinMaxFailures, pinWindow),
	}
}

func (h *ProviderSettingsHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// RequireElevation gates the settings routes with this handler's clock.
func (h *ProviderSettingsHandlers) RequireElevation() gin.HandlerFunc {
	return requireElevationAt(h.TTL, h.now)
}

// providerUnavailable answers every settings route when provider wiring is
// absent, matching the store-less startup path.
func providerUnavailable(c *gin.Context) {
	writeAPIError(c, http.StatusServiceUnavailable, "provider_unavailable", "provider settings are not configured")
}

type elevateRequest struct {
	PIN string `json:"pin"`
}

// Elevate handles POST /api/settings/elevate. It verifies the signed-in
// owner's PIN against their existing hash and stamps the session. Failures use
// their own limiter bucket, so unlocking never spends the login PIN budget.
func (h *ProviderSettingsHandlers) Elevate(c *gin.Context) {
	if h.Store == nil {
		providerUnavailable(c)
		return
	}
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	now := h.now()
	var req elevateRequest
	if err := decodeAuthBody(c, &req); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid request body")
		return
	}
	if auth.ValidatePIN(req.PIN) != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "pin must be 4 to 12 digits")
		return
	}

	bucket := "elevate:" + sess.UserID
	if retry := h.limiter.retryAfter(bucket, "", now); retry > 0 {
		c.Header("Retry-After", strconv.Itoa(int(retry.Seconds()+0.999)))
		writeAPIError(c, http.StatusTooManyRequests, "too_many_attempts", "too many unlock attempts; try again later")
		return
	}

	u, err := h.Store.UserByID(c.Request.Context(), sess.UserID)
	if err != nil {
		// The session row outlived its account; fail closed without revealing
		// which of the two is missing.
		h.limiter.recordFailure(bucket, "", now)
		writeAPIError(c, http.StatusUnauthorized, "invalid_pin", "PIN is incorrect")
		return
	}
	matched, verifyErr := auth.VerifyPIN(u.PINHash, req.PIN)
	if verifyErr != nil || !matched {
		h.limiter.recordFailure(bucket, "", now)
		writeAPIError(c, http.StatusUnauthorized, "invalid_pin", "PIN is incorrect")
		return
	}
	h.limiter.reset(bucket)

	if err := h.Store.SetSessionElevatedAt(c.Request.Context(), sess.ID, now); err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not unlock settings")
		return
	}
	c.JSON(http.StatusOK, gin.H{"elevatedUntil": now.Add(h.TTL)})
}

// GetProvider handles GET /api/settings/provider.
func (h *ProviderSettingsHandlers) GetProvider(c *gin.Context) {
	if h.Settings == nil {
		providerUnavailable(c)
		return
	}
	snapshot, err := h.Settings.Snapshot(c.Request.Context())
	if err != nil {
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not load provider settings")
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

type providerKeyRequest struct {
	Key string `json:"key"`
}

// SetProviderKey handles PUT /api/settings/provider/key. The key is encrypted
// at rest and never echoed or logged.
func (h *ProviderSettingsHandlers) SetProviderKey(c *gin.Context) {
	if h.Settings == nil {
		providerUnavailable(c)
		return
	}
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	var req providerKeyRequest
	if err := decodeAuthBody(c, &req); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid request body")
		return
	}
	if strings.TrimSpace(req.Key) == "" {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "key is required")
		return
	}
	if err := h.Settings.SetKey(c.Request.Context(), req.Key, sess.UserID); err != nil {
		if errors.Is(err, provider.ErrInvalidSetting) {
			writeAPIError(c, http.StatusBadRequest, "invalid_setting", err.Error())
			return
		}
		writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not store the key")
		return
	}
	c.JSON(http.StatusOK, gin.H{"keyConfigured": true})
}

// PatchProvider handles PATCH /api/settings/provider.
func (h *ProviderSettingsHandlers) PatchProvider(c *gin.Context) {
	if h.Settings == nil {
		providerUnavailable(c)
		return
	}
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	var patch provider.Patch
	if err := decodeAuthBody(c, &patch); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid request body")
		return
	}
	snapshot, err := h.Settings.Update(c.Request.Context(), patch, sess.UserID)
	if err != nil {
		switch {
		case errors.Is(err, provider.ErrUnknownModel):
			writeAPIError(c, http.StatusBadRequest, "unknown_model", "model is not available in the catalog")
		case errors.Is(err, provider.ErrInvalidSetting):
			writeAPIError(c, http.StatusBadRequest, "invalid_setting", err.Error())
		default:
			writeAPIError(c, http.StatusInternalServerError, "internal_error", "could not update provider settings")
		}
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

// GetUsage handles GET /api/settings/usage.
func (h *ProviderSettingsHandlers) GetUsage(c *gin.Context) {
	if h.Settings == nil {
		providerUnavailable(c)
		return
	}
	days := 30
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 90 {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "days must be between 1 and 90")
			return
		}
		days = parsed
	}
	report, err := h.Settings.Usage(c.Request.Context(), days)
	if err != nil {
		if code, _ := opencode.ClassifyError(err); code == "unauthorized" {
			writeAPIError(c, http.StatusServiceUnavailable, "provider_unauthorized", "OpenCode rejected the stored key; update it in the settings panel")
			return
		}
		writeAPIError(c, http.StatusBadGateway, "provider_error", "could not load provider usage")
		return
	}
	c.JSON(http.StatusOK, report)
}
