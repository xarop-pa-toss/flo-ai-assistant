package admin_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/admin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

func newAuditStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "audit.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return store.New(db)
}

func TestRecordRedactsAndPersists(t *testing.T) {
	repo := newAuditStore(t)
	writer := &admin.Writer{Store: repo}
	now := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)

	err := writer.Record(context.Background(), admin.Entry{
		ActorUserID:   "usr_owner",
		ActorDeviceID: "tablet",
		Action:        "user.create",
		TargetKind:    "user",
		TargetID:      "usr_guest",
		Outcome:       "ok",
		RequestID:     "req_audit_test",
		CreatedAt:     now,
		Detail: map[string]any{
			"pin":         "482196",
			"pinHash":     "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
			"apiKey":      "sk-super-secret",
			"displayName": "Guest",
			"settings":    []string{"chat.model"},
		},
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	rows, err := repo.ListAdminAudit(context.Background(), 10, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.ActorUserID != "usr_owner" || row.ActorDeviceID != "tablet" || row.Action != "user.create" {
		t.Errorf("row identity = %+v", row)
	}
	if row.Outcome != "ok" || row.RequestID != "req_audit_test" || row.TargetID != "usr_guest" {
		t.Errorf("row outcome/request/target = %+v", row)
	}
	if !row.CreatedAt.Equal(now) {
		t.Errorf("createdAt = %s, want %s", row.CreatedAt, now)
	}

	for _, secret := range []string{"482196", "argon2id", "sk-super-secret"} {
		if strings.Contains(row.Detail, secret) {
			t.Errorf("detail leaked %q: %s", secret, row.Detail)
		}
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(row.Detail), &detail); err != nil {
		t.Fatalf("detail is not JSON: %v (%s)", err, row.Detail)
	}
	for _, key := range []string{"pin", "pinHash", "apiKey"} {
		if detail[key] != "[redacted]" {
			t.Errorf("detail[%s] = %v, want [redacted]", key, detail[key])
		}
	}
	if detail["displayName"] != "Guest" {
		t.Errorf("non-secret detail lost: %+v", detail)
	}
	if _, ok := detail["settings"]; !ok {
		t.Errorf("non-secret list detail lost: %+v", detail)
	}
}

func TestRecordEmptyDetailIsJSONObject(t *testing.T) {
	repo := newAuditStore(t)
	writer := &admin.Writer{Store: repo}
	if err := writer.Record(context.Background(), admin.Entry{Action: "auth.lock", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("record: %v", err)
	}
	rows, err := repo.ListAdminAudit(context.Background(), 10, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 || rows[0].Detail != "{}" {
		t.Fatalf("rows = %+v, want one row with {} detail", rows)
	}
}

func TestRedactDetailTruncatesOversizedValues(t *testing.T) {
	detail := admin.RedactDetail(map[string]any{"note": strings.Repeat("x", 5000)})
	if detail != `{"truncated":true}` {
		t.Errorf("oversized detail = %s, want truncation marker", detail)
	}
}

func TestListAdminAuditOrdersNewestFirstAndPages(t *testing.T) {
	repo := newAuditStore(t)
	writer := &admin.Writer{Store: repo}
	base := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if err := writer.Record(context.Background(), admin.Entry{
			Action:    "setting.update",
			TargetID:  string(rune('a' + i)),
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}

	rows, err := repo.ListAdminAudit(context.Background(), 2, "")
	if err != nil {
		t.Fatalf("list page: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("page length = %d, want 2", len(rows))
	}
	if rows[0].TargetID != "c" || rows[1].TargetID != "b" {
		t.Errorf("order = %s,%s, want c,b", rows[0].TargetID, rows[1].TargetID)
	}

	before := base.Add(time.Minute).UTC().Format(time.RFC3339Nano)
	rows, err = repo.ListAdminAudit(context.Background(), 10, before)
	if err != nil {
		t.Fatalf("list before: %v", err)
	}
	if len(rows) != 1 || rows[0].TargetID != "a" {
		t.Errorf("before page = %+v, want only a", rows)
	}
}
