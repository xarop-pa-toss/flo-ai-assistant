package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/conversation"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/gemini"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/hub"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/llm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/mcp"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/radioplaylist"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/telemetry"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const (
	// maxChatBodyBytes bounds POST /api/chat request bodies (1 MiB).
	maxChatBodyBytes = 1 << 20
	// maxChatMessages and maxChatContentRunes bound the decoded payload so a
	// small body cannot still amplify into an unbounded upstream request.
	maxChatMessages     = 50
	maxChatContentRunes = 8000
)

// upstreamSpokenPT is what the household hears when a model call fails. The
// classified diagnostic (which names env vars and models) is operator-facing:
// it goes to the server log with the request id and never to the UI.
const upstreamSpokenPT = "Estou com dificuldade em ligar-me ao serviço neste momento. Tenta outra vez daqui a pouco."

// ChatTimeout bounds a single Gemini text call. Exported so tests can shorten it.
var ChatTimeout = 30 * time.Second

// TTSTimeout bounds a single Gemini TTS call. Exported so tests can shorten it.
var TTSTimeout = 30 * time.Second

// ActorResolver maps an HTTP request to the auth session acting on it. Phase 5
// wires real session validation here; until then it stays nil and the handler
// falls back to the local household default.
type ActorResolver func(*gin.Context) auth.AuthSession

// RouterDeps injects transport dependencies into the router.
type RouterDeps struct {
	ChatClient    gemini.ChatClient
	ActorResolver ActorResolver
	LiveDialer    gemini.LiveDialer
	LiveAuth      LiveAuthValidator
	Store         *store.Store
	Conversations *conversation.Store
	Auth          *AuthHandlers
	Tools         *tools.Registry
	Telemetry     *telemetry.Recorder
	// ProviderSettings drives the owner settings panel. A nil value makes the
	// /api/settings routes answer 503 provider_unavailable.
	ProviderSettings *provider.Settings
	// AdminNow injects the admin console clock in tests. Nil means time.Now.
	AdminNow func() time.Time
	// MusicLibrary is the mutable local audio library. It is injected by
	// cmd/flo; a nil library makes track requests 404 and music.play fall back
	// to streams.
	MusicLibrary *music.Index
	// MusicRadio is the live Portuguese station catalogue. A nil value simply
	// omits radio-pt-* sources from /api/music/sources.
	MusicRadio *radioplaylist.Catalogue
	// Soulbeet is the household music server link. Nil means the integration
	// is not configured on this deployment.
	Soulbeet *mcp.Service
	// Navidrome streams the remote library through Flo's signed proxy. Nil
	// means no Subsonic account is configured.
	Navidrome *navidrome.Client
	// Hub is the discovered hostname list behind GET /api/hub/services. Nil
	// means the hand-written list in src/hub/services.ts is the whole hub.
	Hub *hub.Discoverer
}

// chatErrorBody is the typed error payload for /api/chat failures.
type chatErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"requestId"`
	Spoken    string `json:"spoken"`
	Retryable bool   `json:"retryable,omitempty"`
}

type chatErrorResponse struct {
	Error chatErrorBody `json:"error"`
}

// NewChatHandler returns the POST /api/chat handler.
func NewChatHandler(cfg config.Config, deps RouterDeps) gin.HandlerFunc {
	client := deps.ChatClient
	if client == nil {
		client = gemini.NewClient(cfg.GeminiAPIKey)
	}
	resolveActor := deps.ActorResolver
	if resolveActor == nil {
		resolveActor = func(c *gin.Context) auth.AuthSession {
			sess, _ := SessionFrom(c)
			return sess
		}
	}
	conversations := deps.Conversations

	return func(c *gin.Context) {
		requestID := newRequestID()

		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxChatBodyBytes)

		var payload ChatRequest
		if err := json.NewDecoder(c.Request.Body).Decode(&payload); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeChatError(c, requestID, http.StatusRequestEntityTooLarge, "body_too_large",
					lingo.T(lingo.PT, "Essa mensagem é longa demais para eu ler. Podes encurtá-la?",
						"That message was too large for me to read. Could you shorten it?"))
				return
			}
			// No turn exists yet, so this one is always pt-PT.
			writeChatError(c, requestID, http.StatusBadRequest, "invalid_json",
				"Não consegui ler essa mensagem. Podes dizer outra vez?")
			return
		}

		// The turn language is decided once, from the last user turn: Flo
		// mirrors the language she is addressed in and defaults to pt-PT.
		lang := lingo.Detect(lastUserText(payload.Messages))

		if len(payload.Messages) == 0 {
			writeChatError(c, requestID, http.StatusBadRequest, "empty_messages",
				lingo.T(lang, "Não apanhei nenhuma mensagem. Podes repetir?",
					"I didn't catch any message. Could you say that again?"))
			return
		}
		if len(payload.Messages) > maxChatMessages {
			writeChatError(c, requestID, http.StatusBadRequest, "bad_request",
				lingo.T(lang, "Essa conversa é longa demais para uma só vez. Começa uma mais curta, por favor.",
					"That conversation is too long for one turn. Please start a shorter one."))
			return
		}

		messages := make([]gemini.Message, 0, len(payload.Messages))
		for _, msg := range payload.Messages {
			role := strings.ToLower(strings.TrimSpace(msg.Role))
			if role != "user" && role != "assistant" {
				writeChatError(c, requestID, http.StatusBadRequest, "invalid_role",
					lingo.T(lang, "Não consegui perceber quem estava a falar. Podes tentar outra vez?",
						"I couldn't tell who was speaking. Could you try again?"))
				return
			}
			if strings.TrimSpace(msg.Content) == "" {
				writeChatError(c, requestID, http.StatusBadRequest, "empty_content",
					lingo.T(lang, "Não apanhei essa mensagem. Podes dizer outra vez?",
						"I didn't catch that message. Could you say it again?"))
				return
			}
			if utf8.RuneCountInString(msg.Content) > maxChatContentRunes {
				writeChatError(c, requestID, http.StatusBadRequest, "bad_request",
					lingo.T(lang, "Uma dessas mensagens é longa demais para eu ler. Podes encurtá-la?",
						"One of those messages is too long for me to read. Could you shorten it?"))
				return
			}
			messages = append(messages, gemini.Message{Role: role, Content: msg.Content})
		}

		actor := resolveActor(c)
		turn := resolveChatTurn(c.Request.Context(), cfg, deps, actor)
		model := turn.model

		// One context carries both the turn language (for tools) and the
		// configured TTS language code (for spoken audio).
		baseCtx := lingo.WithLang(lingo.WithSpeechLanguage(c.Request.Context(), cfg.TTSLanguage), lang)

		replyCtx, cancelReply := context.WithTimeout(baseCtx, ChatTimeout)
		defer cancelReply()

		modelStart := time.Now()
		var toolResults []tools.ToolResult
		var reply string
		var usage gemini.Usage
		var err error
		usedTools := false
		if turn.provider != nil {
			var specs []llm.ToolSpec
			if deps.Tools != nil {
				specs = deps.Tools.ToolSpecs(actor)
			}
			usedTools = true
			reply, toolResults, usage, err = runToolChat(replyCtx, turn.provider, model, messages, specs, deps.Tools, actor, deps.Telemetry)
			// A model that vanished from the plan between catalog refresh and the
			// call is recoverable: refresh the catalog, re-resolve and retry once.
			if err != nil && retryableModelError(err) && deps.ProviderSettings != nil {
				if refreshErr := deps.ProviderSettings.RefreshCatalog(replyCtx); refreshErr == nil {
					if retryTurn := resolveChatTurn(replyCtx, cfg, deps, actor); retryTurn.provider != nil && retryTurn.model != model {
						model = retryTurn.model
						turn = retryTurn
						if deps.Tools != nil {
							specs = deps.Tools.ToolSpecs(actor)
						}
						reply, toolResults, usage, err = runToolChat(replyCtx, turn.provider, model, messages, specs, deps.Tools, actor, deps.Telemetry)
					}
				}
			}
		}
		if !usedTools {
			if caller, ok := client.(gemini.FunctionCaller); ok && deps.Tools != nil {
				specs := deps.Tools.ToolSpecs(actor)
				if len(specs) > 0 {
					usedTools = true
					reply, toolResults, usage, err = runToolChat(replyCtx, llm.NewGeminiProvider(caller, model), model, messages, specs, deps.Tools, actor, deps.Telemetry)
				}
			}
		}
		if !usedTools {
			if usageClient, ok := client.(gemini.UsageChatClient); ok {
				var result gemini.ReplyResult
				result, err = usageClient.GenerateReplyWithUsage(replyCtx, model, messages)
				reply, usage = result.Text, result.Usage
			} else {
				reply, err = client.GenerateReply(replyCtx, model, messages)
			}
		}
		modelLatency := time.Since(modelStart)
		if err != nil {
			if errors.Is(err, gemini.ErrMissingAPIKey) {
				log.Printf("chat api key missing requestId=%s model=%s", requestID, model)
				recordChatEvent(deps.Telemetry, actor, model, usage, modelLatency, "api_key_missing")
				writeChatError(c, requestID, http.StatusServiceUnavailable, "api_key_missing",
					lingo.T(lang, "O backend de IA da Flo ainda não está configurado. Pede ao responsável da casa para adicionar a chave da API Gemini.",
						"Flo's AI backend is not configured yet. Please ask the household operator to add the Gemini API key."))
				return
			}
			code, msg := classifyChatError(turn.provider, err)
			log.Printf("chat upstream error requestId=%s model=%s provider=%s code=%s: %s", requestID, model, turn.providerName(), code, redactSecrets(err.Error(), cfg))
			recordChatEvent(deps.Telemetry, actor, model, usage, modelLatency, code)
			status := http.StatusBadGateway
			switch code {
			case gemini.CodeTimeout:
				status = http.StatusGatewayTimeout
			case "rate_limited", "quota_exceeded":
				status = http.StatusTooManyRequests
			case "model_unavailable":
				status = http.StatusServiceUnavailable
			}
			// The household hears a short sentence in the turn language, never
			// the operator diagnostic naming env vars and models: that stays in
			// the server log above with the request id. Codes never change;
			// English turns keep the classified English message.
			writeChatError(c, requestID, status, code, lingo.T(lang, upstreamSpokenPT, msg))
			return
		}
		withAudio := payload.AudioRequested()
		streaming := AcceptsNDJSON(c.GetHeader("Accept"))

		// Persist before any body is written: a streamed reply cannot be taken
		// back, so the conversation_gone path must still be able to answer 409.
		if conversations != nil && actor.UserID != "" && actor.Allows(true) {
			userTurn := ""
			for i := len(messages) - 1; i >= 0; i-- {
				if messages[i].Role == "user" {
					userTurn = messages[i].Content
					break
				}
			}
			if userTurn != "" {
				if err := conversations.RecordTurn(c.Request.Context(), actor.UserID, userTurn, reply); err != nil {
					if errors.Is(err, store.ErrConversationGone) {
						log.Printf("chat history gone requestId=%s: %s", requestID, redactSecrets(err.Error(), cfg))
						writeChatRetryableError(c, requestID, http.StatusConflict, "conversation_gone",
							lingo.T(lang, "Essa conversa expirou antes de eu a conseguir guardar. Tenta outra vez.",
								"That conversation expired before I could save it. Please try again."))
						return
					}
					log.Printf("chat history persist warning requestId=%s: %s", requestID, redactSecrets(err.Error(), cfg))
				}
			}
		}

		if streaming {
			// The model turn is done. Write the text now and let speech follow on
			// the same connection: the reader should never wait on TTS to see
			// what Flo said.
			writeChatStreamHeaders(c)
			if err := writeChatStreamFrame(c.Writer, ChatStreamFrame{
				Type:        "reply",
				Reply:       reply,
				RequestID:   requestID,
				Model:       model,
				ToolResults: toolResults,
			}); err != nil {
				log.Printf("chat stream write failed requestId=%s: %s", requestID, redactSecrets(err.Error(), cfg))
				return
			}
			if withAudio && cfg.TTSEnabled {
				if audioWavBase64 := synthesizeReplyWAV(baseCtx, client, cfg, requestID, reply, resolveFunctionModel(baseCtx, deps, provider.FunctionTTS, cfg.TTSModel)); audioWavBase64 != "" {
					if err := writeChatStreamFrame(c.Writer, ChatStreamFrame{
						Type:           "audio",
						AudioWavBase64: audioWavBase64,
					}); err != nil {
						log.Printf("chat stream write failed requestId=%s: %s", requestID, redactSecrets(err.Error(), cfg))
						return
					}
				}
			}
			if err := writeChatStreamFrame(c.Writer, ChatStreamFrame{Type: "done"}); err != nil {
				log.Printf("chat stream write failed requestId=%s: %s", requestID, redactSecrets(err.Error(), cfg))
				return
			}
			// The body is complete, so recording now can never delay the reply.
			recordChatEvent(deps.Telemetry, actor, model, usage, modelLatency, "")
			return
		}

		audioWavBase64 := ""
		if withAudio && cfg.TTSEnabled {
			ttsCtx, cancelTTS := context.WithTimeout(baseCtx, TTSTimeout)
			model := resolveFunctionModel(ttsCtx, deps, provider.FunctionTTS, cfg.TTSModel)
			wav, ttsErr := client.SynthesizeWAV(ttsCtx, model, cfg.TTSVoice, reply)
			cancelTTS()
			if ttsErr != nil {
				// TTS degradation: a failed voice rendering must not fail the
				// text reply, so the turn returns 200 with no audio.
				log.Printf("chat tts warning requestId=%s model=%s: %s", requestID, model, redactSecrets(ttsErr.Error(), cfg))
			} else if len(wav) > 0 {
				audioWavBase64 = base64.StdEncoding.EncodeToString(wav)
			}
		}

		response := ChatResponse{
			Reply:          reply,
			AudioWavBase64: audioWavBase64,
			RequestID:      requestID,
			Model:          model,
			ToolResults:    toolResults,
		}
		// The body is complete, so recording now can never delay the reply.
		recordChatEvent(deps.Telemetry, actor, model, usage, modelLatency, "")
		c.JSON(http.StatusOK, response)
	}
}

// AcceptsNDJSON reports whether the client asked for a streamed chat body.
// Anything else keeps the single-JSON contract, so older clients are unaffected.
func AcceptsNDJSON(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(part)), "application/x-ndjson") {
			return true
		}
	}
	return false
}

func writeChatStreamHeaders(c *gin.Context) {
	c.Header("Content-Type", "application/x-ndjson")
	c.Header("Cache-Control", "no-store")
	// Proxies must not buffer frames: buffering would restore the very wait
	// this streaming exists to remove.
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
}

func writeChatStreamFrame(w http.ResponseWriter, frame ChatStreamFrame) error {
	encoded, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if _, err := w.Write(append(encoded, '\n')); err != nil {
		return err
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

// synthesizeReplyWAV renders the spoken form of a reply. A TTS failure is a
// warning, not a failed turn: the text already reached the reader.
func synthesizeReplyWAV(ctx context.Context, client gemini.ChatClient, cfg config.Config, requestID, reply, ttsModel string) string {
	ttsCtx, cancelTTS := context.WithTimeout(ctx, TTSTimeout)
	defer cancelTTS()
	wav, err := client.SynthesizeWAV(ttsCtx, ttsModel, cfg.TTSVoice, reply)
	if err != nil {
		log.Printf("chat tts warning requestId=%s model=%s: %s", requestID, ttsModel, redactSecrets(err.Error(), cfg))
		return ""
	}
	if len(wav) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(wav)
}

// lastUserText returns the most recent user-authored content in the payload.
// It seeds the turn language for errors raised before the messages are
// normalized into gemini.Message values.
func lastUserText(msgs []ChatMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(msgs[i].Role), "user") {
			return msgs[i].Content
		}
	}
	return ""
}

func writeChatError(c *gin.Context, requestID string, status int, code, spoken string) {
	c.JSON(status, chatErrorResponse{Error: chatErrorBody{
		Code:      code,
		Message:   spoken,
		RequestID: requestID,
		Spoken:    spoken,
	}})
}

func writeChatRetryableError(c *gin.Context, requestID string, status int, code, spoken string) {
	c.JSON(status, chatErrorResponse{Error: chatErrorBody{
		Code:      code,
		Message:   spoken,
		RequestID: requestID,
		Spoken:    spoken,
		Retryable: true,
	}})
}

// redactSecrets removes configured secret values from text before it reaches logs.
func redactSecrets(text string, cfg config.Config) string {
	if len(cfg.DataKey) > 0 {
		text = strings.ReplaceAll(text, base64.StdEncoding.EncodeToString(cfg.DataKey), "[REDACTED]")
	}
	if cfg.GeminiAPIKey != "" {
		text = strings.ReplaceAll(text, cfg.GeminiAPIKey, "[REDACTED]")
	}
	if cfg.OpenCodeAPIKey != "" {
		text = strings.ReplaceAll(text, cfg.OpenCodeAPIKey, "[REDACTED]")
	}
	return text
}

// chatTurn is the provider + model pair resolved for one request. provider is
// nil when the turn runs on the Gemini client (the pre-Phase-13 path).
type chatTurn struct {
	provider llm.Provider
	model    string
}

func (t chatTurn) providerName() string {
	if t.provider == nil {
		return "gemini"
	}
	return t.provider.Name()
}

// resolveFunctionModel returns the operator's choice for a Gemini-only
// function, falling back to the environment default when nothing is stored or
// the settings service is absent.
func resolveFunctionModel(ctx context.Context, deps RouterDeps, function, fallback string) string {
	if deps.ProviderSettings == nil {
		return fallback
	}
	if model := deps.ProviderSettings.FunctionModel(ctx, function); model != "" {
		return model
	}
	return fallback
}

// resolveChatTurn picks the provider and model for the actor. Any settings
// failure degrades to the configured Gemini model instead of failing the turn:
// a broken settings row must never make Flo mute.
func resolveChatTurn(ctx context.Context, cfg config.Config, deps RouterDeps, actor auth.AuthSession) chatTurn {
	model := cfg.ChatModel
	if actor.Role == auth.RoleGuest {
		model = cfg.GuestModel
	}
	if deps.ProviderSettings == nil {
		return chatTurn{model: model}
	}
	role := provider.RoleChat
	if actor.Role == auth.RoleGuest {
		role = provider.RoleGuest
	}
	selection, err := deps.ProviderSettings.Resolve(ctx, role)
	if err != nil {
		log.Printf("chat provider resolve warning: %v", err)
		return chatTurn{model: model}
	}
	if selection.Provider != "opencode" {
		return chatTurn{model: selection.Model}
	}
	key, err := deps.ProviderSettings.Key(ctx)
	if err != nil || key == "" {
		if err != nil {
			log.Printf("chat provider key warning: %v", err)
		}
		return chatTurn{model: selection.Model}
	}
	sessionID := "flo-" + strings.TrimSpace(actor.UserID)
	if strings.TrimSpace(actor.UserID) == "" {
		sessionID = "flo-local"
	}
	settings := deps.ProviderSettings
	client := opencode.New(opencode.Config{
		BaseURL: cfg.OpenCodeBaseURL,
		APIKey:  key,
	})
	turn := chatTurn{
		model: selection.Model,
		provider: llm.NewOpenCodeProvider(client, sessionID, selection.Model, func(model string, allowance, listCost float64) {
			if err := settings.RecordTurn(context.Background(), model, allowance, listCost); err != nil {
				log.Printf("chat usage record warning model=%s: %v", model, err)
			}
		}),
	}
	return turn
}

// classifyChatError maps a provider failure to the code and household-facing
// sentence /api/chat returns. Provider diagnostics stay in the log line.
func classifyChatError(turnProvider llm.Provider, err error) (string, string) {
	if turnProvider != nil && turnProvider.Name() == "opencode" {
		code, _ := opencode.ClassifyError(err)
		return code, upstreamSpokenPT
	}
	return gemini.ClassifyUpstreamError(err)
}

// retryableModelError reports whether a failed turn is worth one retry after a
// catalog refresh: only a model the plan no longer includes.
func retryableModelError(err error) bool {
	code, _ := opencode.ClassifyError(err)
	return code == "model_unavailable"
}
