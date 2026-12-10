package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// AdminAudit is one admin-console action record. It deliberately has no
// foreign key to users: the record of who deleted whom must survive the
// deletion, and it is never touched by the 15-day retention sweep.
type AdminAudit struct {
	ID            string
	ActorUserID   string
	ActorDeviceID string
	Action        string
	TargetKind    string
	TargetID      string
	Outcome       string
	Detail        string
	RequestID     string
	CreatedAt     time.Time
}

// AppendAdminAudit records one admin action.
func (s *Store) AppendAdminAudit(ctx context.Context, entry AdminAudit) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_audit (
			id, actor_user_id, actor_device_id, action, target_kind,
			target_id, outcome, detail, request_id, created_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auditID(entry), entry.ActorUserID, entry.ActorDeviceID, entry.Action,
		entry.TargetKind, entry.TargetID, entry.Outcome, auditDetail(entry.Detail),
		entry.RequestID, formatTime(auditCreatedAt(entry)),
	); err != nil {
		return fmt.Errorf("append admin audit: %w", err)
	}
	return nil
}

// ListAdminAudit returns newest-first audit rows, optionally older than the
// before cursor.
func (s *Store) ListAdminAudit(ctx context.Context, limit int, before string) ([]AdminAudit, error) {
	query := `SELECT id, actor_user_id, actor_device_id, action, target_kind,
	                 target_id, outcome, detail, request_id, created_at
	          FROM admin_audit`
	args := []any{}
	if before != "" {
		query += ` WHERE julianday(created_at) < julianday(?)`
		args = append(args, before)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list admin audit: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var entries []AdminAudit
	for rows.Next() {
		var (
			entry     AdminAudit
			createdAt string
		)
		if err := rows.Scan(
			&entry.ID, &entry.ActorUserID, &entry.ActorDeviceID, &entry.Action,
			&entry.TargetKind, &entry.TargetID, &entry.Outcome, &entry.Detail,
			&entry.RequestID, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("scan admin audit: %w", err)
		}
		if entry.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, fmt.Errorf("parse admin audit time: %w", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate admin audit: %w", err)
	}
	return entries, nil
}

func appendAdminAuditTx(ctx context.Context, tx *sql.Tx, entry AdminAudit) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO admin_audit (
			id, actor_user_id, actor_device_id, action, target_kind,
			target_id, outcome, detail, request_id, created_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auditID(entry), entry.ActorUserID, entry.ActorDeviceID, entry.Action,
		entry.TargetKind, entry.TargetID, entry.Outcome, auditDetail(entry.Detail),
		entry.RequestID, formatTime(auditCreatedAt(entry)),
	); err != nil {
		return fmt.Errorf("append admin audit: %w", err)
	}
	return nil
}

func auditID(entry AdminAudit) string {
	if entry.ID != "" {
		return entry.ID
	}
	id, err := newID("aud")
	if err != nil {
		return "aud_" + formatTime(time.Now().UTC())
	}
	return id
}

func auditCreatedAt(entry AdminAudit) time.Time {
	if entry.CreatedAt.IsZero() {
		return time.Now().UTC()
	}
	return entry.CreatedAt
}

func auditDetail(detail string) string {
	if strings.TrimSpace(detail) == "" {
		return "{}"
	}
	return detail
}
