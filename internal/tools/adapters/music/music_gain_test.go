package music_test

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

type gainDetail struct {
	Gain    float64 `json:"gain"`
	Percent int     `json:"percent"`
}

func invokeGain(t *testing.T, r *tools.Registry, input string, actor auth.AuthSession) (tools.ToolResult, gainDetail) {
	t.Helper()
	result, err := r.Invoke(context.Background(), music.ToolSetGain, json.RawMessage(input), actor)
	if err != nil {
		t.Fatalf("Invoke %s: %v", input, err)
	}
	var detail gainDetail
	if result.Error == nil {
		if err := json.Unmarshal(result.Detail, &detail); err != nil {
			t.Fatalf("decode detail %s: %v", result.Detail, err)
		}
	}
	return result, detail
}

func TestSetGainDeltaUsesStoredLevel(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	if err := repo.SetMusicGain(ctx, "u_owner", 20); err != nil {
		t.Fatalf("seed stored gain: %v", err)
	}

	result, detail := invokeGain(t, r, `{"delta":0.10}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if math.Abs(detail.Gain-0.30) > 1e-9 || detail.Percent != 30 {
		t.Fatalf("detail = %+v, want 0.30 and 30 percent", detail)
	}
	if percent, ok, _ := repo.MusicGain(ctx, "u_owner"); !ok || percent != 30 {
		t.Fatalf("stored gain = %d, %v; want 30, true", percent, ok)
	}

	// The next step starts from the level the first one persisted.
	_, detail = invokeGain(t, r, `{"delta":0.10}`, owner)
	if math.Abs(detail.Gain-0.40) > 1e-9 || detail.Percent != 40 {
		t.Fatalf("second step detail = %+v, want 0.40 and 40 percent", detail)
	}
}

func TestSetGainDeltaClamps(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	if err := repo.SetMusicGain(ctx, "u_owner", 95); err != nil {
		t.Fatalf("seed high gain: %v", err)
	}
	_, detail := invokeGain(t, r, `{"delta":0.10}`, owner)
	if detail.Gain != 1 || detail.Percent != 100 {
		t.Fatalf("high clamp detail = %+v, want 1 and 100 percent", detail)
	}

	if err := repo.SetMusicGain(ctx, "u_owner", 5); err != nil {
		t.Fatalf("seed low gain: %v", err)
	}
	_, detail = invokeGain(t, r, `{"delta":-0.10}`, owner)
	if detail.Gain != 0 || detail.Percent != 0 {
		t.Fatalf("low clamp detail = %+v, want 0 and 0 percent", detail)
	}
}

func TestSetGainAbsolutePersists(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, detail := invokeGain(t, r, `{"gain":0.35}`, owner)
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if math.Abs(detail.Gain-0.35) > 1e-9 || detail.Percent != 35 {
		t.Fatalf("detail = %+v, want 0.35 and 35 percent", detail)
	}
	if percent, ok, _ := repo.MusicGain(ctx, "u_owner"); !ok || percent != 35 {
		t.Fatalf("stored gain = %d, %v; want 35, true", percent, ok)
	}
}

func TestSetGainGuestIsStateless(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	_, detail := invokeGain(t, r, `{"delta":0.10}`, guest)
	if math.Abs(detail.Gain-0.35) > 1e-9 || detail.Percent != 35 {
		t.Fatalf("guest detail = %+v, want 0.35 computed from the 0.25 default", detail)
	}
	if _, ok, _ := repo.MusicGain(ctx, "u_owner"); ok {
		t.Fatal("guest write persisted a member row")
	}
}

func TestSetGainRejectsBothOrNeither(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	for _, input := range []string{`{}`, `{"gain":0.5,"delta":0.1}`} {
		result, _ := invokeGain(t, r, input, owner)
		if result.Error == nil || result.Error.Code != "bad_input" {
			t.Fatalf("%s error = %+v, want bad_input", input, result.Error)
		}
		if result.Spoken == "" {
			t.Fatalf("%s has no spoken fallback", input)
		}
	}
}
