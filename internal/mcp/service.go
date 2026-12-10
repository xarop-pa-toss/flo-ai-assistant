package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

const (
	// pendingTTL bounds a consent flight. The operator who starts a link is at
	// the browser; a stale tab must not complete a grant much later.
	pendingTTL = 10 * time.Minute
	// refreshWindow refreshes the access token before it expires, so a tool
	// call never races the one-hour boundary.
	refreshWindow = 60 * time.Second
	// ReconnectRequired is the persisted reason a grant needs a fresh consent.
	ReconnectRequired = "reconnect_required"
)

// Status is the link state the settings card renders. It never carries a token.
type Status struct {
	Configured bool       `json:"configured"`
	Connected  bool       `json:"connected"`
	ServerURL  string     `json:"serverUrl,omitempty"`
	Scope      string     `json:"scope,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
	NeedsAuth  bool       `json:"needsAuth,omitempty"`
}

// Service owns one remote MCP endpoint: discovery, linking, token rotation and
// tool calls. A zero Service with no endpoint reports Configured false and
// every call returns ErrDisabled.
type Service struct {
	Endpoint string
	Store    *store.Store
	Vault    *Vault
	HTTP     *http.Client
	// Now is the service clock. Nil means time.Now.
	Now func() time.Time

	mu        sync.Mutex
	userLocks map[string]*sync.Mutex
	version   string
}

// NewService builds the service for endpoint. An empty endpoint yields a
// disabled service; a configured one requires the store and the data key.
func NewService(endpoint string, st *store.Store, dataKey []byte) (*Service, error) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	svc := &Service{Endpoint: endpoint, Store: st}
	if endpoint == "" {
		return svc, nil
	}
	if st == nil {
		return nil, errors.New("mcp: a configured server needs the store")
	}
	vault, err := NewVault(dataKey)
	if err != nil {
		return nil, err
	}
	svc.Vault = vault
	return svc, nil
}

// Enabled reports whether a server is configured and usable.
func (s *Service) Enabled() bool {
	return s != nil && s.Endpoint != "" && s.Store != nil && s.Vault != nil
}

// Status reports the link state for userID.
func (s *Service) Status(ctx context.Context, userID string) (Status, error) {
	if s == nil || s.Endpoint == "" {
		return Status{Configured: false}, nil
	}
	if s.Store == nil {
		return Status{Configured: true}, ErrDisabled
	}
	grant, err := s.Store.MCPGrant(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return Status{Configured: true, ServerURL: s.Endpoint}, nil
	}
	if err != nil {
		return Status{}, err
	}
	expiry := grant.TokenExpiry
	return Status{
		Configured: true,
		Connected:  true,
		ServerURL:  grant.ServerURL,
		Scope:      grant.Scope,
		ExpiresAt:  &expiry,
		LastError:  grant.LastError,
		NeedsAuth:  grant.LastError == ReconnectRequired,
	}, nil
}

// StartConnect registers Flo with the server and returns the consent URL. The
// redirect URI must be the address the browser will reach Flo at.
func (s *Service) StartConnect(ctx context.Context, userID, redirectURI string) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	meta, err := Discover(ctx, s.httpClient(), s.Endpoint)
	if err != nil {
		return "", err
	}
	registration, err := Register(ctx, s.httpClient(), meta, redirectURI)
	if err != nil {
		return "", err
	}
	verifier, err := NewVerifier()
	if err != nil {
		return "", err
	}
	state, err := NewState()
	if err != nil {
		return "", err
	}
	sealedVerifier, err := s.Vault.Seal(verifier)
	if err != nil {
		return "", err
	}
	if err := s.Store.SaveMCPPending(ctx, store.MCPPending{
		State:       state,
		UserID:      userID,
		ServerURL:   s.Endpoint,
		ClientID:    registration.ClientID,
		RedirectURI: redirectURI,
		ResourceURL: meta.Resource,
		Verifier:    sealedVerifier,
		CreatedAt:   s.now(),
	}); err != nil {
		return "", err
	}
	_ = s.Store.PruneMCPPending(ctx, s.now().Add(-pendingTTL))
	return AuthorizeURL(meta, registration.ClientID, redirectURI, verifier, state)
}

// FinishConnect consumes the consent callback, exchanges the code and stores
// the resulting grant. It returns the user the flight belonged to, which does
// not rely on the browser still holding a Flo session.
func (s *Service) FinishConnect(ctx context.Context, state, code string) (string, error) {
	if !s.Enabled() {
		return "", ErrDisabled
	}
	pending, err := s.Store.TakeMCPPending(ctx, state)
	if errors.Is(err, store.ErrNotFound) {
		return "", errors.New("mcp: the link request is unknown or already used")
	}
	if err != nil {
		return "", err
	}
	if s.now().Sub(pending.CreatedAt) > pendingTTL {
		return "", errors.New("mcp: the link request expired")
	}
	verifier, err := s.Vault.Open(pending.Verifier)
	if err != nil {
		return "", err
	}
	meta, err := Discover(ctx, s.httpClient(), pending.ServerURL)
	if err != nil {
		return "", err
	}
	tokens, err := Exchange(ctx, s.httpClient(), meta, pending.ClientID, code, verifier, pending.RedirectURI)
	if err != nil {
		return "", err
	}
	if err := s.saveTokens(ctx, pending.UserID, pending.ClientID, pending.ServerURL, tokens); err != nil {
		return "", err
	}
	return pending.UserID, nil
}

// Disconnect revokes the refresh token and deletes the local grant. Revocation
// is best effort: the local link is dropped even when the server is offline.
func (s *Service) Disconnect(ctx context.Context, userID string) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	grant, err := s.Store.MCPGrant(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if meta, err := Discover(ctx, s.httpClient(), grant.ServerURL); err == nil {
		if refresh, err := s.Vault.Open(grant.RefreshToken); err == nil && refresh != "" {
			revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = Revoke(revokeCtx, s.httpClient(), meta, grant.ClientID, refresh)
			cancel()
		}
	}
	return s.Store.DeleteMCPGrant(ctx, userID)
}

// Call invokes one tool for userID and returns the server's JSON document.
// It refreshes an expiring token, and retries once when the server rejects a
// token it had not expired locally.
func (s *Service) Call(ctx context.Context, userID, tool string, args map[string]any) (json.RawMessage, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	lock := s.userLock(userID)
	lock.Lock()
	defer lock.Unlock()

	grant, err := s.Store.MCPGrant(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	token, err := s.accessToken(ctx, &grant)
	if err != nil {
		return nil, err
	}
	doc, err := s.callWithToken(ctx, token, tool, args)
	if errors.Is(err, ErrUnauthorized) {
		if token, err = s.refresh(ctx, &grant); err != nil {
			return nil, err
		}
		doc, err = s.callWithToken(ctx, token, tool, args)
	}
	return doc, err
}

func (s *Service) callWithToken(ctx context.Context, token, tool string, args map[string]any) (json.RawMessage, error) {
	version, err := s.protocolVersion(ctx, token)
	if err != nil {
		return nil, err
	}
	result, err := s.client().CallTool(ctx, token, version, tool, args)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(result.Text)
	if !json.Valid([]byte(text)) {
		return nil, fmt.Errorf("mcp: %s returned a non-JSON document", tool)
	}
	return json.RawMessage(text), nil
}

func (s *Service) accessToken(ctx context.Context, grant *store.MCPGrant) (string, error) {
	token, err := s.Vault.Open(grant.AccessToken)
	if err != nil {
		return "", err
	}
	if token == "" || grant.TokenExpiry.IsZero() || !s.now().Add(refreshWindow).After(grant.TokenExpiry) {
		return token, nil
	}
	return s.refresh(ctx, grant)
}

func (s *Service) refresh(ctx context.Context, grant *store.MCPGrant) (string, error) {
	refreshToken, err := s.Vault.Open(grant.RefreshToken)
	if err != nil {
		return "", err
	}
	if refreshToken == "" {
		return "", s.markReconnect(ctx, grant, errors.New("no refresh token"))
	}
	meta, err := Discover(ctx, s.httpClient(), grant.ServerURL)
	if err != nil {
		return "", err
	}
	tokens, err := Refresh(ctx, s.httpClient(), meta, grant.ClientID, refreshToken)
	if err != nil {
		if errors.Is(err, ErrUnusable) {
			return "", s.markReconnect(ctx, grant, err)
		}
		return "", err
	}
	if tokens.RefreshToken == "" {
		tokens.RefreshToken = refreshToken
	}
	if err := s.saveTokens(ctx, grant.UserID, grant.ClientID, grant.ServerURL, tokens); err != nil {
		return "", err
	}
	grant.AccessToken, _ = s.Vault.Seal(tokens.AccessToken)
	grant.RefreshToken, _ = s.Vault.Seal(tokens.RefreshToken)
	grant.TokenExpiry = tokens.ExpiresAt
	grant.LastError = ""
	return tokens.AccessToken, nil
}

func (s *Service) saveTokens(ctx context.Context, userID, clientID, serverURL string, tokens TokenSet) error {
	access, err := s.Vault.Seal(tokens.AccessToken)
	if err != nil {
		return err
	}
	refresh, err := s.Vault.Seal(tokens.RefreshToken)
	if err != nil {
		return err
	}
	expiry := tokens.ExpiresAt
	if expiry.IsZero() {
		expiry = s.now().Add(time.Hour)
	}
	created := s.now()
	if existing, err := s.Store.MCPGrant(ctx, userID); err == nil {
		created = existing.CreatedAt
	}
	return s.Store.SaveMCPGrant(ctx, store.MCPGrant{
		UserID:       userID,
		ServerURL:    serverURL,
		ClientID:     clientID,
		AccessToken:  access,
		RefreshToken: refresh,
		TokenExpiry:  expiry,
		Scope:        tokens.Scope,
		CreatedAt:    created,
		UpdatedAt:    s.now(),
	})
}

// markReconnect records why the grant is unusable and returns the typed error
// the tool layer maps to a "reconnect" instruction. The message never carries
// a token or a server response body beyond the server's own description.
func (s *Service) markReconnect(ctx context.Context, grant *store.MCPGrant, cause error) error {
	grant.LastError = ReconnectRequired
	grant.UpdatedAt = s.now()
	_ = s.Store.SaveMCPGrant(ctx, *grant)
	return fmt.Errorf("%w: %v", ErrUnusable, cause)
}

func (s *Service) protocolVersion(ctx context.Context, token string) (string, error) {
	s.mu.Lock()
	version := s.version
	s.mu.Unlock()
	if version != "" {
		return version, nil
	}
	version, err := s.client().Initialize(ctx, token)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.version = version
	s.mu.Unlock()
	return version, nil
}

func (s *Service) client() *Client {
	return &Client{Endpoint: s.Endpoint, HTTP: s.httpClient()}
}

func (s *Service) httpClient() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	// The music server is a household LAN dependency: fail fast when it is
	// down (a 2 s dial) but allow a full 60 s for a search that scans slskd.
	return &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: connectTimeout}).DialContext,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: requestTimeout,
		},
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) userLock(userID string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.userLocks == nil {
		s.userLocks = make(map[string]*sync.Mutex)
	}
	lock, ok := s.userLocks[userID]
	if !ok {
		lock = &sync.Mutex{}
		s.userLocks[userID] = lock
	}
	return lock
}
