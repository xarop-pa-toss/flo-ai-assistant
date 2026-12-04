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
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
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
	// MusicLibrary is the scanned local audio library. It is injected by
	// cmd/flo; a nil library makes track requests 404 and music.play fall back
	// to streams.
	MusicLibrary *music.Library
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
		model := cfg.ChatModel
		if actor.Role == auth.RoleGuest {
			model = cfg.GuestModel
		}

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
		if deps.Tools != nil {
			if caller, ok := client.(gemini.FunctionCaller); ok {
				decls := deps.Tools.Declarations(actor)
				if len(decls) > 0 {
					usedTools = true
					reply, toolResults, usage, err = runToolChat(replyCtx, caller, model, messages, decls, deps.Tools, actor, deps.Telemetry)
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
			code, msg := gemini.ClassifyUpstreamError(err)
			log.Printf("chat upstream error requestId=%s model=%s code=%s: %s", requestID, model, code, redactSecrets(err.Error(), cfg))
			recordChatEvent(deps.Telemetry, actor, model, usage, modelLatency, code)
			status := http.StatusBadGateway
			if code == gemini.CodeTimeout {
				status = http.StatusGatewayTimeout
			}
			// The household hears a short sentence in the turn language, never
			// the operator diagnostic naming env vars and models: that stays in
			// the server log above with the request id. Codes never change;
			// English turns keep the classified English message.
			writeChatError(c, requestID, status, code, lingo.T(lang, upstreamSpokenPT, msg))
			return
		}
		withAudio := payload.AudioRequested()

		audioWavBase64 := ""
		if withAudio && cfg.TTSEnabled {
			ttsCtx, cancelTTS := context.WithTimeout(baseCtx, TTSTimeout)
			wav, ttsErr := client.SynthesizeWAV(ttsCtx, cfg.TTSModel, cfg.TTSVoice, reply)
			cancelTTS()
			if ttsErr != nil {
				// TTS degradation: a failed voice rendering must not fail the
				// text reply, so the turn returns 200 with no audio.
				log.Printf("chat tts warning requestId=%s model=%s: %s", requestID, cfg.TTSModel, redactSecrets(ttsErr.Error(), cfg))
			} else if len(wav) > 0 {
				audioWavBase64 = base64.StdEncoding.EncodeToString(wav)
			}
		}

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
	return text
}
