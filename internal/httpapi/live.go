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
)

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

// UpgradeLiveHandlerWithTimeout returns the GET /live handler. The first frame
// must be a valid auth frame received before authTimeout; failures close the
// socket with a typed error and never open a Gemini session.
func UpgradeLiveHandlerWithTimeout(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, authTimeout time.Duration, managers ...*tools.Registry) gin.HandlerFunc {
	return upgradeLiveHandler(cfg, dialer, validate, authTimeout, nil, managers...)
}

func upgradeLiveHandler(cfg config.Config, dialer gemini.LiveDialer, validate LiveAuthValidator, authTimeout time.Duration, recorder *telemetry.Recorder, managers ...*tools.Registry) gin.HandlerFunc {
	if authTimeout <= 0 {
		authTimeout = defaultAuthTimeout
	}
	var registry *tools.Registry
	if len(managers) > 0 {
		registry = managers[0]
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

		runLiveBridge(c.Request.Context(), conn, frame, actor, cfg, dialer, registry, recorder)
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
	// lastInputNano is the unix-nano timestamp of the most recent client
	// audio/text/end frame, used as the per-turn latency start.
	lastInputNano atomic.Int64
}

// runLiveBridge sends the connected frame, opens the Gemini session, and pumps
// frames in both directions until either side closes.
func runLiveBridge(parent context.Context, conn *websocket.Conn, frame ClientFrame, actor auth.AuthSession, cfg config.Config, dialer gemini.LiveDialer, registry *tools.Registry, recorder *telemetry.Recorder) {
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
	if actor.Role == auth.RoleGuest {
		model = cfg.GuestLiveModel
		if strings.TrimSpace(model) == "" {
			model = cfg.GuestModel
		}
	}

	session, err := dialer.Dial(ctx, gemini.LiveConnectConfig{Model: model, Voice: cfg.TTSVoice})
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
	defer func() { _ = session.Close() }()

	bridge := &liveBridge{
		ctx:      ctx,
		conn:     conn,
		session:  session,
		writes:   make(chan liveWrite, liveWriteBuffer),
		registry: registry,
		actor:    actor,
		model:    model,
		recorder: recorder,
	}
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
	select {
	case <-parent.Done():
	case err := <-errCh:
		// A clean Gemini close (ErrLiveClosed, including GoAway mapped to it by
		// pumpServer) is a normal end of session, not a fault.
		if err != nil && !errors.Is(err, errLiveClientClosed) && !errors.Is(err, gemini.ErrLiveClosed) {
			bridgeErr = err
		}
	}

	if bridgeErr != nil {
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

	cancel()
	_ = session.Close()
	_ = conn.Close()
	wg.Wait()
}

func (b *liveBridge) writeLoop() {
	for {
		select {
		case write := <-b.writes:
			_ = b.conn.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
			if err := b.conn.WriteJSON(write.frame); err != nil {
				return
			}
			if write.final {
				return
			}
		case <-b.ctx.Done():
			return
		}
	}
}

// isControlFrame reports frames whose loss would strand the UI (turn_complete,
// interrupted) or hide a failure (error). These must not be dropped under
// backpressure; audio and transcripts may be.
func isControlFrame(kind string) bool {
	switch kind {
	case "interrupted", "turn_complete", "error", "connected", "confirmation":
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
func (b *liveBridge) confirm(frame ClientFrame) {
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
		result, err = b.registry.Manager().Approve(frame.RequestID, b.actor)
	} else {
		result = b.registry.Manager().Cancel(frame.RequestID, b.actor)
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
			Type:      "confirmation",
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
			if err := b.session.Send(b.ctx, "audio", data, ""); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "text":
			if strings.TrimSpace(frame.Text) == "" {
				b.sendBadFrame("text frame is empty")
				continue
			}
			if err := b.session.Send(b.ctx, "text", nil, frame.Text); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "end":
			if err := b.session.Send(b.ctx, "end", nil, ""); err != nil {
				return err
			}
			b.lastInputNano.Store(time.Now().UnixNano())
		case "confirm":
			b.confirm(frame)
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
		event, err := b.session.Receive(b.ctx)
		if err != nil {
			return err
		}
		if event.Kind == gemini.LiveEventGoAway {
			// A GoAway is an orderly server-side shutdown, not a fault.
			return gemini.ErrLiveClosed
		}
		frame, ok := serverFrameForLiveEvent(event)
		if !ok {
			continue
		}
		b.trySend(frame)
		// Record only after this turn's frames are on the wire, so a slow
		// telemetry write cannot hold back speech or transcripts.
		if event.Kind == gemini.LiveEventTurnComplete && event.HasUsage {
			b.recordTurnUsage(event)
		}
	}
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
