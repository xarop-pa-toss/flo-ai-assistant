package gemini

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/genai"
)

// audioPart builds a model-turn part carrying inline audio bytes.
func audioPart(data []byte) *genai.Part {
	return &genai.Part{InlineData: &genai.Blob{MIMEType: "audio/pcm;rate=24000", Data: data}}
}

func TestLiveEventsFromMessage(t *testing.T) {
	tests := []struct {
		name    string
		message *genai.LiveServerMessage
		want    []LiveEvent
	}{
		{
			name: "model turn inline audio becomes audio event with copied bytes",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					ModelTurn: &genai.Content{Parts: []*genai.Part{audioPart([]byte{1, 2, 3})}},
				},
			},
			want: []LiveEvent{{Kind: LiveEventAudio, Data: []byte{1, 2, 3}}},
		},
		{
			name: "multiple inline audio parts keep emission order",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					ModelTurn: &genai.Content{Parts: []*genai.Part{
						audioPart([]byte{1}),
						audioPart([]byte{2}),
					}},
				},
			},
			want: []LiveEvent{
				{Kind: LiveEventAudio, Data: []byte{1}},
				{Kind: LiveEventAudio, Data: []byte{2}},
			},
		},
		{
			name: "empty inline audio is skipped",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					ModelTurn: &genai.Content{Parts: []*genai.Part{audioPart(nil), nil}},
				},
			},
			want: nil,
		},
		{
			name: "input transcription carries text and unfinished flag",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					InputTranscription: &genai.Transcription{Text: "hello flo"},
				},
			},
			want: []LiveEvent{{Kind: LiveEventInputTranscript, Text: "hello flo"}},
		},
		{
			name: "finished input transcription sets Finished",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					InputTranscription: &genai.Transcription{Text: "hello flo", Finished: true},
				},
			},
			want: []LiveEvent{{Kind: LiveEventInputTranscript, Text: "hello flo", Finished: true}},
		},
		{
			name: "finished input transcription with no text still emits",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					InputTranscription: &genai.Transcription{Finished: true},
				},
			},
			want: []LiveEvent{{Kind: LiveEventInputTranscript, Finished: true}},
		},
		{
			name: "output transcription becomes output_transcript",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					OutputTranscription: &genai.Transcription{Text: "sure thing", Finished: true},
				},
			},
			want: []LiveEvent{{Kind: LiveEventOutputTranscript, Text: "sure thing", Finished: true}},
		},
		{
			name: "empty transcriptions produce no events",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					InputTranscription:  &genai.Transcription{},
					OutputTranscription: &genai.Transcription{},
				},
			},
			want: nil,
		},
		{
			name: "turn complete emits turn_complete",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{TurnComplete: true},
			},
			want: []LiveEvent{{Kind: LiveEventTurnComplete}},
		},
		{
			name: "interrupted emits interrupted",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{Interrupted: true},
			},
			want: []LiveEvent{{Kind: LiveEventInterrupted}},
		},
		{
			name:    "go away is classified as clean close",
			message: &genai.LiveServerMessage{GoAway: &genai.LiveServerGoAway{}},
			want:    []LiveEvent{{Kind: LiveEventGoAway}},
		},
		{
			name: "audio transcript interruption and turn complete keep order",
			message: &genai.LiveServerMessage{
				ServerContent: &genai.LiveServerContent{
					ModelTurn:          &genai.Content{Parts: []*genai.Part{audioPart([]byte{7})}},
					InputTranscription: &genai.Transcription{Text: "hi", Finished: true},
					Interrupted:        true,
					TurnComplete:       true,
				},
			},
			want: []LiveEvent{
				{Kind: LiveEventAudio, Data: []byte{7}},
				{Kind: LiveEventInputTranscript, Text: "hi", Finished: true},
				{Kind: LiveEventInterrupted},
				{Kind: LiveEventTurnComplete},
			},
		},
		{
			name:    "empty message produces no events",
			message: &genai.LiveServerMessage{},
			want:    nil,
		},
		{
			name:    "nil server content with go away still emits",
			message: &genai.LiveServerMessage{GoAway: &genai.LiveServerGoAway{}, ServerContent: nil},
			want:    []LiveEvent{{Kind: LiveEventGoAway}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := liveEventsFromMessage(tc.message)
			if len(got) != len(tc.want) {
				t.Fatalf("liveEventsFromMessage(%s) returned %d events (%+v), want %d", tc.name, len(got), got, len(tc.want))
			}
			for i := range tc.want {
				if got[i].Kind != tc.want[i].Kind {
					t.Fatalf("event %d kind = %q, want %q", i, got[i].Kind, tc.want[i].Kind)
				}
				if got[i].Text != tc.want[i].Text {
					t.Fatalf("event %d text = %q, want %q", i, got[i].Text, tc.want[i].Text)
				}
				if got[i].Finished != tc.want[i].Finished {
					t.Fatalf("event %d finished = %v, want %v", i, got[i].Finished, tc.want[i].Finished)
				}
				if !bytes.Equal(got[i].Data, tc.want[i].Data) {
					t.Fatalf("event %d data = %v, want %v", i, got[i].Data, tc.want[i].Data)
				}
			}
		})
	}
}

func TestLiveEventsFromMessageCopiesAudio(t *testing.T) {
	source := []byte{4, 5, 6}
	events := liveEventsFromMessage(&genai.LiveServerMessage{
		ServerContent: &genai.LiveServerContent{
			ModelTurn: &genai.Content{Parts: []*genai.Part{audioPart(source)}},
		},
	})
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	source[0] = 99
	if events[0].Data[0] != 4 {
		t.Fatalf("event data aliases source buffer: got %v", events[0].Data)
	}
}

func TestSendParams(t *testing.T) {
	tests := []struct {
		name         string
		kind         string
		data         []byte
		text         string
		wantRealtime *genai.LiveRealtimeInput
		wantClient   *genai.LiveClientContentInput
		wantErr      bool
	}{
		{
			name:         "audio uses realtime input with 16k pcm blob",
			kind:         "audio",
			data:         []byte{1, 2, 3},
			wantRealtime: &genai.LiveRealtimeInput{Audio: &genai.Blob{MIMEType: "audio/pcm;rate=16000", Data: []byte{1, 2, 3}}},
		},
		{
			name:         "text uses realtime input text not client content",
			kind:         "text",
			text:         "turn on the lamp",
			wantRealtime: &genai.LiveRealtimeInput{Text: "turn on the lamp"},
		},
		{
			name:         "empty text still maps to realtime input",
			kind:         "text",
			wantRealtime: &genai.LiveRealtimeInput{},
		},
		{
			name:       "end uses client content with turn complete",
			kind:       "end",
			wantClient: &genai.LiveClientContentInput{TurnComplete: genai.Ptr(true)},
		},
		{
			name:    "unknown kind is rejected",
			kind:    "video",
			wantErr: true,
		},
		{
			name:    "empty kind is rejected",
			kind:    "",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			realtime, client, err := sendParams(tc.kind, tc.data, tc.text)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("sendParams(%q) err = nil, want error", tc.kind)
				}
				if realtime != nil || client != nil {
					t.Fatalf("sendParams(%q) returned params alongside error", tc.kind)
				}
				return
			}
			if err != nil {
				t.Fatalf("sendParams(%q) err = %v", tc.kind, err)
			}

			if tc.wantRealtime != nil {
				if realtime == nil {
					t.Fatalf("sendParams(%q) realtime = nil, want %+v", tc.kind, tc.wantRealtime)
				}
				if client != nil {
					t.Fatalf("sendParams(%q) client = %+v, want nil", tc.kind, client)
				}
				if realtime.Text != tc.wantRealtime.Text {
					t.Fatalf("realtime text = %q, want %q", realtime.Text, tc.wantRealtime.Text)
				}
				if (realtime.Audio == nil) != (tc.wantRealtime.Audio == nil) {
					t.Fatalf("realtime audio presence = %v, want %v", realtime.Audio, tc.wantRealtime.Audio)
				}
				if realtime.Audio != nil {
					if realtime.Audio.MIMEType != tc.wantRealtime.Audio.MIMEType {
						t.Fatalf("audio mime = %q, want %q", realtime.Audio.MIMEType, tc.wantRealtime.Audio.MIMEType)
					}
					if !bytes.Equal(realtime.Audio.Data, tc.wantRealtime.Audio.Data) {
						t.Fatalf("audio data = %v, want %v", realtime.Audio.Data, tc.wantRealtime.Audio.Data)
					}
				}
				// Typed text must never force-complete the turn (N11 parity):
				// no client-content params are built for kind "text".
				if client != nil {
					t.Fatalf("client content = %+v, want nil", client)
				}
				return
			}

			if client == nil {
				t.Fatalf("sendParams(%q) client = nil, want %+v", tc.kind, tc.wantClient)
			}
			if realtime != nil {
				t.Fatalf("sendParams(%q) realtime = %+v, want nil", tc.kind, realtime)
			}
			if client.TurnComplete == nil || !*client.TurnComplete {
				t.Fatalf("client TurnComplete = %v, want true", client.TurnComplete)
			}
			if len(client.Turns) != 0 {
				t.Fatalf("client Turns = %v, want empty", client.Turns)
			}
		})
	}
}

func TestDialWithoutAPIKeyReturnsSentinels(t *testing.T) {
	dialer := NewFloLiveDialer("  ")

	_, err := dialer.Dial(context.Background(), LiveConnectConfig{Model: "gemini-2.0-flash-live-001", Voice: "Kore"})
	if !errors.Is(err, ErrLiveNotConfigured) {
		t.Fatalf("Dial err = %v, want ErrLiveNotConfigured", err)
	}
	if !errors.Is(err, ErrMissingAPIKey) {
		t.Fatalf("Dial err = %v, want ErrMissingAPIKey", err)
	}
}

// TestLiveSessionConfigGrounding guards the handshake shape: google_search is
// only declared when the session asks for it, and the persona/transcription
// fields survive either way.
func TestLiveSessionConfigGrounding(t *testing.T) {
	plain := liveSessionConfig(LiveConnectConfig{Model: "m", Voice: "Leda"})
	if len(plain.Tools) != 0 {
		t.Fatalf("ungrounded session tools = %d, want 0", len(plain.Tools))
	}
	if plain.SystemInstruction == nil {
		t.Error("system instruction missing from the ungrounded handshake")
	}
	if plain.InputAudioTranscription == nil || plain.OutputAudioTranscription == nil {
		t.Error("transcription config missing from the ungrounded handshake")
	}

	grounded := liveSessionConfig(LiveConnectConfig{Model: "m", Voice: "Leda", Grounding: true})
	if len(grounded.Tools) != 1 || grounded.Tools[0] == nil || grounded.Tools[0].GoogleSearch == nil {
		t.Fatalf("grounded session tools = %+v, want one google_search tool", grounded.Tools)
	}
	if grounded.Tools[0].GoogleSearch.SearchTypes != nil {
		t.Error("search types left set; the server default (web) is what we want")
	}
}

// TestIsGroundingRejection keeps the retry trigger narrow: transport errors must
// not be mistaken for a tool refusal, or a live session would be retried twice
// for every network blip.
func TestIsGroundingRejection(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"Unknown name \"google_search\" at 'setup.tools'", true},
		{"google search is not supported by this model", true},
		{"tool is not supported for this model", true},
		{"grounding is disabled for native audio models", true},
		{"dial tcp 10.0.0.1:443: connect: connection refused", false},
		{"websocket: close 1008 (policy violation)", false},
	}
	for _, tc := range cases {
		if got := isGroundingRejection(errors.New(tc.msg)); got != tc.want {
			t.Errorf("isGroundingRejection(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

// TestLiveEventsFromToolCall keeps the mapping exact: the bridge answers with
// the same id and name it received, so a dropped or renamed field would leave
// the model waiting on a response it cannot match.
func TestLiveEventsFromToolCall(t *testing.T) {
	message := &genai.LiveServerMessage{
		ToolCall: &genai.LiveServerToolCall{
			FunctionCalls: []*genai.FunctionCall{
				{ID: "call-1", Name: "music.play", Args: map[string]any{"query": "fado"}},
				{ID: "call-2", Name: "todo.add", Args: nil},
				{ID: "call-3", Name: ""}, // nameless calls are dropped
			},
		},
	}
	events := liveEventsFromMessage(message)
	if len(events) != 1 || events[0].Kind != LiveEventToolCall {
		t.Fatalf("events = %+v, want one tool_call", events)
	}
	calls := events[0].ToolCalls
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want 2 (nameless dropped)", calls)
	}
	if calls[0].ID != "call-1" || calls[0].Name != "music.play" {
		t.Errorf("first call = %+v", calls[0])
	}
	if !strings.Contains(calls[0].Args, `"fado"`) {
		t.Errorf("first call args = %q, want the model's arguments preserved", calls[0].Args)
	}
	if calls[1].Args != "{}" {
		t.Errorf("call without args = %q, want {}", calls[1].Args)
	}
}

// TestLiveInstructionMentionsToolsOnlyWhenPresent guards the persona: a model
// told about tools it was not given stalls or invents results.
func TestLiveInstructionMentionsToolsOnlyWhenPresent(t *testing.T) {
	plain := liveInstruction(LiveConnectConfig{Language: "pt-PT"})
	if strings.Contains(plain, "Flo's own tools") {
		t.Error("ungrounded session advertises tools it does not have")
	}
	if !strings.Contains(plain, FloSystemInstruction) {
		t.Error("shared persona missing from the live instruction")
	}
	if !strings.Contains(plain, "português europeu") {
		t.Error("session language not restated for a pt-PT session")
	}

	withTools := liveInstruction(LiveConnectConfig{
		Language: "en-US",
		Tools:    []*genai.FunctionDeclaration{{Name: "music.play"}},
	})
	if !strings.Contains(withTools, "Flo's own tools") {
		t.Error("tool directive missing when declarations are sent")
	}
	if !strings.Contains(withTools, "Conversation language: English.") {
		t.Error("English session language not restated")
	}
}

// TestLiveInstructionNamesWhatThisSessionCanDo pins the orientation the voice
// model gets: only the capability families it actually holds, plus the caller's
// context block. A model told "you can do things" without the list behaves as
// if it could do nothing.
func TestLiveInstructionNamesWhatThisSessionCanDo(t *testing.T) {
	withTools := liveInstruction(LiveConnectConfig{
		Language: "pt-PT",
		Tools: []*genai.FunctionDeclaration{
			{Name: "music.play"},
			{Name: "todo.add"},
			{Name: "llm.unrelated"},
		},
		Context: "Agora: sexta-feira, 11 de dezembro de 2026, 15:45.",
	})
	if !strings.Contains(withTools, "música (tocar, parar, volume, favoritos)") {
		t.Errorf("instruction = %q, want the music capability", withTools)
	}
	if !strings.Contains(withTools, "tarefas da casa") {
		t.Errorf("instruction = %q, want the to-do capability", withTools)
	}
	if strings.Contains(withTools, "mapas") || strings.Contains(withTools, "pesquisa na web") {
		t.Errorf("instruction = %q, want only the capabilities this session holds", withTools)
	}
	if !strings.Contains(withTools, "Contexto desta conversa") || !strings.Contains(withTools, "sexta-feira, 11 de dezembro de 2026") {
		t.Errorf("instruction = %q, want the caller's context block", withTools)
	}

	without := liveInstruction(LiveConnectConfig{Language: "pt-PT"})
	if strings.Contains(without, "Contexto desta conversa") {
		t.Error("empty context must not add an empty section")
	}
}

// TestLiveSessionConfigCarriesToolDeclarations checks the handshake, not the
// behaviour: declarations must reach the API under a FunctionDeclarations tool.
func TestLiveSessionConfigCarriesToolDeclarations(t *testing.T) {
	decls := []*genai.FunctionDeclaration{{Name: "music.play", Description: "play music"}}
	cfg := liveSessionConfig(LiveConnectConfig{Model: "m", Voice: "Leda", Grounding: true, Tools: decls})
	if len(cfg.Tools) != 2 {
		t.Fatalf("tools = %d, want google_search plus the function declarations", len(cfg.Tools))
	}
	var found bool
	for _, tool := range cfg.Tools {
		if tool != nil && len(tool.FunctionDeclarations) == 1 && tool.FunctionDeclarations[0].Name == "music.play" {
			found = true
		}
	}
	if !found {
		t.Fatalf("function declarations missing from handshake: %+v", cfg.Tools)
	}
}
