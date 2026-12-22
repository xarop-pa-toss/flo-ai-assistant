// Package music provides playback and volume tools: configured radio streams
// and the household music server are resolved here, but the browser plays the bytes.
package music

import (
	"context"
	"encoding/json"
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
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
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
	ToolQueue   = "music.queue"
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
	// soulbeetSearchTimeout allows the linked music server to answer a library
	// lookup, including slow searches, without hanging the turn forever.
	soulbeetSearchTimeout = 30 * time.Second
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
	// AlbumID plays every track of one household album in order, using the
	// album id a Soulbeet lookup (soulbeet.album or search results) returned.
	AlbumID string `json:"album_id"`
	// Favourites plays a random station the member saved with
	// music.favourite. It is a member-only behaviour even though play itself
	// is guest-allowed.
	Favourites bool `json:"favourites"`
}

// SoulbeetCaller is the linked music-server MCP subset used for library
// searches. A nil caller or an unlinked grant falls back to Navidrome.
type SoulbeetCaller interface {
	Call(ctx context.Context, userID, tool string, args map[string]any) (json.RawMessage, error)
}

// errSoulbeetUnusable means no linked grant can search, so Navidrome is the
// next best catalogue. Other Soulbeet failures are reported as tool errors.
var errSoulbeetUnusable = errors.New("soulbeet grant unusable")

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
	// Soulbeet searches the linked household library first when its grant is
	// usable, matching the MCP tools the model sees.
	Soulbeet SoulbeetCaller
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
	// Queue lists the tracks that follow this one when a whole album was asked
	// for; the browser plays them in order without another model turn.
	Queue []playQueueItem `json:"queue,omitempty"`
}

// playQueueItem is one track after the current one: the same signed proxy URL
// shape a single remote track uses.
type playQueueItem struct {
	URL    string `json:"url"`
	Label  string `json:"label"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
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

	if albumID := strings.TrimSpace(in.AlbumID); albumID != "" {
		return t.playRemoteAlbum(ctx, lang, albumID, actor, def, current), nil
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

// playRemoteAlbum plays a whole album in order: the first track is the detail
// and the rest travel in queue, each with its own signed URL so the browser
// can advance without another model turn. It uses the owner's account only.
func (t *Play) playRemoteAlbum(ctx context.Context, lang lingo.Lang, albumID string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	if t.Remote == nil {
		return adaptutil.Error(ToolPlay, "remote_unavailable", "no Subsonic account is configured",
			lingo.T(lang, "A biblioteca de casa não está configurada.", "The household library isn't configured."))
	}
	if actor.Role != auth.RoleOwner {
		return adaptutil.Error(ToolPlay, "guest_tool_denied", "the household library belongs to the owner",
			lingo.T(lang, "A biblioteca de casa é privada. Entra com o teu PIN para a usar.", "The household library is private. Sign in with your PIN to use it."))
	}
	if utf8.RuneCountInString(albumID) > maxQueryRunes {
		return adaptutil.BadInput(lang, ToolPlay, "album_id is too long")
	}
	albumCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	album, err := t.Remote.GetAlbum(albumCtx, albumID)
	if err != nil {
		if errors.Is(err, navidrome.ErrNotFound) {
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("the household library has no album %q", albumID),
				lingo.T(lang, "A biblioteca de casa não tem esse álbum.", "The household library doesn't have that album."))
		}
		return adaptutil.Error(ToolPlay, "remote_error", "the household music server did not answer",
			lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now."))
	}
	return t.remoteAlbumResult(lang, album, actor, def, current)
}

func (t *Play) remoteAlbumResult(lang lingo.Lang, album navidrome.Album, actor auth.AuthSession, def, current float64) tools.ToolResult {
	expiry := time.Now().Add(musiclib.AlbumTrackTokenTTL)
	items := make([]playQueueItem, 0, len(album.Songs))
	for _, song := range album.Songs {
		if strings.TrimSpace(song.ID) == "" {
			continue
		}
		trackID := musiclib.RemoteTrackID(song.ID)
		token, err := musiclib.SignTrackToken(t.TokenKey, trackID, actor.UserID, actor.DeviceID, expiry)
		if err != nil {
			return adaptutil.Internal(lang, ToolPlay, "could not sign the track URL")
		}
		items = append(items, playQueueItem{
			URL:    "/api/music/remote/" + trackID + "?t=" + token,
			Label:  songLabel(song),
			Title:  song.Title,
			Artist: song.Artist,
		})
	}
	if len(items) == 0 {
		return adaptutil.Error(ToolPlay, "not_found", "the album has no tracks to play",
			lingo.T(lang, "Esse álbum não tem faixas para tocar.", "That album has no tracks to play."))
	}
	name := strings.TrimSpace(album.Name)
	if name == "" {
		name = strings.TrimSpace(album.Songs[0].Album)
	}
	if name == "" {
		name = items[0].Title
	}
	spoken := lingo.T(lang,
		"A tocar o álbum «"+name+"» — "+countPT(len(items))+" faixas.",
		"Playing the album \""+name+"\" — "+countEN(len(items))+" tracks.")
	first := items[0]
	return adaptutil.Result(ToolPlay, spoken, playDetail{
		Kind:        "track",
		URL:         first.URL,
		Label:       first.Label,
		Title:       first.Title,
		Artist:      first.Artist,
		DefaultGain: def,
		CurrentGain: current,
		Queue:       items[1:],
	})
}

// songLabel is the display form of a remote track: title, then artist when known.
func songLabel(song navidrome.Song) string {
	label := song.Title
	if song.Artist != "" {
		label = song.Title + " — " + song.Artist
	}
	return label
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

// playRemote searches the linked Soulbeet catalogue first and falls back to
// the household server's search3 only when no MCP grant is usable. Only the
// owner's account is used, so a guest query never reaches either server. The
// second return value says whether a result was produced; an unreachable
// server is reported instead of pretending the track is missing.
func (t *Play) playRemote(ctx context.Context, lang lingo.Lang, query string, actor auth.AuthSession, def, current float64) (tools.ToolResult, bool) {
	if t.Remote == nil || actor.Role != auth.RoleOwner {
		return tools.ToolResult{}, false
	}
	var songs []navidrome.Song
	if t.Soulbeet != nil {
		found, err := t.searchSoulbeet(ctx, query, actor)
		switch {
		case err == nil:
			// A usable grant owns the search: no fallback when it finds
			// nothing, so a linked catalogue is not silently bypassed. A
			// mistyped artist is retried once against the household index.
			if len(found) == 0 {
				if corrected, ok := t.correctedArtistQuery(ctx, query); ok {
					if retried, retryErr := t.searchSoulbeet(ctx, corrected, actor); retryErr == nil {
						found = retried
					}
				}
			}
			return t.finishRemoteSearch(lang, found, actor, def, current)
		case errors.Is(err, errSoulbeetUnusable):
			// No usable grant: the owner's Navidrome account still answers.
		default:
			return adaptutil.Error(ToolPlay, "remote_error", "the household music server did not answer",
				lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now.")), true
		}
	}
	searchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var err error
	songs, err = t.Remote.Search(searchCtx, query, remoteSearchLimit)
	if err != nil {
		return adaptutil.Error(ToolPlay, "remote_error", "the household music server did not answer",
			lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now.")), true
	}
	if len(songs) == 0 {
		if corrected, ok := t.correctedArtistQuery(ctx, query); ok {
			retryCtx, retryCancel := context.WithTimeout(ctx, 10*time.Second)
			retried, retryErr := t.Remote.Search(retryCtx, corrected, remoteSearchLimit)
			retryCancel()
			if retryErr == nil {
				songs = retried
			}
		}
	}
	return t.finishRemoteSearch(lang, songs, actor, def, current)
}

// correctedArtistQuery asks the household library which artist a mistyped
// search probably meant. It is only a hint for a retry: the caller keeps the
// original query when no household artist is close enough.
func (t *Play) correctedArtistQuery(ctx context.Context, query string) (string, bool) {
	if t.Remote == nil {
		return query, false
	}
	corrected, ok := t.Remote.CorrectArtist(ctx, query)
	if !ok || strings.TrimSpace(corrected) == "" {
		return query, false
	}
	if strings.EqualFold(strings.TrimSpace(corrected), strings.TrimSpace(query)) {
		return query, false
	}
	return corrected, true
}

func (t *Play) finishRemoteSearch(lang lingo.Lang, songs []navidrome.Song, actor auth.AuthSession, def, current float64) (tools.ToolResult, bool) {
	if len(songs) == 0 {
		return tools.ToolResult{}, false
	}
	if options := remoteChoiceLabels(songs); len(options) > 1 {
		return needsChoice(lang, "track", options), true
	}
	return t.remoteTrackResult(lang, songs[0], actor, def, current), true
}

// searchSoulbeet resolves free-text playback against the linked music server.
// The server returns full catalogue documents, so only the fields playback
// needs are read here.
func (t *Play) searchSoulbeet(ctx context.Context, query string, actor auth.AuthSession) ([]navidrome.Song, error) {
	searchCtx, cancel := context.WithTimeout(ctx, soulbeetSearchTimeout)
	defer cancel()
	raw, err := t.Soulbeet.Call(searchCtx, actor.UserID, "search_library", map[string]any{
		"query": query,
		"kind":  "songs",
		"limit": remoteSearchLimit,
	})
	if err != nil {
		if errors.Is(err, mcp.ErrNotConnected) || errors.Is(err, mcp.ErrDisabled) || errors.Is(err, mcp.ErrUnusable) {
			return nil, errSoulbeetUnusable
		}
		return nil, err
	}
	return parseSoulbeetSongs(raw)
}

// parseSoulbeetSongs accepts the common search envelope spellings so a server
// version change does not silently break playback. A document that explicitly
// reports ok:false is an error, not an empty library.
func parseSoulbeetSongs(raw json.RawMessage) ([]navidrome.Song, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("soulbeet search returned an unreadable document: %w", err)
	}
	if ok, present := doc["ok"].(bool); present && !ok {
		return nil, errors.New("soulbeet search failed")
	}
	var items []any
	for _, key := range []string{"songs", "items", "results", "tracks"} {
		if arr, ok := doc[key].([]any); ok {
			items = arr
			break
		}
	}
	songs := make([]navidrome.Song, 0, len(items))
	collectSoulbeetSongs(&songs, items, remoteSearchLimit)
	return songs, nil
}

func collectSoulbeetSongs(out *[]navidrome.Song, items []any, limit int) {
	for _, item := range items {
		if len(*out) >= limit {
			return
		}
		object, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if matches, ok := object["matches"].([]any); ok {
			collectSoulbeetSongs(out, matches, limit)
			continue
		}
		if nested, ok := object["song"].(map[string]any); ok {
			merged := make(map[string]any, len(nested)+len(object))
			for key, value := range nested {
				merged[key] = value
			}
			for key, value := range object {
				if key != "song" {
					merged[key] = value
				}
			}
			object = merged
		}
		id := soulbeetScalar(object, "song_id", "id", "track_id", "navidrome_id", "subsonic_id")
		title := soulbeetScalar(object, "title", "name", "track")
		if id == "" || title == "" {
			continue
		}
		song := navidrome.Song{
			ID:     id,
			Title:  title,
			Artist: soulbeetScalar(object, "artist", "artist_name", "album_artist", "creator"),
			Album:  soulbeetScalar(object, "album", "album_name"),
		}
		if duration, ok := soulbeetNumber(object, "duration", "duration_s", "seconds"); ok && duration > 0 {
			song.Duration = int(duration)
		}
		*out = append(*out, song)
	}
}

func soulbeetScalar(object map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := object[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				return trimmed
			}
		case float64:
			return strconv.FormatFloat(typed, 'f', -1, 64)
		case map[string]any:
			if name, ok := typed["name"].(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	return ""
}

func soulbeetNumber(object map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := object[key].(float64); ok {
			return value, true
		}
	}
	return 0, false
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
	label := songLabel(song)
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

// QueueInput is the input for music.queue. Either song_id (exact, preferred)
// or query (free text resolved against the household library).
type QueueInput struct {
	SongID string `json:"song_id"`
	Query  string `json:"query"`
}

// queueDetail is the wire shape the frontend consumes to append a track to the
// playing list without interrupting current playback.
type queueDetail struct {
	Kind  string          `json:"kind"`
	Items []playQueueItem `json:"items"`
	Count int             `json:"count"`
}

// Queue adds one remote track to the end of the browser's play queue. It is
// a read (nothing is written) and only the owner's household library is
// consulted, so a guest never reaches the music server.
type Queue struct {
	TokenKey []byte
	Remote   *navidrome.Client
	Soulbeet SoulbeetCaller
}

func (*Queue) Name() string { return ToolQueue }

func (t *Queue) Run(ctx context.Context, in QueueInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if t.Remote == nil {
		return adaptutil.Error(ToolQueue, "remote_unavailable", "no Subsonic account is configured",
			lingo.T(lang, "A biblioteca de casa não está configurada.", "The household library isn't configured.")), nil
	}
	if actor.Role != auth.RoleOwner {
		return adaptutil.Error(ToolQueue, "guest_tool_denied", "the household library belongs to the owner",
			lingo.T(lang, "A biblioteca de casa é privada. Entra com o teu PIN para a usar.", "The household library is private. Sign in with your PIN to use it.")), nil
	}
	songID := strings.TrimSpace(in.SongID)
	query := strings.TrimSpace(in.Query)
	var song navidrome.Song
	switch {
	case songID != "":
		if utf8.RuneCountInString(songID) > maxQueryRunes {
			return adaptutil.BadInput(lang, ToolQueue, "song_id is too long"), nil
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		found, err := t.Remote.GetSong(lookupCtx, songID)
		if err != nil {
			if errors.Is(err, navidrome.ErrNotFound) {
				return adaptutil.Error(ToolQueue, "not_found", fmt.Sprintf("the household library has no song %q", songID),
					lingo.T(lang, "A biblioteca de casa não tem essa música.", "The household library doesn't have that track.")), nil
			}
			return adaptutil.Error(ToolQueue, "remote_error", "the household music server did not answer",
				lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now.")), nil
		}
		song = found
	case query != "":
		if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
			return adaptutil.Error(ToolQueue, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
				lingo.T(lang, "Diz-me o nome da música em duas letras a uma frase curta.", "Give me the track name in two letters to a short phrase.")), nil
		}
		songs, failure := t.searchSongs(ctx, lang, query, actor)
		if failure != nil {
			return *failure, nil
		}
		if len(songs) == 0 {
			return adaptutil.Error(ToolQueue, "not_found", fmt.Sprintf("no track matching %q", query),
				lingo.T(lang, "A biblioteca de casa não tem essa música.", "The household library doesn't have that track.")), nil
		}
		song = songs[0]
	default:
		return adaptutil.BadInput(lang, ToolQueue, "say which song to queue"), nil
	}

	// Queued tracks can start long after the request, so the URL uses the
	// album TTL rather than the five-minute single-track one.
	trackID := musiclib.RemoteTrackID(song.ID)
	token, err := musiclib.SignTrackToken(t.TokenKey, trackID, actor.UserID, actor.DeviceID, time.Now().Add(musiclib.AlbumTrackTokenTTL))
	if err != nil {
		return adaptutil.Internal(lang, ToolQueue, "could not sign the track URL"), nil
	}
	item := playQueueItem{
		URL:    "/api/music/remote/" + trackID + "?t=" + token,
		Label:  songLabel(song),
		Title:  song.Title,
		Artist: song.Artist,
	}
	spoken := lingo.T(lang, "Na fila: "+item.Label+".", "Queued "+item.Label+".")
	return adaptutil.Result(ToolQueue, spoken, queueDetail{
		Kind:  "queue",
		Items: []playQueueItem{item},
		Count: 1,
	}), nil
}

// searchSongs resolves a free-text queue request the same way music.play does:
// the linked Soulbeet catalogue first when its grant is usable, then the
// household server's search3.
func (t *Queue) searchSongs(ctx context.Context, lang lingo.Lang, query string, actor auth.AuthSession) ([]navidrome.Song, *tools.ToolResult) {
	p := &Play{Remote: t.Remote, Soulbeet: t.Soulbeet}
	if p.Soulbeet != nil {
		found, err := p.searchSoulbeet(ctx, query, actor)
		switch {
		case err == nil:
			if len(found) == 0 {
				if corrected, ok := p.correctedArtistQuery(ctx, query); ok {
					if retried, retryErr := p.searchSoulbeet(ctx, corrected, actor); retryErr == nil {
						found = retried
					}
				}
			}
			return found, nil
		case errors.Is(err, errSoulbeetUnusable):
		default:
			result := adaptutil.Error(ToolQueue, "remote_error", "the household music server did not answer",
				lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now."))
			return nil, &result
		}
	}
	searchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	songs, err := t.Remote.Search(searchCtx, query, remoteSearchLimit)
	if err != nil {
		result := adaptutil.Error(ToolQueue, "remote_error", "the household music server did not answer",
			lingo.T(lang, "A biblioteca de casa não respondeu agora.", "The household library didn't answer just now."))
		return nil, &result
	}
	if len(songs) == 0 {
		if corrected, ok := p.correctedArtistQuery(ctx, query); ok {
			retryCtx, retryCancel := context.WithTimeout(ctx, 10*time.Second)
			retried, retryErr := t.Remote.Search(retryCtx, corrected, remoteSearchLimit)
			retryCancel()
			if retryErr == nil {
				songs = retried
			}
		}
	}
	return songs, nil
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
	// Soulbeet searches the linked household library when its grant is usable.
	Soulbeet SoulbeetCaller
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
	play := &Play{Sources: cfg.Sources, Catalogue: cfg.Catalogue, DefaultGain: cfg.DefaultGain, Store: cfg.Store, TokenKey: musiclib.TrackTokenKey(cfg.DataKey), Remote: cfg.Remote, Soulbeet: cfg.Soulbeet}
	tools.Register(r, play, tools.Spec{
		Name:         ToolPlay,
		Description:  "Play music now. For a song, artist, genre or mood request, call this directly with query: it searches the household library first when available, then configured stations. Use song_id only when a song id was already returned, album_id for a whole album from soulbeet.album (every track plays in order), or an exact station source id when asked for that station. Set favourites for a random saved station. Never call soulbeet.search first just to play a free-text request.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":     map[string]any{"type": "string", "description": "Configured stream id, for example tsf, comercial, or somafm-groovesalad."},
				"query":      map[string]any{"type": "string", "description": "Song title, artist, station name, genre, or mood. Searches the household library and stations directly."},
				"favourites": map[string]any{"type": "boolean", "description": "Play a random station the signed-in member saved; members only."},
				"song_id":    map[string]any{"type": "string", "description": "Exact song id from a household library lookup; plays that song without searching."},
				"album_id":   map[string]any{"type": "string", "description": "Exact album id from a household library lookup (soulbeet.album); plays every track of the album in order."},
			},
		},
	})
	queue := &Queue{TokenKey: musiclib.TrackTokenKey(cfg.DataKey), Remote: cfg.Remote, Soulbeet: cfg.Soulbeet}
	tools.Register(r, queue, tools.Spec{
		Name:         ToolQueue,
		Description:  "Add a track to the end of the music queue without interrupting what is playing; if nothing is playing, the track starts. Use song_id when a household library lookup already returned one (exact, preferred), otherwise query with the artist and title. Never call soulbeet.search first just to queue a free-text request.",
		GuestAllowed: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"song_id": map[string]any{"type": "string", "description": "Exact song id from a household library lookup; queues that song without searching."},
				"query":   map[string]any{"type": "string", "description": "Song title and/or artist to resolve against the household library; the best match is queued."},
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
