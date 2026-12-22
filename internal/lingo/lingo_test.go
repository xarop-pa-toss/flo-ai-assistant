package lingo

import (
	"context"
	"testing"
)

func TestDetectPortuguese(t *testing.T) {
	cases := []string{
		"Olá Flo, podes adicionar leite à minha lista?",
		"Quero que ponhas o leite na lista.",   // accents present
		"quero que ponhas leite na lista hoje", // no accents at all
		"Avança com isso.",
		"obrigado",
	}
	for _, text := range cases {
		if got := Detect(text); got != PT {
			t.Errorf("Detect(%q) = %q, want %q", text, got, PT)
		}
	}
}

func TestDetectPortugueseWithoutAccents(t *testing.T) {
	const text = "quero que ponhas leite na lista hoje"
	if got := Detect(text); got != PT {
		t.Fatalf("Detect(%q) = %q, want %q", text, got, PT)
	}
}

func TestDetectEnglish(t *testing.T) {
	cases := []string{
		"Could you please add milk to my list?",
		"Hey Flo, what is on my calendar today?",
		"How are you?",
	}
	for _, text := range cases {
		if got := Detect(text); got != EN {
			t.Errorf("Detect(%q) = %q, want %q", text, got, EN)
		}
	}
}

// "no" is a Portuguese-looking token that the detector must not score: an
// English sentence containing it stays English.
func TestDetectEnglishWithNo(t *testing.T) {
	const text = "No, I don't want that."
	if got := Detect(text); got != EN {
		t.Fatalf("Detect(%q) = %q, want %q", text, got, EN)
	}
}

// Short English household turns must not fall through to the pt-PT default:
// every case below was previously misdetected as Portuguese, which made the
// model answer in English and TTS speak it with pt-PT phonemes.
func TestDetectShortEnglishTurns(t *testing.T) {
	cases := []string{
		"play some jazz",
		"play jazz",
		"call mom",
		"good morning",
		"well done",
		"pause",
	}
	for _, text := range cases {
		if got := Detect(text); got != EN {
			t.Errorf("Detect(%q) = %q, want %q", text, got, EN)
		}
	}
}

// "some" is a Portuguese verb form, so it is scored only as part of the
// "play some" phrase: on its own it must not tip a Portuguese turn.
func TestDetectDoesNotScoreSomeAlone(t *testing.T) {
	if got := Detect("some leite na lista"); got != PT {
		t.Errorf("Detect(%q) = %q, want %q", "some leite na lista", got, PT)
	}
}

func TestDetectMixed(t *testing.T) {
	cases := []struct {
		text string
		want Lang
	}{
		// Portuguese-dominant mixed turn: English borrowing keeps pt-PT.
		{"Olá Flo, podes adicionar milk à minha lista hoje, please?", PT},
		// Exact tie: the default (pt-PT) wins, never a coin flip.
		{"the para", PT},
		// English-dominant mixed turn: it mirrors English back.
		{"Add milk to my lista, please.", EN},
	}
	for _, tc := range cases {
		if got := Detect(tc.text); got != tc.want {
			t.Errorf("Detect(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestDetectDefaultsToPortuguese(t *testing.T) {
	cases := []string{"", "   ", "\n\t", "ok", "Flo", "123", "?"}
	for _, text := range cases {
		if got := Detect(text); got != PT {
			t.Errorf("Detect(%q) = %q, want default %q", text, got, PT)
		}
	}
}

func TestDetectIsPure(t *testing.T) {
	const text = "Olá Flo, podes adicionar leite à lista?"
	first := Detect(text)
	for i := 0; i < 5; i++ {
		if got := Detect(text); got != first {
			t.Fatalf("Detect(%q) returned %q then %q", text, first, got)
		}
	}
}

func TestT(t *testing.T) {
	if got := T(PT, "Adicionei.", "Added."); got != "Adicionei." {
		t.Errorf("T(PT) = %q", got)
	}
	if got := T(EN, "Adicionei.", "Added."); got != "Added." {
		t.Errorf("T(EN) = %q", got)
	}
	// Unknown languages are Portuguese: a missing key must never flip Flo to
	// English.
	if got := T(Lang("fr"), "Adicionei.", "Added."); got != "Adicionei." {
		t.Errorf("T(unknown) = %q", got)
	}
}

func TestContextLanguage(t *testing.T) {
	if got := FromContext(context.Background()); got != PT {
		t.Errorf("FromContext(empty) = %q, want %q", got, PT)
	}
	//nolint:staticcheck // a nil context must still resolve to the default.
	if got := FromContext(nil); got != PT {
		t.Errorf("FromContext(nil) = %q, want %q", got, PT)
	}
	ctx := WithLang(context.Background(), EN)
	if got := FromContext(ctx); got != EN {
		t.Errorf("FromContext(EN) = %q, want %q", got, EN)
	}
	if got := WithLang(nil, EN); FromContext(got) != EN {
		t.Errorf("WithLang(nil) lost the language")
	}
}

func TestSpeechLanguage(t *testing.T) {
	ctx := context.Background()
	if got := SpeechLanguage(ctx); got != SpeechPT {
		t.Errorf("SpeechLanguage(empty) = %q, want %q", got, SpeechPT)
	}
	ctx = WithSpeechLanguage(ctx, "pt-BR")
	if got := SpeechLanguage(ctx); got != "pt-BR" {
		t.Errorf("SpeechLanguage(configured) = %q", got)
	}
	if got := SpeechCode(ctx, PT); got != "pt-BR" {
		t.Errorf("SpeechCode(PT) = %q, want the configured code", got)
	}
	if got := SpeechCode(ctx, EN); got != SpeechEN {
		t.Errorf("SpeechCode(EN) = %q, want %q", got, SpeechEN)
	}
	if got := WithSpeechLanguage(ctx, "  "); SpeechLanguage(got) != "pt-BR" {
		t.Errorf("WithSpeechLanguage(blank) overwrote the configured code")
	}
}

func TestDetectWithEvidence(t *testing.T) {
	// Ambiguous input reports the Default language but no evidence, which is how
	// reply-language repair avoids a coin-flip retry on "Ok." or "42".
	cases := []struct {
		text      string
		wantLang  Lang
		wantProof bool
	}{
		{"", Default, false},
		{"Ok.", Default, false},
		{"42", Default, false},
		{"Olá, tudo bem?", Default, true},
		{"play some jazz", EN, true},
	}
	for _, tc := range cases {
		lang, evidenced := DetectWithEvidence(tc.text)
		if lang != tc.wantLang || evidenced != tc.wantProof {
			t.Errorf("DetectWithEvidence(%q) = (%s, %t), want (%s, %t)", tc.text, lang, evidenced, tc.wantLang, tc.wantProof)
		}
		if got := Detect(tc.text); got != lang {
			t.Errorf("Detect(%q) = %s, want it to agree with DetectWithEvidence (%s)", tc.text, got, lang)
		}
	}
}

func TestDetectConfident(t *testing.T) {
	cases := []struct {
		text          string
		wantLang      Lang
		wantConfident bool
	}{
		{"", Default, false},
		{"Ok.", Default, false},
		// A lone short token, even an unambiguous English command, is not
		// enough to reconnect a Live session.
		{"please", EN, false},
		{"play", EN, false},
		{"Olá", PT, false},
		// Confident full turns in both directions.
		{"Could you please add milk to my list?", EN, true},
		{"good morning", EN, true},
		{"play some jazz", EN, true},
		{"Olá Flo, podes adicionar leite à minha lista hoje?", PT, true},
		{"Quero que ponhas o leite na lista hoje.", PT, true},
		// A loanword inside a Portuguese sentence stays Portuguese, and the
		// detector does not report a confident switch away from PT.
		{"Olá Flo, podes adicionar milk à minha lista hoje, please?", PT, true},
		// Ties carry no confident winner even though Default is PT.
		{"the para", Default, false},
	}
	for _, tc := range cases {
		lang, confident := DetectConfident(tc.text)
		if lang != tc.wantLang || confident != tc.wantConfident {
			t.Errorf("DetectConfident(%q) = (%s, %t), want (%s, %t)", tc.text, lang, confident, tc.wantLang, tc.wantConfident)
		}
	}
}

func TestLooksBrazilianPortuguese(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"Vou tocar três músicas, você vai gostar.", true},
		{"Estou tocando Intro dos C-Mon & Kypski.", true},
		{"A gente pode ouvir isso.", true},
		{"Queres um gelado? O telemóvel está na mesa.", false},
		{"Vou tocar três músicas desse álbum.", false},
		{"Estou a tocar Intro.", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := LooksBrazilianPortuguese(tc.text); got != tc.want {
			t.Errorf("LooksBrazilianPortuguese(%q) = %t, want %t", tc.text, got, tc.want)
		}
	}
}
