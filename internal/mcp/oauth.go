// Package mcp is a small client for the MCP Streamable HTTP transport and the
// OAuth 2.1 authorization it needs. It is deliberately protocol-shaped rather
// than Soulbeet-shaped: the same code can link any spec-compliant remote MCP
// server that offers dynamic client registration and PKCE.
package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// ScopeRead is the read scope the design approved for household use.
	ScopeRead = "soulful"
	// ScopeOffline asks for a refresh token, so the link survives a restart
	// without a second trip through the Soulbeet consent page.
	ScopeOffline = "offline_access"
	// ClientName is the label the operator sees on Soulbeet's consent page.
	ClientName = "Flo"

	// protocolVersion is the MCP revision this client speaks. The server may
	// answer with a different one; Initialize records what it chose.
	protocolVersion = "2025-11-25"

	maxBodyBytes = 1 << 20
	// connectTimeout bounds the TCP/TLS setup to the household server.
	connectTimeout = 2 * time.Second
	// requestTimeout bounds one discovery or token round trip and the wait for
	// the first byte of an MCP response; a search may legitimately take ~50 s.
	requestTimeout = 60 * time.Second
)

var (
	// ErrDisabled reports that no remote MCP server is configured.
	ErrDisabled = errors.New("mcp: no server is configured")
	// ErrNotConnected reports that this user has no grant for the server.
	ErrNotConnected = errors.New("mcp: the user has not connected the server")
	// ErrUnusable reports a grant the server refuses to refresh. The caller
	// must ask the user to connect again; it is not retried.
	ErrUnusable = errors.New("mcp: the grant must be reconnected")
	// ErrUnauthorized reports a bearer token the server rejected.
	ErrUnauthorized = errors.New("mcp: the access token was rejected")
)

// HTTPError is a typed failure from the authorization server or the MCP
// endpoint. Description is the server's own text, which is safe to show.
type HTTPError struct {
	Status      int
	Code        string
	Description string
}

func (e *HTTPError) Error() string {
	if e == nil {
		return "mcp: http error"
	}
	if e.Code == "" {
		return fmt.Sprintf("mcp: http status %d", e.Status)
	}
	if e.Description == "" {
		return fmt.Sprintf("mcp: %s (http %d)", e.Code, e.Status)
	}
	return fmt.Sprintf("mcp: %s: %s (http %d)", e.Code, e.Description, e.Status)
}

// Metadata is the subset of RFC 8414/RFC 9728 metadata the client uses.
type Metadata struct {
	Issuer                string
	Resource              string
	AuthorizationEndpoint string
	TokenEndpoint         string
	RegistrationEndpoint  string
	RevocationEndpoint    string
	ScopesSupported       []string
}

// Discover reads the protected-resource document for endpoint and then the
// authorization-server document it names.
func Discover(ctx context.Context, httpc *http.Client, endpoint string) (Metadata, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Metadata{}, errors.New("mcp: the server url must be an absolute http(s) URL")
	}
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	if err := getJSON(ctx, httpc, wellKnownURL(parsed, "/.well-known/oauth-protected-resource"), &prm); err != nil {
		return Metadata{}, fmt.Errorf("mcp: protected resource metadata: %w", err)
	}
	if len(prm.AuthorizationServers) == 0 || strings.TrimSpace(prm.AuthorizationServers[0]) == "" {
		return Metadata{}, errors.New("mcp: the server names no authorization server")
	}
	issuer := strings.TrimRight(strings.TrimSpace(prm.AuthorizationServers[0]), "/")
	issuerURL, err := url.Parse(issuer)
	if err != nil || issuerURL.Host == "" {
		return Metadata{}, errors.New("mcp: the authorization server url is invalid")
	}
	var as struct {
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RegistrationEndpoint  string   `json:"registration_endpoint"`
		RevocationEndpoint    string   `json:"revocation_endpoint"`
		ScopesSupported       []string `json:"scopes_supported"`
	}
	if err := getJSON(ctx, httpc, wellKnownURL(issuerURL, "/.well-known/oauth-authorization-server"), &as); err != nil {
		return Metadata{}, fmt.Errorf("mcp: authorization server metadata: %w", err)
	}
	meta := Metadata{
		Issuer:                issuer,
		Resource:              strings.TrimRight(strings.TrimSpace(prm.Resource), "/"),
		AuthorizationEndpoint: strings.TrimSpace(as.AuthorizationEndpoint),
		TokenEndpoint:         strings.TrimSpace(as.TokenEndpoint),
		RegistrationEndpoint:  strings.TrimSpace(as.RegistrationEndpoint),
		RevocationEndpoint:    strings.TrimSpace(as.RevocationEndpoint),
		ScopesSupported:       as.ScopesSupported,
	}
	if meta.Resource == "" {
		meta.Resource = strings.TrimRight(endpoint, "/")
	}
	for name, value := range map[string]string{
		"authorization_endpoint": meta.AuthorizationEndpoint,
		"token_endpoint":         meta.TokenEndpoint,
	} {
		if value == "" {
			return Metadata{}, fmt.Errorf("mcp: the authorization server metadata has no %s", name)
		}
	}
	return meta, nil
}

// Registration is the public client identity issued by dynamic registration.
type Registration struct {
	ClientID string
}

// Register performs RFC 7591 dynamic client registration for redirectURI.
func Register(ctx context.Context, httpc *http.Client, meta Metadata, redirectURI string) (Registration, error) {
	if meta.RegistrationEndpoint == "" {
		return Registration{}, errors.New("mcp: the server offers no dynamic client registration")
	}
	if err := validateRedirectURI(redirectURI); err != nil {
		return Registration{}, err
	}
	body, err := json.Marshal(map[string]any{
		"client_name":                ClientName,
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	if err != nil {
		return Registration{}, fmt.Errorf("mcp: encode registration: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RegistrationEndpoint, bytes.NewReader(body))
	if err != nil {
		return Registration{}, fmt.Errorf("mcp: registration request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return Registration{}, fmt.Errorf("mcp: registration: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return Registration{}, fmt.Errorf("mcp: read registration: %w", err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return Registration{}, oauthError("register", resp.StatusCode, raw)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Registration{}, fmt.Errorf("mcp: decode registration: %w", err)
	}
	if strings.TrimSpace(out.ClientID) == "" {
		return Registration{}, errors.New("mcp: the registration response carried no client id")
	}
	return Registration{ClientID: out.ClientID}, nil
}

// NewVerifier returns an RFC 7636 code verifier (86 base64url characters).
func NewVerifier() (string, error) {
	raw := make([]byte, 64)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mcp: verifier: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Challenge derives the S256 code challenge for a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// NewState returns an unguessable OAuth state value.
func NewState() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mcp: state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// AuthorizeURL builds the consent URL for a public client using PKCE S256.
func AuthorizeURL(meta Metadata, clientID, redirectURI, verifier, state string) (string, error) {
	base, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil || base.Host == "" {
		return "", errors.New("mcp: the authorization endpoint is invalid")
	}
	query := base.Query()
	query.Set("response_type", "code")
	query.Set("client_id", clientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("state", state)
	query.Set("code_challenge", Challenge(verifier))
	query.Set("code_challenge_method", "S256")
	query.Set("scope", ScopeRead+" "+ScopeOffline)
	query.Set("resource", meta.Resource)
	base.RawQuery = query.Encode()
	return base.String(), nil
}

// TokenSet is a successful token response.
type TokenSet struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	Scope        string
	ExpiresIn    int64
	ExpiresAt    time.Time
}

// Exchange redeems an authorization code for tokens.
func Exchange(ctx context.Context, httpc *http.Client, meta Metadata, clientID, code, verifier, redirectURI string) (TokenSet, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {meta.Resource},
	}
	return tokenRequest(ctx, httpc, meta.TokenEndpoint, form)
}

// Refresh rotates the grant. The server may return a new refresh token; when
// it does not, the caller keeps the previous one.
func Refresh(ctx context.Context, httpc *http.Client, meta Metadata, clientID, refreshToken string) (TokenSet, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
		"resource":      {meta.Resource},
	}
	return tokenRequest(ctx, httpc, meta.TokenEndpoint, form)
}

// Revoke asks the server to drop a token. The response body is ignored: RFC
// 7009 makes revocation best effort, and a failed revoke must not block the
// local disconnect.
func Revoke(ctx context.Context, httpc *http.Client, meta Metadata, clientID, token string) error {
	if meta.RevocationEndpoint == "" || token == "" {
		return nil
	}
	form := url.Values{"token": {token}, "client_id": {clientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RevocationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("mcp: revoke request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return fmt.Errorf("mcp: revoke: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("mcp: revoke answered http %d", resp.StatusCode)
	}
	return nil
}

func tokenRequest(ctx context.Context, httpc *http.Client, endpoint string, form url.Values) (TokenSet, error) {
	if strings.TrimSpace(endpoint) == "" {
		return TokenSet{}, errors.New("mcp: no token endpoint")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, fmt.Errorf("mcp: token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return TokenSet{}, fmt.Errorf("mcp: token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return TokenSet{}, fmt.Errorf("mcp: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return TokenSet{}, oauthError("token", resp.StatusCode, raw)
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return TokenSet{}, fmt.Errorf("mcp: decode token response: %w", err)
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return TokenSet{}, errors.New("mcp: the token response carried no access token")
	}
	set := TokenSet{
		AccessToken:  out.AccessToken,
		RefreshToken: out.RefreshToken,
		TokenType:    out.TokenType,
		Scope:        out.Scope,
		ExpiresIn:    out.ExpiresIn,
	}
	if out.ExpiresIn > 0 {
		set.ExpiresAt = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	return set, nil
}

func oauthError(op string, status int, body []byte) error {
	var payload struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &payload)
	if payload.Error == "invalid_grant" {
		return fmt.Errorf("%w: %s", ErrUnusable, firstNonEmpty(payload.Description, op+" refused the grant"))
	}
	return &HTTPError{Status: status, Code: firstNonEmpty(payload.Error, op+"_failed"), Description: payload.Description}
}

func getJSON(ctx context.Context, httpc *http.Client, target string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{Status: resp.StatusCode, Code: "metadata_unavailable"}
	}
	return json.Unmarshal(raw, out)
}

// wellKnownURL inserts wellKnown at the root of u and keeps u's path as the
// RFC 8414/9728 suffix, so https://host/mcp maps to
// https://host/.well-known/<suffix>/mcp.
func wellKnownURL(u *url.URL, wellKnown string) string {
	copied := *u
	copied.RawQuery = ""
	copied.Fragment = ""
	copied.Path = wellKnown + strings.TrimSuffix(copied.Path, "/")
	return copied.String()
}

func validateRedirectURI(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.Scheme == "" {
		return errors.New("mcp: the redirect uri must be absolute")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := parsed.Hostname()
	if parsed.Scheme == "http" && (host == "localhost" || isLoopbackIP(host)) {
		return nil
	}
	return errors.New("mcp: the redirect uri must be https, or http on a loopback host")
}

func isLoopbackIP(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
