package tools

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

func pendingCall(id, userID, deviceID string, count *int32) PendingCall {
	return PendingCall{
		RequestID:     id,
		Tool:          "test.write",
		Prompt:        "Write?",
		ActorUserID:   userID,
		ActorDeviceID: deviceID,
		Input:         json.RawMessage(`{}`),
		run: func(context.Context, auth.AuthSession) (ToolResult, error) {
			atomic.AddInt32(count, 1)
			return ToolResult{Spoken: "wrote", Detail: json.RawMessage(`{}`)}, nil
		},
	}
}

func TestManagerRejectsUnboundOrOversizedCalls(t *testing.T) {
	m := NewManager()
	var count int32
	oversized := pendingCall("req_3", "u_owner", "dev_owner", &count)
	oversized.Input = json.RawMessage(`"` + string(make([]byte, 4<<10)) + `"`)

	cases := []struct {
		name string
		call PendingCall
	}{
		{"empty user", pendingCall("req_1", "", "dev_owner", &count)},
		{"empty device", pendingCall("req_2", "u_owner", "", &count)},
		{"oversized input", oversized},
	}
	for _, tc := range cases {
		if m.Add(tc.call) {
			t.Fatalf("%s: Add returned true, want rejection", tc.name)
		}
	}
}

func TestManagerExpiryUsesInjectedClock(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var count int32
	m := NewManager(
		WithManagerTTL(time.Minute),
		WithManagerClock(func() time.Time { return now }),
	)
	if !m.Add(pendingCall("req_exp", "u_owner", "dev_owner", &count)) {
		t.Fatal("Add returned false")
	}

	now = now.Add(time.Minute) // exactly at the expiry boundary
	if _, ok := m.Pending("req_exp"); ok {
		t.Fatal("pending call survived its expiry boundary")
	}
	result, err := m.Approve("req_exp", auth.AuthSession{UserID: "u_owner", DeviceID: "dev_owner", Role: auth.RoleOwner})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if result.Error == nil || result.Error.Code != "confirmation_not_found" {
		t.Fatalf("error = %+v, want confirmation_not_found", result.Error)
	}
	if atomic.LoadInt32(&count) != 0 {
		t.Fatalf("count = %d, want expired call never executed", count)
	}
}

func TestManagerCapsPendingCallsPerActor(t *testing.T) {
	m := NewManager()
	var count int32
	ids := make([]string, 12)
	for i := range ids {
		ids[i] = "req_a_" + string(rune('a'+i))
		if !m.Add(pendingCall(ids[i], "u_a", "dev_a", &count)) {
			t.Fatalf("Add A %d returned false", i)
		}
	}
	if !m.Add(pendingCall("req_b", "u_b", "dev_b", &count)) {
		t.Fatal("Add B returned false")
	}

	pendingA := 0
	for _, id := range ids {
		if _, ok := m.Pending(id); ok {
			pendingA++
		}
	}
	if pendingA != 10 {
		t.Fatalf("pending for actor A = %d, want per-actor cap 10", pendingA)
	}
	if _, ok := m.Pending("req_b"); !ok {
		t.Fatal("actor B's pending call was evicted by actor A")
	}
	if _, ok := m.Pending(ids[0]); ok {
		t.Fatal("oldest call for actor A was not evicted")
	}
}
