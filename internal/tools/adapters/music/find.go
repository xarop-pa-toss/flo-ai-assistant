package music

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolFind      = "music.find"
	ToolFavourite = "music.favourite"
	// findLimit is how many stations Flo will list when asked what she has.
	findLimit = 6
	// alternativeLimit is how many "I also have..." options travel with a play.
	alternativeLimit = 3
)

// queryCandidate is one possible answer to a spoken query, across the local
// library, the configured radio streams, and the SomaFM channels. Confidence
// is a local 0-100 scale so the three kinds can be compared; a SomaFM score is
// doubled because curated tags start at 10 while a local title hit starts at
// 60. Ties resolve by kind (track, then stream), then label, then id.
type queryCandidate struct {
	confidence int
	kind       string // "track" or "stream"
	track      musiclib.Track
	source     config.MusicSource
	match      somafm.Match
}

// candidates ranks every kind of match for a query. Local track titles are
// checked first for an exact/prefix hit, because asking for a file by name is
// unambiguous; SomaFM tags then fill in mood and genre requests. The library
// is member-only: a guest sees streams, never a member's private filenames.
func (t *Play) candidates(query string, actor auth.AuthSession) []queryCandidate {
	folded := somafm.Fold(strings.TrimSpace(query))
	out := make([]queryCandidate, 0, 8)

	if t.Library != nil && actor.Role != auth.RoleGuest {
		for _, track := range t.Library.Search(query) {
			out = append(out, queryCandidate{
				confidence: trackConfidence(folded, track),
				kind:       "track",
				track:      track,
			})
			if len(out) >= findLimit {
				break
			}
		}
	}

	for _, source := range t.Sources {
		if strings.HasPrefix(source.ID, "somafm-") {
			continue
		}
		if confidence := streamConfidence(folded, source); confidence > 0 {
			out = append(out, queryCandidate{confidence: confidence, kind: "stream", source: source})
		}
	}

	if t.Catalogue != nil {
		for _, match := range t.Catalogue.Match(query, findLimit) {
			source, ok := t.Catalogue.Source(somafm.SourceID(match.Channel.ID))
			if !ok {
				continue
			}
			out = append(out, queryCandidate{
				confidence: match.Score * 2,
				kind:       "stream",
				source:     source,
				match:      match,
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].confidence != out[j].confidence {
			return out[i].confidence > out[j].confidence
		}
		if out[i].kind != out[j].kind {
			return out[i].kind == "track"
		}
		return candidateLabel(out[i]) < candidateLabel(out[j])
	})
	return out
}

func candidateLabel(candidate queryCandidate) string {
	if candidate.kind == "track" {
		label := candidate.track.Title
		if candidate.track.Artist != "" {
			label += " — " + candidate.track.Artist
		}
		return label
	}
	return candidate.source.Label
}

func trackConfidence(foldedQuery string, track musiclib.Track) int {
	if foldedQuery == "" {
		return 0
	}
	title := somafm.Fold(track.Title)
	artist := somafm.Fold(track.Artist)
	switch {
	case title == foldedQuery:
		return 100
	case strings.HasPrefix(title, foldedQuery):
		return 80
	case strings.Contains(title, foldedQuery):
		return 60
	case artist != "" && strings.Contains(artist, foldedQuery):
		return 50
	default:
		return 40
	}
}

func streamConfidence(foldedQuery string, source config.MusicSource) int {
	if foldedQuery == "" {
		return 0
	}
	id := somafm.Fold(source.ID)
	label := somafm.Fold(source.Label)
	switch {
	case id == foldedQuery || label == foldedQuery:
		return 95
	case strings.Contains(label, foldedQuery):
		return 70
	case strings.Contains(id, foldedQuery):
		return 70
	default:
		return 0
	}
}

// alternativesFor offers other stations only when the top match is genuinely
// ambiguous. A runaway winner makes the runner-up noise, and scoring it again
// would rebuild every channel set for a query that already has an answer.
func (t *Play) alternativesFor(query string, top queryCandidate, ranked []queryCandidate) []alternative {
	if len(ranked) < 2 || ranked[0].confidence-ranked[1].confidence >= unambiguousLead {
		return nil
	}
	chosenID := ""
	if top.kind == "stream" {
		chosenID = top.source.ID
	}
	return t.alternatives(query, chosenID)
}

// alternatives returns up to three SomaFM channels other than the chosen one,
// so Flo can offer "também tenho...".
func (t *Play) alternatives(query string, chosenID string) []alternative {
	if t.Catalogue == nil {
		return nil
	}
	matches := t.Catalogue.Match(query, findLimit)
	out := make([]alternative, 0, alternativeLimit)
	for _, match := range matches {
		id := somafm.SourceID(match.Channel.ID)
		if id == chosenID {
			continue
		}
		out = append(out, alternative{ID: id, Label: match.Channel.Title + " — SomaFM", Why: match.Why})
		if len(out) == alternativeLimit {
			break
		}
	}
	return out
}

// FindInput is the input for music.find.
type FindInput struct {
	Query string `json:"query"`
}

// Find lists SomaFM options without playing anything.
type Find struct {
	Catalogue *somafm.Catalogue
}

func (*Find) Name() string { return ToolFind }

// findResult is one row of music.find.
type findResult struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Genre       string `json:"genre"`
	Description string `json:"description"`
	Mood        string `json:"mood"`
}

func (t *Find) Run(ctx context.Context, in FindInput, _ auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	query := strings.TrimSpace(in.Query)
	if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
		return adaptutil.Error(ToolFind, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
			lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que procuras.", "Give me between two letters and a short phrase of what you are looking for.")), nil
	}
	if t.Catalogue == nil || !t.Catalogue.Enabled() {
		// With the SomaFM integration off there is no station catalogue to
		// search, so the honest answer is not-found rather than an empty list.
		return adaptutil.Error(ToolFind, "not_found", "SomaFM is disabled; there are no stations to search",
			lingo.T(lang, "Não tenho estações da SomaFM ligadas.", "I don't have any SomaFM stations turned on.")), nil
	}
	matches := t.Catalogue.Match(query, findLimit)
	if len(matches) == 0 {
		return adaptutil.Result(ToolFind,
			lingo.T(lang, "Não encontrei estações para \""+query+"\".", "I found no stations for \""+query+"\"."),
			map[string]any{"results": []findResult{}}), nil
	}
	results := make([]findResult, 0, len(matches))
	labels := make([]string, 0, len(matches))
	for _, match := range matches {
		results = append(results, findResult{
			ID:          somafm.SourceID(match.Channel.ID),
			Label:       match.Channel.Title + " — SomaFM",
			Genre:       somafm.GenreLabel(match.Channel.Genre),
			Description: match.Channel.Description,
			Mood:        somafm.Mood(match.Channel.ID),
		})
		labels = append(labels, match.Channel.Title)
	}
	spoken := lingo.T(lang,
		fmt.Sprintf("Tenho %s.", joinNatural(labels, "e")),
		fmt.Sprintf("I have %s.", joinNatural(labels, "and")))
	return adaptutil.Result(ToolFind, spoken, map[string]any{"results": results}), nil
}

// joinNatural joins labels with commas and a final conjunction.
func joinNatural(labels []string, conjunction string) string {
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return labels[0]
	case 2:
		return labels[0] + " " + conjunction + " " + labels[1]
	}
	return strings.Join(labels[:len(labels)-1], ", ") + " " + conjunction + " " + labels[len(labels)-1]
}

// alternative is one option offered alongside a play result.
type alternative struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Why   string `json:"why"`
}
