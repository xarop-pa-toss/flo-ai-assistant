package testutil

import (
	"context"
	"sync"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
)

// LiveSend records one LiveSession.Send invocation.
type LiveSend struct {
	Kind string
	Data []byte
	Text string
}

// ScriptedLiveDialer is a thread-safe gemini.LiveDialer test double. Events
// preloaded in Events are replayed by every session it creates; tests can also
// push events or fail a specific session after dialing.
type ScriptedLiveDialer struct {
	// Events are queued on every new session before Dial returns.
	Events []gemini.LiveEvent
	// DialErr, when non-nil, is returned by Dial.
	DialErr error

	mu       sync.Mutex
	configs  []gemini.LiveConnectConfig
	sessions []*ScriptedLiveSession
}

// Dial records cfg and returns a scripted session, or DialErr.
func (d *ScriptedLiveDialer) Dial(_ context.Context, cfg gemini.LiveConnectConfig) (gemini.LiveSession, error) {
	d.mu.Lock()
	d.configs = append(d.configs, cfg)
	err := d.DialErr
	events := append([]gemini.LiveEvent(nil), d.Events...)
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}

	session := NewScriptedLiveSession()
	for _, event := range events {
		session.Push(event)
	}

	d.mu.Lock()
	d.sessions = append(d.sessions, session)
	d.mu.Unlock()
	return session, nil
}

// DialedConfigs returns a copy of every LiveConnectConfig passed to Dial.
func (d *ScriptedLiveDialer) DialedConfigs() []gemini.LiveConnectConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]gemini.LiveConnectConfig, len(d.configs))
	copy(out, d.configs)
	return out
}

// DialCount reports how many times Dial was called, including failed calls.
func (d *ScriptedLiveDialer) DialCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.configs)
}

// Sessions returns a copy of every session created by Dial.
func (d *ScriptedLiveDialer) Sessions() []*ScriptedLiveSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]*ScriptedLiveSession, len(d.sessions))
	copy(out, d.sessions)
	return out
}

// ScriptedLiveSession is a thread-safe gemini.LiveSession test double. Push
// events to feed Receive; Fail makes Receive return err after draining queued
// events; Close unblocks Receive with gemini.ErrLiveClosed.
type ScriptedLiveSession struct {
	events     chan gemini.LiveEvent
	failed     chan struct{}
	closed     chan struct{}
	failOnce   sync.Once
	closeOnce  sync.Once
	mu         sync.Mutex
	sends      []LiveSend
	toolResps  [][]gemini.LiveToolResponse
	sendErr    error
	failReason error
	closeCount int
}

// NewScriptedLiveSession creates an open scripted session.
func NewScriptedLiveSession() *ScriptedLiveSession {
	return &ScriptedLiveSession{
		events: make(chan gemini.LiveEvent, 256),
		failed: make(chan struct{}),
		closed: make(chan struct{}),
	}
}

// Send records the call and returns the error configured by SetSendErr.
func (s *ScriptedLiveSession) Send(_ context.Context, kind string, data []byte, text string) error {
	recorded := make([]byte, len(data))
	copy(recorded, data)

	s.mu.Lock()
	s.sends = append(s.sends, LiveSend{Kind: kind, Data: recorded, Text: text})
	err := s.sendErr
	s.mu.Unlock()
	return err
}

// SendToolResponse records the responses the bridge returned to the model.
func (s *ScriptedLiveSession) SendToolResponse(_ context.Context, responses []gemini.LiveToolResponse) error {
	recorded := make([]gemini.LiveToolResponse, len(responses))
	copy(recorded, responses)
	s.mu.Lock()
	s.toolResps = append(s.toolResps, recorded)
	err := s.sendErr
	s.mu.Unlock()
	return err
}

// ToolResponses returns a copy of every SendToolResponse call.
func (s *ScriptedLiveSession) ToolResponses() [][]gemini.LiveToolResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]gemini.LiveToolResponse, len(s.toolResps))
	copy(out, s.toolResps)
	return out
}

// Receive returns queued events first, then a configured failure, then
// gemini.ErrLiveClosed once Close is called.
func (s *ScriptedLiveSession) Receive(ctx context.Context) (gemini.LiveEvent, error) {
	select {
	case event := <-s.events:
		return event, nil
	default:
	}

	select {
	case event := <-s.events:
		return event, nil
	case <-s.failed:
		s.mu.Lock()
		err := s.failReason
		s.mu.Unlock()
		if err == nil {
			err = gemini.ErrLiveClosed
		}
		return gemini.LiveEvent{}, err
	case <-s.closed:
		return gemini.LiveEvent{}, gemini.ErrLiveClosed
	case <-ctx.Done():
		return gemini.LiveEvent{}, gemini.ErrLiveClosed
	}
}

// Close closes the session and records the call.
func (s *ScriptedLiveSession) Close() error {
	s.closeOnce.Do(func() {
		close(s.closed)
		s.mu.Lock()
		s.closeCount++
		s.mu.Unlock()
	})
	return nil
}

// Push queues an event for Receive.
func (s *ScriptedLiveSession) Push(event gemini.LiveEvent) {
	s.events <- event
}

// Fail makes Receive return err after queued events are drained.
func (s *ScriptedLiveSession) Fail(err error) {
	s.mu.Lock()
	s.failReason = err
	s.mu.Unlock()
	s.failOnce.Do(func() {
		close(s.failed)
	})
}

// Sends returns a copy of every Send call.
func (s *ScriptedLiveSession) Sends() []LiveSend {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]LiveSend, len(s.sends))
	copy(out, s.sends)
	return out
}

// CloseCount reports how many times Close was called (at most one).
func (s *ScriptedLiveSession) CloseCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCount
}

// Closed reports whether Close has been called.
func (s *ScriptedLiveSession) Closed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

// SetSendErr makes Send return err on subsequent calls.
func (s *ScriptedLiveSession) SetSendErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sendErr = err
}
