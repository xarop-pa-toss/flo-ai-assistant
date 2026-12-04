package music_test

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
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
	music.Register(r, music.Config{Store: repo, DefaultGain: 0.25})
	return repo, r
}

func TestSetGainTable(t *testing.T) {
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
		{"guest is allowed", `{"gain":0.55}`, guest, "", 0.55},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, r := fixture(t)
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
}

// TestSetGainIsNotConfirmationGated pins the stateless contract: no jump, guest
// or member, is destructive enough to prompt, because the server owns no
// playback level to protect.
func TestSetGainIsNotConfirmationGated(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	guest := auth.AuthSession{Role: auth.RoleGuest, DeviceID: "dev_guest"}

	for _, actor := range []auth.AuthSession{owner, guest} {
		result, err := r.Invoke(context.Background(), music.ToolSetGain, json.RawMessage(`{"gain":1}`), actor)
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		if result.Error != nil {
			t.Fatalf("unexpected error: %+v", result.Error)
		}
		if result.Confirmation != nil {
			t.Fatalf("confirmation = %+v, want none for a stateless gain intent", result.Confirmation)
		}
	}
}

func TestMusicSpokenLinesAreBilingual(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	enCtx := lingo.WithLang(context.Background(), lingo.EN)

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
}

func TestMusicQueryLengthIsCapped(t *testing.T) {
	_, r := fixture(t)
	owner := auth.AuthSession{UserID: "u_owner", Role: auth.RoleOwner, DeviceID: "dev_owner"}
	long := strings.Repeat("a", 201)
	for _, name := range []string{"music.find", music.ToolPlay} {
		result, err := r.Invoke(context.Background(), name, json.RawMessage(`{"query":"`+long+`"}`), owner)
		if err != nil {
			t.Fatalf("Invoke %s: %v", name, err)
		}
		if result.Error == nil || result.Error.Code != "bad_input" {
			t.Fatalf("%s error = %+v, want bad_input for a 201-rune query", name, result.Error)
		}
		if !strings.Contains(result.Error.Message, "200") {
			t.Fatalf("%s message = %q, want the 200-rune cap named", name, result.Error.Message)
		}
	}
}
