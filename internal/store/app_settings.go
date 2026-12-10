package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GetAppSetting returns a deployment-wide setting. The boolean reports whether
// the row exists; an absent row means "use the environment default".
func (s *Store) GetAppSetting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx,
		`SELECT value FROM app_settings WHERE key = ?`, key,
	).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get app setting: %w", err)
	}
	return value, true, nil
}

// SetAppSetting upserts a deployment-wide setting. updatedBy records the owner
// account that last changed it and never contains a secret value.
func (s *Store) SetAppSetting(ctx context.Context, key, value, updatedBy string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("store: app setting requires key")
	}
	updatedAt := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value, dtype, updated_by, updated_at)
		 VALUES (?, ?, 'string', ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   value = excluded.value,
		   updated_by = excluded.updated_by,
		   updated_at = excluded.updated_at`,
		key, value, updatedBy, updatedAt,
	); err != nil {
		return fmt.Errorf("set app setting: %w", err)
	}
	return nil
}

// DeleteAppSetting removes a deployment-wide setting. Missing rows are not an
// error so resetting a setting is idempotent.
func (s *Store) DeleteAppSetting(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete app setting: %w", err)
	}
	return nil
}

// ProviderUsage is one local per-turn allowance record. The provider's usage
// export is day-granular, so the 5-hour window is computed from these rows.
type ProviderUsage struct {
	At        time.Time
	Model     string
	Allowance float64
	CostUSD   float64
}

// RecordProviderUsage appends one per-turn allowance record.
func (s *Store) RecordProviderUsage(ctx context.Context, at time.Time, model string, allowance, costUSD float64) error {
	id, err := newID("pu")
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO provider_usage (id, at, model, allowance, cost_usd) VALUES (?, ?, ?, ?, ?)`,
		id, formatTime(at), model, allowance, costUSD,
	); err != nil {
		return fmt.Errorf("insert provider usage: %w", err)
	}
	return nil
}

// ProviderUsageSince returns every per-turn record at or after since.
func (s *Store) ProviderUsageSince(ctx context.Context, since time.Time) ([]ProviderUsage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT at, model, allowance, cost_usd FROM provider_usage
		 WHERE julianday(at) >= julianday(?) ORDER BY at`,
		formatTime(since),
	)
	if err != nil {
		return nil, fmt.Errorf("select provider usage: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ProviderUsage
	for rows.Next() {
		var (
			raw       string
			row       ProviderUsage
			allowance float64
		)
		if err := rows.Scan(&raw, &row.Model, &allowance, &row.CostUSD); err != nil {
			return nil, fmt.Errorf("scan provider usage: %w", err)
		}
		at, err := parseTime(raw)
		if err != nil {
			return nil, err
		}
		row.At = at
		row.Allowance = allowance
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate provider usage: %w", err)
	}
	return out, nil
}

// AppSetting is one deployment-wide settings row. The value is the raw stored
// representation; interpretation belongs to internal/config.
type AppSetting struct {
	Key       string
	Value     string
	DType     string
	UpdatedBy string
	UpdatedAt string
}

// ListAppSettings returns every deployment-wide row. The resolver caches this
// view; callers must not treat it as a live stream.
func (s *Store) ListAppSettings(ctx context.Context) ([]AppSetting, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT key, value, dtype, updated_by, updated_at FROM app_settings ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("list app settings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var settings []AppSetting
	for rows.Next() {
		var row AppSetting
		if err := rows.Scan(&row.Key, &row.Value, &row.DType, &row.UpdatedBy, &row.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan app setting: %w", err)
		}
		settings = append(settings, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate app settings: %w", err)
	}
	return settings, nil
}

// AppSettingUpdate is one validated settings write.
type AppSettingUpdate struct {
	Key   string
	Value string
	DType string
}

// ApplyAppSettings writes every update and the audit row in one transaction.
// A settings PATCH is all-or-nothing: a failure leaves the previous values in
// place and leaves no audit row claiming success.
func (s *Store) ApplyAppSettings(ctx context.Context, updates []AppSettingUpdate, audit AdminAudit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin settings update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	updatedAt := formatTime(time.Now().UTC())
	for _, update := range updates {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO app_settings (key, value, dtype, updated_by, updated_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET
			   value = excluded.value,
			   dtype = excluded.dtype,
			   updated_by = excluded.updated_by,
			   updated_at = excluded.updated_at`,
			update.Key, update.Value, update.DType, audit.ActorUserID, updatedAt,
		); err != nil {
			return fmt.Errorf("update app setting %s: %w", update.Key, err)
		}
	}
	if err := appendAdminAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit settings update: %w", err)
	}
	return nil
}

// DeleteAppSettingAudited removes one row and records the reset in the same
// transaction. Missing rows are not an error, matching DeleteAppSetting.
func (s *Store) DeleteAppSettingAudited(ctx context.Context, key string, audit AdminAudit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin setting reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete app setting: %w", err)
	}
	if err := appendAdminAuditTx(ctx, tx, audit); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit setting reset: %w", err)
	}
	return nil
}
