package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
	"google.golang.org/genai"
)

// Live event kinds exchanged between the Gemini adapter and the HTTP bridge.
const (
	LiveEventAudio            = "audio"
	LiveEventInputTranscript  = "input_transcript"
	LiveEventOutputTranscript = "output_transcript"
	LiveEventTurnComplete     = "turn_complete"
	LiveEventInterrupted      = "interrupted"
	LiveEventGoAway           = "go_away"
	// LiveEventToolCall carries the function calls the model wants executed.
	// The bridge must answer every call with SendToolResponse or the turn
	// stalls until the server times it out.
	LiveEventToolCall = "tool_call"
)

var (
	// ErrLiveNotConfigured indicates the Live API cannot be dialed because no
	// API key was supplied.
	ErrLiveNotConfigured = errors.New("live API is not configured")
	// ErrLiveClosed indicates the underlying Gemini Live session was closed or
	// the connection reached EOF.
	ErrLiveClosed = errors.New("live session is closed")
)

// LiveConnectConfig carries the per-session model, voice, and speech language
// chosen by the HTTP layer.
type LiveConnectConfig struct {
	Model string
	Voice string
	// Language is the SpeechConfig.LanguageCode for the session
	// (FLO_TTS_LANGUAGE, pt-PT by default). Empty omits the field.
	Language string
	// Grounding enables the google_search tool for the session so spoken turns
	// can answer fresh questions without a separate search round trip. A model
	// that refuses the tool is retried once with it disabled.
	Grounding bool
	// Tools are the Flo tools the voice model may call. They are declared
	// alongside grounding; the HTTP bridge executes them and answers with
	// SendToolResponse.
	Tools []*genai.FunctionDeclaration
	// Context is the per-session block the caller composes (date, who is
	// speaking, what was said recently). It is plain text appended to the
	// system instruction, so the voice model starts a session already oriented
	// instead of asking questions the chat side already answered.
	Context string
}

// LiveFunctionCall is one function invocation requested by the model.
type LiveFunctionCall struct {
	ID   string
	Name string
	// Args is the raw JSON object the model supplied; it is validated by the
	// tool registry before anything runs.
	Args string
}

// LiveToolResponse is the result of executing one LiveFunctionCall.
type LiveToolResponse struct {
	ID   string
	Name string
	// Response is the JSON object handed back to the model.
	Response map[string]any
}

// LiveEvent is one normalized event received from a Gemini Live session.
type LiveEvent struct {
	Kind          string
	Data          []byte
	Text          string
	Finished      bool
	InteractionID string
	// Usage carries the token counts reported on turn_complete. HasUsage is
	// false when the server omitted usage metadata.
	Usage    Usage
	HasUsage bool
	// ToolCalls is set on LiveEventToolCall: the calls to execute before the
	// model can continue its turn.
	ToolCalls []LiveFunctionCall
}

// LiveSession is the narrow Gemini Live contract used by /live. Keeping it an
// interface lets HTTP tests run without a real websocket.
type LiveSession interface {
	Send(ctx context.Context, kind string, data []byte, text string) error
	Receive(ctx context.Context) (LiveEvent, error)
	// SendToolResponse returns the results of a tool call to the model. Sending
	// no responses for a call leaves the turn waiting, so callers answer every
	// call they received.
	SendToolResponse(ctx context.Context, responses []LiveToolResponse) error
	Close() error
}

// LiveDialer opens Gemini Live sessions.
type LiveDialer interface {
	Dial(ctx context.Context, cfg LiveConnectConfig) (LiveSession, error)
}

// FloLiveDialer connects to the Gemini API Live endpoint with Flo's persona and
// audio transcription enabled.
type FloLiveDialer struct {
	apiKey    string
	client    *genai.Client
	clientErr error
}

// NewFloLiveDialer constructs a Live dialer for the supplied API key. An empty
// key is allowed: Dial returns ErrLiveNotConfigured instead of panicking.
//
// The genai client is built once here and reused for every Dial so each Live
// session shares one HTTP connection pool instead of allocating a fresh client
// (and transport) per session.
func NewFloLiveDialer(apiKey string) LiveDialer {
	d := &FloLiveDialer{apiKey: strings.TrimSpace(apiKey)}
	if d.apiKey == "" {
		return d
	}
	d.client, d.clientErr = genai.NewClient(context.Background(), &genai.ClientConfig{
		APIKey:  d.apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	return d
}

// Dial opens a Gemini Live session.
func (d *FloLiveDialer) Dial(ctx context.Context, cfg LiveConnectConfig) (LiveSession, error) {
	if d.apiKey == "" {
		return nil, fmt.Errorf("%w: %w", ErrLiveNotConfigured, ErrMissingAPIKey)
	}

	if d.clientErr != nil {
		return nil, fmt.Errorf("init gemini live client: %w", d.clientErr)
	}
	if d.client == nil {
		return nil, fmt.Errorf("init gemini live client: %w", ErrMissingAPIKey)
	}

	session, err := d.client.Live.Connect(ctx, cfg.Model, liveSessionConfig(cfg))
	if err != nil && cfg.Grounding && isGroundingRejection(err) {
		// A Live model that does not accept google_search must not cost the
		// household the session: fall back to an ungrounded voice session.
		log.Printf("warning: live model %s rejected google_search grounding (%v); retrying without it", cfg.Model, err)
		cfg.Grounding = false
		session, err = d.client.Live.Connect(ctx, cfg.Model, liveSessionConfig(cfg))
	}
	if err != nil && len(cfg.Tools) > 0 && isGroundingRejection(err) {
		// Some Live models accept google_search but reject function
		// declarations (or the reverse). Losing her hands is survivable; losing
		// the session is not, so drop the declarations last.
		log.Printf("warning: live model %s rejected tool declarations (%v); retrying without them", cfg.Model, err)
		cfg.Tools = nil
		session, err = d.client.Live.Connect(ctx, cfg.Model, liveSessionConfig(cfg))
	}
	if err != nil && strings.TrimSpace(cfg.Language) != "" && isLanguageRejection(err) {
		// An unrecognized language code must not cost the household the
		// session: retry once with the field omitted.
		warnLanguageCodeFallback(cfg.Language)
		cfg.Language = ""
		session, err = d.client.Live.Connect(ctx, cfg.Model, liveSessionConfig(cfg))
	}
	if err != nil {
		return nil, fmt.Errorf("connect gemini live: %w", err)
	}

	ls := &floLivSession{
		session: session,
		ctx:     ctx,
		done:    make(chan struct{}),
	}
	go ls.watchContext()
	return ls, nil
}

// liveSessionConfig builds the Live handshake for one session, including the
// speech language code that keeps synthesized audio on the household language.
func liveSessionConfig(cfg LiveConnectConfig) *genai.LiveConnectConfig {
	speech := &genai.SpeechConfig{
		VoiceConfig: &genai.VoiceConfig{
			PrebuiltVoiceConfig: &genai.PrebuiltVoiceConfig{
				VoiceName: cfg.Voice,
			},
		},
	}
	if code := strings.TrimSpace(cfg.Language); code != "" {
		speech.LanguageCode = code
	}
	connectCfg := &genai.LiveConnectConfig{
		ResponseModalities: []genai.Modality{genai.ModalityAudio},
		SpeechConfig:       speech,
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(liveInstruction(cfg))},
		},
		InputAudioTranscription:  &genai.AudioTranscriptionConfig{},
		OutputAudioTranscription: &genai.AudioTranscriptionConfig{},
	}
	if cfg.Grounding {
		// google_search runs server-side inside the Live session: the model
		// searches and answers in the same audio turn, so voice keeps its
		// sub-200ms handoff instead of waiting on an external tool loop.
		connectCfg.Tools = append(connectCfg.Tools, &genai.Tool{GoogleSearch: &genai.GoogleSearch{}})
	}
	if len(cfg.Tools) > 0 {
		connectCfg.Tools = append(connectCfg.Tools, &genai.Tool{FunctionDeclarations: cfg.Tools})
	}
	return connectCfg
}

// LiveToolDirective tells the voice model how to behave when it has Flo's own
// tools. It is appended only when declarations are actually sent: a model told
// about tools it was not given either stalls or invents results.
const LiveToolDirective = `You can call Flo's own tools during this voice conversation: %s.
- Call a tool whenever the user asks for something a tool does, instead of guessing or saying you cannot.
- A request with more than one possible answer (an artist with several albums, an ambiguous day) gets one short question back, then the tool call. Never guess between options.
- Every result carries a spoken summary: say that summary in your own words, in the conversation language, and never read raw JSON aloud.
- When a result has ok:false, say plainly that it did not work. Never claim something happened when the result says it did not.
- Destructive actions cannot be done by voice: when asked, say you can do it in the chat instead.`

// liveInstruction builds the Live system instruction: the shared persona plus
// the tool directive when this session carries tools, plus the language rule
// for the session's speech language.
func liveInstruction(cfg LiveConnectConfig) string {
	instruction := FloSystemInstruction
	if capabilities := liveCapabilities(cfg.Tools); capabilities != "" {
		instruction += "\n\n" + fmt.Sprintf(LiveToolDirective, capabilities)
	}
	if context := strings.TrimSpace(cfg.Context); context != "" {
		instruction += "\n\nContexto desta conversa (usa-o, nao o repitas):\n" + context
	}
	switch {
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.Language)), "pt"):
		instruction += "\n\nIdioma desta conversa: português europeu."
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.Language)), "en"):
		instruction += "\n\nConversation language: English."
	}
	return instruction
}

// liveCapabilities turns the declared tool names into the one phrase the tool
// directive needs, so the model is told what it can actually do in this
// session instead of a generic list of things it may not have.
func liveCapabilities(tools []*genai.FunctionDeclaration) string {
	type capability struct{ prefix, phrase string }
	order := []capability{
		{"music.", "música (tocar, parar, volume, favoritos)"},
		{"todo.", "tarefas da casa"},
		{"calendar.", "agenda"},
		{"maps.", "mapas e sítios"},
		{"search.", "pesquisa na web"},
	}
	present := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if tool == nil {
			continue
		}
		for _, cap := range order {
			if strings.HasPrefix(tool.Name, cap.prefix) {
				present[cap.prefix] = true
			}
		}
	}
	phrases := make([]string, 0, len(order))
	for _, cap := range order {
		if present[cap.prefix] {
			phrases = append(phrases, cap.phrase)
		}
	}
	return strings.Join(phrases, ", ")
}

// isGroundingRejection reports whether a Live connect error looks like the
// model or API refusing the google_search tool rather than a transport problem.
func isGroundingRejection(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"google_search", "grounding", "google search", "tool"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// floLivSession adapts *genai.Session to LiveSession and normalizes server
// messages into LiveEvent values.
type floLivSession struct {
	session *genai.Session
	ctx     context.Context

	pending []LiveEvent

	closeOnce sync.Once
	done      chan struct{}
}

// watchContext closes the underlying Gemini socket when the bridge lifetime
// context is canceled, which also unblocks a pending Receive.
func (s *floLivSession) watchContext() {
	select {
	case <-s.ctx.Done():
		_ = s.Close()
	case <-s.done:
	}
}

// Send forwards one client frame to Gemini Live.
func (s *floLivSession) Send(ctx context.Context, kind string, data []byte, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-s.done:
		return ErrLiveClosed
	default:
	}

	realtime, client, err := sendParams(kind, data, text)
	if err != nil {
		return err
	}
	if realtime != nil {
		return s.session.SendRealtimeInput(*realtime)
	}
	return s.session.SendClientContent(*client)
}

// sendParams maps one bridge send kind to the SDK call shape it requires.
// Exactly one of realtime or client is non-nil on success.
func sendParams(kind string, data []byte, text string) (*genai.LiveRealtimeInput, *genai.LiveClientContentInput, error) {
	switch kind {
	case "audio":
		// genai's SendRealtimeInput takes the high-level Audio blob; the
		// lower-level LiveClientRealtimeInput.MediaChunks field is not exposed
		// by this SDK method.
		return &genai.LiveRealtimeInput{
			Audio: &genai.Blob{
				MIMEType: "audio/pcm;rate=16000",
				Data:     data,
			},
		}, nil, nil
	case "text":
		// Parity with the retired Express bridge: typed text goes through
		// sendRealtimeInput({text}) rather than client content, so it joins the
		// ongoing realtime turn instead of force-completing it and cutting any
		// in-flight model audio.
		return &genai.LiveRealtimeInput{Text: text}, nil, nil
	case "end":
		// An empty turn with TurnComplete=true is accepted by the SDK and asks
		// Gemini to start generating from the accumulated realtime audio. The
		// realtime path has no AudioStreamEnd equivalent in this SDK version,
		// so client content is the portable end-of-turn signal. This is the
		// only kind that may set TurnComplete.
		return nil, &genai.LiveClientContentInput{
			Turns:        nil,
			TurnComplete: genai.Ptr(true),
		}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported live send kind %q", kind)
	}
}

// Receive returns the next normalized event, blocking until one is available.
func (s *floLivSession) Receive(ctx context.Context) (LiveEvent, error) {
	for {
		if len(s.pending) > 0 {
			event := s.pending[0]
			s.pending = s.pending[1:]
			return event, nil
		}
		if err := ctx.Err(); err != nil {
			return LiveEvent{}, ErrLiveClosed
		}

		message, err := s.session.Receive()
		if err != nil {
			return LiveEvent{}, s.receiveError(err)
		}
		if message == nil {
			continue
		}
		s.pending = append(s.pending, liveEventsFromMessage(message)...)
	}
}

func (s *floLivSession) receiveError(err error) error {
	if s.ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrLiveClosed
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return ErrLiveClosed
	}
	if websocket.IsCloseError(err,
		websocket.CloseNormalClosure,
		websocket.CloseGoingAway,
		websocket.CloseAbnormalClosure,
		websocket.CloseNoStatusReceived,
	) {
		return ErrLiveClosed
	}
	return fmt.Errorf("gemini live receive: %w", err)
}

// Close terminates the Gemini session exactly once.
func (s *floLivSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		close(s.done)
		err = s.session.Close()
	})
	return err
}

// liveEventsFromMessage converts one LiveServerMessage into zero or more
// normalized events, preserving the emission order used by the retired
// Express bridge.
//
// Note: the HTTP layer currently flushes on turn_complete only. LiveEvent's
// Finished flag (transcription end) is carried here for Phase 5; no HTTP frame
// consumes it yet.
func liveEventsFromMessage(message *genai.LiveServerMessage) []LiveEvent {
	var events []LiveEvent

	if content := message.ServerContent; content != nil {
		if content.ModelTurn != nil {
			for _, part := range content.ModelTurn.Parts {
				if part == nil || part.InlineData == nil || len(part.InlineData.Data) == 0 {
					continue
				}
				audio := make([]byte, len(part.InlineData.Data))
				copy(audio, part.InlineData.Data)
				events = append(events, LiveEvent{Kind: LiveEventAudio, Data: audio})
			}
		}
		if t := content.InputTranscription; t != nil && (t.Text != "" || t.Finished) {
			events = append(events, LiveEvent{
				Kind:     LiveEventInputTranscript,
				Text:     t.Text,
				Finished: t.Finished,
			})
		}
		if t := content.OutputTranscription; t != nil && (t.Text != "" || t.Finished) {
			events = append(events, LiveEvent{
				Kind:     LiveEventOutputTranscript,
				Text:     t.Text,
				Finished: t.Finished,
			})
		}
		if content.Interrupted {
			events = append(events, LiveEvent{Kind: LiveEventInterrupted})
		}
		if content.TurnComplete {
			event := LiveEvent{Kind: LiveEventTurnComplete}
			if message.UsageMetadata != nil {
				event.Usage = usageFromLiveMessage(message)
				event.HasUsage = true
			}
			events = append(events, event)
		}
	}
	// GoAway is classified as a clean-close signal: the bridge treats it as a
	// normal session end rather than a transport error.
	if call := message.ToolCall; call != nil && len(call.FunctionCalls) > 0 {
		event := LiveEvent{Kind: LiveEventToolCall, ToolCalls: make([]LiveFunctionCall, 0, len(call.FunctionCalls))}
		for _, fn := range call.FunctionCalls {
			if fn == nil || strings.TrimSpace(fn.Name) == "" {
				continue
			}
			args := "{}"
			if len(fn.Args) > 0 {
				if encoded, err := json.Marshal(fn.Args); err == nil {
					args = string(encoded)
				}
			}
			event.ToolCalls = append(event.ToolCalls, LiveFunctionCall{ID: fn.ID, Name: fn.Name, Args: args})
		}
		if len(event.ToolCalls) > 0 {
			events = append(events, event)
		}
	}
	// GoAway is classified as a clean-close signal: the bridge treats it as a
	// normal session end rather than a transport error.
	if message.GoAway != nil {
		events = append(events, LiveEvent{Kind: LiveEventGoAway})
	}
	return events
}

// SendToolResponse hands the executed tool results back to the model so it can
// finish the interrupted turn.
func (s *floLivSession) SendToolResponse(ctx context.Context, responses []LiveToolResponse) error {
	if s.session == nil {
		return ErrLiveNotConfigured
	}
	if len(responses) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return ErrLiveClosed
	}
	input := genai.LiveSendToolResponseParameters{
		FunctionResponses: make([]*genai.FunctionResponse, 0, len(responses)),
	}
	for _, r := range responses {
		body := r.Response
		if body == nil {
			body = map[string]any{"ok": false}
		}
		input.FunctionResponses = append(input.FunctionResponses, &genai.FunctionResponse{
			ID:       r.ID,
			Name:     r.Name,
			Response: body,
		})
	}
	if err := s.session.SendToolResponse(input); err != nil {
		return fmt.Errorf("gemini live tool response: %w", err)
	}
	return nil
}

// usageFromLiveMessage copies Live token counts defensively. ResponseTokenCount
// is the output count; older servers only populate TotalTokenCount, so the
// difference from the prompt count is used as a fallback.
func usageFromLiveMessage(message *genai.LiveServerMessage) Usage {
	meta := message.UsageMetadata
	if meta == nil {
		return Usage{}
	}
	output := int(meta.ResponseTokenCount)
	if output == 0 && meta.TotalTokenCount > meta.PromptTokenCount {
		output = int(meta.TotalTokenCount - meta.PromptTokenCount)
	}
	return Usage{
		InputTokens:  int(meta.PromptTokenCount),
		OutputTokens: output,
	}
}

// ProbeLiveGrounding asks one current-events question through a grounded Live
// session and reports whether the server returned grounding metadata. It is the
// only way to know whether a given Live model accepts google_search: the field
// exists in the handshake either way, and the API rejects it at connect time.
func ProbeLiveGrounding(ctx context.Context, apiKey, model, voice, language string) (bool, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return false, fmt.Errorf("%w: %w", ErrLiveNotConfigured, ErrMissingAPIKey)
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  key,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return false, fmt.Errorf("init gemini live client: %w", err)
	}
	cfg := liveSessionConfig(LiveConnectConfig{
		Model:     model,
		Voice:     voice,
		Language:  language,
		Grounding: true,
	})
	session, err := client.Live.Connect(ctx, model, cfg)
	if err != nil {
		return false, fmt.Errorf("connect gemini live: %w", err)
	}
	defer func() { _ = session.Close() }()

	if err := session.SendClientContent(genai.LiveClientContentInput{
		Turns:        []*genai.Content{genai.NewContentFromText("What is the weather in Lisbon right now?", genai.RoleUser)},
		TurnComplete: genai.Ptr(true),
	}); err != nil {
		return false, fmt.Errorf("send live turn: %w", err)
	}

	for {
		msg, err := session.Receive()
		if err != nil {
			return false, fmt.Errorf("receive live message: %w", err)
		}
		if msg == nil || msg.ServerContent == nil {
			continue
		}
		if msg.ServerContent.GroundingMetadata != nil {
			return true, nil
		}
		if msg.ServerContent.TurnComplete {
			return false, nil
		}
	}
}
