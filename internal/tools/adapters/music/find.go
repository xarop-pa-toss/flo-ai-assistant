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

// queryCandidate is one possible answer to a spoken query across the
// configured radio streams and the SomaFM channels. Confidence is a local
// 0-100 scale so both kinds can be compared; a SomaFM score is doubled
// because curated tags start at 10 while a station label hit starts at 70.
// Ties resolve by label, then id.
type queryCandidate struct {
	confidence int
	kind       string // "stream"
	source     config.MusicSource
	match      somafm.Match
}

// candidates ranks every station match for a query: configured streams and
// SomaFM tags both fill in station, mood, and genre requests.
func (t *Play) candidates(query string) []queryCandidate {
	folded := somafm.Fold(strings.TrimSpace(query))
	out := make([]queryCandidate, 0, 8)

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
		return out[i].source.Label < out[j].source.Label
	})
	return out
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
	return t.alternatives(query, top.source.ID)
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

// FindInput is the input for music.find. Query is the free-form spoken text.
type FindInput struct {
	Query string `json:"query"`
}

// Find lists stations matching a query without playing anything.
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
	if query == "" {
		return adaptutil.Error(ToolFind, "bad_input", "give a query",
			lingo.T(lang, "Diz-me o que procuras.", "Tell me what to look for.")), nil
	}
	if runes := utf8.RuneCountInString(query); runes < minQueryRunes || runes > maxQueryRunes {
		return adaptutil.Error(ToolFind, "bad_input", fmt.Sprintf("query must be 2 to %d characters", maxQueryRunes),
			lingo.T(lang, "Diz-me entre duas letras e uma frase curta do que procuras.", "Give me between two letters and a short phrase of what you are looking for.")), nil
	}

	results := make([]findResult, 0, findLimit)
	labels := make([]string, 0, findLimit)
	if t.Catalogue != nil && t.Catalogue.Enabled() {
		for _, match := range t.Catalogue.Match(query, findLimit) {
			results = append(results, findResult{
				ID:          somafm.SourceID(match.Channel.ID),
				Label:       match.Channel.Title + " — SomaFM",
				Genre:       somafm.GenreLabel(match.Channel.Genre),
				Description: match.Channel.Description,
				Mood:        somafm.Mood(match.Channel.ID),
			})
			labels = append(labels, match.Channel.Title)
		}
	}

	detail := map[string]any{
		"results": results,
		"matches": map[string]any{
			"stations": results,
		},
		"total": len(results),
	}
	if len(results) == 0 {
		if t.Catalogue == nil || !t.Catalogue.Enabled() {
			return adaptutil.Error(ToolFind, "not_found", "SomaFM is disabled; there are no stations to search",
				lingo.T(lang, "Não tenho estações da SomaFM ligadas.", "I don't have any SomaFM stations turned on.")), nil
		}
		return adaptutil.Result(ToolFind,
			lingo.T(lang, "Não encontrei nada para \""+query+"\".", "I found nothing for \""+query+"\"."),
			detail), nil
	}

	spoken := lingo.T(lang,
		"Tenho "+joinNatural(labels, "e")+".",
		"I have "+joinNatural(labels, "and")+".")
	return adaptutil.Result(ToolFind, spoken, detail), nil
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
