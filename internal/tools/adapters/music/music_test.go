package music_test

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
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
	ctx := context.Background()
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	cases := []struct {
		name       string
		input      string
		actor      auth.AuthSession
		wantCode   string
		wantGain   float64
		wantPrompt bool
	}{
		{"fraction", `{"gain":0.35}`, owner, "", 0.35, false},
		{"clamps high", `{"gain":2.5}`, owner, "", 1, true},
		{"clamps low", `{"gain":-3}`, owner, "", 0, true},
		{"string is bad input", `{"gain":"loud"}`, owner, "bad_input", 0, false},
		{"missing is bad input", `{}`, owner, "bad_input", 0, false},
		// defaultGain is 0.5 and largeGainJump is 0.3, so the guest row must stay
		// inside that band: 0.05 would be a 45-point drop and would need approval,
		// which is covered by the member rows and the dedicated guest test.
		{"guest small nudge", `{"gain":0.55}`, guest, "", 0.55, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each subtest owns its store: gain is persisted per member, so a
			// shared registry makes the result depend on subtest order.
			repo, r := fixture(t)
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
			if tc.wantPrompt {
				if result.Confirmation == nil || result.Confirmation.Prompt == "" {
					t.Fatalf("confirmation = %+v, want a prompt for a large gain jump", result.Confirmation)
				}
				result, err = r.Manager().Approve(result.Confirmation.RequestID, tc.actor)
				if err != nil {
					t.Fatalf("Approve: %v", err)
				}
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

			if tc.actor.UserID != "" {
				stored, err := repo.GetSetting(ctx, tc.actor.UserID, "music.gain")
				if err != nil {
					t.Fatalf("get setting: %v", err)
				}
				persisted, err := strconv.ParseFloat(stored, 64)
				if err != nil || math.Abs(persisted-tc.wantGain) > 1e-9 {
					t.Fatalf("stored gain = %q, want %v", stored, tc.wantGain)
				}
			} else if _, err := repo.GetSetting(ctx, "", "music.gain"); err == nil {
				t.Fatal("guest gain was persisted without a user row")
			}
		})
	}
}

func TestSetGainGuestLargeJumpRequiresConfirmation(t *testing.T) {
	_, r := fixture(t)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	result, err := r.Invoke(context.Background(), "music.set_gain", json.RawMessage(`{"gain":1}`), guest)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if result.Confirmation == nil || result.Confirmation.Prompt == "" {
		t.Fatalf("confirmation = %+v, want a prompt for a large guest gain jump", result.Confirmation)
	}
	if !strings.Contains(result.Confirmation.Prompt, "50%") || !strings.Contains(result.Confirmation.Prompt, "100%") {
		t.Fatalf("prompt = %q, want old and new percentages", result.Confirmation.Prompt)
	}
}

func TestSetGainGuestSmallNudgeExecutes(t *testing.T) {
	_, r := fixture(t)
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	result, err := r.Invoke(context.Background(), "music.set_gain", json.RawMessage(`{"gain":0.55}`), guest)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil || result.Confirmation != nil {
		t.Fatalf("result = %+v, want direct execution for a small guest nudge", result)
	}
}

func TestSetGainMemberLargeJumpRequiresConfirmation(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}

	result, err := r.Invoke(context.Background(), "music.set_gain", json.RawMessage(`{"gain":0.9}`), owner)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("unexpected error: %+v", result.Error)
	}
	if result.Confirmation == nil || result.Confirmation.Prompt == "" {
		t.Fatalf("confirmation = %+v, want a prompt for a large member gain jump", result.Confirmation)
	}
}

func TestMusicSpokenLinesAreBilingual(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	enCtx := lingo.WithLang(context.Background(), lingo.EN)

	// A small nudge runs directly and speaks the confirmed volume.
	ptRun, err := r.Invoke(context.Background(), music.ToolSetGain, json.RawMessage(`{"gain":0.55}`), owner)
	if err != nil {
		t.Fatalf("pt set_gain: %v", err)
	}
	if want := "Volume da música em 55 por cento."; ptRun.Spoken != want {
		t.Fatalf("pt spoken = %q, want %q", ptRun.Spoken, want)
	}
	enRun, err := r.Invoke(enCtx, music.ToolSetGain, json.RawMessage(`{"gain":0.6}`), owner)
	if err != nil {
		t.Fatalf("en set_gain: %v", err)
	}
	if want := "Music volume set to 60 percent."; enRun.Spoken != want {
		t.Fatalf("en spoken = %q, want %q", enRun.Spoken, want)
	}

	// A large jump is destructive and the prompt names both percentages.
	ptConfirm, err := r.Invoke(context.Background(), music.ToolSetGain, json.RawMessage(`{"gain":1}`), owner)
	if err != nil {
		t.Fatalf("pt loud set_gain: %v", err)
	}
	if ptConfirm.Confirmation == nil {
		t.Fatalf("pt loud set_gain was not gated behind confirmation")
	}
	if want := "Aumentar o volume da música de 60% para 100%?"; ptConfirm.Confirmation.Prompt != want {
		t.Fatalf("pt confirm prompt = %q, want %q", ptConfirm.Confirmation.Prompt, want)
	}
	enConfirm, err := r.Invoke(enCtx, music.ToolSetGain, json.RawMessage(`{"gain":0}`), owner)
	if err != nil {
		t.Fatalf("en quiet set_gain: %v", err)
	}
	if enConfirm.Confirmation == nil {
		t.Fatalf("en quiet set_gain was not gated behind confirmation")
	}
	if want := "Set music volume from 60% to 0%?"; enConfirm.Confirmation.Prompt != want {
		t.Fatalf("en confirm prompt = %q, want %q", enConfirm.Confirmation.Prompt, want)
	}
	// Lowering the volume keeps the same numeric prompt in pt-PT.
	ptDown, err := r.Invoke(context.Background(), music.ToolSetGain, json.RawMessage(`{"gain":0}`), owner)
	if err != nil {
		t.Fatalf("pt quiet set_gain: %v", err)
	}
	if ptDown.Confirmation == nil {
		t.Fatalf("pt quiet set_gain was not gated behind confirmation")
	}
	if want := "Baixar o volume da música de 60% para 0%?"; ptDown.Confirmation.Prompt != want {
		t.Fatalf("pt down prompt = %q, want %q", ptDown.Confirmation.Prompt, want)
	}
}
