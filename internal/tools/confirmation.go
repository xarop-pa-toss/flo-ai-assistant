package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
)

const (
	defaultConfirmationTTL   = 5 * time.Minute
	defaultConfirmationLimit = 100
	// confirmationPerActorLimit keeps one actor from filling the global store
	// and evicting another member's pending call.
	confirmationPerActorLimit = 10
	// confirmationMaxInputBytes bounds the copied tool input held per call.
	confirmationMaxInputBytes = 4 << 10
	confirmationRunTimeout    = 30 * time.Second
)

// PendingCall is one destructive invocation waiting for explicit approval.
// The executable closure is intentionally unexported so callers cannot run a
// pending tool without going through Manager.Approve.
type PendingCall struct {
	RequestID     string
	Tool          string
	Prompt        string
	ActorUserID   string
	ActorDeviceID string
	Input         json.RawMessage
	// Lang is the turn language captured when the call was queued, so the
	// approval/cancel acknowledgement and the executed tool speak the same
	// language as the request that queued them.
	Lang      lingo.Lang
	CreatedAt time.Time
	ExpiresAt time.Time

	run func(ctx context.Context, actor auth.AuthSession) (ToolResult, error)
}

// Manager is an in-memory, single-use confirmation store. Pending calls are
// bound to the approving actor's user id and device id.
type Manager struct {
	mu      sync.Mutex
	pending map[string]PendingCall
	ttl     time.Duration
	limit   int
	now     func() time.Time
}

// ManagerOption configures a Manager.
type ManagerOption func(*Manager)

// WithManagerTTL changes how long pending confirmations live.
func WithManagerTTL(ttl time.Duration) ManagerOption {
	return func(m *Manager) {
		if ttl > 0 {
			m.ttl = ttl
		}
	}
}

// WithManagerLimit changes the maximum number of pending confirmations.
func WithManagerLimit(limit int) ManagerOption {
	return func(m *Manager) {
		if limit > 0 {
			m.limit = limit
		}
	}
}

// WithManagerClock injects a clock for tests.
func WithManagerClock(now func() time.Time) ManagerOption {
	return func(m *Manager) {
		if now != nil {
			m.now = now
		}
	}
}

// NewManager returns a confirmation manager with a 5 minute TTL and a
// 100-entry bound.
func NewManager(opts ...ManagerOption) *Manager {
	m := &Manager{
		pending: make(map[string]PendingCall),
		ttl:     defaultConfirmationTTL,
		limit:   defaultConfirmationLimit,
		now:     time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

// Add stores a pending call. It returns false when the call has no request
// id, no actor binding, or an oversized input. Old entries are evicted to
// honor both the global and per-actor bounds.
func (m *Manager) Add(call PendingCall) bool {
	if m == nil || strings.TrimSpace(call.RequestID) == "" {
		return false
	}
	if strings.TrimSpace(call.ActorUserID) == "" || strings.TrimSpace(call.ActorDeviceID) == "" {
		return false
	}
	if len(call.Input) > confirmationMaxInputBytes {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
	now := m.now()
	call.CreatedAt = now
	call.ExpiresAt = now.Add(m.ttl)
	m.pending[call.RequestID] = call
	for m.actorCountLocked(call.ActorUserID) > confirmationPerActorLimit {
		m.evictOldestForActorLocked(call.ActorUserID)
	}
	for len(m.pending) > m.limit {
		m.evictOldestLocked()
	}
	return true
}

// Pending returns a pending call by request id. Expired calls are treated as
// absent.
func (m *Manager) Pending(requestID string) (PendingCall, bool) {
	if m == nil {
		return PendingCall{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
	call, ok := m.pending[requestID]
	if !ok {
		return PendingCall{}, false
	}
	return call, true
}

// Approve checks ownership binding, removes the pending call, and executes it
// exactly once. A missing, expired, or differently-bound call returns
// confirmation_not_found without revealing which case occurred.
func (m *Manager) Approve(requestID string, actor auth.AuthSession) (ToolResult, error) {
	if m == nil {
		return confirmationNotFound(requestID), nil
	}
	m.mu.Lock()
	m.gcLocked()
	call, ok := m.pending[requestID]
	if !ok || !boundTo(call, actor) {
		m.mu.Unlock()
		return confirmationNotFound(requestID), nil
	}
	delete(m.pending, requestID)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(lingo.WithLang(context.Background(), call.Lang), confirmationRunTimeout)
	defer cancel()
	result, err := call.run(ctx, actor)
	if err != nil {
		return ToolResult{}, err
	}
	finalizeResult(&result, call.RequestID, call.Tool)
	return result, nil
}

// Cancel drops a pending call without executing it. The result is a typed
// acknowledgement; no tool code and no store write occurs.
func (m *Manager) Cancel(requestID string, actor auth.AuthSession) ToolResult {
	if m == nil {
		return confirmationNotFound(requestID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
	call, ok := m.pending[requestID]
	if !ok || !boundTo(call, actor) {
		return confirmationNotFound(requestID)
	}
	delete(m.pending, requestID)
	return ToolResult{
		RequestID: call.RequestID,
		Tool:      call.Tool,
		Spoken:    lingo.T(call.Lang, "Está bem, não vou fazer isso.", "Okay, I won't do that."),
		Detail:    json.RawMessage("{}"),
	}
}

// GC removes expired calls and enforces the entry limit.
func (m *Manager) GC() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked()
}

func (m *Manager) gcLocked() {
	now := m.now()
	for id, call := range m.pending {
		if !call.ExpiresAt.IsZero() && !now.Before(call.ExpiresAt) {
			delete(m.pending, id)
		}
	}
	for len(m.pending) > m.limit {
		m.evictOldestLocked()
	}
}

func (m *Manager) evictOldestLocked() {
	var oldestID string
	var oldest time.Time
	for id, call := range m.pending {
		if oldestID == "" || call.CreatedAt.Before(oldest) {
			oldestID = id
			oldest = call.CreatedAt
		}
	}
	if oldestID != "" {
		delete(m.pending, oldestID)
	}
}

func (m *Manager) actorCountLocked(actorID string) int {
	count := 0
	for _, call := range m.pending {
		if call.ActorUserID == actorID {
			count++
		}
	}
	return count
}

func (m *Manager) evictOldestForActorLocked(actorID string) {
	oldestID := ""
	var oldest time.Time
	for id, call := range m.pending {
		if call.ActorUserID != actorID {
			continue
		}
		if oldestID == "" || call.CreatedAt.Before(oldest) {
			oldestID = id
			oldest = call.CreatedAt
		}
	}
	if oldestID != "" {
		delete(m.pending, oldestID)
	}
}

// confirmationActorID is the identity a pending call is bound to. Members
// bind by user id; guests have no user row, so they bind by device id.
func confirmationActorID(actor auth.AuthSession) string {
	if id := strings.TrimSpace(actor.UserID); id != "" {
		return id
	}
	return strings.TrimSpace(actor.DeviceID)
}

func boundTo(call PendingCall, actor auth.AuthSession) bool {
	return call.ActorUserID == confirmationActorID(actor) && call.ActorDeviceID == actor.DeviceID
}

func confirmationNotFound(requestID string) ToolResult {
	return ToolResult{
		RequestID: requestID,
		Spoken:    lingo.T(lingo.PT, "Essa confirmação já não está disponível.", "That confirmation is no longer available."),
		Detail:    json.RawMessage("{}"),
		Error: &ToolError{
			Code:    "confirmation_not_found",
			Message: "confirmation not found",
		},
	}
}
