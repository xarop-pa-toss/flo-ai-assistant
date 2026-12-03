package adaptutil

import (
	"strings"
	"testing"
	"time"
)

func TestClampString(t *testing.T) {
	if got, problem := ClampString("  hello  ", MaxInputRunes); problem != "" || got != "hello" {
		t.Fatalf("ClampString = %q/%q, want hello/no problem", got, problem)
	}
	if _, problem := ClampString("   ", MaxInputRunes); problem == "" {
		t.Fatal("ClampString accepted an empty value")
	}
	if _, problem := ClampString(strings.Repeat("a", MaxInputRunes+1), MaxInputRunes); problem == "" {
		t.Fatal("ClampString accepted a value over the rune cap")
	}
	if _, problem := ClampString(strings.Repeat("é", MaxInputRunes), MaxInputRunes); problem != "" {
		t.Fatal("ClampString counted bytes instead of runes")
	}
}

func TestClampID(t *testing.T) {
	valid := "todo_" + strings.Repeat("a", 32)
	if got, problem := ClampID("todo", valid); problem != "" || got != valid {
		t.Fatalf("ClampID = %q/%q, want %q/no problem", got, problem, valid)
	}
	for _, bad := range []string{"", "todo_missing", "todo_" + strings.Repeat("a", 31), "todo_" + strings.Repeat("A", 32), "cal_" + strings.Repeat("a", 32)} {
		if _, problem := ClampID("todo", bad); problem == "" {
			t.Fatalf("ClampID accepted %q", bad)
		}
	}
}

func TestRequireFuture(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if err := RequireFuture(now, now); err == nil {
		t.Fatal("RequireFuture accepted the current instant")
	}
	if err := RequireFuture(now.Add(-time.Second), now); err == nil {
		t.Fatal("RequireFuture accepted a past time")
	}
	if err := RequireFuture(now.Add(time.Second), now); err != nil {
		t.Fatalf("RequireFuture rejected a future time: %v", err)
	}
}
