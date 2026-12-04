// Package music provides playback and volume tools: the local library and the
// configured radio streams are resolved here, but the browser plays the bytes.
package music

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolSetGain = "music.set_gain"
	ToolPlay    = "music.play"
	ToolStop    = "music.stop"
	gainKey     = "music.gain"
	// defaultGain is the room-level gain assumed until a set_gain runs.
	defaultGain = 0.5
	// largeGainJump is the delta (both directions) that counts as destructive.
	// Smaller nudges stay harmless so household members can fine-tune.
	largeGainJump = 0.3
	// gainNoticeSlack keeps float formatting from announcing a notice at an
	// exact default (0.25 parses back as 0.25000000000000006 in some paths).
	gainNoticeSlack = 0.001
	// minQueryRunes is the shortest library query worth searching.
	minQueryRunes = 2
	// maxQueryRunes caps a spoken query before it reaches the tokenizer: a
	// pasted paragraph must not drive per-channel set rebuilding.
	maxQueryRunes = 200
	// unambiguousLead is the confidence gap above which the runner-up is so far
	// behind that offering alternatives is noise (and costs a second match).
	unambiguousLead = 12
	// maxTrackedGains bounds the per-actor baseline map. Like the PIN limiter,
	// eviction is lazy and bounded rather than a background sweep.
	maxTrackedGains = 64
)

// sourceRef is the wire shape every music detail uses for a station: the
// frontend reads detail.source.id and detail.source.label, so a bare id string
// there renders as no source at all.
type sourceRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// SetGainInput is the input for music.set_gain.
type SetGainInput struct {
	Gain *float64 `json:"gain"`
}

// SetGain stores a clamped per-user playback gain and tracks the room-level
// gain so a large jump can require confirmation. The jump is measured against
// the last value the same actor confirmed, so two actors cannot each make a
// sub-threshold nudge and together move the room far past the prompt; a value
// that slipped under the threshold never becomes the next comparison point,
// which also stops one actor walking the gain up in small steps.
type SetGain struct {
	Store *store.Store

	mu      sync.Mutex
	current float64
	known   bool
	// anchors is the per-actor comparison baseline behind the jump check; the
	// room-wide current stays the real playback gain.
	anchors map[string]float64
	order   []string
	// pending marks gains the actor was just asked to approve, so Run only
	// moves the anchor for a value that actually went through a prompt.
	pending map[string]float64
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
	key := actorKey(actor)
	if asked, ok := t.takePending(key); ok && asked == gain {
		t.setAnchor(key, gain)
	}
	t.apply(gain)
	percent := strconv.Itoa(int(math.Round(gain * 100)))
	return adaptutil.Result(ToolSetGain,
		lingo.T(lang, "Volume da música em "+percent+" por cento.", "Music volume set to "+percent+" percent."),
		map[string]any{"gain": gain}), nil
}

// actorKey names the baseline owner: the member id when signed in, otherwise
// the guest device. A guest has no user row, so the device is its only stable
// identity across a session.
func actorKey(actor auth.AuthSession) string {
	if id := strings.TrimSpace(actor.UserID); id != "" {
		return "u:" + id
	}
	return "d:" + strings.TrimSpace(actor.DeviceID)
}

// needsConfirmation treats a large gain jump in either direction as
// destructive. The prompt names the old and new percentages.
func (t *SetGain) needsConfirmation(ctx context.Context, raw json.RawMessage, actor auth.AuthSession) (bool, string) {
	var in SetGainInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return false, ""
	}
	gain, err := clampGain(in.Gain)
	if err != nil {
		return false, ""
	}
	key := actorKey(actor)
	// The prompt always names what the room is playing right now; the gate
	// itself uses the actor's own baseline.
	shown := t.roomGain()
	last, tracked := t.anchor(key)
	if !tracked {
		if actor.Role == auth.RoleGuest {
			// A guest has no persisted setting to fall back on, so its first
			// write always asks.
			t.markPending(key, gain)
			return true, gainPrompt(ctx, shown, gain)
		}
		// A member's first write is measured from the process default, never
		// from a level another actor walked the room up to.
		last = defaultGain
	}
	if math.Abs(gain-last) < largeGainJump {
		return false, ""
	}
	t.markPending(key, gain)
	return true, gainPrompt(ctx, shown, gain)
}

func gainPrompt(ctx context.Context, old, gain float64) string {
	lang := lingo.FromContext(ctx)
	oldPercent, newPercent := int(math.Round(old*100)), int(math.Round(gain*100))
	// PT distinguishes raising from lowering the volume; EN keeps one prompt.
	if newPercent >= oldPercent {
		return lingo.T(lang,
			fmt.Sprintf("Aumentar o volume da música de %d%% para %d%%?", oldPercent, newPercent),
			fmt.Sprintf("Set music volume from %d%% to %d%%?", oldPercent, newPercent))
	}
	return lingo.T(lang,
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

func (t *SetGain) anchor(key string) (float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	gain, ok := t.anchors[key]
	return gain, ok
}

func (t *SetGain) markPending(key string, gain float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == nil {
		t.pending = make(map[string]float64, maxTrackedGains)
	}
	t.pending[key] = gain
}

func (t *SetGain) takePending(key string) (float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	gain, ok := t.pending[key]
	delete(t.pending, key)
	return gain, ok
}

// setAnchor records the value the actor just confirmed, so a rejected prompt
// never becomes the next comparison point. Eviction is
// first-in-first-out once the map is full, the same bounded shape as the PIN
// limiter: bounded memory, no background sweeper.
func (t *SetGain) setAnchor(key string, gain float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.anchors == nil {
		t.anchors = make(map[string]float64, maxTrackedGains)
	}
	if _, tracked := t.anchors[key]; !tracked {
		if len(t.order) >= maxTrackedGains {
			delete(t.anchors, t.order[0])
			t.order = t.order[1:]
		}
		t.order = append(t.order, key)
	}
	t.anchors[key] = gain
}

// apply records the room-wide gain, which stays the real playback level.
func (t *SetGain) apply(gain float64) {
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

// PlayInput is the input for music.play. Both fields are optional: a source id
// wins over a library query, and a lone configured stream is the fallback.
type PlayInput struct {
	Source string `json:"source"`
	Query  string `json:"query"`
	// Favourites plays a random station the member saved with
	// music.favourite. It is a member-only behaviour even though play itself
	// is guest-allowed.
	Favourites bool `json:"favourites"`
}

// Play resolves one stream or library track for the browser to play. It is a
// read: nothing is written, so it never needs confirmation.
type Play struct {
	Library     *musiclib.Library
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	// TokenKey signs the short-lived query token on local track URLs. It
	// derives from the deployment data key, so no extra secret is configured.
	TokenKey []byte
}

func (*Play) Name() string { return ToolPlay }

// playDetail is the wire shape the frontend consumes.
type playDetail struct {
	Kind        string  `json:"kind"`
	URL         string  `json:"url"`
	Label       string  `json:"label"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	CurrentGain float64 `json:"currentGain"`
	DefaultGain float64 `json:"defaultGain"`
	GainNotice  bool    `json:"gainNotice"`
	// Alternatives lists up to three other stations the query also matched.
	Alternatives []alternative `json:"alternatives,omitempty"`
}

func (t *Play) Run(ctx context.Context, in PlayInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	current, def, notice := t.gains(ctx, actor)

	if in.Favourites {
		if actor.Role == auth.RoleGuest || strings.TrimSpace(actor.UserID) == "" {
			return adaptutil.Error(ToolPlay, "guest_tool_denied", "guests have no favourites",
				lingo.T(lang, "Os favoritos são privados. Entra com o teu PIN para os usar.", "Favourites are private. Sign in with your PIN to use them.")), nil
		}
		source, ok, err := t.randomFavourite(ctx, actor.UserID)
		if err != nil {
			return adaptutil.Internal(lang, ToolPlay, "could not read the favourites"), nil
		}
		if !ok {
			return adaptutil.Error(ToolPlay, "not_found", "the member has no favourites",
				lingo.T(lang, "Ainda não tens favoritos. Diz-me uma estação para guardar.", "You have no favourites yet. Tell me a station to save.")), nil
		}
		return streamResult(lang, source, current, def, notice, nil), nil
	}

	if sourceID := strings.TrimSpace(in.Source); sourceID != "" {
		source, ok := t.sourceByID(sourceID)
		if !ok {
			return adaptutil.Error(ToolPlay, "bad_input", unknownSourceMessage(sourceID, t.Sources),
				lingo.T(lang, "Não tenho essa estação. "+sourceChoicesPT(t.Sources), "I don't have that station. "+sourceChoicesEN(t.Sources))), nil
		}
		return streamResult(lang, source, current, def, notice, nil), nil
	}

	if query := strings.TrimSpace(in.Query); query != "" {
		if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
			return adaptutil.Error(ToolPlay, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
				lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que queres ouvir.", "Give me between two letters and a short phrase of what you want to hear.")), nil
		}
		candidates := t.candidates(query, actor)
		if len(candidates) == 0 {
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no track or station matching %q", query),
				lingo.T(lang, "Não encontrei essa música nem essa estação.", "I couldn't find that track or station.")), nil
		}
		top := candidates[0]
		if top.kind == "track" {
			return t.trackResult(lang, top.track, actor, current, def, notice, t.alternativesFor(query, top, candidates)), nil
		}
		return streamResult(lang, top.source, current, def, notice, t.alternativesFor(query, top, candidates)), nil
	}

	if len(t.Sources) == 1 {
		return streamResult(lang, t.Sources[0], current, def, notice, nil), nil
	}
	if len(t.Sources) == 0 {
		return adaptutil.Error(ToolPlay, "bad_input", "no stream sources are configured and no query was given",
			lingo.T(lang, "Não tenho estações configuradas. Diz-me o nome da música que queres ouvir.", "No stations are configured. Tell me the name of the track you want to hear.")), nil
	}
	return adaptutil.Error(ToolPlay, "bad_input", "say which source to play; available source ids: "+sourceIDs(t.Sources),
		lingo.T(lang, "Diz-me o que queres ouvir. "+sourceChoicesPT(t.Sources), "Tell me what to play. "+sourceChoicesEN(t.Sources))), nil
}

// gains resolves the actor's stored gain. Guests always hear the default and
// never trigger the notice.
func (t *Play) gains(ctx context.Context, actor auth.AuthSession) (current, def float64, notice bool) {
	def = t.DefaultGain
	if math.IsNaN(def) || math.IsInf(def, 0) || def < 0 || def > 1 {
		def = config.DefaultMusicGain
	}
	current = def
	if actor.Role == auth.RoleGuest {
		return def, def, false
	}
	if strings.TrimSpace(actor.UserID) != "" && t.Store != nil {
		if raw, err := t.Store.GetSetting(ctx, actor.UserID, gainKey); err == nil {
			if stored, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil && !math.IsNaN(stored) && !math.IsInf(stored, 0) {
				current = math.Min(math.Max(stored, 0), 1)
			}
		}
	}
	return current, def, current > def+gainNoticeSlack
}

// sourceByID resolves a configured station. The live catalogue is consulted
// first so a channel whose ice host was re-elected, or was added by a refresh
// after startup, still plays from its current URL.
func (t *Play) sourceByID(id string) (config.MusicSource, bool) {
	if t.Catalogue != nil {
		if source, ok := t.Catalogue.Source(id); ok {
			return source, true
		}
	}
	for _, source := range t.Sources {
		if strings.EqualFold(strings.TrimSpace(source.ID), id) {
			return source, true
		}
	}
	return config.MusicSource{}, false
}

// randomFavourite picks one saved station at random, skipping ids that are no
// longer configured so a stale favourite cannot break playback.
func (t *Play) randomFavourite(ctx context.Context, userID string) (config.MusicSource, bool, error) {
	if t.Store == nil {
		return config.MusicSource{}, false, nil
	}
	saved, err := t.Store.ListMusicFavourites(ctx, userID)
	if err != nil {
		return config.MusicSource{}, false, err
	}
	known := make([]config.MusicSource, 0, len(saved))
	for _, favourite := range saved {
		if source, ok := t.sourceByID(favourite.SourceID); ok {
			known = append(known, source)
		}
	}
	if len(known) == 0 {
		return config.MusicSource{}, false, nil
	}
	return known[rand.IntN(len(known))], true, nil
}

func streamResult(lang lingo.Lang, source config.MusicSource, current, def float64, notice bool, alternatives []alternative) tools.ToolResult {
	return adaptutil.Result(ToolPlay,
		withAlternatives(lang, lingo.T(lang, "A tocar "+source.Label+".", "Playing "+source.Label+"."), alternatives),
		playDetail{
			Kind:         "stream",
			URL:          source.URL,
			Label:        source.Label,
			CurrentGain:  current,
			DefaultGain:  def,
			GainNotice:   notice,
			Alternatives: alternatives,
		})
}

// withAlternatives lets Flo mention one or two other options without turning
// the answer into a catalogue dump.
func withAlternatives(lang lingo.Lang, spoken string, alternatives []alternative) string {
	if len(alternatives) == 0 {
		return spoken
	}
	labels := make([]string, 0, len(alternatives))
	for _, option := range alternatives {
		labels = append(labels, option.Label)
	}
	return spoken + " " + lingo.T(lang,
		"Também tenho "+joinNatural(labels, "e")+".", "I also have "+joinNatural(labels, "and")+".")
}

// trackResult builds the signed play URL for one local track. The token is
// what lets the browser play audio.src: it cannot attach the X-Flo-Device
// header, so the URL itself proves the track, user, and device for five
// minutes.
func (t *Play) trackResult(lang lingo.Lang, track musiclib.Track, actor auth.AuthSession, current, def float64, notice bool, alternatives []alternative) tools.ToolResult {
	label := track.Title
	if track.Artist != "" {
		label = track.Title + " — " + track.Artist
	}
	spoken := lingo.T(lang, "A tocar "+label+".", "Playing "+label+".")
	if track.Artist == "" {
		spoken = lingo.T(lang, "A tocar \""+track.Title+"\".", "Playing \""+track.Title+"\".")
	}
	token, err := musiclib.SignTrackToken(t.TokenKey, track.ID, actor.UserID, actor.DeviceID, time.Now().Add(musiclib.TrackTokenTTL))
	if err != nil {
		return adaptutil.Internal(lang, ToolPlay, "could not sign the track URL")
	}
	return adaptutil.Result(ToolPlay, withAlternatives(lang, spoken, alternatives), playDetail{
		Kind:         "track",
		URL:          "/api/music/track/" + track.ID + "?t=" + token,
		Label:        label,
		Title:        track.Title,
		Artist:       track.Artist,
		CurrentGain:  current,
		DefaultGain:  def,
		GainNotice:   notice,
		Alternatives: alternatives,
	})
}

func sourceIDs(sources []config.MusicSource) string {
	if len(sources) <= 8 {
		ids := make([]string, 0, len(sources))
		for _, source := range sources {
			ids = append(ids, source.ID)
		}
		return strings.Join(ids, ", ")
	}
	ids := make([]string, 0, 6)
	for _, source := range sources[:6] {
		ids = append(ids, source.ID)
	}
	return strings.Join(ids, ", ") + fmt.Sprintf(", … (+%d more)", len(sources)-6)
}

func unknownSourceMessage(id string, sources []config.MusicSource) string {
	return fmt.Sprintf("unknown source %q; valid sources: %s", id, sourceIDs(sources))
}

// sourceChoicesPT/EN name the stations in a sentence Flo can say aloud.
func sourceChoicesPT(sources []config.MusicSource) string {
	if len(sources) == 0 {
		return ""
	}
	if len(sources) > 5 {
		return fmt.Sprintf("Tenho %s e mais %d estações.", joinLabels(sources[:3]), len(sources)-3)
	}
	return "Tenho " + joinLabels(sources) + "."
}

func sourceChoicesEN(sources []config.MusicSource) string {
	if len(sources) == 0 {
		return ""
	}
	if len(sources) > 5 {
		return fmt.Sprintf("I have %s and %d more stations.", joinLabels(sources[:3]), len(sources)-3)
	}
	return "I have " + joinLabels(sources) + "."
}

func joinLabels(sources []config.MusicSource) string {
	labels := make([]string, 0, len(sources))
	for _, source := range sources {
		labels = append(labels, source.Label)
	}
	return strings.Join(labels, ", ")
}

// StopInput is the input for music.stop.
type StopInput struct{}

// Stop halts whatever the browser is playing. It is harmless.
type Stop struct{}

func (*Stop) Name() string { return ToolStop }

func (*Stop) Run(ctx context.Context, _ StopInput, _ auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	return adaptutil.Result(ToolStop,
		lingo.T(lang, "Parei a música.", "Stopped the music."),
		map[string]any{"action": "stop"}), nil
}

// Config wires the music tools to the scanned library and the configured
// stations. DataKey is the deployment key the track URL tokens derive from.
type Config struct {
	Library     *musiclib.Library
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	DataKey     []byte
}

// Register adds the music tools to the registry.
func Register(r *tools.Registry, cfg Config) {
	if r == nil {
		return
	}
	gain := &SetGain{Store: cfg.Store}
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
	play := &Play{Library: cfg.Library, Sources: cfg.Sources, Catalogue: cfg.Catalogue, DefaultGain: cfg.DefaultGain, Store: cfg.Store, TokenKey: musiclib.TrackTokenKey(cfg.DataKey)}
	tools.Register(r, play, tools.Spec{
		Name:         ToolPlay,
		Description:  "Play a station by source id, a local track by title/artist, or the best match for a mood/genre query. Also plays a random favourite when favourites is true.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":     map[string]any{"type": "string", "description": "Configured stream id, for example tsf, comercial, or somafm-groovesalad."},
				"query":      map[string]any{"type": "string", "description": "Track title, artist, station name, genre, or mood."},
				"favourites": map[string]any{"type": "boolean", "description": "Play a random station the signed-in member saved; members only."},
			},
		},
	})
	find := &Find{Catalogue: cfg.Catalogue}
	tools.Register(r, find, tools.Spec{
		Name:         ToolFind,
		Description:  "List up to six SomaFM stations matching a genre, mood, or description, without playing anything.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Genre, mood, or station name, for example \"soul ou jazz\"."},
			},
			"required": []any{"query"},
		},
	})
	favourite := &Favourite{Store: cfg.Store, Sources: cfg.Sources}
	tools.Register(r, favourite, tools.Spec{
		Name:         ToolFavourite,
		Description:  "Save a configured station to the signed-in member's private favourites.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source": map[string]any{"type": "string", "description": "Configured stream id to save."},
			},
			"required": []any{"source"},
		},
	})
	unfavourite := &Unfavourite{Store: cfg.Store, Sources: cfg.Sources}
	tools.Register(r, unfavourite, tools.Spec{
		Name:         ToolUnfavourite,
		Description:  "Remove a station from the signed-in member's private favourites.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source": map[string]any{"type": "string", "description": "Configured stream id to remove."},
			},
			"required": []any{"source"},
		},
	})
	favourites := &Favourites{Store: cfg.Store, Sources: cfg.Sources}
	tools.Register(r, favourites, tools.Spec{
		Name:         ToolFavourites,
		Description:  "List the signed-in member's private favourite stations.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	})
	nowPlaying := &NowPlaying{Catalogue: cfg.Catalogue, Library: cfg.Library, Sources: cfg.Sources}
	tools.Register(r, nowPlaying, tools.Spec{
		Name:         ToolNowPlaying,
		Description:  "Report the current track on a SomaFM station; other sources return unsupported.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source": map[string]any{"type": "string", "description": "Configured stream id, for example somafm-groovesalad."},
			},
		},
	})
	stop := &Stop{}
	tools.Register(r, stop, tools.Spec{
		Name:         ToolStop,
		Description:  "Stop the music currently playing in the browser.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	})
}
