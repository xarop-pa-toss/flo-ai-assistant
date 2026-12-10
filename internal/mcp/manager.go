package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// refreshLead is how long before expiry a token is renewed. Soulbeet's access
// tokens last an hour; a minute of slack covers clock skew and a slow call.
const refreshLead = time.Minute

// Manager owns the grants and the per-server clients: it decrypts tokens,
// refreshes them single-flight, and retries one unauthorized call. Adapters see
// only Call/Tools, never a token.
type Manager struct {
	Store   *store.Store
	Key     []byte
	Servers map[string]string // Flo slug -> endpoint URL
	HTTP    *http.Client
	// Now is the clock seam for tests.
	Now func() time.Time

	mu      sync.Mutex
	clients map[string]*Client
	locks   map[string]*sync.Mutex
	pending map[string]pendingAuth
}

// NewManager builds a manager. Servers maps Flo's slug (for example
// "soulbeet") to the MCP endpoint; an unconfigured slug fails with ErrNoGrant.
func NewManager(st *store.Store, key []byte, servers map[string]string) *Manager {
	return &Manager{
		Store:   st,
		Key:     append([]byte(nil), key...),
		Servers: servers,
		HTTP:    &http.Client{Timeout: 60 * time.Second},
		Now:     time.Now,
		clients: make(map[string]*Client),
		locks:   make(map[string]*sync.Mutex),
	}
}

func (m *Manager) now() time.Time {
	if m != nil && m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// ServerURL resolves a configured slug.
func (m *Manager) ServerURL(server string) (string, bool) {
	if m == nil {
		return "", false
	}
	url, ok := m.Servers[server]
	return url, ok && strings.TrimSpace(url) != ""
}

func (m *Manager) client(server string) (*Client, error) {
	url, ok := m.ServerURL(server)
	if !ok {
		return nil, fmt.Errorf("mcp: server %q is not configured", server)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.clients[server]; ok {
		return c, nil
	}
	c := NewClient(url, m.HTTP)
	m.clients[server] = c
	return c, nil
}

func (m *Manager) keyLock(server, userID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := server + "\x00" + userID
	lock, ok := m.locks[key]
	if !ok {
		lock = &sync.Mutex{}
		m.locks[key] = lock
	}
	return lock
}

// Token returns a usable access token, refreshing it when it is within
// refreshLead of expiry. ErrNoGrant means "never connected" and
// ErrReauthRequired means "connect again".
func (m *Manager) Token(ctx context.Context, server, userID string) (string, error) {
	grant, err := m.Store.MCPGrant(ctx, server, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNoGrant
	}
	if err != nil {
		return "", err
	}
	if grant.NeedsAuth {
		return "", ErrReauthRequired
	}
	if m.now().Before(grant.ExpiresAt.Add(-refreshLead)) {
		return m.decrypt(grant.AccessToken, "access token")
	}

	lock := m.keyLock(server, userID)
	lock.Lock()
	defer lock.Unlock()

	// Re-read under the lock: another caller may have refreshed already.
	grant, err = m.Store.MCPGrant(ctx, server, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNoGrant
	}
	if err != nil {
		return "", err
	}
	if grant.NeedsAuth {
		return "", ErrReauthRequired
	}
	if m.now().Before(grant.ExpiresAt.Add(-refreshLead)) {
		return m.decrypt(grant.AccessToken, "access token")
	}
	return m.refreshLocked(ctx, grant)
}

func (m *Manager) refreshLocked(ctx context.Context, grant store.MCPGrant) (string, error) {
	refresh, err := m.decrypt(grant.RefreshToken, "refresh token")
	if err != nil {
		m.markNeedsAuth(ctx, grant)
		return "", ErrReauthRequired
	}
	meta := Metadata{TokenEndpoint: grant.TokenEndpoint}
	token, err := Refresh(ctx, m.HTTP, meta, grant.ClientID, refresh, grant.Resource)
	if err != nil {
		if IsInvalidGrant(err) {
			m.markNeedsAuth(ctx, grant)
			return "", ErrReauthRequired
		}
		return "", err
	}
	if token.RefreshToken == "" {
		token.RefreshToken = refresh
	}
	if err := m.persist(ctx, grant, token); err != nil {
		return "", err
	}
	log.Printf("mcp: refreshed access token for %s/%s", grant.Server, grant.UserID)
	return token.AccessToken, nil
}

func (m *Manager) persist(ctx context.Context, grant store.MCPGrant, token Token) error {
	access, err := m.encrypt(token.AccessToken, "access token")
	if err != nil {
		return err
	}
	refresh, err := m.encrypt(token.RefreshToken, "refresh token")
	if err != nil {
		return err
	}
	grant.AccessToken = access
	grant.RefreshToken = refresh
	grant.ExpiresAt = token.Expiry(m.now())
	if scope := strings.TrimSpace(token.Scope); scope != "" {
		grant.Scope = scope
	}
	grant.NeedsAuth = false
	grant.UpdatedAt = m.now()
	return m.Store.SaveMCPGrant(ctx, grant)
}

func (m *Manager) markNeedsAuth(ctx context.Context, grant store.MCPGrant) {
	grant.NeedsAuth = true
	grant.UpdatedAt = m.now()
	if err := m.Store.SaveMCPGrant(ctx, grant); err != nil {
		log.Printf("mcp: could not mark %s/%s for reauth: %v", grant.Server, grant.UserID, err)
	}
}

func (m *Manager) encrypt(value, label string) ([]byte, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	blob, err := auth.Encrypt(m.Key, []byte(value))
	if err != nil {
		return nil, fmt.Errorf("mcp: encrypt %s: %w", label, err)
	}
	return blob, nil
}

func (m *Manager) decrypt(blob []byte, label string) (string, error) {
	if len(blob) == 0 {
		return "", nil
	}
	plain, err := auth.Decrypt(m.Key, blob)
	if err != nil {
		return "", fmt.Errorf("mcp: decrypt %s: %w", label, err)
	}
	return string(plain), nil
}

// StoreGrant encrypts and persists a token pair obtained by the HTTP layer.
func (m *Manager) StoreGrant(ctx context.Context, server, userID, clientID, redirectURI, scope, resource, tokenEndpoint string, token Token) error {
	access, err := m.encrypt(token.AccessToken, "access token")
	if err != nil {
		return err
	}
	refresh, err := m.encrypt(token.RefreshToken, "refresh token")
	if err != nil {
		return err
	}
	now := m.now()
	return m.Store.SaveMCPGrant(ctx, store.MCPGrant{
		Server:        server,
		UserID:        userID,
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		Scope:         scope,
		Resource:      resource,
		TokenEndpoint: tokenEndpoint,
		AccessToken:   access,
		RefreshToken:  refresh,
		ExpiresAt:     token.Expiry(now),
		CreatedAt:     now,
		UpdatedAt:     now,
	})
}

// Call invokes a remote tool, refreshing and retrying once when the server says
// the token is no longer good.
func (m *Manager) Call(ctx context.Context, server, userID, tool string, args json.RawMessage) (CallResult, error) {
	client, err := m.client(server)
	if err != nil {
		return CallResult{}, err
	}
	token, err := m.Token(ctx, server, userID)
	if err != nil {
		return CallResult{}, err
	}
	result, err := client.Call(ctx, token, tool, args)
	if !IsUnauthorized(err) {
		return result, err
	}
	// Force one refresh: the cached expiry lied (revoked, restarted server, or
	// a clock jump). A second 401 is reported, not looped.
	grant, loadErr := m.Store.MCPGrant(ctx, server, userID)
	if loadErr != nil {
		return CallResult{}, err
	}
	grant.ExpiresAt = m.now().Add(-time.Hour)
	if saveErr := m.Store.SaveMCPGrant(ctx, grant); saveErr != nil {
		return CallResult{}, err
	}
	token, err = m.Token(ctx, server, userID)
	if err != nil {
		return CallResult{}, err
	}
	return client.Call(ctx, token, tool, args)
}

// Tools lists the remote tools. It is used at connect time to prove the grant
// works and to surface a protocol mismatch, not to build declarations.
func (m *Manager) Tools(ctx context.Context, server, userID string) ([]Tool, error) {
	client, err := m.client(server)
	if err != nil {
		return nil, err
	}
	token, err := m.Token(ctx, server, userID)
	if err != nil {
		return nil, err
	}
	return client.ListTools(ctx, token)
}

// Info returns the server identity for a connected actor.
func (m *Manager) Info(ctx context.Context, server, userID string) (ServerInfo, error) {
	client, err := m.client(server)
	if err != nil {
		return ServerInfo{}, err
	}
	token, err := m.Token(ctx, server, userID)
	if err != nil {
		return ServerInfo{}, err
	}
	return client.Info(ctx, token)
}

// Grant returns the stored grant without token material. The boolean reports
// whether a grant exists.
func (m *Manager) Grant(ctx context.Context, server, userID string) (store.MCPGrant, bool, error) {
	grant, err := m.Store.MCPGrant(ctx, server, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.MCPGrant{}, false, nil
	}
	if err != nil {
		return store.MCPGrant{}, false, err
	}
	grant.AccessToken = nil
	grant.RefreshToken = nil
	return grant, true, nil
}

// Disconnect removes the local grant and best-effort revokes the refresh token
// so a stolen copy stops working.
func (m *Manager) Disconnect(ctx context.Context, server, userID string) error {
	grant, err := m.Store.MCPGrant(ctx, server, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if refresh, decErr := m.decrypt(grant.RefreshToken, "refresh token"); decErr == nil && refresh != "" {
		meta := Metadata{RevocationEndpoint: m.revocationEndpoint(grant)}
		if revErr := Revoke(ctx, m.HTTP, meta, grant.ClientID, refresh); revErr != nil {
			log.Printf("mcp: revoke %s/%s failed (local grant still removed): %v", server, userID, revErr)
		}
	}
	return m.Store.DeleteMCPGrant(ctx, server, userID)
}

// revocationEndpoint is discovered lazily; the token endpoint's origin is the
// authorization server, so its /oauth/revoke path is the documented location.
// A server that publishes metadata is queried properly by the caller; this
// fallback keeps a disconnect working while offline.
func (m *Manager) revocationEndpoint(grant store.MCPGrant) string {
	if serverURL, ok := m.ServerURL(grant.Server); ok {
		if meta, err := Discover(context.Background(), m.HTTP, serverURL); err == nil {
			if meta.RevocationEndpoint != "" {
				return meta.RevocationEndpoint
			}
		}
	}
	return strings.TrimSuffix(grant.TokenEndpoint, "/token") + "/revoke"
}
