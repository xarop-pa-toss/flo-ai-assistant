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
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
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

	// Blank reply falls back to FallbackSpokenLine.
	fallback, err := client.GenerateReply(context.Background(), "empty-model", []gemini.Message{
		{Role: "user", Content: "Hi"},
	})
	if err != nil {
		t.Fatalf("GenerateReply fallback error: %v", err)
	}
	if fallback != gemini.FallbackSpokenLine {
		t.Fatalf("fallback = %q, want %q", fallback, gemini.FallbackSpokenLine)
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
