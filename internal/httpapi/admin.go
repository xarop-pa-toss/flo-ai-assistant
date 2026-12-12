package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/admin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

const (
	maxAdminBodyBytes   = 8 << 10
	defaultAuditLimit   = 50
	maxAuditLimit       = 200
	adminElevationAudit = "auth.elevate"
	// adminPINSetAudit records the one-time write of a first admin PIN. It is
	// separate from the elevation entry so the audit can answer "when did this
	// household start having an admin PIN at all".
	adminPINSetAudit = "admin.pin.set"
)

// AdminHandlers serves the admin console foundation: elevation, the effective
// configuration view, settings writes and the audit read.
type AdminHandlers struct {
	Store   *store.Store
	Policy  *config.Policy
	Auditor *admin.Writer
	Now     func() time.Time
	// limiter is the dedicated admin-PIN budget. It is keyed "admin:"+userID so
	// a wrong admin PIN can never spend the household's login budget.
	limiter *pinLimiter
}

// NewAdminHandlers builds the admin surface over the shared session store and
// a policy resolver that reads app_settings lazily.
func NewAdminHandlers(st *store.Store, policy *config.Policy, auditWriter *admin.Writer, now func() time.Time) *AdminHandlers {
	if now == nil {
		now = time.Now
	}
	if policy == nil {
		policy = NewConfigPolicy(st)
	}
	if auditWriter == nil {
		auditWriter = &admin.Writer{Store: st}
	}
	return &AdminHandlers{
		Store:   st,
		Policy:  policy,
		Auditor: auditWriter,
		Now:     now,
		limiter: newPINLimiter(pinMaxFailures, pinWindow),
	}
}

// NewConfigPolicy wires the resolver to the deployment-wide settings table.
func NewConfigPolicy(st *store.Store) *config.Policy {
	var loader config.RowLoader
	if st != nil {
		loader = func(ctx context.Context) ([]config.Row, error) {
			rows, err := st.ListAppSettings(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]config.Row, 0, len(rows))
			for _, row := range rows {
				out = append(out, config.Row{
					Key:       row.Key,
					Value:     row.Value,
					DType:     row.DType,
					UpdatedBy: row.UpdatedBy,
					UpdatedAt: row.UpdatedAt,
				})
			}
			return out, nil
		}
	}
	return config.NewPolicy(loader, nil, nil)
}

// RequireAdmin rejects guests and members without the is_admin capability.
// It runs after RequireSession, which already enforced TTL and device binding.
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		if !sess.Admin {
			writeAPIError(c, http.StatusForbidden, "admin_forbidden", "admin capability is required")
			return
		}
		c.Next()
	}
}

// RequireAdminElevation rejects an admin session whose admin PIN unlock has
// expired. The TTL comes from the household policy row so a PATCH takes effect
// on the next request without a restart.
func (h *AdminHandlers) RequireAdminElevation() gin.HandlerFunc {
	return func(c *gin.Context) {
		sess, ok := SessionFrom(c)
		if !ok {
			writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
			return
		}
		ttl, err := h.Policy.Duration("auth.admin_elevation_seconds")
		if err != nil {
			ttl = auth.AdminElevationTTL
		}
		if !sess.AllowsAdminWithin(ttl, h.now()) {
			writeAPIError(c, http.StatusForbidden, "elevation_required", "re-enter the admin PIN to unlock the admin console")
			return
		}
		c.Next()
	}
}

// State reports what the drawer must know before it draws a PIN pad: whether an
// admin PIN has ever been set. Without it the owner cannot tell "unlock" from
// "choose the PIN", and the console would ask for a secret nobody created.
func (h *AdminHandlers) State(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	user, err := h.Store.UserByID(c.Request.Context(), sess.UserID)
	if err != nil {
		h.writeStoreError(c, "load admin user", err)
		return
	}
	payload := gin.H{"adminPinSet": user.AdminPINHash != ""}
	if ttl, ttlErr := h.Policy.Duration("auth.admin_elevation_seconds"); ttlErr == nil {
		if sess.AllowsAdminWithin(ttl, h.now()) {
			payload["elevatedUntil"] = sess.AdminElevatedAt.Add(ttl)
		}
	} else if sess.AllowsAdminWithin(auth.AdminElevationTTL, h.now()) {
		payload["elevatedUntil"] = sess.AdminElevatedAt.Add(auth.AdminElevationTTL)
	}
	c.JSON(http.StatusOK, payload)
}

// Elevate accepts the admin PIN and starts the elevation window. When no admin
// PIN exists yet, the first call defines it instead of verifying it.
func (h *AdminHandlers) Elevate(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	var body struct {
		PIN     string `json:"pin"`
		Confirm string `json:"confirm"`
	}
	if !decodeAdminBody(c, &body) {
		return
	}
	now := h.now()
	bucket := "admin:" + sess.UserID
	if wait := h.limiter.retryAfter(bucket, "", now); wait > 0 {
		c.Header("Retry-After", strconv.Itoa(int(wait.Seconds()+0.5)))
		writeAPIError(c, http.StatusTooManyRequests, "too_many_attempts", "too many admin PIN attempts")
		return
	}

	user, err := h.Store.UserByID(c.Request.Context(), sess.UserID)
	if err != nil {
		h.writeStoreError(c, "load admin user", err)
		return
	}
	if !user.Admin {
		writeAPIError(c, http.StatusForbidden, "admin_forbidden", "this account cannot open the admin console")
		return
	}
	// An empty admin PIN hash is the state the upgrade path deliberately leaves
	// behind: bootstrap sets login PINs only and nothing invents an admin secret.
	// The owner session is the proof of identity here, and `confirm` keeps a
	// mistyped PIN from locking the console for good.
	if user.AdminPINHash == "" {
		h.setFirstAdminPIN(c, sess, user, body.PIN, body.Confirm, now)
		return
	}
	if !validAdminPINShape(body.PIN, h.adminPINMinLength()) {
		h.limiter.recordFailure(bucket, "", now)
		writeAPIError(c, http.StatusUnauthorized, "invalid_admin_pin", "admin PIN is invalid")
		return
	}
	ok, verifyErr := auth.VerifyPIN(user.AdminPINHash, body.PIN)
	if verifyErr != nil || !ok {
		h.limiter.recordFailure(bucket, "", now)
		writeAPIError(c, http.StatusUnauthorized, "invalid_admin_pin", "admin PIN is invalid")
		return
	}
	h.limiter.reset(bucket)
	h.grantElevation(c, sess, now)
}

// setFirstAdminPIN stores the admin PIN the owner just chose and unlocks with
// it. The PIN is never echoed, logged or returned; only its hash reaches
// SQLite.
func (h *AdminHandlers) setFirstAdminPIN(c *gin.Context, sess auth.AuthSession, user store.User, pin, confirm string, now time.Time) {
	min := h.adminPINMinLength()
	if !validAdminPINShape(pin, min) {
		writeAPIError(c, http.StatusBadRequest, "admin_pin_invalid", fmt.Sprintf("admin PIN must be %d to 12 digits", min))
		return
	}
	if confirm != pin {
		writeAPIError(c, http.StatusBadRequest, "admin_pin_mismatch", "the two admin PIN entries differ")
		return
	}
	hash, err := auth.HashPIN(pin)
	if err != nil {
		h.writeStoreError(c, "hash admin PIN", err)
		return
	}
	if err := h.Store.SetAdminPINHash(c.Request.Context(), user.ID, hash); err != nil {
		h.writeStoreError(c, "store admin PIN", err)
		return
	}
	h.limiter.reset("admin:" + sess.UserID)

	if err := h.Auditor.Record(c.Request.Context(), admin.Entry{
		ActorUserID:   sess.UserID,
		ActorDeviceID: sess.DeviceID,
		Action:        adminPINSetAudit,
		TargetKind:    "user",
		TargetID:      user.ID,
		Outcome:       "ok",
		RequestID:     newRequestID(),
		CreatedAt:     now,
	}); err != nil {
		log.Printf("admin audit: set admin PIN: %v", err)
	}
	h.grantElevation(c, sess, now)
}

// grantElevation marks the session unlocked and answers with the expiry. Both
// the verify path and the first-set path end here so the client sees one shape.
func (h *AdminHandlers) grantElevation(c *gin.Context, sess auth.AuthSession, now time.Time) {
	if err := h.Store.SetSessionElevatedAt(c.Request.Context(), sess.ID, now); err != nil {
		h.writeStoreError(c, "elevate session", err)
		return
	}
	ttl, err := h.Policy.Duration("auth.admin_elevation_seconds")
	if err != nil {
		ttl = auth.AdminElevationTTL
	}
	if err := h.Auditor.Record(c.Request.Context(), admin.Entry{
		ActorUserID:   sess.UserID,
		ActorDeviceID: sess.DeviceID,
		Action:        adminElevationAudit,
		TargetKind:    "session",
		TargetID:      sess.ID,
		Outcome:       "ok",
		RequestID:     newRequestID(),
		CreatedAt:     now,
	}); err != nil {
		log.Printf("admin audit: elevate: %v", err)
	}
	c.JSON(http.StatusOK, gin.H{"elevatedUntil": now.Add(ttl)})
}

// Lock drops admin elevation without ending the session.
func (h *AdminHandlers) Lock(c *gin.Context) {
	sess, ok := SessionFrom(c)
	if !ok {
		writeAPIError(c, http.StatusUnauthorized, "unauthenticated", "a valid session is required")
		return
	}
	if err := h.Store.ClearSessionElevatedAt(c.Request.Context(), sess.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		h.writeStoreError(c, "lock session", err)
		return
	}
	if err := h.Auditor.Record(c.Request.Context(), admin.Entry{
		ActorUserID:   sess.UserID,
		ActorDeviceID: sess.DeviceID,
		Action:        "auth.lock",
		TargetKind:    "session",
		TargetID:      sess.ID,
		Outcome:       "ok",
		RequestID:     newRequestID(),
		CreatedAt:     h.now(),
	}); err != nil {
		log.Printf("admin audit: lock: %v", err)
	}
	c.Status(http.StatusNoContent)
}

// Config returns every known setting with its source, class and validation.
func (h *AdminHandlers) Config(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"rows": h.Policy.Rows()})
}

type adminSettingPatch struct {
	Settings []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	} `json:"settings"`
}

// PatchSettings validates every entry, then writes all of them and the audit
// row in one transaction. All-or-nothing is deliberate: a partially applied
// settings form is harder to explain than a rejection.
func (h *AdminHandlers) PatchSettings(c *gin.Context) {
	sess, _ := SessionFrom(c)
	var body adminSettingPatch
	if !decodeAdminBody(c, &body) {
		return
	}
	if len(body.Settings) == 0 {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "at least one setting is required")
		return
	}

	updates := make([]store.AppSettingUpdate, 0, len(body.Settings))
	keys := make([]string, 0, len(body.Settings))
	overrides := make(map[string]string, len(body.Settings))
	for _, setting := range body.Settings {
		value, dtype, err := h.Policy.ValidateWrite(setting.Key, setting.Value)
		if err != nil {
			h.writePolicyError(c, err)
			return
		}
		settingKey, err := h.Policy.SettingKey(setting.Key)
		if err != nil {
			h.writePolicyError(c, err)
			return
		}
		updates = append(updates, store.AppSettingUpdate{Key: settingKey, Value: value, DType: dtype})
		keys = append(keys, settingKey)
		overrides[settingKey] = value
	}
	if err := h.Policy.ValidateBatch(overrides); err != nil {
		h.writePolicyError(c, err)
		return
	}

	now := h.now()
	if err := h.Store.ApplyAppSettings(c.Request.Context(), updates, store.AdminAudit{
		ActorUserID:   sess.UserID,
		ActorDeviceID: sess.DeviceID,
		Action:        "setting.update",
		TargetKind:    "setting",
		TargetID:      strings.Join(keys, ","),
		Outcome:       "ok",
		Detail:        admin.RedactDetail(map[string]any{"settings": keys}),
		RequestID:     newRequestID(),
		CreatedAt:     now,
	}); err != nil {
		h.writeStoreError(c, "apply settings", err)
		return
	}
	if err := h.Policy.Refresh(c.Request.Context()); err != nil {
		log.Printf("admin settings: refresh policy: %v", err)
	}

	rows := make([]config.Value, 0, len(body.Settings))
	for _, setting := range body.Settings {
		value, _, _ := h.Policy.Resolve(setting.Key)
		rows = append(rows, value)
	}
	c.JSON(http.StatusOK, gin.H{"rows": rows})
}

// ResetSetting deletes the household row so the environment or compiled
// default applies again.
func (h *AdminHandlers) ResetSetting(c *gin.Context) {
	sess, _ := SessionFrom(c)
	key := c.Param("key")
	value, _, err := h.Policy.Resolve(key)
	if err != nil {
		h.writePolicyError(c, err)
		return
	}
	if !value.Editable {
		writeAPIError(c, http.StatusBadRequest, "setting_not_editable", "this setting is environment-owned")
		return
	}
	settingKey, err := h.Policy.SettingKey(key)
	if err != nil {
		h.writePolicyError(c, err)
		return
	}
	if err := h.Store.DeleteAppSettingAudited(c.Request.Context(), settingKey, store.AdminAudit{
		ActorUserID:   sess.UserID,
		ActorDeviceID: sess.DeviceID,
		Action:        "setting.reset",
		TargetKind:    "setting",
		TargetID:      settingKey,
		Outcome:       "ok",
		Detail:        admin.RedactDetail(map[string]any{"settings": []string{settingKey}}),
		RequestID:     newRequestID(),
		CreatedAt:     h.now(),
	}); err != nil {
		h.writeStoreError(c, "reset setting", err)
		return
	}
	if err := h.Policy.Refresh(c.Request.Context()); err != nil {
		log.Printf("admin settings: refresh policy: %v", err)
	}
	value, _, _ = h.Policy.Resolve(key)
	c.JSON(http.StatusOK, gin.H{"row": value})
}

// Audit returns newest-first admin audit rows.
func (h *AdminHandlers) Audit(c *gin.Context) {
	limit := defaultAuditLimit
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
			return
		}
		if parsed > maxAuditLimit {
			parsed = maxAuditLimit
		}
		limit = parsed
	}
	before := strings.TrimSpace(c.Query("before"))
	if before != "" {
		if _, err := time.Parse(time.RFC3339Nano, before); err != nil {
			writeAPIError(c, http.StatusBadRequest, "bad_request", "before must be an RFC3339 timestamp")
			return
		}
	}
	entries, err := h.Store.ListAdminAudit(c.Request.Context(), limit, before)
	if err != nil {
		h.writeStoreError(c, "list audit", err)
		return
	}
	rows := make([]adminAuditRow, 0, len(entries))
	for _, entry := range entries {
		row := adminAuditRow{
			ID:            entry.ID,
			ActorUserID:   entry.ActorUserID,
			ActorDeviceID: entry.ActorDeviceID,
			Action:        entry.Action,
			TargetKind:    entry.TargetKind,
			TargetID:      entry.TargetID,
			Outcome:       entry.Outcome,
			RequestID:     entry.RequestID,
			CreatedAt:     entry.CreatedAt.UTC().Format(time.RFC3339Nano),
		}
		if json.Valid([]byte(entry.Detail)) {
			row.Detail = json.RawMessage(entry.Detail)
		} else {
			row.Detail = json.RawMessage("{}")
		}
		rows = append(rows, row)
	}
	c.JSON(http.StatusOK, gin.H{"rows": rows})
}

type adminAuditRow struct {
	ID            string          `json:"id"`
	ActorUserID   string          `json:"actorUserId"`
	ActorDeviceID string          `json:"actorDeviceId"`
	Action        string          `json:"action"`
	TargetKind    string          `json:"targetKind"`
	TargetID      string          `json:"targetId"`
	Outcome       string          `json:"outcome"`
	Detail        json.RawMessage `json:"detail"`
	RequestID     string          `json:"requestId"`
	CreatedAt     string          `json:"createdAt"`
}

func (h *AdminHandlers) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

func (h *AdminHandlers) adminPINMinLength() int {
	value, _, err := h.Policy.Resolve("auth.admin_pin_min_length")
	if err == nil {
		if n, convErr := strconv.Atoi(value.Raw); convErr == nil && n >= 6 && n <= 12 {
			return n
		}
	}
	return 6
}

func (h *AdminHandlers) writePolicyError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, config.ErrUnknownSetting):
		writeAPIError(c, http.StatusBadRequest, "unknown_setting", "unknown setting")
	case errors.Is(err, config.ErrNotEditable):
		writeAPIError(c, http.StatusBadRequest, "setting_not_editable", "this setting is environment-owned")
	case errors.Is(err, config.ErrOutOfRange):
		writeAPIError(c, http.StatusBadRequest, "setting_out_of_range", "setting value is outside its allowed range")
	case errors.Is(err, config.ErrInvalidType):
		writeAPIError(c, http.StatusBadRequest, "setting_invalid_type", "setting value has the wrong type")
	default:
		writeAPIError(c, http.StatusBadRequest, "policy_invalid", "setting value is invalid")
	}
}

func (h *AdminHandlers) writeStoreError(c *gin.Context, op string, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(c, http.StatusNotFound, "not_found", "record not found")
		return
	}
	log.Printf("admin: %s: %v", op, err)
	writeAPIError(c, http.StatusServiceUnavailable, "store_unavailable", "session store unavailable")
}

func decodeAdminBody(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAdminBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(c, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return false
	}
	return true
}

func validAdminPINShape(pin string, minLength int) bool {
	if len(pin) < minLength || len(pin) > 12 {
		return false
	}
	for _, r := range pin {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
