package music

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const ToolNowPlaying = "music.now_playing"

// NowPlayingInput is the input for music.now_playing.
type NowPlayingInput struct {
	Source string `json:"source"`
}

// NowPlaying reports the current track on a SomaFM channel, or says honestly
// that the source cannot be inspected.
type NowPlaying struct {
	Catalogue *somafm.Catalogue
	Library   *musiclib.Index
	Sources   []config.MusicSource
}

func (*NowPlaying) Name() string { return ToolNowPlaying }

type songView struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
}

type nowPlayingDetail struct {
	Source      sourceRef  `json:"source"`
	Now         *songView  `json:"now,omitempty"`
	Recent      []songView `json:"recent,omitempty"`
	Unsupported bool       `json:"unsupported,omitempty"`
}

func (t *NowPlaying) Run(ctx context.Context, in NowPlayingInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	sourceID := strings.TrimSpace(in.Source)
	if sourceID == "" {
		sourceID = t.defaultSource()
	}
	if sourceID == "" {
		return adaptutil.Error(ToolNowPlaying, "bad_input", "source is required",
			lingo.T(lang, "Diz-me de que estação queres saber o que está a dar.", "Tell me which station you want to know about.")), nil
	}

	if !strings.HasPrefix(strings.ToLower(sourceID), "somafm-") {
		// The local library is member-only: a guest must not confirm that a
		// file exists, even through an unsupported-source answer.
		lib := t.Library.Snapshot()
		if actor.Role != auth.RoleGuest {
			if track, ok := lib.Resolve(sourceID); ok {
				return t.unsupported(lang, sourceID, track.Title)
			}
		}
		if label, ok := t.knownStream(sourceID); ok {
			return t.unsupported(lang, sourceID, label)
		}
		return adaptutil.Error(ToolNowPlaying, "not_found", unknownSourceMessage(sourceID, t.Sources),
			lingo.T(lang, "Não tenho essa estação.", "I don't have that station.")), nil
	}

	if t.Catalogue == nil {
		return adaptutil.Error(ToolNowPlaying, "not_found", unknownSourceMessage(sourceID, t.Sources),
			lingo.T(lang, "Não tenho essa estação.", "I don't have that station.")), nil
	}
	channel, ok := t.Catalogue.Channel(sourceID)
	if !ok {
		return adaptutil.Error(ToolNowPlaying, "not_found", unknownSourceMessage(sourceID, t.Sources),
			lingo.T(lang, "Não tenho essa estação.", "I don't have that station.")), nil
	}
	playing, err := t.Catalogue.NowPlaying(ctx, channel.ID)
	if err != nil {
		// Typed upstream failure: say so, never invent a track.
		if errors.Is(err, somafm.ErrUpstreamUnavailable) {
			return adaptutil.Error(ToolNowPlaying, "upstream_unavailable", err.Error(),
				lingo.T(lang, "Não consigo ver o que está a dar agora em "+channel.Title+".",
					"I can't see what is playing on "+channel.Title+" right now.")), nil
		}
		return adaptutil.Internal(lang, ToolNowPlaying, "could not read now playing"), nil
	}

	detail := nowPlayingDetail{
		Source: sourceRef{ID: somafm.SourceID(channel.ID), Label: channel.Title + " — SomaFM"},
		Now:    songViewOf(playing.Now),
		Recent: make([]songView, 0, len(playing.Recent)),
	}
	for _, song := range playing.Recent {
		detail.Recent = append(detail.Recent, *songViewOf(song))
	}
	spoken := spokenNow(lang, channel.Title, playing.Now)
	return adaptutil.Result(ToolNowPlaying, spoken, detail), nil
}

func (t *NowPlaying) defaultSource() string {
	if t.Catalogue != nil && t.Catalogue.Len() == 1 {
		for _, channel := range t.Catalogue.Channels() {
			return somafm.SourceID(channel.ID)
		}
	}
	somafmCount := 0
	last := ""
	for _, source := range t.Sources {
		if strings.HasPrefix(source.ID, "somafm-") {
			somafmCount++
			last = source.ID
		}
	}
	if somafmCount == 1 {
		return last
	}
	return ""
}

func (t *NowPlaying) knownStream(sourceID string) (string, bool) {
	for _, source := range t.Sources {
		if strings.EqualFold(source.ID, sourceID) {
			return source.Label, true
		}
	}
	return "", false
}

func (t *NowPlaying) unsupported(lang lingo.Lang, sourceID, label string) (tools.ToolResult, error) {
	if label == "" {
		label = sourceID
	}
	return adaptutil.Result(ToolNowPlaying,
		lingo.T(lang, "Não consigo saber o que está a dar em "+label+".", "I can't tell what is playing on "+label+"."),
		nowPlayingDetail{Source: sourceRef{ID: sourceID, Label: label}, Unsupported: true}), nil
}

func songViewOf(song somafm.Song) *songView {
	return &songView{Title: song.Title, Artist: song.Artist, Album: song.Album}
}

// spokenNow builds the pt-PT/English sentence, omitting absent fields instead
// of saying "unknown artist".
func spokenNow(lang lingo.Lang, channelTitle string, song somafm.Song) string {
	credit := song.Title
	if song.Artist != "" && song.Title != "" {
		credit = song.Artist + ", " + song.Title
	} else if song.Artist != "" {
		credit = song.Artist
	}
	if credit == "" {
		return lingo.T(lang, "Não sei o que está a dar agora em "+channelTitle+".", "I don't know what is playing on "+channelTitle+" right now.")
	}
	return lingo.T(lang,
		fmt.Sprintf("A dar agora em %s: %s.", channelTitle, credit),
		fmt.Sprintf("Now playing on %s: %s.", channelTitle, credit))
}
