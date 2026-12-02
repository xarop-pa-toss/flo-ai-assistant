package testutil

import (
	"context"
	"sync"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
)

// ChatCall records one GenerateReply invocation on FakeChatClient.
type ChatCall struct {
	Model    string
	Messages []gemini.Message
}

// TTSCall records one SynthesizeWAV invocation on FakeChatClient.
type TTSCall struct {
	Model string
	Voice string
	Text  string
}

// FakeChatClient is a thread-safe gemini.ChatClient test double that records
// every call. Configure Reply, ReplyErr, WAV and TTSErr before issuing requests.
type FakeChatClient struct {
	// Reply is returned by GenerateReply when ReplyErr is nil.
	Reply string
	// ReplyErr, when non-nil, is returned by GenerateReply.
	ReplyErr error
	// WAV is returned by SynthesizeWAV when TTSErr is nil.
	WAV []byte
	// TTSErr, when non-nil, is returned by SynthesizeWAV.
	TTSErr error

	mu       sync.Mutex
	chatLog  []ChatCall
	ttsCalls []TTSCall
}

// GenerateReply records the call and returns the configured reply or error.
func (f *FakeChatClient) GenerateReply(_ context.Context, model string, messages []gemini.Message) (string, error) {
	recorded := make([]gemini.Message, len(messages))
	copy(recorded, messages)

	f.mu.Lock()
	f.chatLog = append(f.chatLog, ChatCall{Model: model, Messages: recorded})
	reply, err := f.Reply, f.ReplyErr
	f.mu.Unlock()

	if err != nil {
		return "", err
	}
	return reply, nil
}

// SynthesizeWAV records the call and returns the configured audio or error.
func (f *FakeChatClient) SynthesizeWAV(_ context.Context, model, voice, text string) ([]byte, error) {
	f.mu.Lock()
	f.ttsCalls = append(f.ttsCalls, TTSCall{Model: model, Voice: voice, Text: text})
	wav, err := f.WAV, f.TTSErr
	f.mu.Unlock()

	if err != nil {
		return nil, err
	}
	out := make([]byte, len(wav))
	copy(out, wav)
	return out, nil
}

// ChatCalls returns a copy of all recorded GenerateReply calls.
func (f *FakeChatClient) ChatCalls() []ChatCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]ChatCall, len(f.chatLog))
	copy(out, f.chatLog)
	return out
}

// TTSCalls returns a copy of all recorded SynthesizeWAV calls.
func (f *FakeChatClient) TTSCalls() []TTSCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]TTSCall, len(f.ttsCalls))
	copy(out, f.ttsCalls)
	return out
}

// ChatCallCount reports how many GenerateReply calls were recorded.
func (f *FakeChatClient) ChatCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.chatLog)
}

// TTSCallCount reports how many SynthesizeWAV calls were recorded.
func (f *FakeChatClient) TTSCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ttsCalls)
}

// TTSCalled reports whether SynthesizeWAV was invoked at least once.
func (f *FakeChatClient) TTSCalled() bool {
	return f.TTSCallCount() > 0
}

// LastChatCall returns the most recent GenerateReply call, if any.
func (f *FakeChatClient) LastChatCall() (ChatCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.chatLog) == 0 {
		return ChatCall{}, false
	}
	return f.chatLog[len(f.chatLog)-1], true
}

// LastTTSCall returns the most recent SynthesizeWAV call, if any.
func (f *FakeChatClient) LastTTSCall() (TTSCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.ttsCalls) == 0 {
		return TTSCall{}, false
	}
	return f.ttsCalls[len(f.ttsCalls)-1], true
}

// Reset clears all recorded calls without changing configuration.
func (f *FakeChatClient) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chatLog = nil
	f.ttsCalls = nil
}
