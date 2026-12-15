// Package music provides playback and volume tools: configured radio streams
// and the household music server are resolved here, but the browser plays the bytes.
package music

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolSetGain = "music.set_gain"
	ToolPlay    = "music.play"
	ToolStop    = "music.stop"
	// minQueryRunes is the shortest remote library query worth searching.
	minQueryRunes = 2
	// maxQueryRunes caps a spoken query before it reaches the tokenizer: a
	// pasted paragraph must not drive per-channel set rebuilding.
	maxQueryRunes = 200
	// unambiguousLead is the confidence gap above which the runner-up is so far
	// behind that offering alternatives is noise (and costs a second match).
	unambiguousLead = 12
	// remoteSourceID names the household music server in music.play source
	// lookups. It is not a station: the bytes arrive through the signed proxy.
	remoteSourceID = "navidrome"
	// remoteSearchLimit bounds a remote lookup before titles are disambiguated.
	remoteSearchLimit = 8
	// remoteChoiceLimit caps how many remote titles are read out at once.
	remoteChoiceLimit = 3
)

// sourceRef is the wire shape every music detail uses for a station: the
// frontend reads detail.source.id and detail.source.label, so a bare id string
// there renders as no source at all.
type sourceRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// SetGainInput is the input for music.set_gain. Gain and Delta are mutually
// exclusive: Gain is an absolute fraction and Delta a relative step.
type SetGainInput struct {
	Gain  *float64 `json:"gain"`
	Delta *float64 `json:"delta"`
}

// SetGain owns the current playback level per member: the server stores the
// percent a voice command or the player UI sets, and the browser applies it.
// Guests stay stateless and compute from the configured default.
type SetGain struct {
	Store       *store.Store
	DefaultGain float64
}

func (*SetGain) Name() string { return ToolSetGain }

func (t *SetGain) Run(ctx context.Context, in SetGainInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if (in.Gain == nil) == (in.Delta == nil) {
		return adaptutil.BadInput(lang, ToolSetGain, "set exactly one of gain or delta"), nil
	}
	if in.Gain != nil && (math.IsNaN(*in.Gain) || math.IsInf(*in.Gain, 0)) {
		return adaptutil.BadInput(lang, ToolSetGain, "gain must be a finite number"), nil
	}
	if in.Delta != nil && (math.IsNaN(*in.Delta) || math.IsInf(*in.Delta, 0)) {
		return adaptutil.BadInput(lang, ToolSetGain, "delta must be a finite number"), nil
	}

	current, err := t.currentGain(ctx, actor)
	if err != nil {
		return adaptutil.Internal(lang, ToolSetGain, "could not read the current music gain"), nil
	}
	gain := current
	if in.Gain != nil {
		gain = *in.Gain
	} else {
		gain += *in.Delta
	}
	if gain < 0 {
		gain = 0
	}
	if gain > 1 {
		gain = 1
	}
	percent := int(math.Round(gain * 100))

	if strings.TrimSpace(actor.UserID) != "" && t.Store != nil {
		if err := t.Store.SetMusicGain(ctx, actor.UserID, percent); err != nil {
			return adaptutil.Internal(lang, ToolSetGain, "could not save the music gain"), nil
		}
	}

	level := strconv.Itoa(percent)
	return adaptutil.Result(ToolSetGain,
		lingo.T(lang, "Volume da música em "+level+" por cento.", "Music volume set to "+level+" percent."),
		map[string]any{"gain": float64(percent) / 100, "percent": percent}), nil
}

// currentGain resolves the level a step starts from: the member's stored
// percent, or the configured default when there is no row, no store, or the
// actor is a guest.
func (t *SetGain) currentGain(ctx context.Context, actor auth.AuthSession) (float64, error) {
	def := t.DefaultGain
	if math.IsNaN(def) || math.IsInf(def, 0) || def < 0 || def > 1 {
		def = config.DefaultMusicGain
	}
	if strings.TrimSpace(actor.UserID) == "" || t.Store == nil {
		return def, nil
	}
	percent, ok, err := t.Store.MusicGain(ctx, actor.UserID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return def, nil
	}
	return float64(percent) / 100, nil
}

// PlayInput is the input for music.play. A source id wins, then a song id or
// free query, and a lone configured stream is the fallback.
type PlayInput struct {
	Source string `json:"source"`
	Query  string `json:"query"`
	// SongID plays one song of the household music server by the id a Soulbeet
	// lookup returned. MCP song ids are Navidrome ids, so no search is needed.
	SongID string `json:"song_id"`
	// Favourites plays a random station the member saved with
	// music.favourite. It is a member-only behaviour even though play itself
	// is guest-allowed.
	Favourites bool `json:"favourites"`
}

// Play resolves one stream or remote track for the browser to play. It is a
// read: nothing is written, so it never needs confirmation.
type Play struct {
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	// TokenKey signs the short-lived query token on remote track URLs. It
	// derives from the deployment data key, so no extra secret is configured.
	TokenKey []byte
	// Remote searches the household music server. It is consulted only for the
	// owner, whose account it uses.
	Remote *navidrome.Client
}

func (*Play) Name() string { return ToolPlay }

// playDetail is the wire shape the frontend consumes.
type playDetail struct {
	Kind        string  `json:"kind"`
	URL         string  `json:"url"`
	Label       string  `json:"label"`
	Title       string  `json:"title"`
	Artist      string  `json:"artist"`
	DefaultGain float64 `json:"defaultGain"`
	// CurrentGain is the server-owned level for this member; guests get the
	// same value as DefaultGain.
	CurrentGain float64 `json:"currentGain"`
	// Alternatives lists up to three other stations the query also matched.
	Alternatives []alternative `json:"alternatives,omitempty"`
}

func (t *Play) Run(ctx context.Context, in PlayInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	// The browser applies the server-owned level; defaultGain stays published
	// for a fresh playback where no level has been stored yet.
	def := t.DefaultGain
	if math.IsNaN(def) || math.IsInf(def, 0) || def < 0 || def > 1 {
		def = config.DefaultMusicGain
	}
	current := def
	if strings.TrimSpace(actor.UserID) != "" && t.Store != nil {
		percent, ok, err := t.Store.MusicGain(ctx, actor.UserID)
		if err != nil {
			return adaptutil.Internal(lang, ToolPlay, "could not read the music gain"), nil
		}
		if ok {
			current = float64(percent) / 100
		}
	}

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
		return streamResult(lang, source, def, current, nil), nil
	}

	if songID := strings.TrimSpace(in.SongID); songID != "" {
		return t.playRemoteSong(ctx, lang, songID, actor, def, current), nil
	}

	if sourceID := strings.TrimSpace(in.Source); sourceID != "" {
		if strings.EqualFold(sourceID, remoteSourceID) {
			return t.playRemoteSource(ctx, lang, in.Query, actor, def, current), nil
		}
		source, ok := t.sourceByID(sourceID)
		if !ok {
			return adaptutil.Error(ToolPlay, "bad_input", unknownSourceMessage(sourceID, t.Sources),
				lingo.T(lang, "Não tenho essa estação. "+sourceChoicesPT(t.Sources), "I don't have that station. "+sourceChoicesEN(t.Sources))), nil
		}
		return streamResult(lang, source, def, current, nil), nil
	}

	if query := strings.TrimSpace(in.Query); query != "" {
		if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
			return adaptutil.Error(ToolPlay, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
				lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que queres ouvir.", "Give me between two letters and a short phrase of what you want to hear.")), nil
		}
		candidates := t.candidates(query)
		if len(candidates) == 0 {
			if result, found := t.playRemote(ctx, lang, query, actor, def, current); found {
				return result, nil
			}
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no track or station matching %q", query),
				lingo.T(lang, "Não encontrei essa música nem essa estação.", "I couldn't find that track or station.")), nil
		}
		top := candidates[0]
		return streamResult(lang, top.source, def, current, t.alternativesFor(query, top, candidates)), nil
	}

	if len(t.Sources) == 1 {
		return streamResult(lang, t.Sources[0], def, current, nil), nil
	}
	if len(t.Sources) == 0 {
		return adaptutil.Error(ToolPlay, "bad_input", "no stream sources are configured and no query was given",
			lingo.T(lang, "Não tenho estações configuradas. Diz-me o nome da música que queres ouvir.", "No stations are configured. Tell me the name of the track you want to hear.")), nil
	}
	return adaptutil.Error(ToolPlay, "bad_input", "say which source to play; available source ids: "+sourceIDs(t.Sources),
		lingo.T(lang, "Diz-me o que queres ouvir. "+sourceChoicesPT(t.Sources), "Tell me what to play. "+sourceChoicesEN(t.Sources))), nil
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

func streamResult(lang lingo.Lang, source config.MusicSource, def, current float64, alternatives []alternative) tools.ToolResult {
	return adaptutil.Result(ToolPlay,
		withAlternatives(lang, lingo.T(lang, "A tocar "+source.Label+".", "Playing "+source.Label+"."), alternatives),
		playDetail{
			Kind:         "stream",
			URL:          source.URL,
			Label:        source.Label,
			DefaultGain:  def,
			CurrentGain:  current,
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

// playRemoteSong plays one song the model already identified by id, for
// example from soulbeet.find. The id is a Subsonic id, so the server answers
// with the song itself instead of a search that might pick another track.
func (t *Play) playRemoteSong(ctx context.Context, lang lingo.Lang, songID string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	if t.Remote == nil {
		return adaptutil.Error(ToolPlay, "remote_unavailable", "no Subsonic account is configured",
			lingo.T(lang, "A biblioteca de casa não está configurada.", "The household library isn't configured."))
	}
	if actor.Role != auth.RoleOwner {
		return adaptutil.Error(ToolPlay, "guest_tool_denied", "the household library belongs to the owner",
			lingo.T(lang, "A biblioteca de casa é privada. Entra com o teu PIN para a usar.", "The household library is private. Sign in with your PIN to use it."))
	}
	if utf8.RuneCountInString(songID) > maxQueryRunes {
		return adaptutil.BadInput(lang, ToolPlay, "song_id is too long")
	}
	songCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	song, err := t.Remote.GetSong(songCtx, songID)
	if err != nil {
		if errors.Is(err, navidrome.ErrNotFound) {
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("the household library has no song %q", songID),
				lingo.T(lang, "A biblioteca de casa não tem essa música.", "The household library doesn't have that track."))
		}
		return adaptutil.Error(ToolPlay, "remote_error", "the household music server did not answer",
			lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now."))
	}
	return t.remoteTrackResult(lang, song, actor, def, current)
}

// playRemoteSource handles the explicit {"source":"navidrome"} request. The
// owner's account is used, so a guest never reaches the server.
func (t *Play) playRemoteSource(ctx context.Context, lang lingo.Lang, query string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	if t.Remote == nil {
		return adaptutil.Error(ToolPlay, "remote_unavailable", "no Subsonic account is configured",
			lingo.T(lang, "A biblioteca de casa não está configurada.", "The household library isn't configured."))
	}
	if actor.Role != auth.RoleOwner {
		return adaptutil.Error(ToolPlay, "guest_tool_denied", "the household library belongs to the owner",
			lingo.T(lang, "A biblioteca de casa é privada. Entra com o teu PIN para a usar.", "The household library is private. Sign in with your PIN to use it."))
	}
	trimmed := strings.TrimSpace(query)
	if runes := utf8.RuneCountInString(trimmed); runes < minQueryRunes || runes > maxQueryRunes {
		return adaptutil.Error(ToolPlay, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
			lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que queres ouvir.", "Give me between two letters and a short phrase of what you want to hear."))
	}
	if result, found := t.playRemote(ctx, lang, trimmed, actor, def, current); found {
		return result
	}
	return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("the household library has no track matching %q", trimmed),
		lingo.T(lang, "A biblioteca de casa não tem essa música.", "The household library doesn't have that track."))
}

// playRemote searches the household music server. Only the owner's account is
// used, so a guest query never reaches it. The second return value says whether a result was produced; an
// unreachable server is reported instead of pretending the track is missing.
func (t *Play) playRemote(ctx context.Context, lang lingo.Lang, query string, actor auth.AuthSession, def, current float64) (tools.ToolResult, bool) {
	if t.Remote == nil || actor.Role != auth.RoleOwner {
		return tools.ToolResult{}, false
	}
	searchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	songs, err := t.Remote.Search(searchCtx, query, remoteSearchLimit)
	if err != nil {
		return adaptutil.Error(ToolPlay, "remote_error", "the household music server did not answer",
			lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now.")), true
	}
	if len(songs) == 0 {
		return tools.ToolResult{}, false
	}
	if options := remoteChoiceLabels(songs); len(options) > 1 {
		return needsChoice(lang, "track", options), true
	}
	return t.remoteTrackResult(lang, songs[0], actor, def, current), true
}

// remoteChoiceLabels names the distinct remote titles so Flo asks instead of
// guessing when one query matches several songs.
func remoteChoiceLabels(songs []navidrome.Song) []string {
	options := make([]string, 0, remoteChoiceLimit)
	seen := make(map[string]struct{}, remoteChoiceLimit)
	for _, song := range songs {
		label := song.Title
		if song.Artist != "" {
			label = song.Title + " — " + song.Artist
		}
		key := strings.ToLower(label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		options = append(options, label)
		if len(options) == remoteChoiceLimit {
			break
		}
	}
	return options
}

// remoteTrackResult builds the signed proxy URL for one remote song. The
// browser still plays audio.src without headers; the token proves the song,
// user, and device.
func (t *Play) remoteTrackResult(lang lingo.Lang, song navidrome.Song, actor auth.AuthSession, def, current float64) tools.ToolResult {
	label := song.Title
	if song.Artist != "" {
		label = song.Title + " — " + song.Artist
	}
	spoken := lingo.T(lang, "A tocar "+label+".", "Playing "+label+".")
	trackID := musiclib.RemoteTrackID(song.ID)
	token, err := musiclib.SignTrackToken(t.TokenKey, trackID, actor.UserID, actor.DeviceID, time.Now().Add(musiclib.TrackTokenTTL))
	if err != nil {
		return adaptutil.Internal(lang, ToolPlay, "could not sign the track URL")
	}
	return adaptutil.Result(ToolPlay, spoken, playDetail{
		Kind:        "track",
		URL:         "/api/music/remote/" + trackID + "?t=" + token,
		Label:       label,
		Title:       song.Title,
		Artist:      song.Artist,
		DefaultGain: def,
		CurrentGain: current,
	})
}

// needsChoice answers ok:true with the options, because the request was
// understood; only the choice is missing.
func needsChoice(lang lingo.Lang, kind string, options []string) tools.ToolResult {
	return adaptutil.Result(ToolPlay, lingo.T(lang,
		"Tenho "+countPT(len(options))+" opções: "+joinNatural(options, "e")+". Qual queres?",
		"I have "+countEN(len(options))+" options: "+joinNatural(options, "and")+". Which one do you want?"),
		map[string]any{
			"status":  "needs_choice",
			"kind":    kind,
			"options": options,
		})
}

func countPT(n int) string {
	switch n {
	case 2:
		return "duas"
	case 3:
		return "três"
	case 4:
		return "quatro"
	case 5:
		return "cinco"
	case 6:
		return "seis"
	}
	return strconv.Itoa(n)
}

func countEN(n int) string {
	switch n {
	case 2:
		return "two"
	case 3:
		return "three"
	case 4:
		return "four"
	case 5:
		return "five"
	case 6:
		return "six"
	}
	return strconv.Itoa(n)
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

// Config wires the music tools to the configured stations and household
// music server. DataKey is the deployment key the track URL tokens derive from.
type Config struct {
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	DataKey     []byte
	// Remote is the household music server. Nil leaves remote playback unavailable.
	Remote *navidrome.Client
}

// Register adds the music tools to the registry.
func Register(r *tools.Registry, cfg Config) {
	if r == nil {
		return
	}
	gain := &SetGain{Store: cfg.Store, DefaultGain: cfg.DefaultGain}
	tools.Register(r, gain, tools.Spec{
		Name:         ToolSetGain,
		Description:  "Set the music playback level. The server owns the current level per member. Use exactly one of gain (absolute 0..1) or delta (relative step). Speech mapping: \"aumenta o volume\" -> delta 0.10; \"baixa o volume\" -> delta -0.10; \"um bocado\"/\"um bocadinho\" -> delta 0.05 or -0.05; an explicit percentage such as \"mete em 30 por cento\" -> gain 0.30.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"gain":  map[string]any{"type": "number", "description": "Absolute level from 0.0 to 1.0, for example 0.30 for 30 percent. Mutually exclusive with delta."},
				"delta": map[string]any{"type": "number", "description": "Relative step, for example 0.10 to raise, -0.10 to lower, 0.05 or -0.05 for a small step. Mutually exclusive with gain."},
			},
		},
	})
	play := &Play{Sources: cfg.Sources, Catalogue: cfg.Catalogue, DefaultGain: cfg.DefaultGain, Store: cfg.Store, TokenKey: musiclib.TrackTokenKey(cfg.DataKey), Remote: cfg.Remote}
	tools.Register(r, play, tools.Spec{
		Name:         ToolPlay,
		Description:  "Play a station by source id, a household library song by song_id, or the best match for a mood/genre query. Also plays a random favourite when favourites is true.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":     map[string]any{"type": "string", "description": "Configured stream id, for example tsf, comercial, or somafm-groovesalad."},
				"query":      map[string]any{"type": "string", "description": "Song title, artist, station name, genre, or mood."},
				"favourites": map[string]any{"type": "boolean", "description": "Play a random station the signed-in member saved; members only."},
				"song_id":    map[string]any{"type": "string", "description": "Exact song id from a household library lookup (soulbeet.find, soulbeet.search); plays that song without searching."},
			},
		},
	})
	find := &Find{Catalogue: cfg.Catalogue}
	tools.Register(r, find, tools.Spec{
		Name:         ToolFind,
		Description:  "List up to six stations matching a genre, mood, or description, without playing anything.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "description": "Genre, mood, or station, for example \"soul ou jazz\"."},
				"required": []any{"query"},
			},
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
	nowPlaying := &NowPlaying{Catalogue: cfg.Catalogue, Sources: cfg.Sources}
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
