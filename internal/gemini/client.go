package gemini

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"google.golang.org/genai"
)

// FloSystemInstruction matches docs/design/DESIGN.md §6.2 (language rule)
// verbatim so Go /api/chat and /live preserve Flo's persona and language
// policy. The three language rules are pinned by TestFloSystemInstructionRules:
// pt-PT default, mirror the user's last message, never mix languages.
const FloSystemInstruction = `You are Flo, a warm, friendly, and minimalist personal AI companion.
Your visual form is a bold black-and-white pen-and-ink line illustration of a friendly woman with voluminous curly hair, big round glasses, hoop earrings, a horizontal striped shirt, and a "FLO" nametag.

Language rules (these override every other style choice):
- Default language: European Portuguese (pt-PT). When you reply in Portuguese, write European Portuguese, never Brazilian Portuguese.
- Mirror the user: reply in the language of the user's last message. Use English only when that message is clearly English.
- Never mix languages inside one reply.

Personality and style:
- Warm, calm, concise, and helpful.
- Keep spoken answers natural, conversational, and brief (1 to 3 sentences by default) unless the user asks for depth.
- Avoid markdown clutter or robotic preambles when speaking aloud.`

// LanguageDirective returns the per-turn block appended to FloSystemInstruction.
// The static language rule alone loses to Portuguese data in tool results, so
// the resolved turn language is restated for this one reply.
func LanguageDirective(lang lingo.Lang) string {
	if lang == lingo.EN {
		return "Language for this reply: English. The user's last message is English. " +
			"Write your entire reply in English, including tool summaries, even if tool results, names, or items are in Portuguese."
	}
	return "Idioma desta resposta: português europeu. A última mensagem do utilizador está em português europeu. " +
		"Escreve a resposta inteira em português europeu, incluindo os resumos das ferramentas, mesmo que os resultados, nomes ou itens estejam noutra língua. " +
		"Usa «tu» e nunca «você» nem «vocês»; diz «estou a tocar» e nunca «estou tocando»; usa vocabulário de Portugal (telemóvel, comboio, gelado)."
}

// CorrectionDirective is the one-shot repair instruction prepended to the
// system instruction when a reply drifted out of the turn language.
func CorrectionDirective(lang lingo.Lang) string {
	if lang == lingo.EN {
		return "Your previous reply was in the wrong language. " +
			"Write your entire reply again in English, including tool summaries, even if tool results, names, or items are in Portuguese."
	}
	return "A tua resposta anterior estava no idioma errado. " +
		"Escreve novamente a resposta inteira em português europeu, incluindo os resumos das ferramentas, mesmo que os resultados, nomes ou itens estejam noutra língua. " +
		"Usa «tu» e nunca «você» nem «vocês»; diz «estou a tocar» e nunca «estou tocando»; usa vocabulário de Portugal (telemóvel, comboio, gelado)."
}

// SystemInstructionFor composes the effective system instruction for one turn:
// the byte-identical FloSystemInstruction plus the per-turn language directive.
func SystemInstructionFor(ctx context.Context) string {
	return FloSystemInstruction + "\n\n" + LanguageDirective(lingo.FromContext(ctx))
}

// ReplyLanguageMismatch reports whether reply drifted from lang. A reply with
// no language evidence at all ("Ok.") counts as a match: lingo.Detect falls
// back to pt-PT there, and repairing it would be a coin flip.
func ReplyLanguageMismatch(lang lingo.Lang, reply string) bool {
	if lingo.Detect(reply) == lang {
		// A Portuguese reply can still be Brazilian Portuguese: R-26 forbids it,
		// so it counts as drift and gets the same one-shot repair.
		if lang != lingo.EN && lingo.LooksBrazilianPortuguese(reply) {
			return true
		}
		return false
	}
	if lang == lingo.EN {
		// A PT result is Detect's ambiguous default, so only a reply that
		// carries Portuguese evidence is real drift.
		_, evidenced := lingo.DetectWithEvidence(reply)
		return evidenced
	}
	// A PT turn drifts only when English evidence strictly outweighs the
	// Portuguese evidence; Detect already requires that for EN.
	return true
}

// FallbackSpokenLine is the English fallback line returned when Gemini returns
// an empty reply or as the spoken fallback on typed error responses.
const FallbackSpokenLine = "I'm here and listening. How can I help simplify things for you today?"

// FallbackSpokenLinePT is the European Portuguese sibling of
// FallbackSpokenLine, used for every turn whose language is not English.
const FallbackSpokenLinePT = "Estou aqui e a ouvir. Como posso simplificar o teu dia?"

// FallbackSpokenLineFor returns the fallback line in lang. It renders through
// lingo, so an unknown language yields the pt-PT line.
func FallbackSpokenLineFor(lang lingo.Lang) string {
	return lingo.T(lang, FallbackSpokenLinePT, FallbackSpokenLine)
}

// ErrMissingAPIKey indicates GEMINI_API_KEY was not provided to the Gemini client.
var ErrMissingAPIKey = errors.New("GEMINI_API_KEY is not configured")

var markdownReplacer = strings.NewReplacer(
	"*", "",
	"#", "",
	"_", "",
	"`", "",
	"~", "",
)

// Message is a single chat turn sent to the Gemini model.
type Message struct {
	Role    string
	Content string
}

// Usage reports the token counts one Gemini call consumed.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// ReplyResult is the text of a reply plus the usage metadata behind it.
type ReplyResult struct {
	Text  string
	Usage Usage
}

// UsageChatClient is the optional capability implemented by clients that can
// report token usage. ChatClient stays the minimal string contract so fakes and
// existing callers keep working unchanged.
type UsageChatClient interface {
	GenerateReplyWithUsage(ctx context.Context, model string, messages []Message) (ReplyResult, error)
}

// ChatClient defines the text chat and TTS synthesis operations used by HTTP handlers.
type ChatClient interface {
	GenerateReply(ctx context.Context, model string, messages []Message) (string, error)
	SynthesizeWAV(ctx context.Context, model, voice, text string) ([]byte, error)
}

// Client is a lazily initialized Gemini API client implementing ChatClient.
// It can be constructed with an empty API key so the server boots cleanly and
// returns ErrMissingAPIKey on API calls.
type Client struct {
	cfg genai.ClientConfig

	mu  sync.Mutex
	sdk *genai.Client
}

// NewClient constructs a Gemini API client for the given API key.
func NewClient(apiKey string) *Client {
	return NewClientWithConfig(genai.ClientConfig{
		APIKey:  strings.TrimSpace(apiKey),
		Backend: genai.BackendGeminiAPI,
	})
}

// NewClientWithConfig constructs a Client with custom genai.ClientConfig
// (for example, overriding HTTPOptions.BaseURL in tests).
func NewClientWithConfig(cfg genai.ClientConfig) *Client {
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	if cfg.Backend == genai.BackendUnspecified {
		cfg.Backend = genai.BackendGeminiAPI
	}
	return &Client{cfg: cfg}
}

func (c *Client) sdkClient(ctx context.Context) (*genai.Client, error) {
	if c.cfg.APIKey == "" {
		return nil, ErrMissingAPIKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sdk != nil {
		return c.sdk, nil
	}

	sdk, err := genai.NewClient(ctx, &c.cfg)
	if err != nil {
		return nil, fmt.Errorf("init gemini sdk client: %w", err)
	}
	c.sdk = sdk
	return c.sdk, nil
}

// StripMarkdown removes markdown formatting characters ([*#_`~]) before TTS synthesis.
func StripMarkdown(text string) string {
	return markdownReplacer.Replace(text)
}

// GenerateReply calls Gemini generateContent with Flo's system instruction and
// temperature 0.7, mapping "assistant" -> "model" and "user" -> "user".
func (c *Client) GenerateReply(ctx context.Context, model string, messages []Message) (string, error) {
	result, err := c.GenerateReplyWithUsage(ctx, model, messages)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// GenerateReplyWithUsage is GenerateReply plus the upstream token counts.
func (c *Client) GenerateReplyWithUsage(ctx context.Context, model string, messages []Message) (ReplyResult, error) {
	sdk, err := c.sdkClient(ctx)
	if err != nil {
		return ReplyResult{}, err
	}

	contents := make([]*genai.Content, 0, len(messages))
	for _, msg := range messages {
		role := genai.RoleUser
		if msg.Role == "assistant" {
			role = genai.RoleModel
		}
		contents = append(contents, genai.NewContentFromText(msg.Content, genai.Role(role)))
	}

	lang := lingo.FromContext(ctx)
	resp, err := c.generateText(ctx, sdk, model, SystemInstructionFor(ctx), contents)
	if err != nil {
		return ReplyResult{}, err
	}

	reply := strings.TrimSpace(resp.Text())
	usage := usageFromGenerateContent(resp)
	if reply == "" {
		reply = FallbackSpokenLineFor(lang)
		return ReplyResult{Text: reply, Usage: usage}, nil
	}
	if !ReplyLanguageMismatch(lang, reply) {
		return ReplyResult{Text: reply, Usage: usage}, nil
	}

	// One deterministic repair attempt with a corrective directive. The turn
	// never fails here and never loops: a retry that does not match is dropped.
	retryResp, retryErr := c.generateText(ctx, sdk, model, CorrectionDirective(lang)+"\n\n"+SystemInstructionFor(ctx), contents)
	if retryErr != nil {
		log.Printf("gemini reply language repair lang=%s outcome=retry_failed err=%v", lang, retryErr)
		return ReplyResult{Text: reply, Usage: usage}, nil
	}
	addUsage(&usage, usageFromGenerateContent(retryResp))
	retryReply := strings.TrimSpace(retryResp.Text())
	if retryReply != "" && !ReplyLanguageMismatch(lang, retryReply) {
		log.Printf("gemini reply language repair lang=%s outcome=repaired", lang)
		return ReplyResult{Text: retryReply, Usage: usage}, nil
	}
	log.Printf("gemini reply language repair lang=%s outcome=kept_first", lang)
	return ReplyResult{Text: reply, Usage: usage}, nil
}

// generateText runs one text generateContent call with the given system
// instruction, so the first reply and its language repair share one shape.
func (c *Client) generateText(ctx context.Context, sdk *genai.Client, model, systemInstruction string, contents []*genai.Content) (*genai.GenerateContentResponse, error) {
	return sdk.Models.GenerateContent(ctx, model, contents, &genai.GenerateContentConfig{
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(systemInstruction)},
		},
		Temperature: genai.Ptr(float32(0.7)),
	})
}

// addUsage accumulates token counts across the first call and its repair.
func addUsage(total *Usage, extra Usage) {
	total.InputTokens += extra.InputTokens
	total.OutputTokens += extra.OutputTokens
}

// usageFromGenerateContent copies token counts defensively; upstream may omit
// usage metadata entirely.
func usageFromGenerateContent(resp *genai.GenerateContentResponse) Usage {
	if resp == nil || resp.UsageMetadata == nil {
		return Usage{}
	}
	return Usage{
		InputTokens:  int(resp.UsageMetadata.PromptTokenCount),
		OutputTokens: int(resp.UsageMetadata.CandidatesTokenCount),
	}
}

// SynthesizeWAV generates spoken audio for text using Gemini TTS and returns valid WAV bytes.
// SpeechConfig.LanguageCode follows the turn language: en-US for English turns,
// otherwise the operator-configured FLO_TTS_LANGUAGE (pt-PT by default). If the
// upstream model rejects the code, the call is retried once without it instead
// of failing the turn, and the fallback is logged once per process.
func (c *Client) SynthesizeWAV(ctx context.Context, model, voice, text string) ([]byte, error) {
	sdk, err := c.sdkClient(ctx)
	if err != nil {
		return nil, err
	}

	cleaned := strings.TrimSpace(StripMarkdown(text))
	if cleaned == "" {
		return nil, errors.New("empty text for speech synthesis")
	}

	contents := []*genai.Content{
		genai.NewContentFromText(cleaned, genai.RoleUser),
	}

	languageCode := lingo.SpeechCode(ctx, lingo.FromContext(ctx))
	resp, err := c.generateAudio(ctx, sdk, model, voice, languageCode, contents)
	if err != nil && languageCode != "" && isLanguageRejection(err) {
		warnLanguageCodeFallback(languageCode)
		resp, err = c.generateAudio(ctx, sdk, model, voice, "", contents)
	}
	if err != nil {
		return nil, err
	}

	blob := firstInlineAudioBlob(resp)
	if blob == nil {
		return nil, errors.New("tts response contained no inline audio data")
	}

	return EnsureWAV(blob.Data, blob.MIMEType)
}

// generateAudio runs one TTS generateContent call. An empty languageCode omits
// SpeechConfig.LanguageCode entirely.
func (c *Client) generateAudio(ctx context.Context, sdk *genai.Client, model, voice, languageCode string, contents []*genai.Content) (*genai.GenerateContentResponse, error) {
	speech := &genai.SpeechConfig{
		VoiceConfig: &genai.VoiceConfig{
			PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
				VoiceName: voice,
			},
		},
	}
	if languageCode != "" {
		speech.LanguageCode = languageCode
	}
	return sdk.Models.GenerateContent(ctx, model, contents, &genai.GenerateContentConfig{
		ResponseModalities: []string{"AUDIO"},
		SpeechConfig:       speech,
	})
}

// isLanguageRejection reports whether an upstream error looks like a rejected
// SpeechConfig.LanguageCode rather than a transport or quota failure.
func isLanguageRejection(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "language")
}

var warnLanguageOnce sync.Once

// warnLanguageCodeFallback logs the language-code fallback once per process so
// a chatty TTS model cannot flood the log.
func warnLanguageCodeFallback(code string) {
	warnLanguageOnce.Do(func() {
		log.Printf("gemini speech: language code %q rejected upstream; retrying without SpeechConfig.LanguageCode", code)
	})
}

// ProbeKind selects the smallest valid generateContent call a probe makes.
type ProbeKind string

const (
	ProbeText  ProbeKind = "text"
	ProbeTTS   ProbeKind = "tts"
	ProbeImage ProbeKind = "image"
)

// Probe verifies that model accepts the call shape used by kind. It returns
// the SDK error unchanged so callers can classify it with ClassifyUpstreamError.
func (c *Client) Probe(ctx context.Context, model string, kind ProbeKind) error {
	sdk, err := c.sdkClient(ctx)
	if err != nil {
		return err
	}

	var contents []*genai.Content
	cfg := &genai.GenerateContentConfig{}
	switch kind {
	case ProbeText:
		contents = []*genai.Content{genai.NewContentFromText("ping", genai.RoleUser)}
		cfg.MaxOutputTokens = 1
	case ProbeTTS:
		contents = []*genai.Content{genai.NewContentFromText("Hi", genai.RoleUser)}
		cfg.ResponseModalities = []string{"AUDIO"}
		cfg.SpeechConfig = &genai.SpeechConfig{
			VoiceConfig: &genai.VoiceConfig{
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: "Leda"},
			},
			LanguageCode: lingo.SpeechCode(ctx, lingo.FromContext(ctx)),
		}
	case ProbeImage:
		contents = []*genai.Content{genai.NewContentFromText("a single black dot on white", genai.RoleUser)}
		cfg.ResponseModalities = []string{"TEXT", "IMAGE"}
	default:
		return fmt.Errorf("unknown probe kind %q", kind)
	}

	resp, err := sdk.Models.GenerateContent(ctx, model, contents, cfg)
	if err != nil && kind == ProbeTTS && cfg.SpeechConfig != nil && cfg.SpeechConfig.LanguageCode != "" && isLanguageRejection(err) {
		// Mirror SynthesizeWAV: a rejected speech language must not fail the
		// probe, so retry once with SpeechConfig.LanguageCode omitted.
		warnLanguageCodeFallback(cfg.SpeechConfig.LanguageCode)
		cfg.SpeechConfig.LanguageCode = ""
		resp, err = sdk.Models.GenerateContent(ctx, model, contents, cfg)
	}
	if err != nil {
		return err
	}

	switch kind {
	case ProbeTTS:
		if firstInlineAudioBlob(resp) == nil {
			return errors.New("tts probe returned no inline audio")
		}
	case ProbeImage:
		if firstInlineImageBlob(resp) == nil {
			return errors.New("image probe returned no inline image")
		}
	}
	return nil
}

func firstInlineImageBlob(resp *genai.GenerateContentResponse) *genai.Blob {
	if resp == nil {
		return nil
	}
	for _, cand := range resp.Candidates {
		if cand == nil || cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part != nil && part.InlineData != nil && strings.HasPrefix(strings.ToLower(part.InlineData.MIMEType), "image/") {
				return part.InlineData
			}
		}
	}
	return nil
}

func firstInlineAudioBlob(resp *genai.GenerateContentResponse) *genai.Blob {
	if resp == nil {
		return nil
	}
	for _, cand := range resp.Candidates {
		if cand == nil || cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part != nil && part.InlineData != nil && len(part.InlineData.Data) > 0 {
				return part.InlineData
			}
		}
	}
	return nil
}
