package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// pendingAuthTTL bounds how long a consent URL stays valid. Ten minutes is the
// design contract: one browser tab, one attempt.
const pendingAuthTTL = 10 * time.Minute

// ErrUnknownState means the callback did not match a live consent attempt:
// expired, already used, or forged.
var ErrUnknownState = errors.New("mcp: unknown or expired oauth state")

type pendingAuth struct {
	server      string
	userID      string
	verifier    string
	redirectURI string
	expires     time.Time
}

// BeginConnect discovers the server, registers Flo once, and returns the
// consent URL with PKCE. The state and verifier never leave this manager.
func (m *Manager) BeginConnect(ctx context.Context, server, userID, redirectURI string) (string, error) {
	if m == nil || m.Store == nil {
		return "", fmt.Errorf("mcp: connect is unavailable")
	}
	serverURL, ok := m.ServerURL(server)
	if !ok {
		return "", fmt.Errorf("mcp: server %q is not configured", server)
	}
	redirectURI = strings.TrimSpace(redirectURI)
	if redirectURI == "" {
		return "", fmt.Errorf("mcp: redirect uri is required")
	}
	meta, err := Discover(ctx, m.HTTP, serverURL)
	if err != nil {
		return "", err
	}
	clientID, err := m.clientID(ctx, server, meta, redirectURI)
	if err != nil {
		return "", err
	}
	verifier, err := NewVerifier()
	if err != nil {
		return "", err
	}
	state, err := NewVerifier()
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.pending == nil {
		m.pending = make(map[string]pendingAuth)
	}
	now := m.now()
	for key, pending := range m.pending {
		if now.After(pending.expires) {
			delete(m.pending, key)
		}
	}
	m.pending[state] = pendingAuth{
		server:      server,
		userID:      userID,
		verifier:    verifier,
		redirectURI: redirectURI,
		expires:     now.Add(pendingAuthTTL),
	}
	m.mu.Unlock()

	url, err := AuthorizeURL(meta, clientID, redirectURI, state, verifier, meta.Resource)
	if err != nil {
		return "", err
	}
	// Discovery metadata is not persisted: the grant stores what the refresh
	// path needs, and a reconnect re-reads the document.
	if meta.TokenEndpoint == "" {
		return "", fmt.Errorf("mcp: authorization server has no token endpoint")
	}
	return url, nil
}

func (m *Manager) clientID(ctx context.Context, server string, meta Metadata, redirectURI string) (string, error) {
	if cached, err := m.Store.MCPClient(ctx, server); err == nil && cached.RedirectURI == redirectURI && cached.ClientID != "" {
		return cached.ClientID, nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if meta.RegistrationEndpoint == "" {
		return "", fmt.Errorf("mcp: server offers no dynamic registration")
	}
	clientID, err := Register(ctx, m.HTTP, meta.RegistrationEndpoint, redirectURI)
	if err != nil {
		return "", err
	}
	if err := m.Store.SaveMCPClient(ctx, store.MCPClient{
		Server:      server,
		ClientID:    clientID,
		RedirectURI: redirectURI,
	}); err != nil {
		return "", err
	}
	return clientID, nil
}

// CompleteConnect validates the callback state, exchanges the code with the
// resource indicator, and stores one encrypted grant. The state is single use
// even when the exchange fails.
func (m *Manager) CompleteConnect(ctx context.Context, state, code string) (string, string, error) {
	if m == nil || m.Store == nil {
		return "", "", fmt.Errorf("mcp: connect is unavailable")
	}
	state = strings.TrimSpace(state)
	m.mu.Lock()
	pending, ok := m.pending[state]
	delete(m.pending, state)
	m.mu.Unlock()
	if !ok || m.now().After(pending.expires) {
		return "", "", ErrUnknownState
	}
	if strings.TrimSpace(code) == "" {
		return "", "", fmt.Errorf("mcp: callback has no code")
	}
	meta, err := Discover(ctx, m.HTTP, m.Servers[pending.server])
	if err != nil {
		return "", "", err
	}
	client, err := m.Store.MCPClient(ctx, pending.server)
	if err != nil {
		return "", "", err
	}
	token, err := Exchange(ctx, m.HTTP, meta, client.ClientID, code, pending.verifier, pending.redirectURI, meta.Resource)
	if err != nil {
		return "", "", err
	}
	if err := m.StoreGrant(ctx, pending.server, pending.userID, client.ClientID, pending.redirectURI,
		token.Scope, meta.Resource, meta.TokenEndpoint, token); err != nil {
		return "", "", err
	}
	return pending.server, pending.userID, nil
}

// GrantInfo is the token-free view a settings drawer can show.
type GrantInfo struct {
	Server    string    `json:"server"`
	Scope     string    `json:"scope"`
	ExpiresAt time.Time `json:"expiresAt"`
	NeedsAuth bool      `json:"needsAuth"`
	Connected bool      `json:"connected"`
}

// Status returns the actor's grant status without touching any token.
func (m *Manager) Status(ctx context.Context, server, userID string) (GrantInfo, error) {
	if m == nil || m.Store == nil {
		return GrantInfo{Server: server}, nil
	}
	grant, err := m.Store.MCPGrant(ctx, server, userID)
	if errors.Is(err, store.ErrNotFound) {
		return GrantInfo{Server: server}, nil
	}
	if err != nil {
		return GrantInfo{}, err
	}
	return GrantInfo{
		Server:    grant.Server,
		Scope:     grant.Scope,
		ExpiresAt: grant.ExpiresAt,
		NeedsAuth: grant.NeedsAuth,
		Connected: !grant.NeedsAuth,
	}, nil
}

// RedirectURI derives the callback from the request the browser actually made.
// Caddy terminates TLS, so X-Forwarded-Proto decides https; Host keeps the
// public name (flo.home) instead of the container address.
func RedirectURI(r *http.Request, override string) string {
	if value := strings.TrimSpace(override); value != "" {
		return value
	}
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	host := r.Host
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); forwarded != "" {
		host = forwarded
	}
	return scheme + "://" + host + "/api/mcp/oauth/callback"
}
