package telemetry

import (
	"context"
	"database/sql"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// Sweeper runs the retention sweep at most once at a time. The scheduler uses
// it so a daily tick cannot overlap an operator-triggered sweep.
type Sweeper struct {
	db    *sql.DB
	days  int
	slots chan struct{}
	sweep func(ctx context.Context, db *sql.DB, now time.Time, retentionDays int) (store.RetentionResult, error)
}

// NewSweeper returns a single-flight retention sweeper. retentionDays <= 0
// falls back to the store default.
func NewSweeper(db *sql.DB, retentionDays int) *Sweeper {
	if retentionDays <= 0 {
		retentionDays = store.DefaultRetentionDays
	}
	return &Sweeper{
		db:    db,
		days:  retentionDays,
		slots: make(chan struct{}, 1),
		sweep: store.SweepRetention,
	}
}

// RunOnce sweeps the retention window. It reports ran=false without an error
// when another sweep holds the single-flight slot, so a caller can log
// "skipped" instead of queueing a duplicate run. Retention is calendar-based:
// the sweep anchors on midnight UTC of the current day, so the store cutoff is
// midnight UTC of today-retentionDays whatever time the sweep happens to run.
// A row exactly retentionDays old therefore survives, and one a second older
// is removed by the same sweep.
func (s *Sweeper) RunOnce(ctx context.Context, now time.Time) (store.RetentionResult, bool, error) {
	if s == nil || s.db == nil {
		return store.RetentionResult{}, false, nil
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return store.RetentionResult{}, false, nil
	}
	result, err := s.sweep(ctx, s.db, calendarDay(now), s.days)
	return result, true, err
}

// calendarDay returns midnight UTC of t's calendar day in UTC.
func calendarDay(t time.Time) time.Time {
	utc := t.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}
