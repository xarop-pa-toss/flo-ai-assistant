package somafm

import (
	"sort"
	"strings"
)

// Field weights. A curated tag is the strongest signal because the operator
// reviewed it; the title is next (people name the station they want), then the
// genre, then the free-text description. For each query token only the highest
// matching field counts once, so a channel that says "ambient" five times does
// not outrank a channel whose curated tags match two different query words.
const (
	weightTag   = 10
	weightTitle = 6
	weightGenre = 4
	weightDesc  = 2
	// phraseBonus rewards the whole query (after folding and stopwords)
	// appearing verbatim in the title or a tag: "drone zone" should not be a
	// coin flip against "drone" alone.
	phraseBonus = 6
	// maxQueryTokens caps the token work per query. Scoring rebuilds a set per
	// channel, so a pasted paragraph must not multiply that by hundreds.
	maxQueryTokens = 32
)

// Match is one ranked channel for a query.
type Match struct {
	Channel Channel
	Score   int
	// Why is a short pt-PT explanation for the alternatives list.
	Why string
}

type scoredMatch struct {
	Match
	titleHits int
}

type indexedChannel struct {
	channel Channel
	title   []string
	tags    []string
	genre   []string
	desc    []string
	// folded whole strings, for the phrase bonus
	titleText string
	tagText   string
}

func buildIndex(channels []Channel) []indexedChannel {
	out := make([]indexedChannel, 0, len(channels))
	for _, channel := range channels {
		tags := Tags(channel.ID)
		ic := indexedChannel{
			channel:   channel,
			title:     uniqueTokens(tokenize(channel.Title)),
			tags:      uniqueTokens(flatten(tags)),
			genre:     uniqueTokens(tokenize(GenreLabel(channel.Genre))),
			desc:      uniqueTokens(tokenize(channel.Description)),
			titleText: strings.Join(tokenize(channel.Title), " "),
			tagText:   strings.Join(uniqueTokens(flatten(tags)), " "),
		}
		out = append(out, ic)
	}
	return out
}

func flatten(groups []string) []string {
	out := make([]string, 0, len(groups)*2)
	for _, group := range groups {
		out = append(out, tokenize(group)...)
	}
	return out
}

func uniqueTokens(tokens []string) []string {
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if token == "" {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

// Match ranks the catalogue for a spoken query. It is deterministic: score
// descending, then title-token overlap descending, then channel id ascending.
// The id tie-break is stable across catalogue refreshes because channels are
// stored in id order.
func (c *Catalogue) Match(query string, limit int) []Match {
	if c == nil || !c.cfg.Enabled {
		return nil
	}
	tokens := tokenize(query)
	if len(tokens) > maxQueryTokens {
		tokens = tokens[:maxQueryTokens]
	}
	tokens = expandQuery(tokens)
	if len(tokens) == 0 {
		return nil
	}
	phrase := strings.Join(uniqueTokens(tokens), " ")

	c.mu.RLock()
	index := c.index
	c.mu.RUnlock()

	hits := make([]scoredMatch, 0, len(index))
	for _, ic := range index {
		score, titleHits, why := ic.score(tokens, phrase)
		if score <= 0 {
			continue
		}
		hits = append(hits, scoredMatch{
			Match:     Match{Channel: ic.channel, Score: score, Why: why},
			titleHits: titleHits,
		})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].titleHits != hits[j].titleHits {
			return hits[i].titleHits > hits[j].titleHits
		}
		return hits[i].Channel.ID < hits[j].Channel.ID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Match, len(hits))
	for i, hit := range hits {
		out[i] = hit.Match
	}
	return out
}

func (ic indexedChannel) score(tokens []string, phrase string) (int, int, string) {
	titleSet := toSet(ic.title)
	tagSet := toSet(ic.tags)
	genreSet := toSet(ic.genre)
	descSet := toSet(ic.desc)

	score := 0
	titleHits := 0
	var matchedTags, matchedOther []string
	for _, token := range tokens {
		best := 0
		if _, ok := tagSet[token]; ok {
			best = weightTag
			matchedTags = append(matchedTags, token)
		}
		if _, ok := titleSet[token]; ok {
			titleHits++
			if weightTitle > best {
				best = weightTitle
			}
			matchedOther = append(matchedOther, token)
		}
		if _, ok := genreSet[token]; ok && weightGenre > best {
			best = weightGenre
		}
		if _, ok := descSet[token]; ok && weightDesc > best {
			best = weightDesc
		}
		score += best
	}
	if len(tokens) > 1 {
		if strings.Contains(" "+ic.titleText+" ", " "+phrase+" ") ||
			strings.Contains(" "+ic.tagText+" ", " "+phrase+" ") {
			score += phraseBonus
		}
	}
	if score == 0 {
		return 0, 0, ""
	}

	parts := make([]string, 0, 4)
	if len(matchedTags) > 0 {
		parts = append(parts, "tags "+strings.Join(uniqueTokens(matchedTags), ", "))
	}
	if titleHits > 0 {
		parts = append(parts, "título")
	}
	if score > 0 && len(parts) == 0 {
		parts = append(parts, "género ou descrição")
	}
	return score, titleHits, strings.Join(parts, "; ")
}

func toSet(tokens []string) map[string]struct{} {
	set := make(map[string]struct{}, len(tokens))
	for _, token := range tokens {
		set[token] = struct{}{}
	}
	return set
}

// expandQuery adds synonym Tokens. Aliases are additive: the original token
// still scores, so "rock" keeps matching a channel literally tagged rock while
// also reaching metal and indie.
func expandQuery(tokens []string) []string {
	out := make([]string, 0, len(tokens)*2)
	for _, token := range tokens {
		out = append(out, token)
		if aliases, ok := synonyms[token]; ok {
			out = append(out, aliases...)
		}
	}
	return uniqueTokens(out)
}

// tokenize folds accents and lowercases, then splits on anything that is not a
// letter or digit. "Dragão" and "dragao" therefore tokenize identically.
func tokenize(s string) []string {
	folded := Fold(s)
	tokens := make([]string, 0, 8)
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		token := b.String()
		b.Reset()
		if _, stop := stopwords[token]; stop {
			return
		}
		tokens = append(tokens, token)
	}
	for _, r := range folded {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return tokens
}

// Fold strips the Latin accents the household actually types and speaks,
// lowercasing first so one replacer handles both cases. It is exported so the
// music adapter can compare remote track titles on the same folded alphabet.
func Fold(s string) string {
	return accentFolder.Replace(strings.ToLower(s))
}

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

// stopwords are words that carry no taste: articles, prepositions, and the
// verbs people wrap around a request ("põe música de soul"). Portuguese and
// English, already folded.
var stopwords = map[string]struct{}{
	"a": {}, "o": {}, "os": {}, "as": {}, "um": {}, "uma": {}, "uns": {}, "umas": {},
	"de": {}, "da": {}, "do": {}, "das": {}, "dos": {}, "dum": {}, "duma": {},
	"em": {}, "no": {}, "na": {}, "nos": {}, "nas": {}, "num": {}, "numa": {},
	"ao": {}, "aos": {},
	"com": {}, "sem": {}, "por": {}, "para": {}, "pra": {}, "que": {}, "e": {}, "ou": {},
	"me": {}, "te": {}, "se": {}, "lhe": {}, "vos": {},
	"sao": {}, "ser": {}, "esta": {}, "este": {}, "isso": {}, "isto": {},
	"the": {}, "an": {}, "and": {}, "or": {}, "of": {}, "to": {}, "for": {}, "with": {},
	"some": {}, "any": {}, "something": {}, "anything": {},
	"musica": {}, "music": {}, "radio": {}, "estacao": {}, "canal": {}, "channel": {},
	"toca": {}, "tocar": {}, "toque": {}, "toca-me": {}, "poe": {}, "coloca": {},
	"ouvir": {}, "ouve": {}, "ouvimos": {}, "play": {}, "put": {}, "on": {}, "listen": {},
	"quero": {}, "queria": {}, "gostava": {}, "gosto": {}, "want": {}, "would": {}, "like": {},
	"da-me": {}, "give": {}, "find": {}, "procura": {}, "procurar": {},
	"algo": {}, "alguma": {}, "algum": {}, "coisa": {}, "please": {}, "favor": {},
	"flo": {}, "hey": {}, "ola": {}, "bom": {}, "dia": {},
}

// synonyms keeps European Portuguese and a few English phrasings pointing at
// the tags the catalogue actually uses. Small on purpose: every entry is a
// promise that the target tag exists somewhere in channelTags.
var synonyms = map[string][]string{
	"chill":        {"downtempo", "ambient"},
	"calmo":        {"ambient", "chill", "downtempo"},
	"calma":        {"ambient", "chill", "downtempo"},
	"relax":        {"chill", "ambient", "downtempo"},
	"relaxar":      {"chill", "ambient", "downtempo"},
	"foco":         {"focus", "ambient"},
	"concentrar":   {"focus", "ambient"},
	"concentracao": {"focus", "ambient"},
	"estudar":      {"focus", "ambient"},
	"trabalho":     {"focus", "ambient"},
	"dormir":       {"sleep", "ambient", "drone"},
	"sono":         {"sleep", "ambient", "drone"},
	"oitenta":      {"80s"},
	"setenta":      {"70s"},
	"sessenta":     {"60s"},
	"rock":         {"metal", "indie", "alternative"},
	"festa":        {"dance", "electronic"},
	"dancar":       {"dance", "electronic"},
	"dance":        {"electronic"},
	"natal":        {"christmas", "holiday", "festive"},
	"christmas":    {"holiday"},
	"eletronica":   {"electronic"},
	"electronica":  {"electronic"},
	"espacial":     {"space"},
	"space":        {"ambient"},
	"guitarra":     {"guitar", "rock"},
	"rap":          {"hiphop"},
	"hip":          {"hiphop"},
	"hop":          {"hiphop"},
	"clasica":      {"classic", "modern composition"},
	"classica":     {"classic", "modern composition"},
	"celta":        {"celtic", "folk"},
	"vapor":        {"vaporwave"},
	"punk":         {"metal", "rock"},
	"jamaica":      {"reggae", "ska"},
	"brasil":       {"brazilian", "bossa nova", "samba"},
	"japao":        {"world"},
}
