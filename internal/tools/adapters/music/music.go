// Package music provides playback-related settings tools.
package music

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolSetGain = "music.set_gain"
	gainKey     = "music.gain"
	// defaultGain is the room-level gain assumed until a set_gain runs.
	defaultGain = 0.5
	// largeGainJump is the delta (both directions) that counts as destructive.
	// Smaller nudges stay harmless so household members can fine-tune.
	largeGainJump = 0.3
)

// SetGainInput is the input for music.set_gain.
type SetGainInput struct {
	Gain *float64 `json:"gain"`
}

// SetGain stores a clamped per-user playback gain and tracks the room-level
// gain so a large jump can require confirmation.
type SetGain struct {
	Store *store.Store

	mu      sync.Mutex
	current float64
	known   bool
}

func (*SetGain) Name() string { return ToolSetGain }

func (t *SetGain) Run(ctx context.Context, in SetGainInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	gain, err := clampGain(in.Gain)
	if err != nil {
		return adaptutil.BadInput(lang, ToolSetGain, err.Error()), nil
	}
	if strings.TrimSpace(actor.UserID) != "" && actor.Role != auth.RoleGuest && t.Store != nil {
		if err := t.Store.SetSetting(ctx, actor.UserID, gainKey, strconv.FormatFloat(gain, 'f', -1, 64)); err != nil {
			return adaptutil.Internal(lang, ToolSetGain, "could not save music volume"), nil
		}
	}
	t.setCurrent(gain)
	percent := strconv.Itoa(int(math.Round(gain * 100)))
	return adaptutil.Result(ToolSetGain,
		lingo.T(lang, "Volume da música em "+percent+" por cento.", "Music volume set to "+percent+" percent."),
		map[string]any{"gain": gain}), nil
}

// needsConfirmation treats a large gain jump in either direction as
// destructive. The prompt names the old and new percentages.
func (t *SetGain) needsConfirmation(ctx context.Context, raw json.RawMessage, _ auth.AuthSession) (bool, string) {
	var in SetGainInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return false, ""
	}
	gain, err := clampGain(in.Gain)
	if err != nil {
		return false, ""
	}
	old := t.roomGain()
	if math.Abs(gain-old) < largeGainJump {
		return false, ""
	}
	lang := lingo.FromContext(ctx)
	oldPercent, newPercent := int(math.Round(old*100)), int(math.Round(gain*100))
	// PT distinguishes raising from lowering the volume; EN keeps one prompt.
	if newPercent >= oldPercent {
		return true, lingo.T(lang,
			fmt.Sprintf("Aumentar o volume da música de %d%% para %d%%?", oldPercent, newPercent),
			fmt.Sprintf("Set music volume from %d%% to %d%%?", oldPercent, newPercent))
	}
	return true, lingo.T(lang,
		fmt.Sprintf("Baixar o volume da música de %d%% para %d%%?", oldPercent, newPercent),
		fmt.Sprintf("Set music volume from %d%% to %d%%?", oldPercent, newPercent))
}

func (t *SetGain) roomGain() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.known {
		return defaultGain
	}
	return t.current
}

func (t *SetGain) setCurrent(gain float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.current = gain
	t.known = true
}

func clampGain(raw *float64) (float64, error) {
	if raw == nil || math.IsNaN(*raw) || math.IsInf(*raw, 0) {
		return 0, fmt.Errorf("gain must be a finite number")
	}
	gain := *raw
	if gain < 0 {
		gain = 0
	}
	if gain > 1 {
		gain = 1
	}
	return gain, nil
}

// Register adds the music tools to the registry.
func Register(r *tools.Registry, st *store.Store) {
	if r == nil {
		return
	}
	gain := &SetGain{Store: st}
	tools.Register(r, gain, tools.Spec{
		Name:              ToolSetGain,
		Description:       "Set the current user's music playback gain between 0 and 1.",
		GuestAllowed:      true,
		NeedsConfirmation: gain.needsConfirmation,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"gain": map[string]any{"type": "number", "description": "Gain from 0.0 to 1.0; values outside are clamped."},
			},
			"required": []any{"gain"},
		},
	})
}
