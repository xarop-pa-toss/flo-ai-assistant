// Package music provides playback and volume tools: the local library and the
// configured radio streams are resolved here, but the browser plays the bytes.
package music

import (
	"context"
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
	// minQueryRunes is the shortest library query worth searching.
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

// PlayInput is the input for music.play. The structured library fields are
// optional: a source id wins, then artist/album/track, then a free query, and
// a lone configured stream is the fallback.
type PlayInput struct {
	Source string `json:"source"`
	Query  string `json:"query"`
	// Artist, Album, and Track address the local library directly. With more
	// than one album and no album, the tool asks instead of guessing.
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Track  string `json:"track"`
	// Favourites plays a random station the member saved with
	// music.favourite. It is a member-only behaviour even though play itself
	// is guest-allowed.
	Favourites bool `json:"favourites"`
}

// Play resolves one stream or library track for the browser to play. It is a
// read: nothing is written, so it never needs confirmation.
type Play struct {
	Library     *musiclib.Index
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	// TokenKey signs the short-lived query token on local and remote track
	// URLs. It derives from the deployment data key, so no extra secret is
	// configured.
	TokenKey []byte
	// Remote searches the household music server when the local library has
	// no match. It is consulted only for the owner, whose account it uses.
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
	// One snapshot per call: an upload or delete is visible on the next turn,
	// never halfway through this one.
	lib := t.Library.Snapshot()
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

	// Structured library selection is explicit, so it outranks the free query.
	if strings.TrimSpace(in.Artist) != "" || strings.TrimSpace(in.Album) != "" || strings.TrimSpace(in.Track) != "" {
		return t.playLibrarySelection(lang, lib, in.Artist, in.Album, in.Track, actor, def, current), nil
	}

	if query := strings.TrimSpace(in.Query); query != "" {
		if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
			return adaptutil.Error(ToolPlay, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
				lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que queres ouvir.", "Give me between two letters and a short phrase of what you want to hear.")), nil
		}
		// Asking for an artist with several albums is ambiguous: ask which
		// album instead of silently choosing the alphabetically first one.
		if artist, ok := matchArtist(lib.Artists(), query); ok {
			return t.playArtist(lang, artist, "", "", actor, def, current), nil
		}
		candidates := t.candidates(lib, query, actor)
		if len(candidates) == 0 {
			if result, found := t.playRemote(ctx, lang, query, actor, def, current); found {
				return result, nil
			}
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no track or station matching %q", query),
				lingo.T(lang, "Não encontrei essa música nem essa estação.", "I couldn't find that track or station.")), nil
		}
		top := candidates[0]
		if top.kind == "track" {
			return t.trackResult(lang, top.track, actor, def, current, t.alternativesFor(query, top, candidates)), nil
		}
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

// trackResult builds the signed play URL for one local track. The token is
// what lets the browser play audio.src: it cannot attach the X-Flo-Device
// header, so the URL itself proves the track, user, and device for five
// minutes.
func (t *Play) trackResult(lang lingo.Lang, track musiclib.Track, actor auth.AuthSession, def, current float64, alternatives []alternative) tools.ToolResult {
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
		DefaultGain:  def,
		CurrentGain:  current,
		Alternatives: alternatives,
	})
}

// playRemoteSource handles the explicit {"source":"navidrome"} request. The
// owner's account is used, so a guest never reaches the server; the account
// guard is the same one the free-query fallback applies.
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

// playRemote searches the household music server when the local library has
// no match. Only the owner's account is used, so a guest query never reaches
// it. The second return value says whether a result was produced; an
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
		return needsChoice(lang, "track", "", options), true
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

// playLibrarySelection resolves explicit artist/album/track fields. An artist
// with several albums and no album choice returns needs_choice; nothing is
// guessed and no station is invented.
func (t *Play) playLibrarySelection(lang lingo.Lang, lib *musiclib.Library, artistName, albumName, trackName string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	artists := lib.Artists()
	if strings.TrimSpace(artistName) != "" {
		artist, ok := matchArtist(artists, artistName)
		if !ok {
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no library artist matching %q", artistName),
				lingo.T(lang, "Não tenho esse artista na biblioteca.", "I don't have that artist in the library."))
		}
		return t.playArtist(lang, artist, albumName, trackName, actor, def, current)
	}

	if strings.TrimSpace(albumName) != "" {
		options := make([]string, 0, 4)
		var chosen musiclib.Artist
		for _, artist := range artists {
			if _, ok := matchAlbum(artist.Albums, albumName); ok {
				options = append(options, artist.Name)
				chosen = artist
			}
		}
		switch len(options) {
		case 0:
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no library album matching %q", albumName),
				lingo.T(lang, "Não tenho esse álbum na biblioteca.", "I don't have that album in the library."))
		case 1:
			return t.playArtist(lang, chosen, albumName, trackName, actor, def, current)
		default:
			return needsChoice(lang, "artist", "", options)
		}
	}

	if strings.TrimSpace(trackName) != "" {
		type hit struct {
			artist musiclib.Artist
			track  musiclib.Track
		}
		hits := make([]hit, 0, 4)
		for _, artist := range artists {
			for _, album := range artist.Albums {
				if track, ok := matchTrack(album.Tracks, trackName); ok {
					hits = append(hits, hit{artist: artist, track: track})
				}
			}
		}
		if len(hits) == 0 {
			return adaptutil.Error(ToolPlay, "not_found", fmt.Sprintf("no library track matching %q", trackName),
				lingo.T(lang, "Não tenho essa faixa na biblioteca.", "I don't have that track in the library."))
		}
		if len(hits) > 1 {
			options := make([]string, 0, len(hits))
			for _, h := range hits {
				options = append(options, h.track.Title+" — "+h.artist.Name)
			}
			return needsChoice(lang, "track", "", options)
		}
		return t.trackResult(lang, hits[0].track, actor, def, current, nil)
	}
	return adaptutil.Error(ToolPlay, "bad_input", "give an artist, album, or track",
		lingo.T(lang, "Diz-me o artista, o álbum ou a faixa.", "Tell me the artist, album, or track."))
}

// playArtist plays one album of an artist, or asks which album when the artist
// has several and the caller did not choose.
func (t *Play) playArtist(lang lingo.Lang, artist musiclib.Artist, albumName, trackName string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	if strings.TrimSpace(albumName) == "" {
		if len(artist.Albums) > 1 {
			options := albumNames(artist.Albums)
			return needsChoice(lang, "album", artist.Name, options)
		}
		return t.playAlbum(lang, artist.Albums[0], trackName, actor, def, current)
	}
	album, ok := matchAlbum(artist.Albums, albumName)
	if !ok {
		options := albumNames(artist.Albums)
		return adaptutil.Error(ToolPlay, "not_found",
			fmt.Sprintf("artist %q has no album %q; albums: %s", artist.Name, albumName, strings.Join(options, ", ")),
			lingo.T(lang,
				"Não tenho o álbum \""+albumName+"\" dos "+artist.Name+". Tenho estes: "+joinNatural(options, "e")+".",
				artist.Name+" has no album \""+albumName+"\". I have: "+joinNatural(options, "and")+"."))
	}
	return t.playAlbum(lang, album, trackName, actor, def, current)
}

// playAlbum plays a named track or the album's first track.
func (t *Play) playAlbum(lang lingo.Lang, album musiclib.Album, trackName string, actor auth.AuthSession, def, current float64) tools.ToolResult {
	if strings.TrimSpace(trackName) == "" {
		return t.trackResult(lang, album.Tracks[0], actor, def, current, nil)
	}
	track, ok := matchTrack(album.Tracks, trackName)
	if !ok {
		titles := make([]string, 0, len(album.Tracks))
		for _, candidate := range album.Tracks {
			titles = append(titles, candidate.Title)
		}
		return adaptutil.Error(ToolPlay, "not_found",
			fmt.Sprintf("album %q has no track %q; tracks: %s", album.Name, trackName, strings.Join(titles, ", ")),
			lingo.T(lang,
				"Não tenho a faixa \""+trackName+"\" nesse álbum. Tenho estas: "+joinNatural(titles, "e")+".",
				"That album has no track \""+trackName+"\". I have: "+joinNatural(titles, "and")+"."))
	}
	return t.trackResult(lang, track, actor, def, current, nil)
}

// needsChoice answers ok:true with the options, because the request was
// understood; only the choice is missing.
func needsChoice(lang lingo.Lang, kind, artist string, options []string) tools.ToolResult {
	detail := map[string]any{
		"status":  "needs_choice",
		"kind":    kind,
		"options": options,
	}
	if artist != "" {
		detail["artist"] = artist
	}
	var spoken string
	switch {
	case kind == "album" && artist != "":
		spoken = lingo.T(lang,
			"Tenho "+albumCountPT(len(options))+" álbuns dos "+artist+": "+joinNatural(options, "e")+". Qual queres ouvir?",
			"I have "+albumCountEN(len(options))+" "+artist+" albums: "+joinNatural(options, "and")+". Which one do you want to hear?")
	case kind == "album":
		spoken = lingo.T(lang,
			"Tenho "+albumCountPT(len(options))+" álbuns: "+joinNatural(options, "e")+". Qual queres ouvir?",
			"I have "+albumCountEN(len(options))+" albums: "+joinNatural(options, "and")+". Which one do you want to hear?")
	default:
		spoken = lingo.T(lang,
			"Tenho "+albumCountPT(len(options))+" opções: "+joinNatural(options, "e")+". Qual queres?",
			"I have "+albumCountEN(len(options))+" options: "+joinNatural(options, "and")+". Which one do you want?")
	}
	return adaptutil.Result(ToolPlay, spoken, detail)
}

// albumCountPT/EN spell small counts so Flo does not read "2" as a digit.
func albumCountPT(n int) string {
	switch n {
	case 2:
		return "dois"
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

func albumCountEN(n int) string {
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

func albumNames(albums []musiclib.Album) []string {
	names := make([]string, 0, len(albums))
	for _, album := range albums {
		names = append(names, album.Name)
	}
	return names
}

// matchArtist/matchAlbum/matchTrack accept an exact case- and
// accent-insensitive match, then a unique prefix, then a unique substring.
// Ambiguous input returns false so the caller can ask instead of guessing.
func matchArtist(artists []musiclib.Artist, name string) (musiclib.Artist, bool) {
	query := somafm.Fold(strings.TrimSpace(name))
	if query == "" {
		return musiclib.Artist{}, false
	}
	for _, artist := range artists {
		if somafm.Fold(artist.Name) == query {
			return artist, true
		}
	}
	if index := uniqueFoldMatch(len(artists), func(i int) string { return somafm.Fold(artists[i].Name) }, query, true); index >= 0 {
		return artists[index], true
	}
	if index := uniqueFoldMatch(len(artists), func(i int) string { return somafm.Fold(artists[i].Name) }, query, false); index >= 0 {
		return artists[index], true
	}
	return musiclib.Artist{}, false
}

func matchAlbum(albums []musiclib.Album, name string) (musiclib.Album, bool) {
	query := somafm.Fold(strings.TrimSpace(name))
	if query == "" {
		return musiclib.Album{}, false
	}
	for _, album := range albums {
		if somafm.Fold(album.Name) == query {
			return album, true
		}
	}
	if index := uniqueFoldMatch(len(albums), func(i int) string { return somafm.Fold(albums[i].Name) }, query, true); index >= 0 {
		return albums[index], true
	}
	if index := uniqueFoldMatch(len(albums), func(i int) string { return somafm.Fold(albums[i].Name) }, query, false); index >= 0 {
		return albums[index], true
	}
	return musiclib.Album{}, false
}

func matchTrack(tracks []musiclib.Track, name string) (musiclib.Track, bool) {
	query := somafm.Fold(strings.TrimSpace(name))
	if query == "" {
		return musiclib.Track{}, false
	}
	for _, track := range tracks {
		if somafm.Fold(track.Title) == query {
			return track, true
		}
	}
	if index := uniqueFoldMatch(len(tracks), func(i int) string { return somafm.Fold(tracks[i].Title) }, query, true); index >= 0 {
		return tracks[index], true
	}
	if index := uniqueFoldMatch(len(tracks), func(i int) string { return somafm.Fold(tracks[i].Title) }, query, false); index >= 0 {
		return tracks[index], true
	}
	return musiclib.Track{}, false
}

// uniqueFoldMatch returns the only index whose folded value has the query as a
// prefix (prefix=true) or anywhere as a substring, or -1.
func uniqueFoldMatch(n int, value func(int) string, query string, prefix bool) int {
	found := -1
	for i := 0; i < n; i++ {
		candidate := value(i)
		ok := strings.Contains(candidate, query)
		if prefix {
			ok = strings.HasPrefix(candidate, query)
		}
		if !ok {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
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
	Library     *musiclib.Index
	Sources     []config.MusicSource
	Catalogue   *somafm.Catalogue
	DefaultGain float64
	Store       *store.Store
	DataKey     []byte
	// Remote is the household music server. Nil keeps playback local.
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
	play := &Play{Library: cfg.Library, Sources: cfg.Sources, Catalogue: cfg.Catalogue, DefaultGain: cfg.DefaultGain, Store: cfg.Store, TokenKey: musiclib.TrackTokenKey(cfg.DataKey), Remote: cfg.Remote}
	tools.Register(r, play, tools.Spec{
		Name:         ToolPlay,
		Description:  "Play a station by source id, a local track by title/artist, or the best match for a mood/genre query. Also plays a random favourite when favourites is true.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":     map[string]any{"type": "string", "description": "Configured stream id, for example tsf, comercial, or somafm-groovesalad."},
				"query":      map[string]any{"type": "string", "description": "Track title, artist, album, station name, genre, or mood."},
				"artist":     map[string]any{"type": "string", "description": "Optional library artist. With several albums and no album, the tool asks which album."},
				"album":      map[string]any{"type": "string", "description": "Optional library album."},
				"track":      map[string]any{"type": "string", "description": "Optional library track title."},
				"favourites": map[string]any{"type": "boolean", "description": "Play a random station the signed-in member saved; members only."},
			},
		},
	})
	find := &Find{Catalogue: cfg.Catalogue, Library: cfg.Library}
	tools.Register(r, find, tools.Spec{
		Name:         ToolFind,
		Description:  "List up to six SomaFM stations matching a genre, mood, or description and the matching library artists/albums/tracks, without playing anything. Give query, artist, album, or track.",
		GuestAllowed: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":  map[string]any{"type": "string", "description": "Genre, mood, station, artist, album, or track, for example \"soul ou jazz\"."},
				"artist": map[string]any{"type": "string", "description": "Optional library artist name."},
				"album":  map[string]any{"type": "string", "description": "Optional library album name."},
				"track":  map[string]any{"type": "string", "description": "Optional library track title."},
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
