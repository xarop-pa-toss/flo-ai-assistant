package httpapi_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

// ndjsonPost issues a chat request asking for the streamed body.
func ndjsonPost(t *testing.T, router *chatTestRouter, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	if router.cookie != nil {
		req.AddCookie(router.cookie)
	}
	if router.device != "" {
		req.Header.Set(httpapi.DeviceHeader, router.device)
	}
	router.ServeHTTP(rec, req)
	return rec
}

// decodeFrames parses the whole recorded body into stream frames.
func decodeFrames(t *testing.T, body string) []httpapi.ChatStreamFrame {
	t.Helper()
	var frames []httpapi.ChatStreamFrame
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var frame httpapi.ChatStreamFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("decode frame %q: %v", line, err)
		}
		frames = append(frames, frame)
	}
	return frames
}

func TestAcceptsNDJSONHeader(t *testing.T) {
	tests := []struct {
		accept string
		want   bool
	}{
		{"application/x-ndjson", true},
		{"application/x-ndjson, application/json", true},
		{"application/json, application/x-ndjson;q=0.9", true},
		{"", false},
		{"application/json", false},
		{"text/plain", false},
	}
	for _, tc := range tests {
		got := httpapi.AcceptsNDJSON(tc.accept)
		if got != tc.want {
			t.Fatalf("AcceptsNDJSON(%q) = %v, want %v", tc.accept, got, tc.want)
		}
	}
}

func TestChatStreamSendsReplyThenAudioThenDone(t *testing.T) {
	wav := []byte("RIFF\x00\x00\x00\x00WAVEfake")
	fake := &testutil.FakeChatClient{Reply: "Olá, mundo.", WAV: wav}
	router := newChatRouter(t, fake, nil, nil)

	rec := ndjsonPost(t, router, userTurnBody(""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/x-ndjson") {
		t.Fatalf("content-type = %q, want application/x-ndjson", ct)
	}

	frames := decodeFrames(t, rec.Body.String())
	if len(frames) != 3 {
		t.Fatalf("frames = %d (%v), want 3", len(frames), frames)
	}
	if frames[0].Type != "reply" || frames[0].Reply != "Olá, mundo." {
		t.Fatalf("first frame = %+v, want reply with text", frames[0])
	}
	if frames[0].RequestID == "" || frames[0].Model == "" {
		t.Fatalf("reply frame missing requestId/model: %+v", frames[0])
	}
	if frames[1].Type != "audio" || frames[1].AudioWavBase64 != base64.StdEncoding.EncodeToString(wav) {
		t.Fatalf("second frame = %+v, want audio", frames[1])
	}
	if frames[2].Type != "done" {
		t.Fatalf("last frame = %+v, want done", frames[2])
	}
}

// blockingTTSClient blocks inside SynthesizeWAV until the test releases it, so
// the reply frame can be proven to arrive while speech does not exist yet.
type blockingTTSClient struct {
	release chan struct{}
	once    sync.Once
	started chan struct{}
}

func (c *blockingTTSClient) GenerateReply(context.Context, string, []gemini.Message) (string, error) {
	return "Resposta antes da voz.", nil
}

func (c *blockingTTSClient) SynthesizeWAV(context.Context, string, string, string) ([]byte, error) {
	c.once.Do(func() { close(c.started) })
	<-c.release
	return []byte("wav-late"), nil
}

func TestChatStreamDeliversReplyBeforeSpeechExists(t *testing.T) {
	fake := &blockingTTSClient{
		release: make(chan struct{}),
		started: make(chan struct{}),
	}
	router := newChatRouter(t, fake, nil, nil)
	server := httptest.NewServer(router.Engine)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/chat", strings.NewReader(userTurnBody("")))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	req.AddCookie(router.cookie)
	req.Header.Set(httpapi.DeviceHeader, router.device)

	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })

	reader := bufio.NewReader(resp.Body)
	firstLine := make(chan string, 1)
	go func() {
		line, _ := reader.ReadString('\n')
		firstLine <- line
	}()

	select {
	case line := <-firstLine:
		var frame httpapi.ChatStreamFrame
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatalf("decode first frame %q: %v", line, err)
		}
		if frame.Type != "reply" || frame.Reply == "" {
			t.Fatalf("first frame = %+v, want the reply", frame)
		}
	case <-time.After(3 * time.Second):
		// TTS is still blocked: nothing was written before the text, which is
		// exactly the regression this test exists to catch.
		t.Fatalf("no reply frame while TTS was still blocked")
	}

	// Speech has not been produced yet, so the audio frame cannot have arrived.
	select {
	case <-fake.started:
	default:
		t.Fatalf("TTS never started")
	}

	close(fake.release)

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read rest of stream: %v", err)
	}
	frames := decodeFrames(t, string(rest))
	if len(frames) != 2 {
		t.Fatalf("trailing frames = %+v, want audio then done", frames)
	}
	if frames[0].Type != "audio" || frames[0].AudioWavBase64 != base64.StdEncoding.EncodeToString([]byte("wav-late")) {
		t.Fatalf("frame = %+v, want the late audio", frames[0])
	}
	if frames[1].Type != "done" {
		t.Fatalf("last frame = %+v, want done", frames[1])
	}
}

func TestChatStreamSurvivesTTSError(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "Texto sem voz.", TTSErr: errors.New("tts down")}
	router := newChatRouter(t, fake, nil, nil)

	rec := ndjsonPost(t, router, userTurnBody(""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	frames := decodeFrames(t, rec.Body.String())
	if len(frames) != 2 {
		t.Fatalf("frames = %+v, want reply + done", frames)
	}
	if frames[0].Type != "reply" || frames[0].Reply != "Texto sem voz." {
		t.Fatalf("first frame = %+v", frames[0])
	}
	if frames[1].Type != "done" {
		t.Fatalf("last frame = %+v, want done", frames[1])
	}
	for _, frame := range frames {
		if frame.Type == "audio" {
			t.Fatalf("audio frame sent although TTS failed: %+v", frame)
		}
	}
}

func TestChatStreamSkipsAudioWhenNotRequested(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "Só texto.", WAV: []byte("wav")}
	router := newChatRouter(t, fake, nil, nil)

	rec := ndjsonPost(t, router, userTurnBody("false"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	frames := decodeFrames(t, rec.Body.String())
	if len(frames) != 2 || frames[0].Type != "reply" || frames[1].Type != "done" {
		t.Fatalf("frames = %+v, want reply + done", frames)
	}
	if fake.TTSCalled() {
		t.Fatalf("TTS ran although withAudio was false")
	}
}

func TestChatKeepsJSONContractWithoutNDJSONAccept(t *testing.T) {
	fake := &testutil.FakeChatClient{Reply: "Plain JSON.", WAV: []byte("wav")}
	router := newChatRouter(t, fake, nil, nil)

	rec := postChat(t, router, userTurnBody("false"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json", ct)
	}
	var resp httpapi.ChatResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode single JSON body: %v", err)
	}
	if resp.Reply != "Plain JSON." {
		t.Fatalf("reply = %q", resp.Reply)
	}
}
