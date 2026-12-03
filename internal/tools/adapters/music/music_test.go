package music_test

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
)

func fixture(t *testing.T) (*store.Store, *tools.Registry) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "music.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	if err := repo.CreateUser(context.Background(), store.User{
		ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: "unused",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	r := tools.NewRegistry()
	music.Register(r, repo)
	return repo, r
}

func TestSetGainTable(t *testing.T) {
	repo, r := fixture(t)
	ctx := context.Background()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	cases := []struct {
		name     string
		input    string
		actor    auth.AuthSession
		wantCode string
		wantGain float64
	}{
		{"fraction", `{"gain":0.35}`, owner, "", 0.35},
		{"clamps high", `{"gain":2.5}`, owner, "", 1},
		{"clamps low", `{"gain":-3}`, owner, "", 0},
		{"string is bad input", `{"gain":"loud"}`, owner, "bad_input", 0},
		{"missing is bad input", `{}`, owner, "bad_input", 0},
		{"guest is allowed", `{"gain":0.4}`, guest, "", 0.4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := r.Invoke(ctx, "music.set_gain", json.RawMessage(tc.input), tc.actor)
			if err != nil {
				t.Fatalf("Invoke: %v", err)
			}
			if tc.wantCode != "" {
				if result.Error == nil || result.Error.Code != tc.wantCode {
					t.Fatalf("error = %+v, want %q", result.Error, tc.wantCode)
				}
				return
			}
			if result.Error != nil {
				t.Fatalf("unexpected error: %+v", result.Error)
			}
			var detail struct {
				Gain float64 `json:"gain"`
			}
			if err := json.Unmarshal(result.Detail, &detail); err != nil {
				t.Fatalf("decode detail: %v", err)
			}
			if math.Abs(detail.Gain-tc.wantGain) > 1e-9 {
				t.Fatalf("gain = %v, want %v", detail.Gain, tc.wantGain)
			}
		})
	}

	stored, err := repo.GetSetting(ctx, "u_owner", "music.gain")
	if err != nil {
		t.Fatalf("get setting: %v", err)
	}
	if stored != "0" {
		t.Fatalf("stored gain = %q, want the last member value 0", stored)
	}
	if _, err := repo.GetSetting(ctx, "", "music.gain"); err == nil {
		t.Fatal("guest gain was persisted without a user row")
	}
}
