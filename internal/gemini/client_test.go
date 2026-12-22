package gemini_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"google.golang.org/genai"
)

func TestMissingAPIKeyReturnsSentinel(t *testing.T) {
	client := gemini.NewClient("")

	if _, err := client.GenerateReply(context.Background(), "gemini-2.5-flash-lite", []gemini.Message{
		{Role: "user", Content: "Hi Flo"},
	}); !errors.Is(err, gemini.ErrMissingAPIKey) {
		t.Fatalf("GenerateReply err = %v, want ErrMissingAPIKey", err)
	}

	if _, err := client.SynthesizeWAV(context.Background(), "gemini-2.5-flash-preview-tts", "Kore", "Hello"); !errors.Is(err, gemini.ErrMissingAPIKey) {
		t.Fatalf("SynthesizeWAV err = %v, want ErrMissingAPIKey", err)
	}
}

func TestStripMarkdown(t *testing.T) {
	in := "# Hello **Flo**, check `this` _out_ ~now~!"
	got := gemini.StripMarkdown(in)
	want := " Hello Flo, check this out now!"
	if got != want {
		t.Fatalf("StripMarkdown(%q) = %q, want %q", in, got, want)
	}
}

func TestEncodePCM16MonoWAV(t *testing.T) {
	pcm := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}
	wav, err := gemini.EncodePCM16MonoWAV(pcm, 24000)
	if err != nil {
		t.Fatalf("EncodePCM16MonoWAV error: %v", err)
	}

	if len(wav) != 44+len(pcm) {
		t.Fatalf("len(wav) = %d, want %d", len(wav), 44+len(pcm))
	}
	if !gemini.IsWAV(wav) {
		t.Fatalf("IsWAV returned false")
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("unexpected RIFF/WAVE chunk markers: %q", wav[:44])
	}
	if got := binary.LittleEndian.Uint32(wav[4:8]); got != uint32(36+len(pcm)) {
		t.Errorf("RIFF chunk size = %d, want %d", got, 36+len(pcm))
	}
	if got := binary.LittleEndian.Uint16(wav[20:22]); got != 1 {
		t.Errorf("audio format = %d, want 1 (PCM)", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != 1 {
		t.Errorf("channels = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 24000 {
		t.Errorf("sample rate = %d, want 24000", got)
	}
	if got := binary.LittleEndian.Uint32(wav[28:32]); got != 48000 {
		t.Errorf("byte rate = %d, want 48000", got)
	}
	if got := binary.LittleEndian.Uint16(wav[32:34]); got != 2 {
		t.Errorf("block align = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 16 {
		t.Errorf("bits per sample = %d, want 16", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != uint32(len(pcm)) {
		t.Errorf("data chunk size = %d, want %d", got, len(pcm))
	}
	if !bytes.Equal(wav[44:], pcm) {
		t.Errorf("PCM payload mismatch")
	}
}

func TestEnsureWAV(t *testing.T) {
	pcm := []byte{0x10, 0x00, 0x20, 0x00}

	t.Run("pcm_with_rate_param", func(t *testing.T) {
		wav, err := gemini.EnsureWAV(pcm, "audio/L16;codec=pcm;rate=16000")
		if err != nil {
			t.Fatalf("EnsureWAV error: %v", err)
		}
		if !gemini.IsWAV(wav) {
			t.Fatalf("expected RIFF/WAVE header")
		}
		if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
			t.Fatalf("sample rate = %d, want 16000", got)
		}
	})

	t.Run("pcm_default_rate", func(t *testing.T) {
		wav, err := gemini.EnsureWAV(pcm, "audio/pcm")
		if err != nil {
			t.Fatalf("EnsureWAV error: %v", err)
		}
		if got := binary.LittleEndian.Uint32(wav[24:28]); got != gemini.DefaultTTSSampleRate {
			t.Fatalf("sample rate = %d, want %d", got, gemini.DefaultTTSSampleRate)
		}
	})

	t.Run("already_wav_passthrough", func(t *testing.T) {
		orig, err := gemini.EncodePCM16MonoWAV(pcm, 24000)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		got, err := gemini.EnsureWAV(orig, "audio/wav")
		if err != nil {
			t.Fatalf("EnsureWAV error: %v", err)
		}
		if !bytes.Equal(got, orig) {
			t.Fatalf("expected WAV passthrough bytes to match verbatim")
		}
	})

	t.Run("empty_mime_defaults_to_pcm_24k", func(t *testing.T) {
		wav, err := gemini.EnsureWAV(pcm, "")
		if err != nil {
			t.Fatalf("EnsureWAV error: %v", err)
		}
		if !gemini.IsWAV(wav) {
			t.Fatalf("expected RIFF/WAVE header")
		}
		if got := binary.LittleEndian.Uint32(wav[24:28]); got != gemini.DefaultTTSSampleRate {
			t.Fatalf("sample rate = %d, want %d", got, gemini.DefaultTTSSampleRate)
		}
	})

	t.Run("wav_mime_non_riff_payload_rejected", func(t *testing.T) {
		if _, err := gemini.EnsureWAV(pcm, "audio/wav"); err == nil {
			t.Fatal("expected error for audio/wav payload without RIFF/WAVE header")
		}
	})

	t.Run("rate_too_high_rejected", func(t *testing.T) {
		_, err := gemini.EnsureWAV(pcm, "audio/L16;rate=384001")
		if !errors.Is(err, gemini.ErrUnsupportedWAVFormat) {
			t.Fatalf("err = %v, want ErrUnsupportedWAVFormat", err)
		}
	})

	t.Run("channels_not_mono_rejected", func(t *testing.T) {
		_, err := gemini.EnsureWAV(pcm, "audio/L16;rate=24000;channels=2")
		if !errors.Is(err, gemini.ErrUnsupportedWAVFormat) {
			t.Fatalf("err = %v, want ErrUnsupportedWAVFormat", err)
		}
	})

	t.Run("unsupported_mime", func(t *testing.T) {
		if _, err := gemini.EnsureWAV(pcm, "audio/mpeg"); err == nil {
			t.Fatal("expected error for unsupported audio/mpeg MIME type")
		}
	})
}

func TestClientGenerateReplyAndSynthesizeWAVViaMockHTTP(t *testing.T) {
	pcmBytes := []byte{0x01, 0x02, 0x03, 0x04}
	var lastPath string
	var lastReq map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&lastReq); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "tts") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"role": "model",
							"parts": []map[string]any{
								{
									"inlineData": map[string]any{
										"mimeType": "audio/L16;codec=pcm;rate=24000",
										"data":     base64.StdEncoding.EncodeToString(pcmBytes),
									},
								},
							},
						},
					},
				},
			})
			return
		}

		if strings.Contains(r.URL.Path, "empty-model") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"role":  "model",
							"parts": []map[string]any{{"text": "   "}},
						},
					},
				},
			})
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"role":  "model",
						"parts": []map[string]any{{"text": "Good morning!"}},
					},
				},
			},
		})
	}))
	defer srv.Close()

	client := gemini.NewClientWithConfig(genai.ClientConfig{
		APIKey:     "test-api-key",
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: srv.Client(),
		HTTPOptions: genai.HTTPOptions{
			BaseURL: srv.URL,
		},
	})

	reply, err := client.GenerateReply(context.Background(), "gemini-2.5-flash-lite", []gemini.Message{
		{Role: "user", Content: "Hi"},
		{Role: "assistant", Content: "Hello!"},
		{Role: "user", Content: "How are you?"},
	})
	if err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if reply != "Good morning!" {
		t.Fatalf("reply = %q, want %q", reply, "Good morning!")
	}
	if !strings.Contains(lastPath, "gemini-2.5-flash-lite") {
		t.Fatalf("request path %q did not target gemini-2.5-flash-lite", lastPath)
	}
	contents, _ := lastReq["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("expected 3 contents, got %d", len(contents))
	}
	second, _ := contents[1].(map[string]any)
	if second["role"] != "model" {
		t.Fatalf("assistant role mapped to %v, want model", second["role"])
	}

	// Blank reply falls back to the language-aware FallbackSpokenLine.
	fallback, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "empty-model", []gemini.Message{
		{Role: "user", Content: "Hi"},
	})
	if err != nil {
		t.Fatalf("GenerateReply fallback error: %v", err)
	}
	if fallback != gemini.FallbackSpokenLine {
		t.Fatalf("fallback = %q, want %q", fallback, gemini.FallbackSpokenLine)
	}
	// A Portuguese turn keeps the pt-PT fallback line.
	fallback, err = client.GenerateReply(context.Background(), "empty-model", []gemini.Message{
		{Role: "user", Content: "Olá"},
	})
	if err != nil {
		t.Fatalf("GenerateReply pt fallback error: %v", err)
	}
	if fallback != gemini.FallbackSpokenLinePT {
		t.Fatalf("pt fallback = %q, want %q", fallback, gemini.FallbackSpokenLinePT)
	}

	// SynthesizeWAV strips markdown and wraps PCM16 into RIFF/WAVE.
	wav, err := client.SynthesizeWAV(context.Background(), "gemini-2.5-flash-preview-tts", "Kore", "**Hello** _world_!")
	if err != nil {
		t.Fatalf("SynthesizeWAV error: %v", err)
	}
	if !gemini.IsWAV(wav) {
		t.Fatalf("expected valid WAV output")
	}
	if !bytes.Equal(wav[44:], pcmBytes) {
		t.Fatalf("WAV PCM payload mismatch")
	}
	ttsContents, _ := lastReq["contents"].([]any)
	firstContent, _ := ttsContents[0].(map[string]any)
	firstParts, _ := firstContent["parts"].([]any)
	firstPart, _ := firstParts[0].(map[string]any)
	if firstPart["text"] != "Hello world!" {
		t.Fatalf("TTS text = %v, want %q", firstPart["text"], "Hello world!")
	}
}

func TestFloSystemInstructionLanguageRules(t *testing.T) {
	// Pinned so a future edit cannot silently drop the household language
	// policy: pt-PT default, mirror the user, never mix languages.
	wants := []string{
		"You are Flo, a warm, friendly, and minimalist personal AI companion.",
		"Default language: European Portuguese (pt-PT)",
		"never Brazilian Portuguese",
		"reply in the language of the user's last message",
		"English only when that message is clearly English",
		"Never mix languages inside one reply.",
	}
	for _, want := range wants {
		if !strings.Contains(gemini.FloSystemInstruction, want) {
			t.Errorf("FloSystemInstruction lost %q", want)
		}
	}
}

func TestFallbackSpokenLineFor(t *testing.T) {
	// The English constant is quoted verbatim by docs/design/DESIGN.md §6.2.
	if gemini.FallbackSpokenLine != "I'm here and listening. How can I help simplify things for you today?" {
		t.Fatalf("English fallback changed: %q", gemini.FallbackSpokenLine)
	}
	if gemini.FallbackSpokenLinePT != "Estou aqui e a ouvir. Como posso simplificar o teu dia?" {
		t.Fatalf("Portuguese fallback changed: %q", gemini.FallbackSpokenLinePT)
	}
	if got := gemini.FallbackSpokenLineFor(lingo.PT); got != gemini.FallbackSpokenLinePT {
		t.Errorf("FallbackSpokenLineFor(PT) = %q", got)
	}
	if got := gemini.FallbackSpokenLineFor(lingo.EN); got != gemini.FallbackSpokenLine {
		t.Errorf("FallbackSpokenLineFor(EN) = %q", got)
	}
	if got := gemini.FallbackSpokenLineFor(lingo.Lang("de")); got != gemini.FallbackSpokenLinePT {
		t.Errorf("FallbackSpokenLineFor(unknown) = %q, want the pt-PT line", got)
	}
}

// ttsLanguageCodeServer records every TTS request body and returns PCM audio.
func ttsLanguageCodeServer(t *testing.T, requests *[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		*requests = append(*requests, req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"role": "model",
					"parts": []map[string]any{{
						"inlineData": map[string]any{
							"mimeType": "audio/L16;codec=pcm;rate=24000",
							"data":     base64.StdEncoding.EncodeToString([]byte{0x01, 0x02}),
						},
					}},
				},
			}},
		})
	}))
}

func speechLanguageCode(t *testing.T, req map[string]any) string {
	t.Helper()
	cfg, ok := req["generationConfig"].(map[string]any)
	if !ok {
		t.Fatalf("request has no generationConfig: %v", req)
	}
	speech, ok := cfg["speechConfig"].(map[string]any)
	if !ok {
		t.Fatalf("request has no speechConfig: %v", cfg)
	}
	code, _ := speech["languageCode"].(string)
	return code
}

func TestSynthesizeWAVUsesTurnLanguage(t *testing.T) {
	var requests []map[string]any
	srv := ttsLanguageCodeServer(t, &requests)
	defer srv.Close()

	client := gemini.NewClientWithConfig(genai.ClientConfig{
		APIKey:     "test-api-key",
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: srv.Client(),
		HTTPOptions: genai.HTTPOptions{
			BaseURL: srv.URL,
		},
	})

	cases := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"default", context.Background(), lingo.SpeechPT},
		{"english", lingo.WithLang(context.Background(), lingo.EN), lingo.SpeechEN},
		{"configured", lingo.WithSpeechLanguage(context.Background(), "pt-BR"), "pt-BR"},
	}
	for _, tc := range cases {
		if _, err := client.SynthesizeWAV(tc.ctx, "gemini-tts", "Kore", "Olá!"); err != nil {
			t.Fatalf("%s: SynthesizeWAV error: %v", tc.name, err)
		}
		if got := speechLanguageCode(t, requests[len(requests)-1]); got != tc.want {
			t.Errorf("%s: languageCode = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSynthesizeWAVDropsRejectedLanguageCode(t *testing.T) {
	var requests []map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		requests = append(requests, req)
		if calls == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"code":    400,
					"message": "unsupported language code for this model",
					"status":  "INVALID_ARGUMENT",
				},
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"role": "model",
					"parts": []map[string]any{{
						"inlineData": map[string]any{
							"mimeType": "audio/L16;codec=pcm;rate=24000",
							"data":     base64.StdEncoding.EncodeToString([]byte{0x03, 0x04}),
						},
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	client := gemini.NewClientWithConfig(genai.ClientConfig{
		APIKey:     "test-api-key",
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: srv.Client(),
		HTTPOptions: genai.HTTPOptions{
			BaseURL: srv.URL,
		},
	})

	wav, err := client.SynthesizeWAV(context.Background(), "gemini-tts", "Kore", "Olá!")
	if err != nil {
		t.Fatalf("SynthesizeWAV error: %v", err)
	}
	if !gemini.IsWAV(wav) {
		t.Fatalf("expected valid WAV output")
	}
	if len(requests) != 2 {
		t.Fatalf("expected one retry, got %d call(s)", len(requests))
	}
	if got := speechLanguageCode(t, requests[0]); got != lingo.SpeechPT {
		t.Errorf("first attempt languageCode = %q, want %q", got, lingo.SpeechPT)
	}
	if got := speechLanguageCode(t, requests[1]); got != "" {
		t.Errorf("retry kept languageCode = %q, want it omitted", got)
	}
}

func TestProbeTTSDropsRejectedLanguageCode(t *testing.T) {
	var requests []map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"code":    400,
					"message": "unsupported language code for this model",
					"status":  "INVALID_ARGUMENT",
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"role": "model",
					"parts": []map[string]any{{
						"inlineData": map[string]any{
							"mimeType": "audio/L16;codec=pcm;rate=24000",
							"data":     base64.StdEncoding.EncodeToString([]byte{0x05, 0x06}),
						},
					}},
				},
			}},
		})
	}))
	defer srv.Close()

	client := gemini.NewClientWithConfig(genai.ClientConfig{
		APIKey:      "test-api-key",
		Backend:     genai.BackendGeminiAPI,
		HTTPClient:  srv.Client(),
		HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL},
	})

	if err := client.Probe(context.Background(), "gemini-tts", gemini.ProbeTTS); err != nil {
		t.Fatalf("Probe(tts) error: %v", err)
	}
	if len(requests) != 2 {
		t.Fatalf("expected one retry, got %d call(s)", len(requests))
	}
	if got := speechLanguageCode(t, requests[0]); got != lingo.SpeechPT {
		t.Errorf("first attempt languageCode = %q, want %q", got, lingo.SpeechPT)
	}
	if got := speechLanguageCode(t, requests[1]); got != "" {
		t.Errorf("retry kept languageCode = %q, want it omitted", got)
	}
}

// newReplyServer scripts the text replies of a mock generateContent endpoint and
// records the system instruction of every call, so language repair can be
// tested without network access.
func newReplyServer(t *testing.T, replies ...string) (*httptest.Server, func() int, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls int
	var systems []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SystemInstruction struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"systemInstruction"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		if len(req.SystemInstruction.Parts) > 0 {
			systems = append(systems, req.SystemInstruction.Parts[0].Text)
		}
		reply := ""
		if calls < len(replies) {
			reply = replies[calls]
		}
		calls++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"role":  "model",
					"parts": []map[string]any{{"text": reply}},
				},
			}},
		})
	}))
	t.Cleanup(srv.Close)

	callCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
	systemCalls := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), systems...)
	}
	return srv, callCount, systemCalls
}

func clientForReplyServer(srv *httptest.Server) *gemini.Client {
	return gemini.NewClientWithConfig(genai.ClientConfig{
		APIKey:     "test-api-key",
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: srv.Client(),
		HTTPOptions: genai.HTTPOptions{
			BaseURL: srv.URL,
		},
	})
}

func TestGenerateReplyLanguageDirectiveFollowsTurn(t *testing.T) {
	srv, calls, systems := newReplyServer(t, "Good morning!")
	client := clientForReplyServer(srv)
	messages := []gemini.Message{{Role: "user", Content: "good morning"}}

	if _, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "m", messages); err != nil {
		t.Fatalf("EN GenerateReply error: %v", err)
	}
	if _, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.PT), "m", messages); err != nil {
		t.Fatalf("PT GenerateReply error: %v", err)
	}
	got := systems()
	if len(got) != 2 {
		t.Fatalf("system instructions captured = %d, want 2", len(got))
	}
	if calls() != 2 {
		t.Fatalf("calls = %d, want 2", calls())
	}
	if !strings.HasPrefix(got[0], gemini.FloSystemInstruction) {
		t.Fatalf("EN directive replaced the pinned FloSystemInstruction: %q", got[0])
	}
	if !strings.Contains(got[0], "Language for this reply: English.") {
		t.Fatalf("EN system instruction missing English directive: %q", got[0])
	}
	if !strings.Contains(got[1], "Idioma desta resposta: português europeu.") {
		t.Fatalf("PT system instruction missing Portuguese directive: %q", got[1])
	}
	if strings.Contains(got[1], "Language for this reply: English.") {
		t.Fatalf("PT system instruction leaked the English directive: %q", got[1])
	}
}

func TestGenerateReplyRepairsDriftedLanguageOnce(t *testing.T) {
	srv, calls, systems := newReplyServer(t,
		"Olá! Na tua lista tens leite e pão.",
		"Good morning! Your list has milk and bread.",
	)
	client := clientForReplyServer(srv)

	reply, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "m",
		[]gemini.Message{{Role: "user", Content: "good morning, what is on my list"}})
	if err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if reply != "Good morning! Your list has milk and bread." {
		t.Fatalf("reply = %q, want the repaired English reply", reply)
	}
	if calls() != 2 {
		t.Fatalf("calls = %d, want exactly 2 (one repair)", calls())
	}
	got := systems()
	if !strings.Contains(got[1], "Your previous reply was in the wrong language.") {
		t.Fatalf("repair call missing corrective directive: %q", got[1])
	}
}

func TestGenerateReplyKeepsFirstReplyWhenRepairStillDrifts(t *testing.T) {
	first := "Olá! Na tua lista tens leite e pão."
	srv, calls, _ := newReplyServer(t, first, "Olá outra vez, a tua lista tem leite e pão.")
	client := clientForReplyServer(srv)

	reply, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "m",
		[]gemini.Message{{Role: "user", Content: "what is on my list"}})
	if err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if reply != first {
		t.Fatalf("reply = %q, want the first reply %q", reply, first)
	}
	if calls() != 2 {
		t.Fatalf("calls = %d, want exactly 2 (never a third)", calls())
	}
}

func TestGenerateReplyDoesNotRepairMatchingLanguage(t *testing.T) {
	srv, calls, _ := newReplyServer(t, "Good morning! Your list has milk.")
	client := clientForReplyServer(srv)

	if _, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "m",
		[]gemini.Message{{Role: "user", Content: "what is on my list"}}); err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if calls() != 1 {
		t.Fatalf("calls = %d, want 1 for a matching reply", calls())
	}
}

func TestGenerateReplyDoesNotRepairAmbiguousShortReply(t *testing.T) {
	srv, calls, _ := newReplyServer(t, "Ok.", "Ok.")
	client := clientForReplyServer(srv)

	reply, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.EN), "m",
		[]gemini.Message{{Role: "user", Content: "thanks"}})
	if err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if reply != "Ok." {
		t.Fatalf("reply = %q, want %q", reply, "Ok.")
	}
	if calls() != 1 {
		t.Fatalf("calls = %d, want 1: an evidence-free reply is a match", calls())
	}
}

func TestGenerateReplyRepairsEnglishDriftOnPortugueseTurn(t *testing.T) {
	srv, calls, _ := newReplyServer(t,
		"Sure, I added bread to your list now.",
		"Está feito: adicionei pão à tua lista.",
	)
	client := clientForReplyServer(srv)

	reply, err := client.GenerateReply(lingo.WithLang(context.Background(), lingo.PT), "m",
		[]gemini.Message{{Role: "user", Content: "adiciona pão à lista"}})
	if err != nil {
		t.Fatalf("GenerateReply error: %v", err)
	}
	if reply != "Está feito: adicionei pão à tua lista." {
		t.Fatalf("reply = %q, want the repaired Portuguese reply", reply)
	}
	if calls() != 2 {
		t.Fatalf("calls = %d, want 2", calls())
	}
}

func TestReplyLanguageMismatchRejectsBrazilianPortuguese(t *testing.T) {
	if gemini.ReplyLanguageMismatch(lingo.PT, "Vou tocar três músicas, você vai gostar.") != true {
		t.Error("Brazilian Portuguese reply on a PT turn must count as drift")
	}
	if gemini.ReplyLanguageMismatch(lingo.PT, "Vou tocar três músicas do álbum.") != false {
		t.Error("European Portuguese reply on a PT turn must match")
	}
}
