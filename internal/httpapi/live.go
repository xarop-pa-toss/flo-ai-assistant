package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const (
	liveWriteTimeout = 5 * time.Second
	liveWriteBuffer  = 64
	// liveReadDeadline bounds a half-open authenticated connection: it is
	// refreshed by every client frame and by every pong reply.
	liveReadDeadline = 60 * time.Second
	// livePingInterval keeps idle sockets alive and elicits the pongs that
	// refresh liveReadDeadline.
	livePingInterval = 30 * time.Second
	// liveSessionRevalidate bounds how long a live socket may outlive the
	// session it was opened with.
	liveSessionRevalidate = 60 * time.Second
	// liveConfirmDrain bounds how long shutdown waits for an in-flight
	// confirmation to deliver its result before the writer is cancelled.
	liveConfirmDrain = 5 * time.Second
)

// liveValidatorTimeout bounds a session re-validation so a hung validator
// cannot hang a confirmation or the shutdown wait. A variable so tests can
// shorten it.
var liveValidatorTimeout = 5 * time.Second

// LiveSessionValidator re-checks the session a live socket was opened with.
// It must fail when the session no longer exists, has expired, or no longer
// matches the socket's device.
type LiveSessionValidator func(ctx context.Context) (auth.AuthSession, error)

// LiveAuthValidator authenticates the first /live frame and returns the actor
// bound to the socket. The HTTP request is supplied so a validator can fall
// back to the originating flo_session cookie when the frame omits sessionId.
type LiveAuthValidator func(ctx context.Context, r *http.Request, frame ClientFrame) (auth.AuthSession, error)

// UpgradeLiveHandler returns the GET /live handler using the default auth
// timeout.
func UpgradeLiveHandler(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, managers ...*tools.Registry) gin.HandlerFunc {
	return UpgradeLiveHandlerWithTimeout(cfg, dialer, validate, defaultAuthTimeout, managers...)
}

// UpgradeLiveHandlerWithTelemetry returns the GET /live handler with a local
// usage recorder attached to the bridge.
func UpgradeLiveHandlerWithTelemetry(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, recorder *telemetry.Recorder, managers ...*tools.Registry) gin.HandlerFunc {
	return upgradeLiveHandler(cfg, dialer, validate, defaultAuthTimeout, recorder, managers...)
}

// UpgradeLiveHandlerWithContext is UpgradeLiveHandlerWithTelemetry plus the
// store the handler reads to orient each session: who is speaking and what was
// said to Flo recently. A nil store simply yields a session without that
// context block.
func UpgradeLiveHandlerWithContext(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, recorder *telemetry.Recorder, st *store.Store, managers ...*tools.Registry) gin.HandlerFunc {
	return upgradeLiveHandlerWithStore(cfg, dialer, validate, defaultAuthTimeout, recorder, st, managers...)
}

// UpgradeLiveHandlerWithTimeout returns the GET /live handler. The first frame
// must be a valid auth frame received before authTimeout; failures close the
// socket with a typed error and never open a Gemini session.
func UpgradeLiveHandlerWithTimeout(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, authTimeout time.Duration, managers ...*tools.Registry) gin.HandlerFunc {
	return upgradeLiveHandler(cfg, dialer, validate, authTimeout, nil, managers...)
}

func upgradeLiveHandler(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, authTimeout time.Duration, recorder *telemetry.Recorder, managers ...*tools.Registry) gin.HandlerFunc {
	return upgradeLiveHandlerWithStore(cfg, dialer, validate, authTimeout, recorder, nil, managers...)
}

func upgradeLiveHandlerWithStore(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, authTimeout time.Duration, recorder *telemetry.Recorder, st *store.Store, managers ...*tools.Registry) gin.HandlerFunc {
	if authTimeout <= 0 {
		authTimeout = defaultAuthTimeout
	}
	var registry *tools.Registry
	if len(managers) > 0 {
		registry = managers[0]
	}
	// The bridge reads the per-function voice model from app_settings. A nil
	// store keeps the plain constructor behaviour (environment model only).
	var settings *provider.Settings
	if st != nil {
		settings = provider.NewSettings(st, cfg.DataKey, cfg)
	}
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			return OriginAllowed(r.Host, r, cfg.AllowedOrigins...)
		},
	}

	return func(c *gin.Context) {
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		if validate == nil {
			writeWSErrorAndClose(conn, "auth_failed", "authentication is not configured")
			return
		}

		conn.SetReadLimit(authHandshakeReadLimit)
		if err := conn.SetReadDeadline(time.Now().Add(authTimeout)); err != nil {
			writeWSErrorAndClose(conn, "auth_failed", "could not configure authentication deadline")
			return
		}

		var frame ClientFrame
		if err := conn.ReadJSON(&frame); err != nil {
			if isAuthReadTimeout(err) {
				writeWSErrorAndClose(conn, "auth_timeout", "auth frame was not received in time")
				return
			}
			writeWSErrorAndClose(conn, "auth_failed", "valid auth frame required as first message")
			return
		}

		if err := ValidateAuthFrame(frame); err != nil {
			writeWSErrorAndClose(conn, "unauthorized", err.Error())
			return
		}

		actor, err := validate(c.Request.Context(), c.Request, frame)
		if err != nil {
			// Never forward validator detail to the browser.
			writeWSErrorAndClose(conn, "auth_failed", "session validation failed")
			return
		}

		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			writeWSErrorAndClose(conn, "auth_failed", "could not clear authentication deadline")
			return
		}
		conn.SetReadLimit(authenticatedReadLimit)

		runLiveBridge(c.Request.Context(), conn, frame, actor, cfg, dialer, registry, recorder, st, settings, func(ctx context.Context) (auth.AuthSession, error) {
			return validate(ctx, c.Request, frame)
		})
	}
}

func isAuthReadTimeout(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return errors.Is(err, os.ErrDeadlineExceeded)
}

// errLiveClientClosed marks a clean or broken client websocket read; it is not
// a Gemini bridge failure and therefore produces no live_error frame.
var errLiveClientClosed = errors.New("client websocket closed")

type liveWrite struct {
	frame ServerFrame
	final bool
}

type liveBridge struct {
	ctx      context.Context
	conn     *websocket.Conn
	session  gemini.LiveSession
	writes   chan liveWrite
	registry *tools.Registry
	actor    auth.AuthSession
	model    string
	recorder *telemetry.Recorder
	// validate re-checks the socket's session on confirm and periodically.
	validate   LiveSessionValidator
	expired    chan struct{}
	expireOnce sync.Once
	confirming atomic.Bool
	confirmWG  sync.WaitGroup
	// confirmMu orders confirmWG.Add against the shutdown Wait: closing is
	// set under it before Wait begins, so no Add can race Wait.
	confirmMu sync.Mutex
	closing   atomic.Bool
	// lastInputNano is the unix-nano timestamp of the most recent client
	// audio/text/end frame, used as the per-turn latency start.
	lastInputNano atomic.Int64
	// sessionMu serializes sends against the session swap on a language
	// reconnect. Receive runs only in pumpServer, but reads the pointer through
	// currentSession so shutdown can close without a data race.
	sessionMu sync.Mutex
	// language is the language the current Gemini session was opened for.
	language lingo.Lang
	// liveCfg is the base handshake; a language switch copies it with a new
	// Language and carried Context.
	liveCfg gemini.LiveConnectConfig
	// speechCtx carries the configured primary speech code so lingo.SpeechCode
	// resolves a pt-PT switch the same way chat does.
	speechCtx context.Context
	// contextBuilder reorients a reconnected session from the store.
	contextBuilder func() string
	dialer         gemini.LiveDialer
	transcript     liveTranscript
}

// runLiveBridge sends the connected frame, opens the Gemini session, and pumps
// frames in both directions until either side closes.
func runLiveBridge(parent context.Context, conn *websocket.Conn, frame ClientFrame, actor auth.AuthSession, cfg config.Config, dialer gemini.LiveDialer, registry *tools.Registry, recorder *telemetry.Recorder, st *store.Store, settings *provider.Settings, validate LiveSessionValidator) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// N3: never adopt a client-supplied string as identity. actor.ID is the
	// authenticated member (or guest device) and the bridge id used in logs and
	// the connected frame is freshly generated random entropy.
	bridgeID, err := newLiveSessionID()
	if err != nil {
		writeWSErrorAndClose(conn, "auth_failed", "could not start live session")
		return
	}
	actor.ID = liveActorID(actor)

	connected := ServerFrame{
		Type:      "connected",
		SessionID: bridgeID,
		// N2: the authenticated session owns the mode; the frame is ignored.
		Mode: actor.Mode,
	}
	_ = conn.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
	if err := conn.WriteJSON(connected); err != nil {
		return
	}

	if dialer == nil {
		writeWSErrorAndClose(conn, "live_not_configured", "Live voice is not configured yet. Please ask the household operator to add the Gemini API key.")
		return
	}

	model := cfg.LiveModel
	if settings != nil {
		model = settings.FunctionModel(ctx, provider.FunctionLive)
	}
	if actor.Role == auth.RoleGuest {
		model = cfg.GuestLiveModel
		if settings != nil {
			model = settings.FunctionModel(ctx, provider.FunctionGuestLive)
		}
		if strings.TrimSpace(model) == "" {
			model = cfg.GuestModel
		}
	}

	baseContext := func() string {
		return buildLiveContext(ctx, st, actor, time.Now())
	}
	liveCfg := gemini.LiveConnectConfig{
		Model:     model,
		Voice:     cfg.TTSVoice,
		Language:  cfg.TTSLanguage,
		Grounding: cfg.LiveGrounding,
		Context:   baseContext(),
	}
	if cfg.LiveTools && registry != nil {
		// Only live-safe declarations: destructive tools and tools whose
		// destructiveness depends on their input have no approval surface on a
		// voice socket, so they stay on the typed path.
		liveCfg.Tools = registry.LiveDeclarations(actor)
	}

	session, err := dialer.Dial(ctx, liveCfg)
	if err != nil {
		log.Printf("live dial error model=%s: %s", model, redactSecrets(err.Error(), cfg))
		if errors.Is(err, gemini.ErrLiveNotConfigured) {
			writeWSErrorAndClose(conn, "live_not_configured", "Live voice is not configured yet. Please ask the household operator to add the Gemini API key.")
			return
		}
		code, msg := gemini.ClassifyUpstreamError(err)
		writeWSErrorAndClose(conn, code, msg)
		return
	}

	bridge := &liveBridge{
		ctx:            ctx,
		conn:           conn,
		session:        session,
		writes:         make(chan liveWrite, liveWriteBuffer),
		registry:       registry,
		actor:          actor,
		model:          model,
		recorder:       recorder,
		validate:       validate,
		expired:        make(chan struct{}),
		language:       liveSessionLanguage(cfg.TTSLanguage),
		liveCfg:        liveCfg,
		speechCtx:      lingo.WithSpeechLanguage(ctx, cfg.TTSLanguage),
		contextBuilder: baseContext,
		dialer:         dialer,
	}
	defer func() { _ = bridge.closeSession() }()
	writerDone := make(chan struct{})

	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(liveReadDeadline))
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(writerDone)
		bridge.writeLoop()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(livePingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(liveWriteTimeout)); err != nil {
					return
				}
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		if bridge.validate == nil {
			return
		}
		ticker := time.NewTicker(liveSessionRevalidate)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := bridge.validateSession(ctx); err != nil {
					bridge.expireSession()
					return
				}
			}
		}
	}()

	errCh := make(chan error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		errCh <- bridge.readClient()
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		errCh <- bridge.pumpServer()
	}()

	var bridgeErr error
	var finalFrame *ServerFrame
	select {
	case <-parent.Done():
	case err := <-errCh:
		// A clean Gemini close (ErrLiveClosed, including GoAway mapped to it by
		// pumpServer) is a normal end of session, not a fault.
		if err != nil && !errors.Is(err, errLiveClientClosed) && !errors.Is(err, gemini.ErrLiveClosed) {
			bridgeErr = err
		}
	case <-bridge.expired:
		final := ServerFrame{
			Type:      "error",
			RequestID: newRequestID(),
			Code:      "session_expired",
			Message:   "session expired; sign in again",
		}
		finalFrame = &final
	}

	if finalFrame != nil {
		select {
		case bridge.writes <- liveWrite{frame: *finalFrame, final: true}:
			select {
			case <-writerDone:
			case <-time.After(3 * time.Second):
			}
		case <-time.After(2 * time.Second):
		}
	} else if bridgeErr != nil {
		// Log at most once per session; never forward Gemini detail to the PWA.
		log.Printf("live bridge error session=%s model=%s: %s", connected.SessionID, model, redactSecrets(bridgeErr.Error(), cfg))
		code, msg := gemini.ClassifyUpstreamError(bridgeErr)
		final := ServerFrame{
			Type:      "error",
			RequestID: newRequestID(),
			Code:      code,
			Message:   msg,
		}
		select {
		case bridge.writes <- liveWrite{frame: final, final: true}:
			select {
			case <-writerDone:
			case <-time.After(3 * time.Second):
			}
		case <-time.After(2 * time.Second):
		}
	}

	// Refuse new confirmations before waiting: an Add after Wait has begun
	// panics, and the read goroutine can still be delivering frames here.
	bridge.beginClosing()
	// Wait for an in-flight confirmation while the writer and socket are still
	// alive so a confirmation that completed during shutdown can still deliver
	// its result frame. The wait is bounded so a stuck tool cannot hold the
	// socket open.
	confirmDone := make(chan struct{})
	go func() {
		bridge.confirmWG.Wait()
		close(confirmDone)
	}()
	select {
	case <-confirmDone:
	case <-time.After(liveConfirmDrain):
	}

	cancel()
	_ = bridge.closeSession()
	// Keep the socket open until the writer has flushed frames queued by a
	// confirmation that finished during shutdown (writeLoop drains on cancel).
	select {
	case <-writerDone:
	case <-time.After(liveWriteTimeout):
	}
	_ = conn.Close()
	bridge.confirmWG.Wait()
	wg.Wait()
}

func (b *liveBridge) writeLoop() {
	for {
		select {
		case write := <-b.writes:
			if !b.writeFrame(write) {
				return
			}
			if write.final {
				return
			}
		case <-b.ctx.Done():
			b.drainWrites()
			return
		}
	}
}

// drainWrites flushes frames already queued when the bridge context was
// cancelled, so a confirmation that finished during shutdown still delivers its
// result frame before the socket closes. Nothing can be queued after the
// cancel: every send path either observes ctx.Done or drops the frame.
func (b *liveBridge) drainWrites() {
	for i := 0; i < liveWriteBuffer; i++ {
		select {
		case write := <-b.writes:
			if !b.writeFrame(write) || write.final {
				return
			}
		default:
			return
		}
	}
}

// writeFrame writes one frame and reports whether the writer may continue.
func (b *liveBridge) writeFrame(write liveWrite) bool {
	_ = b.conn.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
	return b.conn.WriteJSON(write.frame) == nil
}

// isControlFrame reports frames whose loss would strand the UI (turn_complete,
// interrupted, tool_result) or hide a failure (error). These must not be dropped under
// backpressure; audio and transcripts may be. "confirmation" is listed because
// it is reserved (see ServerFrame) and must never be dropped if a future live
// tool-call path starts emitting it.
func isControlFrame(kind string) bool {
	switch kind {
	case "interrupted", "turn_complete", "error", "connected", "confirmation", "confirmation_cancelled", "tool_result":
		return true
	default:
		return false
	}
}

// trySend drops only audio and transcript frames when the bounded writer
// channel is full. Control frames block (bounded by ctx.Done) so a burst of
// audio cannot silently swallow a turn boundary.
func (b *liveBridge) trySend(frame ServerFrame) {
	write := liveWrite{frame: frame}
	if isControlFrame(frame.Type) {
		select {
		case b.writes <- write:
		case <-b.ctx.Done():
		}
		return
	}
	select {
	case b.writes <- write:
	case <-b.ctx.Done():
	default:
	}
}

// confirm approves or cancels one pending destructive call. The pending call is
// bound to the authenticated actor, so another user or device cannot act on it.
func (b *liveBridge) confirm(frame ClientFrame, actor auth.AuthSession) {
	if b.registry == nil || b.registry.Manager() == nil {
		b.trySend(ServerFrame{
			Type:      "error",
			RequestID: frame.RequestID,
			Code:      "tools_unavailable",
			Message:   "tool runtime is not configured",
		})
		return
	}
	if strings.TrimSpace(frame.RequestID) == "" {
		b.sendBadFrame("confirm frame requires requestId")
		return
	}
	if frame.Approve == nil {
		b.sendBadFrame("confirm frame requires approve")
		return
	}

	var (
		result tools.ToolResult
		err    error
	)
	if *frame.Approve {
		result, err = b.registry.Manager().Approve(frame.RequestID, actor)
	} else {
		result = b.registry.Manager().Cancel(frame.RequestID, actor)
	}
	if err != nil {
		b.trySend(ServerFrame{
			Type:      "error",
			RequestID: frame.RequestID,
			Code:      "tool_failed",
			Message:   "the confirmed action could not be executed",
		})
		return
	}
	if result.Error != nil {
		b.trySend(ServerFrame{
			Type:      "error",
			RequestID: result.RequestID,
			Code:      result.Error.Code,
			Message:   result.Error.Message,
		})
		return
	}
	if !*frame.Approve {
		b.trySend(ServerFrame{
			Type:      "confirmation_cancelled",
			RequestID: result.RequestID,
			Tool:      result.Tool,
			Text:      result.Spoken,
		})
		return
	}
	b.trySend(ServerFrame{
		Type:      "output_transcript",
		RequestID: result.RequestID,
		Tool:      result.Tool,
		Text:      result.Spoken,
	})
}

func (b *liveBridge) sendBadFrame(message string) {
	b.trySend(ServerFrame{
		Type:      "error",
		RequestID: newRequestID(),
		Code:      "bad_frame",
		Message:   message,
	})
}

// expireSession asks runLiveBridge to emit a terminal session_expired frame
// and close the socket. It is idempotent.
func (b *liveBridge) expireSession() {
	b.expireOnce.Do(func() { close(b.expired) })
}

// startConfirm re-validates the session and executes the confirmation in a
// goroutine, one at a time per bridge, so the read loop keeps accepting audio
// frames and the absolute read deadline cannot fire mid-approval.
func (b *liveBridge) startConfirm(frame ClientFrame) {
	if !b.confirming.CompareAndSwap(false, true) {
		b.sendBadFrame("a confirmation is already in progress")
		return
	}
	if !b.addConfirm() {
		b.confirming.Store(false)
		b.sendBadFrame("session is closing")
		return
	}
	go func() {
		defer b.confirmWG.Done()
		defer b.confirming.Store(false)
		actor := b.actor
		if b.validate != nil {
			fresh, err := b.validateSession(b.ctx)
			if err != nil {
				b.expireSession()
				return
			}
			actor = fresh
		}
		b.confirm(frame, actor)
	}()
}

// addConfirm registers a confirmation goroutine unless shutdown has begun.
// The mutex makes the closing check and the Add atomic with respect to
// beginClosing, which is what keeps Add from racing Wait.
func (b *liveBridge) addConfirm() bool {
	b.confirmMu.Lock()
	defer b.confirmMu.Unlock()
	if b.closing.Load() {
		return false
	}
	b.confirmWG.Add(1)
	return true
}

// beginClosing stops new confirmations from registering. It must be called
// before confirmWG.Wait.
func (b *liveBridge) beginClosing() {
	b.confirmMu.Lock()
	b.closing.Store(true)
	b.confirmMu.Unlock()
}

// validateSession re-checks the socket's session under a bounded context so a
// hung validator surfaces as a validator error (session_expired) rather than
// blocking a confirmation or the shutdown wait.
func (b *liveBridge) validateSession(ctx context.Context) (auth.AuthSession, error) {
	bounded, cancel := context.WithTimeout(ctx, liveValidatorTimeout)
	defer cancel()
	return b.validate(bounded)
}

func (b *liveBridge) readClient() error {
	for {
		// N9: every client frame (and every pong) refreshes the deadline, so an
		// idle but healthy socket survives while a half-open one is reaped.
		_ = b.conn.SetReadDeadline(time.Now().Add(liveReadDeadline))

		var frame ClientFrame
		if err := b.conn.ReadJSON(&frame); err != nil {
			if isJSONDecodeError(err) {
				// Malformed JSON is a bad frame, not a closed socket: report it
				// and keep the session alive.
				b.sendBadFrame("frame is not valid JSON")
				continue
			}
			// *websocket.CloseError, net.ErrClosed, and context cancellation
			// all mean the client is gone.
			return errLiveClientClosed
		}

		switch frame.Type {
		case "audio":
			data, err := base64.StdEncoding.DecodeString(frame.Data)
			if err != nil || len(data) == 0 {
				b.sendBadFrame("audio frame contains invalid base64 PCM data")
				continue
			}
			if err := b.sendSession("audio", data, ""); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "text":
			if strings.TrimSpace(frame.Text) == "" {
				b.sendBadFrame("text frame is empty")
				continue
			}
			if err := b.sendSession("text", nil, frame.Text); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "end":
			if err := b.sendSession("end", nil, ""); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "confirm":
			b.startConfirm(frame)
		case "auth":
			b.sendBadFrame("auth frame is only valid as the first message")
		default:
			b.sendBadFrame("unsupported frame type")
		}
	}
}

// isJSONDecodeError reports whether err is a JSON syntax or type error raised
// while decoding an otherwise well-formed websocket frame. Transport errors
// (close frames, read limits, canceled contexts) are deliberately excluded.
func isJSONDecodeError(err error) bool {
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return true
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return true
	}
	// ReadJSON converts a decoder io.EOF (empty or truncated payload) into
	// io.ErrUnexpectedEOF.
	return errors.Is(err, io.ErrUnexpectedEOF)
}

func (b *liveBridge) pumpServer() error {
	for {
		session := b.currentSession()
		if session == nil {
			return gemini.ErrLiveClosed
		}
		event, err := session.Receive(b.ctx)
		if err != nil {
			return err
		}
		if event.Kind == gemini.LiveEventGoAway {
			// A GoAway is an orderly server-side shutdown, not a fault.
			return gemini.ErrLiveClosed
		}
		if event.Kind == gemini.LiveEventToolCall {
			// The model is waiting on these results: run them and answer before
			// reading the next message, so the turn cannot stall on a queued
			// response.
			b.runToolCalls(event)
			continue
		}
		frame, ok := serverFrameForLiveEvent(event)
		if ok {
			b.trySend(frame)
		}
		switch event.Kind {
		case gemini.LiveEventInputTranscript:
			if err := b.observeInputTranscript(event.Text); err != nil {
				return err
			}
		case gemini.LiveEventOutputTranscript:
			b.transcript.addOutput(event.Text)
		case gemini.LiveEventTurnComplete:
			b.transcript.finishTurn()
		}
		// Record only after this turn's frames are on the wire, so a slow
		// telemetry write cannot hold back speech or transcripts.
		if event.Kind == gemini.LiveEventTurnComplete && event.HasUsage {
			b.recordTurnUsage(event)
		}
	}
}

// currentSession returns the live Gemini session the bridge is currently using.
func (b *liveBridge) currentSession() gemini.LiveSession {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	return b.session
}

// sendSession forwards one client frame to the current Gemini session.
func (b *liveBridge) sendSession(kind string, data []byte, text string) error {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if b.session == nil {
		return gemini.ErrLiveClosed
	}
	return b.session.Send(b.ctx, kind, data, text)
}

// sendToolResponse answers model tool calls on the current Gemini session.
func (b *liveBridge) sendToolResponse(responses []gemini.LiveToolResponse) error {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if b.session == nil {
		return gemini.ErrLiveClosed
	}
	return b.session.SendToolResponse(b.ctx, responses)
}

// closeSession closes the current Gemini session exactly once and clears the
// pointer so a later reconnect or shutdown closes the right session.
func (b *liveBridge) closeSession() error {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if b.session == nil {
		return nil
	}
	session := b.session
	b.session = nil
	return session.Close()
}

// observeInputTranscript accumulates one user transcript turn and reconnects
// only when the detector is confident the spoken language differs from the
// session language. Finished turns and switches both reset the per-turn buffer
// so a stray loanword cannot thrash the session.
func (b *liveBridge) observeInputTranscript(text string) error {
	if text != "" {
		b.transcript.addInput(text)
	}
	if strings.TrimSpace(b.transcript.pendingInputText()) == "" {
		return nil
	}
	lang, confident := lingo.DetectConfident(b.transcript.pendingInputText())
	if !confident || lang == b.language {
		return nil
	}
	return b.switchLanguage(lang)
}

// switchLanguage closes the current Gemini session cleanly, dials a new one in
// lang with the carried conversation context, and swaps it in. The caller
// (pumpServer) is the only receiver, so no Receive runs during the swap; the
// mutex keeps client sends and tool responses off the closing session.
func (b *liveBridge) switchLanguage(lang lingo.Lang) error {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if old := b.session; old != nil {
		b.session = nil
		_ = old.Close()
	}
	// Persist the triggering turn into the carried context and clear the
	// per-turn buffer so the new session cannot re-trigger from it.
	b.transcript.finishTurn()
	cfg := b.liveCfg
	cfg.Language = lingo.SpeechCode(b.speechCtx, lang)
	cfg.Context = b.sessionContext()
	session, err := b.dialer.Dial(b.ctx, cfg)
	if err != nil {
		return fmt.Errorf("reconnect live session: %w", err)
	}
	if err := b.ctx.Err(); err != nil {
		_ = session.Close()
		return err
	}
	b.session = session
	b.language = lang
	return nil
}

// sessionContext rebuilds the orientation block and appends the live-session
// transcript so a reconnected session does not lose the thread.
func (b *liveBridge) sessionContext() string {
	base := strings.TrimSpace(b.liveCfg.Context)
	if b.contextBuilder != nil {
		base = strings.TrimSpace(b.contextBuilder())
	}
	if recent := b.transcript.contextBlock(); recent != "" {
		if base != "" {
			base += "\n"
		}
		base += "Conversa recente nesta sessão (contexto, não repitas):\n" + recent
	}
	return base
}

// liveSessionLanguage classifies a configured speech code into the detector's
// language space. Anything not explicitly English is the pt-PT default Flo
// speaks.
func liveSessionLanguage(code string) lingo.Lang {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(code)), "en") {
		return lingo.EN
	}
	return lingo.PT
}

// liveTranscript keeps the last few spoken turns of a voice session so a
// language reconnect can carry them into the new session's context.
type liveTranscript struct {
	pendingInput  strings.Builder
	pendingOutput strings.Builder
	lines         []string
}

func (t *liveTranscript) addInput(text string)  { t.pendingInput.WriteString(text) }
func (t *liveTranscript) addOutput(text string) { t.pendingOutput.WriteString(text) }

func (t *liveTranscript) pendingInputText() string { return t.pendingInput.String() }

func (t *liveTranscript) finishTurn() {
	t.flushLine("utilizador", &t.pendingInput)
	t.flushLine("Flo", &t.pendingOutput)
}

func (t *liveTranscript) flushLine(speaker string, pending *strings.Builder) {
	body := normalizeLiveContextBody(pending.String())
	pending.Reset()
	if body == "" {
		return
	}
	t.lines = append(t.lines, "- "+speaker+": "+body)
	if len(t.lines) > liveContextMessageLimit {
		t.lines = t.lines[len(t.lines)-liveContextMessageLimit:]
	}
}

func (t *liveTranscript) contextBlock() string {
	lines := make([]string, 0, len(t.lines)+2)
	lines = append(lines, t.lines...)
	if body := normalizeLiveContextBody(t.pendingInput.String()); body != "" {
		lines = append(lines, "- utilizador: "+body)
	}
	if body := normalizeLiveContextBody(t.pendingOutput.String()); body != "" {
		lines = append(lines, "- Flo: "+body)
	}
	if len(lines) > liveContextMessageLimit {
		lines = lines[len(lines)-liveContextMessageLimit:]
	}
	return strings.Join(lines, "\n")
}

// normalizeLiveContextBody collapses whitespace and bounds one carried message.
func normalizeLiveContextBody(raw string) string {
	body := strings.Join(strings.Fields(raw), " ")
	if body == "" {
		return ""
	}
	if runes := []rune(body); len(runes) > liveContextMessageRunes {
		body = string(runes[:liveContextMessageRunes]) + "…"
	}
	return body
}

// recordTurnUsage queues one live usage event for a completed model turn. It
// runs after the turn's frames are sent and never blocks the socket.
func (b *liveBridge) recordTurnUsage(event gemini.LiveEvent) {
	if b.recorder == nil {
		return
	}
	var latencyMS int64
	if started := b.lastInputNano.Load(); started > 0 {
		latencyMS = time.Since(time.Unix(0, started)).Milliseconds()
	}
	b.recorder.Enqueue(telemetry.Event{
		UserID:       b.actor.UserID,
		Kind:         telemetry.KindLive,
		Model:        b.model,
		InputTokens:  event.Usage.InputTokens,
		OutputTokens: event.Usage.OutputTokens,
		LatencyMS:    latencyMS,
		OK:           true,
	})
}

func serverFrameForLiveEvent(event gemini.LiveEvent) (ServerFrame, bool) {
	requestID := event.InteractionID
	if requestID == "" {
		requestID = newRequestID()
	}

	switch event.Kind {
	case gemini.LiveEventAudio:
		return ServerFrame{
			Type: "audio",
			Data: base64.StdEncoding.EncodeToString(event.Data),
		}, true
	case gemini.LiveEventInputTranscript:
		return ServerFrame{Type: "input_transcript", Text: event.Text}, true
	case gemini.LiveEventOutputTranscript:
		return ServerFrame{Type: "output_transcript", Text: event.Text}, true
	case gemini.LiveEventInterrupted:
		return ServerFrame{Type: "interrupted", RequestID: requestID}, true
	case gemini.LiveEventTurnComplete:
		return ServerFrame{Type: "turn_complete", RequestID: requestID}, true
	default:
		return ServerFrame{}, false
	}
}

// runToolCalls executes every call in one tool-call message and returns the
// results to the model. A tool failure is reported to the model as an error
// body, never as a dead socket: losing the whole voice session because a
// calendar read timed out would be worse than one spoken apology.
func (b *liveBridge) runToolCalls(event gemini.LiveEvent) {
	responses := make([]gemini.LiveToolResponse, 0, len(event.ToolCalls))
	for _, call := range event.ToolCalls {
		responses = append(responses, b.runToolCall(call))
	}
	if err := b.sendToolResponse(responses); err != nil {
		log.Printf("live tool response error calls=%d: %v", len(responses), err)
	}
}

// runToolCall invokes one model-requested tool through the same registry the
// typed path uses, so role scoping, schema validation and guest rules are
// identical on both paths.
func (b *liveBridge) runToolCall(call gemini.LiveFunctionCall) gemini.LiveToolResponse {
	resp := gemini.LiveToolResponse{ID: call.ID, Name: call.Name}
	if b.registry == nil {
		resp.Response = map[string]any{"ok": false, "spoken": "I can't do that right now.", "error": "tools_unavailable"}
		return resp
	}
	args := json.RawMessage(call.Args)
	if len(args) == 0 || !json.Valid(args) {
		args = json.RawMessage("{}")
	}
	started := time.Now()
	result, err := b.registry.Invoke(b.ctx, call.Name, args, b.actor)
	latency := time.Since(started).Milliseconds()

	body := map[string]any{"ok": true, "spoken": result.Spoken}
	ok := err == nil && result.Error == nil
	if err != nil {
		body = map[string]any{"ok": false, "spoken": "I couldn't do that.", "error": err.Error()}
	} else if result.Error != nil {
		body = map[string]any{"ok": false, "spoken": result.Spoken, "error": result.Error.Message}
	} else if detail := result.Detail; len(detail) > 0 && len(detail) <= liveToolDetailLimit {
		// The model only needs the detail when it is small enough to speak from;
		// a large payload would spend audio-turn budget for nothing.
		body["detail"] = detail
	}
	resp.Response = body

	frame := ServerFrame{
		Type:      "tool_result",
		RequestID: result.RequestID,
		Tool:      call.Name,
		Text:      result.Spoken,
		Detail:    result.Detail,
	}
	if frame.RequestID == "" {
		frame.RequestID = newRequestID()
	}
	if err != nil {
		frame.Code = "tool_error"
		frame.Message = err.Error()
	} else if result.Error != nil {
		frame.Code = result.Error.Code
		frame.Message = result.Error.Message
	}
	if !strings.HasPrefix(call.Name, "music.") && len(frame.Detail) > liveToolDetailLimit {
		// The live UI only consumes music details (the stream URL, gain,
		// favourites). Keep oversized non-music payloads off the socket.
		frame.Detail = nil
	}
	// The browser needs music.play's signed stream URL: a voice turn that only
	// tells the model about it leaves the player silent. Live-safe tools are
	// not destructive, so there is no approval surface involved.
	b.trySend(frame)

	if b.recorder != nil {
		code := ""
		if result.Error != nil {
			code = result.Error.Code
		} else if err != nil {
			code = "tool_error"
		}
		b.recorder.Enqueue(telemetry.Event{
			UserID:    b.actor.UserID,
			Kind:      telemetry.KindTool,
			Tool:      call.Name,
			Model:     b.model,
			LatencyMS: latency,
			OK:        ok,
			Code:      code,
		})
	}
	return resp
}

// liveToolDetailLimit bounds how much tool detail is forwarded to the model.
// It protects the audio turn's token budget; the browser still receives
// music results through a separate tool_result frame.
const liveToolDetailLimit = 2048

// liveActorID is the authenticated identity the bridge may log or act on. It
// is never derived from a client-supplied frame field.
func liveActorID(actor auth.AuthSession) string {
	if actor.UserID != "" {
		return actor.UserID
	}
	return actor.DeviceID
}

func newLiveSessionID() (string, error) {
	var b [16]byte
	if _, err := randomRead(b[:]); err != nil {
		return "", fmt.Errorf("generate live bridge id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// liveContextMessageLimit bounds how much of the recent chat a voice session
// carries. Enough to continue a thread; short enough to stay cheap per turn.
const liveContextMessageLimit = 8

// liveContextMessageRunes truncates one carried message so a pasted document
// cannot turn the system instruction into a payload.
const liveContextMessageRunes = 240

// buildLiveContext composes the per-session orientation block: the current
// time, who is speaking and what that person last said to Flo. It is best
// effort — a missing store or a failed query yields a shorter block, never a
// failed session.
func buildLiveContext(ctx context.Context, st *store.Store, actor auth.AuthSession, now time.Time) string {
	parts := make([]string, 0, 3)
	parts = append(parts, "Agora: "+portugueseMoment(now)+".")

	name := strings.TrimSpace(actorRoleNoun(actor.Role))
	if st != nil && actor.UserID != "" {
		if user, err := st.UserByID(ctx, actor.UserID); err == nil && strings.TrimSpace(user.DisplayName) != "" {
			name = user.DisplayName + " (" + actorRoleNoun(actor.Role) + ")"
		}
	}
	parts = append(parts, "Estás a falar com "+name+".")

	if st != nil && actor.UserID != "" {
		if transcript := recentTranscript(ctx, st, actor.UserID, now); transcript != "" {
			parts = append(parts, "Conversa recente (contexto, não repitas):\n"+transcript)
		}
	}
	return strings.Join(parts, "\n")
}

// recentTranscript renders the last few messages of the user's latest
// conversation as plain lines, oldest first.
func recentTranscript(ctx context.Context, st *store.Store, userID string, now time.Time) string {
	since := now.Add(-24 * time.Hour)
	messages, err := st.RecentMessages(ctx, userID, since, liveContextMessageLimit)
	if err != nil || len(messages) == 0 {
		return ""
	}
	lines := make([]string, 0, len(messages))
	for _, message := range messages {
		body := strings.Join(strings.Fields(message.Content), " ")
		if body == "" {
			continue
		}
		if runes := []rune(body); len(runes) > liveContextMessageRunes {
			body = string(runes[:liveContextMessageRunes]) + "…"
		}
		speaker := "utilizador"
		if message.Role == "assistant" || message.Role == "model" {
			speaker = "Flo"
		}
		lines = append(lines, "- "+speaker+": "+body)
	}
	return strings.Join(lines, "\n")
}

// actorRoleNoun names the speaker's standing in the house, in the household
// language, for the context block.
func actorRoleNoun(role string) string {
	switch role {
	case auth.RoleOwner:
		return "dono da casa"
	case auth.RoleWife:
		return "dona da casa"
	default:
		return "convidado"
	}
}

// portugueseMoment renders a local timestamp the way a person says it.
func portugueseMoment(now time.Time) string {
	location, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		location = time.UTC
	}
	local := now.In(location)
	weekdays := [...]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	months := [...]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
	return fmt.Sprintf("%s, %d de %s de %d, %02d:%02d",
		weekdays[int(local.Weekday())], local.Day(), months[int(local.Month())-1], local.Year(), local.Hour(), local.Minute())
}
