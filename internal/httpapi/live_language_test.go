package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/testutil"
)

func waitForSessionIndex(t *testing.T, dialer *testutil.ScriptedLiveDialer, index int) *testutil.ScriptedLiveSession {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sessions := dialer.Sessions()
		if len(sessions) > index {
			return sessions[index]
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("session %d was not dialed; dial count = %d", index, dialer.DialCount())
	return nil
}

func waitForSessionClosed(t *testing.T, session *testutil.ScriptedLiveSession) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if session.CloseCount() == 1 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("session CloseCount = %d, want 1", session.CloseCount())
}

func TestLiveLanguageSwitchReconnectsWithENCodeAndContext(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.TTSLanguage = lingo.SpeechPT
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, cfg, dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	first := waitForSession(t, dialer)

	first.Push(gemini.LiveEvent{Kind: gemini.LiveEventInputTranscript, Text: "Could you please add milk to my list?"})
	frame := readLiveFrame(t, conn)
	if frame.Type != "input_transcript" || frame.Text != "Could you please add milk to my list?" {
		t.Fatalf("transcript frame = %+v", frame)
	}

	waitForDialCount(t, dialer, 2)
	configs := dialer.DialedConfigs()
	if len(configs) != 2 {
		t.Fatalf("dialed configs = %d, want exactly one reconnect", len(configs))
	}
	if configs[0].Language != lingo.SpeechPT {
		t.Fatalf("initial language = %q, want %q", configs[0].Language, lingo.SpeechPT)
	}
	if configs[1].Language != lingo.SpeechEN {
		t.Fatalf("reconnected language = %q, want %q", configs[1].Language, lingo.SpeechEN)
	}
	for _, want := range []string{
		"Estás a falar com dono da casa.",
		"Could you please add milk to my list?",
	} {
		if !strings.Contains(configs[1].Context, want) {
			t.Fatalf("reconnected context = %q, want it to contain %q", configs[1].Context, want)
		}
	}
	waitForSessionClosed(t, first)

	second := waitForSessionIndex(t, dialer, 1)
	writeLiveFrame(t, conn, ClientFrame{Type: "text", Text: "still here"})
	waitForSend(t, second, "text")

	time.Sleep(100 * time.Millisecond)
	if got := dialer.DialCount(); got != 2 {
		t.Fatalf("DialCount = %d after reconnect, want stable 2", got)
	}
}

func TestLiveLanguageSwitchIgnoresAmbiguousAndLoanwordTurns(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.TTSLanguage = lingo.SpeechPT
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, cfg, dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	session := waitForSession(t, dialer)

	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventInputTranscript, Text: "Ok."})
	readLiveFrame(t, conn)
	session.Push(gemini.LiveEvent{
		Kind: gemini.LiveEventInputTranscript,
		Text: "Olá Flo, podes adicionar milk à minha lista hoje, please?",
	})
	readLiveFrame(t, conn)
	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventTurnComplete})
	readLiveFrame(t, conn)

	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventInputTranscript, Text: "please"})
	readLiveFrame(t, conn)
	session.Push(gemini.LiveEvent{Kind: gemini.LiveEventTurnComplete})
	readLiveFrame(t, conn)

	time.Sleep(100 * time.Millisecond)
	if got := dialer.DialCount(); got != 1 {
		t.Fatalf("DialCount = %d, want no reconnect on ambiguous/loanword turns", got)
	}
	if session.Closed() {
		t.Fatal("session was closed by an ambiguous/loanword turn")
	}
	writeLiveFrame(t, conn, ClientFrame{Type: "text", Text: "continua"})
	waitForSend(t, session, "text")
}

func TestLiveLanguageSwitchBackToPortugueseIsSticky(t *testing.T) {
	cfg := testutil.TestConfig(t.TempDir())
	cfg.TTSLanguage = lingo.SpeechPT
	dialer := &testutil.ScriptedLiveDialer{}
	server := mockLiveServer(t, cfg, dialer, ownerAuth, time.Second)
	conn := dialMockLive(t, server)

	writeLiveFrame(t, conn, liveAuthFrame(auth.ModeDialogue))
	readLiveFrame(t, conn)
	first := waitForSession(t, dialer)

	first.Push(gemini.LiveEvent{Kind: gemini.LiveEventInputTranscript, Text: "Could you please add milk to my list?"})
	readLiveFrame(t, conn)
	waitForDialCount(t, dialer, 2)
	second := waitForSessionIndex(t, dialer, 1)

	second.Push(gemini.LiveEvent{
		Kind: gemini.LiveEventInputTranscript,
		Text: "Quero que ponhas o leite na lista hoje.",
	})
	readLiveFrame(t, conn)
	waitForDialCount(t, dialer, 3)
	waitForSessionClosed(t, second)

	configs := dialer.DialedConfigs()
	if len(configs) != 3 {
		t.Fatalf("dialed configs = %d, want 3", len(configs))
	}
	if configs[1].Language != lingo.SpeechEN {
		t.Fatalf("second language = %q, want %q", configs[1].Language, lingo.SpeechEN)
	}
	if configs[2].Language != lingo.SpeechPT {
		t.Fatalf("third language = %q, want %q", configs[2].Language, lingo.SpeechPT)
	}
	for _, want := range []string{
		"Could you please add milk to my list?",
		"Quero que ponhas o leite na lista hoje.",
	} {
		if !strings.Contains(configs[2].Context, want) {
			t.Fatalf("pt context = %q, want it to contain %q", configs[2].Context, want)
		}
	}

	third := waitForSessionIndex(t, dialer, 2)
	third.Push(gemini.LiveEvent{
		Kind: gemini.LiveEventInputTranscript,
		Text: "Olá Flo, podes adicionar pão à minha lista?",
	})
	readLiveFrame(t, conn)
	time.Sleep(100 * time.Millisecond)
	if got := dialer.DialCount(); got != 3 {
		t.Fatalf("DialCount = %d after sticky PT turn, want stable 3", got)
	}
	if third.Closed() {
		t.Fatal("PT session was closed by another PT turn")
	}
}
