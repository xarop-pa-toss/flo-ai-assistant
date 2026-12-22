// Package lingo holds Flo's language policy: a deterministic, model-free
// detector for the language of one user turn, the pt-PT/English text helper
// that user-visible strings render through, and the typed context keys that
// carry the resolved turn language and speech language from the HTTP layer to
// the tool runtime.
package lingo

import (
	"context"
	"strings"
	"unicode"
)

// Lang is a language Flo can reply in. PT means European Portuguese (pt-PT);
// Flo never replies in Brazilian Portuguese. EN means English.
type Lang string

const (
	// PT is European Portuguese, Flo's default language.
	PT Lang = "pt-PT"
	// EN is English.
	EN Lang = "en"
)

// Default is the language of a fresh, empty, or ambiguous turn.
const Default = PT

// Speech language codes handed to Gemini TTS in SpeechConfig.LanguageCode.
const (
	SpeechPT = "pt-PT"
	SpeechEN = "en-US"
)

// Scoring weights. An accented character is strong evidence (English never
// uses ã/õ/ç/á), a known word is stronger still, and an unambiguous English
// household phrase is stronger again; ties fall back to Default.
const (
	wordWeight   = 3
	accentWeight = 2
	phraseWeight = 2
)

// portugueseWords holds high-frequency pt-PT words, stored accent-stripped
// because Detect de-accents before lookup. Bare "no", "me", "do", "a" and "e"
// are deliberately absent: they read as English or Portuguese depending on the
// sentence and would cancel the signal out.
var portugueseWords = map[string]struct{}{
	"nao": {}, "esta": {}, "ola": {}, "obrigado": {}, "obrigada": {},
	"para": {}, "que": {}, "com": {}, "meu": {}, "minha": {},
	"hoje": {}, "agora": {}, "tem": {}, "quero": {}, "podes": {}, "podias": {},
	"sao": {}, "tambem": {}, "quando": {}, "onde": {}, "porque": {},
	"fazer": {}, "vou": {}, "bem": {}, "tudo": {}, "muito": {},
	"aqui": {}, "ainda": {}, "depois": {}, "dos": {}, "das": {}, "pelo": {}, "pela": {},
	"ser": {}, "estar": {}, "lista": {}, "adiciona": {}, "apaga": {},
}

// englishWords holds the English function words that never appear in a pt-PT
// sentence, plus the household verbs and nouns that are unambiguous in pt-PT
// and make up most short commands ("play", "pause", "call", "good morning").
// Content words that are also Portuguese are absent: "some" is a form of
// somar, "volume" is spelled the same, and "more"/"bem", "no", "do", "a" and
// "e" all read as Portuguese. Purely quoted English titles stay neutral because
// only these fixed words score.
var englishWords = map[string]struct{}{
	"the": {}, "and": {}, "you": {}, "your": {}, "yours": {},
	"what": {}, "how": {}, "please": {}, "can": {}, "could": {},
	"would": {}, "should": {}, "is": {}, "are": {}, "was": {}, "were": {},
	"will": {}, "this": {}, "that": {}, "these": {}, "those": {},
	"with": {}, "for": {}, "from": {}, "have": {}, "has": {}, "had": {},
	"my": {}, "it": {}, "its": {}, "i": {}, "i'm": {}, "don't": {}, "doesn't": {},
	"not": {}, "add": {}, "show": {}, "tell": {}, "want": {}, "need": {},
	"hello": {}, "hey": {}, "hi": {}, "thanks": {}, "thank": {},
	"today": {}, "now": {}, "list": {},
	// Household verbs and nouns that never occur in pt-PT sentences.
	"play": {}, "pause": {}, "stop": {}, "call": {}, "good": {}, "well": {},
	"done": {}, "morning": {}, "evening": {}, "night": {}, "mom": {}, "dad": {},
	"music": {}, "louder": {}, "quieter": {}, "turn": {}, "on": {}, "off": {},
	"set": {}, "make": {}, "day": {}, "week": {}, "tomorrow": {}, "tonight": {},
	"weather": {}, "rain": {}, "light": {}, "lights": {}, "home": {}, "room": {},
	"kitchen": {}, "timer": {}, "alarm": {}, "remember": {}, "find": {},
	"search": {}, "help": {}, "yes": {}, "sorry": {}, "love": {}, "nice": {},
	"great": {}, "joke": {}, "story": {}, "news": {}, "start": {}, "again": {},
	"later": {}, "everything": {}, "something": {},
}

// englishPhrases holds bigrams that read as one complete English utterance.
// They earn a bonus so a short greeting is not one Portuguese function word
// away from a tie. "play some" covers the ambiguous "some" (a form of somar)
// without ever scoring that token on its own.
var englishPhrases = [][2]string{
	{"good", "morning"}, {"good", "evening"}, {"good", "night"},
	{"well", "done"}, {"thank", "you"}, {"how", "are"}, {"how", "is"},
	{"turn", "on"}, {"turn", "off"}, {"play", "some"},
}

// Detect returns the language of text: EN when the English evidence strictly
// outweighs the Portuguese evidence, PT otherwise. It is a pure function of the
// text, holds no state, and never calls the model. Empty, single-word, or
// ambiguous turns fall back to Default (pt-PT).
func Detect(text string) Lang {
	lang, _ := DetectWithEvidence(text)
	return lang
}

// DetectWithEvidence is Detect plus whether the text carried any language
// evidence at all. Ambiguous input such as "Ok." or "Done" reports Default
// with false, which lets callers treat it as a match instead of a drift.
func DetectWithEvidence(text string) (Lang, bool) {
	if strings.TrimSpace(text) == "" {
		return Default, false
	}
	portuguese, english, _, _ := scoreText(text)
	return resolveLanguage(portuguese, english)
}

// Confidence thresholds for callers that act on a detection (such as
// reconnecting a Live voice session). A lone short token ("please", "play",
// "Olá") scores below confidentScore, and a mixed turn must win by a clear
// margin so a loanword or tie cannot flip the session.
const (
	confidentScore  = 5
	confidentMargin = 3
)

// DetectConfident is Detect with a conservative evidence rule for decisions
// that have a cost (reconnecting a Live session). It returns the detected
// language and true only when the winning evidence clears confidentScore and
// leads by confidentMargin; ambiguous, single-loanword, and tied turns report
// false while leaving the detected language available to the caller.
func DetectConfident(text string) (Lang, bool) {
	if strings.TrimSpace(text) == "" {
		return Default, false
	}
	portuguese, english, portugueseHits, englishHits := scoreText(text)
	lang, evidenced := resolveLanguage(portuguese, english)
	if !evidenced {
		return lang, false
	}
	winning, losing, hits := portuguese, english, portugueseHits
	if lang == EN {
		winning, losing, hits = english, portuguese, englishHits
	}
	if winning < confidentScore || winning-losing < confidentMargin || hits < 2 {
		return lang, false
	}
	return lang, true
}

// scoreText accumulates the Portuguese and English evidence weights for text
// plus the number of matching word/phrase hits on each side. It is the single
// scoring implementation behind Detect, DetectWithEvidence, and
// DetectConfident.
func scoreText(text string) (portuguese, english, portugueseHits, englishHits int) {
	words := make([]string, 0, 16)
	word := make([]byte, 0, 24)

	flush := func() {
		if len(word) == 0 {
			return
		}
		w := string(word)
		words = append(words, w)
		if _, ok := portugueseWords[w]; ok {
			portuguese += wordWeight
			portugueseHits++
		}
		if _, ok := englishWords[w]; ok {
			english += wordWeight
			englishHits++
		}
		word = word[:0]
	}

	for _, r := range text {
		base, accented := stripAccent(unicode.ToLower(r))
		if accented {
			portuguese += accentWeight
		}
		if base >= 'a' && base <= 'z' {
			word = append(word, byte(base))
			continue
		}
		flush()
	}
	flush()

	for i := 0; i+1 < len(words); i++ {
		for _, phrase := range englishPhrases {
			if words[i] == phrase[0] && words[i+1] == phrase[1] {
				english += phraseWeight
				englishHits++
			}
		}
	}
	return portuguese, english, portugueseHits, englishHits
}

// resolveLanguage applies the tie-break rule: English must strictly outweigh
// Portuguese. A tie keeps Default (pt-PT) on every input length, so one
// ambiguous token can never flip the household language; an accent or a second
// Portuguese word settles a short turn in favour of pt-PT, and an unambiguous
// English household word ("play", "pause", "call") reaches EN on its own
// because it scores against zero Portuguese evidence.
func resolveLanguage(portuguese, english int) (Lang, bool) {
	if english > portuguese {
		return EN, true
	}
	return Default, portuguese > 0
}

// stripAccent maps a Latin accented letter to its base letter and reports
// whether the character carried a diacritic at all.
func stripAccent(r rune) (rune, bool) {
	switch r {
	case 'á', 'à', 'â', 'ã', 'ä':
		return 'a', true
	case 'é', 'è', 'ê', 'ë':
		return 'e', true
	case 'í', 'ì', 'î', 'ï':
		return 'i', true
	case 'ó', 'ò', 'ô', 'õ', 'ö':
		return 'o', true
	case 'ú', 'ù', 'û', 'ü':
		return 'u', true
	case 'ç':
		return 'c', true
	case 'ñ':
		return 'n', true
	}
	return r, false
}

// T returns the pt-PT string for lang and en for anything else. Unknown or
// empty languages get the Portuguese string so a missing key can never
// silently switch Flo to English.
func T(lang Lang, pt, en string) string {
	if lang == EN {
		return en
	}
	return pt
}

// brazilianWords are the unmistakable Brazilian Portuguese markers Flo must
// never say: European Portuguese uses tu, telemóvel, comboio, gelado, casa de
// banho and the "estar a + infinitive" construction instead.
var brazilianWords = map[string]struct{}{
	"voce": {}, "voces": {}, "celular": {}, "onibus": {}, "garoto": {}, "garota": {},
	"sorvete": {}, "banheiro": {}, "trem": {}, "carona": {}, "sanduiche": {},
	"planejamento": {}, "torcida": {},
}

// progressiveAuxiliaries open the Brazilian gerund construction ("estou
// tocando"); European Portuguese says "estou a tocar".
var progressiveAuxiliaries = map[string]struct{}{
	"estou": {}, "estas": {}, "esta": {}, "estamos": {}, "estao": {},
	"estava": {}, "estavam": {}, "andas": {}, "anda": {}, "andam": {},
}

// LooksBrazilianPortuguese reports whether text carries Brazilian Portuguese
// vocabulary or the Brazilian gerund progressive. It is only consulted for a
// reply already detected as Portuguese, so a stray English word cannot trip
// it.
func LooksBrazilianPortuguese(text string) bool {
	words := tokenizeLower(text)
	for i, w := range words {
		if _, ok := brazilianWords[w]; ok {
			return true
		}
		if i+1 >= len(words) {
			continue
		}
		next := words[i+1]
		if _, ok := progressiveAuxiliaries[w]; ok && len(next) > 4 && strings.HasSuffix(next, "ndo") {
			return true
		}
		if w == "a" && next == "gente" {
			return true
		}
		if w == "cafe" && next == "da" && i+2 < len(words) && words[i+2] == "manha" {
			return true
		}
	}
	return false
}

// tokenizeLower splits text into lowercased, accent-stripped ASCII words.
func tokenizeLower(text string) []string {
	words := make([]string, 0, 16)
	word := make([]byte, 0, 24)
	flush := func() {
		if len(word) == 0 {
			return
		}
		words = append(words, string(word))
		word = word[:0]
	}
	for _, r := range text {
		base, _ := stripAccent(unicode.ToLower(r))
		if base >= 'a' && base <= 'z' {
			word = append(word, byte(base))
			continue
		}
		flush()
	}
	flush()
	return words
}

type langKey struct{}

// WithLang returns a context carrying the resolved language of one turn. Tool
// adapters read it back with FromContext so spoken text matches the request.
func WithLang(ctx context.Context, lang Lang) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, langKey{}, lang)
}

// FromContext returns the turn language; PT when the context carries none, so
// a tool invoked outside the chat path still speaks pt-PT.
func FromContext(ctx context.Context) Lang {
	if ctx != nil {
		if lang, ok := ctx.Value(langKey{}).(Lang); ok && lang != "" {
			return lang
		}
	}
	return Default
}

type speechKey struct{}

// WithSpeechLanguage records the operator-configured primary speech language
// (FLO_TTS_LANGUAGE) on one request context. An empty code is ignored.
func WithSpeechLanguage(ctx context.Context, code string) context.Context {
	code = strings.TrimSpace(code)
	if code == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, speechKey{}, code)
}

// SpeechLanguage returns the configured primary speech language, defaulting to
// SpeechPT when the context carries none.
func SpeechLanguage(ctx context.Context) string {
	if ctx != nil {
		if code, ok := ctx.Value(speechKey{}).(string); ok {
			if trimmed := strings.TrimSpace(code); trimmed != "" {
				return trimmed
			}
		}
	}
	return SpeechPT
}

// SpeechCode maps a turn language to the Gemini TTS language code. English
// turns use en-US so the audio matches the English text; every other turn uses
// the operator-configured primary code.
func SpeechCode(ctx context.Context, lang Lang) string {
	if lang == EN {
		return SpeechEN
	}
	return SpeechLanguage(ctx)
}
