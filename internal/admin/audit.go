// Package admin holds the admin console's audit log contract. It is separate
// from internal/httpapi so non-HTTP writers (future CLI or maintenance jobs)
// use exactly the same redaction rules.
package admin

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// Entry is one admin action. Detail is a structured, already-non-secret map:
// callers must pass names, keys and outcomes, never a PIN, a hash or a secret
// value. Writer still redacts as defence in depth.
type Entry struct {
	ActorUserID   string
	ActorDeviceID string
	Action        string
	TargetKind    string
	TargetID      string
	Outcome       string
	Detail        map[string]any
	RequestID     string
	CreatedAt     time.Time
}

// Writer appends admin audit rows. A missing store makes Record a no-op so the
// handler path degrades to an error response rather than panicking.
type Writer struct {
	Store *store.Store
}

// Record writes one audit row. It returns a store error so a mutation can fail
// closed when the audit cannot be written.
func (w *Writer) Record(ctx context.Context, entry Entry) error {
	if w == nil || w.Store == nil {
		return nil
	}
	return w.Store.AppendAdminAudit(ctx, store.AdminAudit{
		ActorUserID:   entry.ActorUserID,
		ActorDeviceID: entry.ActorDeviceID,
		Action:        entry.Action,
		TargetKind:    entry.TargetKind,
		TargetID:      entry.TargetID,
		Outcome:       entry.Outcome,
		Detail:        RedactDetail(entry.Detail),
		RequestID:     entry.RequestID,
		CreatedAt:     entry.CreatedAt,
	})
}

// RedactDetail serialises an audit detail map after replacing any entry whose
// key names a secret. The result is what lands in admin_audit.detail, so it is
// the last line of defence against a PIN or hash reaching the log.
func RedactDetail(detail map[string]any) string {
	if len(detail) == 0 {
		return "{}"
	}
	redacted := make(map[string]any, len(detail))
	for key, value := range detail {
		if sensitiveKey(key) {
			redacted[key] = "[redacted]"
			continue
		}
		redacted[key] = value
	}
	encoded, err := json.Marshal(redacted)
	if err != nil {
		return "{}"
	}
	const maxDetailBytes = 4096
	if len(encoded) > maxDetailBytes {
		return `{"truncated":true}`
	}
	return string(encoded)
}

func sensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, fragment := range []string{"pin", "hash", "secret", "token", "password", "credential", "key"} {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}
