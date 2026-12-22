package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/llm"
	"google.golang.org/genai"
)

// Spec is the registry-visible contract for one tool. Schema is a JSON Schema
// object (for example {"type":"object","required":["title"],...}). ConfirmPrompt
// is optional; destructive tools use it to name exactly what will change.
// NeedsConfirmation, when set, lets a tool decide from its concrete input
// whether this invocation is destructive (for example a large volume jump) and
// return a prompt naming the change.
type Spec struct {
	Name         string
	Description  string
	Destructive  bool
	GuestAllowed bool
	// OwnerOnly hides the tool from every role except the owner. It is for
	// tools whose backing account belongs to the owner alone, such as a
	// household music server the owner linked.
	OwnerOnly bool
	// TypedOnly keeps a harmless tool out of voice sessions. Voice has no
	// surface for the result the caller must see, or the tool writes state
	// the operator should read before trusting (playlist writes).
	TypedOnly         bool
	Schema            map[string]any
	ConfirmPrompt     func(context.Context, json.RawMessage) string
	NeedsConfirmation func(ctx context.Context, raw json.RawMessage, actor auth.AuthSession) (bool, string)
	// ValidateInput runs after JSON-schema validation and before a
	// confirmation sheet is shown. A non-nil error rejects the call as
	// bad_input, so an invalid draft never asks the operator to approve it.
	ValidateInput func(ctx context.Context, raw json.RawMessage, actor auth.AuthSession) *ToolError
}

type registeredTool struct {
	spec   Spec
	invoke func(ctx context.Context, raw json.RawMessage, actor auth.AuthSession) (ToolResult, error)
}

// Registry holds the tools an actor may invoke. It is safe for concurrent use.
type Registry struct {
	mu      sync.RWMutex
	tools   map[string]registeredTool
	manager *Manager
}

// RegistryOption configures a Registry.
type RegistryOption func(*Registry)

// WithConfirmationManager wires the confirmation manager used by destructive
// tools. A nil manager is ignored.
func WithConfirmationManager(m *Manager) RegistryOption {
	return func(r *Registry) {
		if m != nil {
			r.manager = m
		}
	}
}

// NewRegistry returns an empty registry with an in-memory confirmation manager.
func NewRegistry(opts ...RegistryOption) *Registry {
	r := &Registry{
		tools:   make(map[string]registeredTool),
		manager: NewManager(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// Manager returns the registry's confirmation manager.
func (r *Registry) Manager() *Manager {
	if r == nil {
		return nil
	}
	return r.manager
}

// Register adds a tool and its declared contract to the registry. It replaces
// any existing registration with the same name.
func Register[I any](r *Registry, t Tool[I], spec Spec) {
	if r == nil || t == nil {
		return
	}
	if strings.TrimSpace(spec.Name) == "" {
		spec.Name = t.Name()
	}
	toolName := spec.Name
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[toolName] = registeredTool{
		spec: spec,
		invoke: func(ctx context.Context, raw json.RawMessage, actor auth.AuthSession) (ToolResult, error) {
			var in I
			if len(raw) == 0 {
				raw = json.RawMessage("{}")
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return ToolResult{
					Tool:   toolName,
					Spoken: "I couldn't understand the details for that.",
					Detail: json.RawMessage("{}"),
					Error: &ToolError{
						Code:    "bad_input",
						Message: "invalid input for " + toolName + ": " + err.Error(),
					},
				}, nil
			}
			return t.Run(ctx, in, actor)
		},
	}
}

// Declarations returns Gemini function declarations for tools the actor may
// use. Guest-denied tools are omitted for guests and unknown roles get none.
func (r *Registry) Declarations(actor auth.AuthSession) []*genai.FunctionDeclaration {
	return r.declarations(actor, false)
}

// LiveDeclarations returns the declarations a voice session may carry. Voice
// has no approval surface, so anything that can require confirmation is left
// out rather than silently executed: destructive tools and tools whose
// destructiveness depends on their input stay typed-only.
func (r *Registry) LiveDeclarations(actor auth.AuthSession) []*genai.FunctionDeclaration {
	return r.declarations(actor, true)
}

// liveUnsafeTools never reach a voice session even though they are harmless:
// their result is something the caller has to see, and a voice socket has no
// surface to show it on.
var liveUnsafeTools = map[string]string{
	"images.generate": "the generated image has no surface on a voice socket",
}

func (r *Registry) declarations(actor auth.AuthSession, liveSafe bool) []*genai.FunctionDeclaration {
	if r == nil || !knownRole(actor.Role) {
		return nil
	}
	r.mu.RLock()
	specs := make([]Spec, 0, len(r.tools))
	for _, tool := range r.tools {
		specs = append(specs, tool.spec)
	}
	r.mu.RUnlock()

	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	decls := make([]*genai.FunctionDeclaration, 0, len(specs))
	for _, spec := range specs {
		if !allowsSpec(spec, actor) {
			continue
		}
		if liveSafe {
			if _, hidden := liveUnsafeTools[spec.Name]; hidden {
				continue
			}
			if spec.Destructive || spec.TypedOnly || spec.NeedsConfirmation != nil {
				continue
			}
		}
		decls = append(decls, &genai.FunctionDeclaration{
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  schemaToGenai(spec.Schema),
		})
	}
	return decls
}

// ToolSpecs returns the provider-neutral declarations for tools the actor may
// use: the same role filtering and the same JSON Schema as Declarations, for
// the text tool loop instead of the Live/Gemini path.
func (r *Registry) ToolSpecs(actor auth.AuthSession) []llm.ToolSpec {
	if r == nil || !knownRole(actor.Role) {
		return nil
	}
	r.mu.RLock()
	specs := make([]Spec, 0, len(r.tools))
	for _, tool := range r.tools {
		specs = append(specs, tool.spec)
	}
	r.mu.RUnlock()

	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	out := make([]llm.ToolSpec, 0, len(specs))
	for _, spec := range specs {
		if !allowsSpec(spec, actor) {
			continue
		}
		parameters := json.RawMessage("{}")
		if len(spec.Schema) > 0 {
			if encoded, err := json.Marshal(spec.Schema); err == nil {
				parameters = encoded
			}
		}
		out = append(out, llm.ToolSpec{
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  parameters,
		})
	}
	return out
}

// Invoke validates and runs a tool. Tool-level failures are returned as
// ToolResult values with a typed Error and a request id; the error return is
// reserved for transport or internal execution problems.
func (r *Registry) Invoke(ctx context.Context, name string, raw json.RawMessage, actor auth.AuthSession) (ToolResult, error) {
	requestID := newRequestID()
	lang := lingo.FromContext(ctx)
	if r == nil {
		return errorResult(requestID, name, "unknown_tool", "unknown tool: "+name,
			lingo.T(lang, "Ainda não sei fazer isso.", "I don't know how to do that yet.")), nil
	}

	r.mu.RLock()
	tool, ok := r.tools[name]
	r.mu.RUnlock()
	if !ok {
		return errorResult(requestID, name, "unknown_tool", "unknown tool: "+name,
			lingo.T(lang, "Ainda não sei fazer isso.", "I don't know how to do that yet.")), nil
	}
	if actor.Role == auth.RoleGuest && (!tool.spec.GuestAllowed || tool.spec.Destructive) {
		return errorResult(requestID, name, "guest_tool_denied", "guest is not allowed to use "+name,
			lingo.T(lang, "Isso só está disponível para os membros da casa.", "That is only available to household members.")), nil
	}
	if !allowsSpec(tool.spec, actor) {
		return errorResult(requestID, name, "unauthorized", "actor role is not allowed to use "+name,
			lingo.T(lang, "Isso não está disponível nesta sessão.", "That is not available for this session.")), nil
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	if err := validateSchema(tool.spec.Schema, raw); err != nil {
		return errorResult(requestID, name, "bad_input", err.Error(),
			lingo.T(lang, "Não consegui perceber os detalhes disso.", "I couldn't understand the details for that.")), nil
	}
	if err := validateJSONObject(raw); err != nil {
		return errorResult(requestID, name, "bad_input", err.Error(),
			lingo.T(lang, "Não consegui perceber os detalhes disso.", "I couldn't understand the details for that.")), nil
	}
	if tool.spec.ValidateInput != nil {
		if problem := tool.spec.ValidateInput(ctx, raw, actor); problem != nil {
			code := problem.Code
			if code == "" {
				code = "bad_input"
			}
			message := problem.Message
			if message == "" {
				message = "invalid input for " + name
			}
			return errorResult(requestID, name, code, message,
				lingo.T(lang, "Não consegui perceber os detalhes disso.", "I couldn't understand the details for that.")), nil
		}
	}

	needsConfirmation := tool.spec.Destructive
	dynamicPrompt := ""
	if tool.spec.NeedsConfirmation != nil {
		confirm, prompt := tool.spec.NeedsConfirmation(ctx, raw, actor)
		if confirm {
			needsConfirmation = true
			dynamicPrompt = strings.TrimSpace(prompt)
		}
	}
	if needsConfirmation {
		if r.manager == nil {
			return errorResult(requestID, name, "confirmation_unavailable", "confirmation manager unavailable",
				lingo.T(lang, "Não consigo confirmar isso agora.", "I can't confirm that right now.")), nil
		}
		prompt := dynamicPrompt
		if prompt == "" && tool.spec.ConfirmPrompt != nil {
			prompt = strings.TrimSpace(tool.spec.ConfirmPrompt(ctx, raw))
		}
		if prompt == "" {
			prompt = genericConfirmPrompt(lang, name)
		}
		call := PendingCall{
			RequestID:     requestID,
			Tool:          name,
			Prompt:        prompt,
			ActorUserID:   confirmationActorID(actor),
			ActorDeviceID: actor.DeviceID,
			Input:         append(json.RawMessage(nil), raw...),
			Lang:          lang,
			run: func(ctx context.Context, actor auth.AuthSession) (ToolResult, error) {
				return r.execute(ctx, tool, requestID, raw, actor)
			},
		}
		if !r.manager.Add(call) {
			return errorResult(requestID, name, "confirmation_unavailable", "confirmation store is full",
				lingo.T(lang, "Não consigo confirmar isso agora.", "I can't confirm that right now.")), nil
		}
		return ToolResult{
			RequestID: requestID,
			Tool:      name,
			Spoken:    prompt,
			Detail:    json.RawMessage("{}"),
			Confirmation: &Confirmation{
				RequestID: requestID,
				Prompt:    prompt,
				Tool:      name,
			},
		}, nil
	}

	return r.execute(ctx, tool, requestID, raw, actor)
}

func (r *Registry) execute(ctx context.Context, tool registeredTool, requestID string, raw json.RawMessage, actor auth.AuthSession) (result ToolResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = errorResult(requestID, tool.spec.Name, "internal_error", "tool panicked",
				lingo.T(lingo.FromContext(ctx), "Algo correu mal enquanto fazia isso.", "Something went wrong while I was doing that."))
			err = nil
		}
	}()
	result, err = tool.invoke(ctx, raw, actor)
	if err != nil {
		return ToolResult{}, err
	}
	finalizeResult(&result, requestID, tool.spec.Name)
	return result, nil
}

func finalizeResult(result *ToolResult, requestID, name string) {
	if result.RequestID == "" {
		result.RequestID = requestID
	}
	if result.Tool == "" {
		result.Tool = name
	}
	if result.Detail == nil {
		result.Detail = json.RawMessage("{}")
	}
	if result.Error != nil && strings.TrimSpace(result.Spoken) == "" {
		result.Spoken = "Something went wrong while I was doing that."
	}
	if result.Confirmation != nil {
		if result.Confirmation.RequestID == "" {
			result.Confirmation.RequestID = result.RequestID
		}
		if result.Confirmation.Tool == "" {
			result.Confirmation.Tool = result.Tool
		}
	}
}

func errorResult(requestID, name, code, message, spoken string) ToolResult {
	return ToolResult{
		RequestID: requestID,
		Tool:      name,
		Spoken:    spoken,
		Detail:    json.RawMessage("{}"),
		Error:     &ToolError{Code: code, Message: message},
	}
}

// knownRole reports whether the role is one Flo issues. An empty or arbitrary
// role string must never inherit member capabilities.
func knownRole(role string) bool {
	return role == auth.RoleOwner || role == auth.RoleWife || role == auth.RoleGuest
}

// destructiveAllowed gates destructive tools through the session contract:
// private/destructive capabilities require Allows(true). Sessions constructed
// in-process without a lifetime (ExpiresAt zero) are trusted only for
// non-private capabilities, so every store-issued session still expires.
func destructiveAllowed(actor auth.AuthSession) bool {
	if actor.Allows(true) {
		return true
	}
	return actor.ExpiresAt.IsZero() && actor.Allows(false)
}

// allowsSpec applies the role and guest rules for one tool spec.
func allowsSpec(spec Spec, actor auth.AuthSession) bool {
	if spec.OwnerOnly && actor.Role != auth.RoleOwner {
		return false
	}
	switch actor.Role {
	case auth.RoleOwner, auth.RoleWife:
		if spec.Destructive && !destructiveAllowed(actor) {
			return false
		}
		return true
	case auth.RoleGuest:
		return spec.GuestAllowed && !spec.Destructive
	default:
		return false
	}
}

func validateJSONObject(raw json.RawMessage) error {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return fmt.Errorf("input must be valid JSON: %w", err)
	}
	if _, ok := decoded.(map[string]any); !ok {
		return fmt.Errorf("input must be a JSON object")
	}
	return nil
}

var fallbackRequestCounter uint64

func newRequestID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "req_" + hex.EncodeToString(buf[:])
	}
	n := atomic.AddUint64(&fallbackRequestCounter, 1)
	return fmt.Sprintf("req_%016x", n)
}

// toolLabel is the human-facing name of a tool in one language. The wire id
// stays in the structured payload, audit record, and telemetry; only this label
// is spoken or shown in the generic confirmation prose.
type toolLabel struct{ pt, en string }

// toolLabels names the registered tools for the generic confirmation prompt.
// A tool with a custom ConfirmPrompt or NeedsConfirmation prompt never reaches
// it, so the entries cover the default and give an unknown tool a safe phrase.
var toolLabels = map[string]toolLabel{
	"todo.add":        {"um item da lista", "a to-do item"},
	"todo.list":       {"a tua lista", "your list"},
	"todo.complete":   {"um item da lista", "a to-do item"},
	"todo.delete":     {"um item da lista", "a to-do item"},
	"calendar.add":    {"o teu calendário", "your calendar"},
	"calendar.list":   {"o teu calendário", "your calendar"},
	"calendar.delete": {"um evento do calendário", "a calendar event"},
	"music.play":      {"a música", "the music"},
	"music.queue":     {"a fila de música", "the music queue"},
	"music.stop":      {"a música", "the music"},
	"search.web":      {"a pesquisa web", "a web search"},
	"maps.search":     {"a pesquisa de mapas", "a maps search"},
	"images.generate": {"a geração de imagens", "an image"},
}

// genericConfirmPrompt renders the fallback confirmation for a tool that did
// not supply one. It names the action in human terms instead of interpolating
// the wire id ("Queres que eu use search.web?" reads like a debug message).
func genericConfirmPrompt(lang lingo.Lang, name string) string {
	label, ok := toolLabels[name]
	if !ok {
		label = toolLabel{pt: "isso", en: "that"}
	}
	return lingo.T(lang, "Queres que eu use "+label.pt+"?", "Go ahead with "+label.en+"?")
}
