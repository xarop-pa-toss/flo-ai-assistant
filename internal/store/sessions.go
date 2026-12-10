package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const sessionSelect = `
SELECT s.id, COALESCE(s.user_id, ''), COALESCE(u.role, 'guest'), s.device_id, s.mode,
       s.expires_at, s.authorized_at, s.created_at, COALESCE(s.admin_elevated_at, ''),
       COALESCE(u.is_admin, 0)
FROM sessions s
LEFT JOIN users u ON u.id = s.user_id`

// CreateSession inserts a session row. A blank UserID stores NULL, which marks
// the row as a guest session.
func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	if sess.ID == "" || sess.DeviceID == "" || sess.Mode == "" {
		return errors.New("store: session requires id, device id, and mode")
	}
	var userID any
	if sess.UserID != "" {
		userID = sess.UserID
	}
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO sessions (id, user_id, device_id, mode, expires_at, authorized_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, userID, sess.DeviceID, sess.Mode,
		formatTime(sess.ExpiresAt), formatTime(sess.AuthorizedAt), formatTime(sess.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var (
		sess                                       Session
		expiresAt, authorizedAt, created, elevated string
		admin                                      int
	)
	if err := row.Scan(
		&sess.ID, &sess.UserID, &sess.Role, &sess.DeviceID, &sess.Mode,
		&expiresAt, &authorizedAt, &created, &elevated, &admin,
	); err != nil {
		return Session{}, err
	}
	var err error
	if sess.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return Session{}, err
	}
	if sess.AuthorizedAt, err = parseTime(authorizedAt); err != nil {
		return Session{}, err
	}
	if sess.CreatedAt, err = parseTime(created); err != nil {
		return Session{}, err
	}
	if elevated != "" {
		if sess.ElevatedAt, err = parseTime(elevated); err != nil {
			return Session{}, err
		}
		sess.AdminElevatedAt = sess.ElevatedAt
	}
	sess.Admin = admin == 1
	return sess, nil
}

// SessionByID loads a session and its account role. Missing rows return
// ErrNotFound.
func (s *Store) SessionByID(ctx context.Context, id string) (Session, error) {
	row := s.db.QueryRowContext(ctx, sessionSelect+` WHERE s.id = ?`, id)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("select session: %w", err)
	}
	return sess, nil
}

// SessionForUserDevice returns the newest unexpired session for a member,
// device, and mode. Guests use UserID "".
func (s *Store) SessionForUserDevice(ctx context.Context, userID, deviceID, mode string, now time.Time) (Session, error) {
	query := sessionSelect + `
 WHERE s.user_id IS NULL AND ? = '' AND s.device_id = ? AND s.mode = ?
   AND julianday(s.expires_at) > julianday(?)
 ORDER BY s.created_at DESC LIMIT 1`
	args := []any{userID, deviceID, mode, formatTime(now)}
	if userID != "" {
		query = sessionSelect + `
 WHERE s.user_id = ? AND s.device_id = ? AND s.mode = ?
   AND julianday(s.expires_at) > julianday(?)
 ORDER BY s.created_at DESC LIMIT 1`
	}
	row := s.db.QueryRowContext(ctx, query, args...)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("select session for device: %w", err)
	}
	return sess, nil
}

// ClearSessionElevatedAt drops the session's admin elevation without ending
// the session.
func (s *Store) ClearSessionElevatedAt(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET admin_elevated_at = '' WHERE id = ?`, id,
	)
	if err != nil {
		return fmt.Errorf("clear session elevation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count cleared sessions: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetSessionElevatedAt records when the owner unlocked the admin console.
func (s *Store) SetSessionElevatedAt(ctx context.Context, id string, at time.Time) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE sessions SET admin_elevated_at = ? WHERE id = ?`,
		formatTime(at), id,
	)
	if err != nil {
		return fmt.Errorf("set session elevation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count elevated sessions: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchSession extends expiry and refreshes the authorization timestamp.
func (s *Store) TouchSession(ctx context.Context, id string, expiresAt, authorizedAt time.Time) error {
	res, err := s.db.ExecContext(
		ctx,
		`UPDATE sessions SET expires_at = ?, authorized_at = ? WHERE id = ?`,
		formatTime(expiresAt), formatTime(authorizedAt), id,
	)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count touched sessions: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSession removes one session. Missing rows are not an error so explicit
// lock is idempotent.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteSessionsForUser removes every session for an account.
func (s *Store) DeleteSessionsForUser(ctx context.Context, userID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}

// DeleteSessionsForDevice removes every session bound to a device. It is used
// when a different member authorizes on the same device.
func (s *Store) DeleteSessionsForDevice(ctx context.Context, deviceID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE device_id = ?`, deviceID); err != nil {
		return fmt.Errorf("delete device sessions: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes sessions whose expiry is at or before now.
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(
		ctx,
		`DELETE FROM sessions WHERE julianday(expires_at) <= julianday(?)`,
		formatTime(now),
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count expired sessions: %w", err)
	}
	return n, nil
}
