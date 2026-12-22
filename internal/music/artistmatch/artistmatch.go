// Package artistmatch finds the household artist a mistyped search query
// probably meant. It is pure and deterministic: no network, no model, so a
// correction can be tested and reasoned about.
package artistmatch

import (
	"strings"
	"unicode"
)

const (
	// MinScore is the average per-token similarity (0..100) a candidate needs
	// before its spelling is trusted enough to rewrite a search.
	MinScore = 75
	// MinCompactRunes keeps very short names from matching by coincidence.
	MinCompactRunes = 4
	// minTokenScore lets a single typo pass ("kipsky" vs "kypski" scores 66)
	// while refusing unrelated words.
	minTokenScore = 55
	// minCompactScore is the whole-name fallback that catches glued or
	// connector words ("cmon and kipsky" against "C-Mon & Kypski").
	minCompactScore = 78
)

var accentFolder = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "ă", "a", "ą", "a",
	"ç", "c", "ć", "c", "č", "c",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ē", "e", "ė", "e", "ę", "e", "ě", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ī", "i", "į", "i", "ı", "i",
	"ñ", "n", "ń", "n", "ň", "n",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o", "ő", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ū", "u", "ų", "u",
	"ý", "y", "ÿ", "y",
	"š", "s", "ś", "s", "ž", "z", "ź", "z", "ż", "z",
	"ğ", "g", "ł", "l", "œ", "oe", "æ", "ae", "ß", "ss",
)

// connectors are ignored when comparing whole names: people say "and" where
// the artist name prints "&".
var connectors = map[string]struct{}{"and": {}, "e": {}, "y": {}, "und": {}}

// Correct rewrites query with the closest artist name from candidates when a
// token-level fuzzy match is confident. Words outside the artist name stay in
// place, so "C'Mon & Kipsky Static Traveller" keeps the album title.
func Correct(query string, candidates []string) (string, bool) {
	original, folded := tokenize(query)
	if len(folded) == 0 || len(folded) > 12 {
		return query, false
	}
	if len(compact(folded)) < MinCompactRunes {
		return query, false
	}

	bestName := ""
	bestScore := -1.0
	var bestMatched []bool
	for _, candidate := range candidates {
		_, candidateFolded := tokenize(candidate)
		if len(candidateFolded) == 0 || len(compact(candidateFolded)) < MinCompactRunes {
			continue
		}
		score := -1.0
		var matched []bool
		if tokenMatched, total, required, ok := matchTokens(candidateFolded, folded); ok {
			average := float64(total) / float64(required)
			if average >= MinScore {
				unmatched := len(folded)
				for _, used := range tokenMatched {
					if used {
						unmatched--
					}
				}
				score = float64(total) * (1 - 0.25*float64(unmatched)/float64(len(folded)))
				matched = tokenMatched
			}
		}
		if compactScore := scoreTokens(compact(withoutConnectors(folded)), compact(candidateFolded)); compactScore >= minCompactScore {
			whole := float64(compactScore) * float64(len(candidateFolded))
			if whole > score {
				score, matched = whole, nil
			}
		}
		if score > bestScore {
			bestScore, bestName, bestMatched = score, candidate, matched
		}
	}
	if bestName == "" {
		return query, false
	}
	if bestMatched == nil {
		return bestName, true
	}

	rewritten := make([]string, 0, len(original))
	replaced := false
	for index, token := range original {
		if bestMatched[index] {
			if !replaced {
				rewritten = append(rewritten, bestName)
				replaced = true
			}
			continue
		}
		rewritten = append(rewritten, token)
	}
	return strings.Join(rewritten, " "), true
}

// matchTokens pairs every meaningful candidate token with the most similar
// unused query token. One-rune tokens ("c" in "C-Mon") are optional: they are
// marked when they match exactly but do not veto a candidate when the speaker
// omitted them.
func matchTokens(candidate, query []string) ([]bool, int, int, bool) {
	used := make([]bool, len(query))
	matched := make([]bool, len(query))
	total := 0
	required := 0
	for _, candidateToken := range candidate {
		optional := len([]rune(candidateToken)) <= 1
		bestIndex, bestSimilarity := -1, 0
		for queryIndex, queryToken := range query {
			if used[queryIndex] {
				continue
			}
			similarity := scoreTokens(candidateToken, queryToken)
			if similarity > bestSimilarity {
				bestIndex, bestSimilarity = queryIndex, similarity
			}
		}
		if optional {
			if bestIndex >= 0 && bestSimilarity == 100 {
				used[bestIndex] = true
				matched[bestIndex] = true
			}
			continue
		}
		if bestIndex < 0 || bestSimilarity < minTokenScore {
			return nil, 0, 0, false
		}
		used[bestIndex] = true
		matched[bestIndex] = true
		total += bestSimilarity
		required++
	}
	if required == 0 {
		return nil, 0, 0, false
	}
	return matched, total, required, true
}

// tokenize returns the original word tokens and their folded matching forms.
func tokenize(value string) ([]string, []string) {
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	var original []string
	start := -1
	for index, r := range value {
		if isWord(r) {
			if start < 0 {
				start = index
			}
			continue
		}
		if start >= 0 {
			original = append(original, value[start:index])
			start = -1
		}
	}
	if start >= 0 {
		original = append(original, value[start:])
	}
	folded := make([]string, len(original))
	for index, token := range original {
		folded[index] = accentFolder.Replace(strings.ToLower(token))
	}
	return original, folded
}

func withoutConnectors(tokens []string) []string {
	kept := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if _, ok := connectors[token]; ok {
			continue
		}
		kept = append(kept, token)
	}
	return kept
}

func compact(tokens []string) string {
	return strings.Join(tokens, "")
}

func scoreTokens(a, b string) int {
	first, second := []rune(a), []rune(b)
	if len(first) == 0 || len(second) == 0 {
		return 0
	}
	longest := max(len(first), len(second))
	distance := editDistance(first, second)
	if distance >= longest {
		return 0
	}
	return 100 * (longest - distance) / longest
}

func editDistance(a, b []rune) int {
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}
