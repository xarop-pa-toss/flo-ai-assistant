package gemini

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"google.golang.org/genai"
)

// FloSystemInstruction matches docs/design/DESIGN.md §6.2 (typed fallback) verbatim
// so Go /api/chat preserves Flo's persona.
const FloSystemInstruction = `You are Flo, a warm, friendly, and minimalist personal AI companion.
Your visual form is a bold black-and-white pen-and-ink line illustration of a friendly woman with voluminous curly hair, big round glasses, hoop earrings, a horizontal striped shirt, and a "FLO" nametag.

Personality and style:
- Warm, calm, concise, and helpful.
- Keep spoken answers natural, conversational, and brief (1 to 3 sentences by default) unless the user asks for depth.
- Avoid markdown clutter or robotic preambles when speaking aloud.`

// FallbackSpokenLine is returned when Gemini returns an empty reply or as the
// spoken fallback line on typed error responses.
const FallbackSpokenLine = "I'm here and listening. How can I help simplify things for you today?"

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

	resp, err := sdk.Models.GenerateContent(ctx, model, contents, &genai.GenerateContentConfig{
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(FloSystemInstruction)},
		},
		Temperature: genai.Ptr(float32(0.7)),
	})
	if err != nil {
		return ReplyResult{}, err
	}

	reply := strings.TrimSpace(resp.Text())
	if reply == "" {
		reply = FallbackSpokenLine
	}
	return ReplyResult{Text: reply, Usage: usageFromGenerateContent(resp)}, nil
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

	resp, err := sdk.Models.GenerateContent(ctx, model, contents, &genai.GenerateContentConfig{
		ResponseModalities: []string{"AUDIO"},
		SpeechConfig: &genai.SpeechConfig{
			VoiceConfig: &genai.VoiceConfig{
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
					VoiceName: voice,
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}

	blob := firstInlineAudioBlob(resp)
	if blob == nil {
		return nil, errors.New("tts response contained no inline audio data")
	}

	return EnsureWAV(blob.Data, blob.MIMEType)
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
				PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{VoiceName: "Kore"},
			},
		}
	case ProbeImage:
		contents = []*genai.Content{genai.NewContentFromText("a single black dot on white", genai.RoleUser)}
		cfg.ResponseModalities = []string{"TEXT", "IMAGE"}
	default:
		return fmt.Errorf("unknown probe kind %q", kind)
	}

	resp, err := sdk.Models.GenerateContent(ctx, model, contents, cfg)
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
