// Package music provides playback-related settings tools.
package music

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolSetGain = "music.set_gain"
	gainKey     = "music.gain"
)

// SetGainInput is the input for music.set_gain.
type SetGainInput struct {
	Gain *float64 `json:"gain"`
}

// SetGain stores a clamped per-user playback gain.
type SetGain struct {
	Store *store.Store
}

func (SetGain) Name() string { return ToolSetGain }

func (t SetGain) Run(ctx context.Context, in SetGainInput, actor auth.AuthSession) (tools.ToolResult, error) {
	if in.Gain == nil || math.IsNaN(*in.Gain) || math.IsInf(*in.Gain, 0) {
		return adaptutil.BadInput(ToolSetGain, "gain must be a finite number"), nil
	}
	gain := *in.Gain
	if gain < 0 {
		gain = 0
	}
	if gain > 1 {
		gain = 1
	}
	if strings.TrimSpace(actor.UserID) != "" && actor.Role != auth.RoleGuest && t.Store != nil {
		if err := t.Store.SetSetting(ctx, actor.UserID, gainKey, strconv.FormatFloat(gain, 'f', -1, 64)); err != nil {
			return adaptutil.Internal(ToolSetGain, "could not save music volume"), nil
		}
	}
	return adaptutil.Result(ToolSetGain, "Music volume set to "+strconv.Itoa(int(math.Round(gain*100)))+" percent.", map[string]any{"gain": gain}), nil
}

// Register adds the music tools to the registry.
func Register(r *tools.Registry, st *store.Store) {
	if r == nil {
		return
	}
	tools.Register(r, SetGain{Store: st}, tools.Spec{
		Name:         ToolSetGain,
		Description:  "Set the current user's music playback gain between 0 and 1.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"gain": map[string]any{"type": "number", "description": "Gain from 0.0 to 1.0; values outside are clamped."},
			},
			"required": []any{"gain"},
		},
	})
}
