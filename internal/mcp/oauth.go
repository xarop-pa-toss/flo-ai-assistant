package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Discovery runs RFC 9728 protected-resource metadata followed by RFC 8414
// authorization-server metadata. Soulbeet publishes both; a server that only
// publishes the resource document is still usable because the authorization
// server it names is queried directly.
func Discover(ctx context.Context, hc *http.Client, serverURL string) (Metadata, error) {
	base, err := url.Parse(normalizeURL(serverURL))
	if err != nil {
		return Metadata{}, fmt.Errorf("mcp: invalid server url: %w", err)
	}
	if base.Scheme != "https" && !isLoopback(base.Hostname()) {
		return Metadata{}, errors.New("mcp: the server must be https or loopback")
	}
	base.Path = ""
	base.RawQuery = ""
	base.Fragment = ""
	origin := base.String()

	path := strings.TrimSuffix(serverURL[len(origin):], "/")
	if path == "" {
		path = "/mcp"
	}
	resourceURLs := []string{
		origin + "/.well-known/oauth-protected-resource" + path,
		origin + "/.well-known/oauth-protected-resource",
	}
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	if err := getJSON(ctx, hc, resourceURLs, &prm); err != nil {
		return Metadata{}, fmt.Errorf("mcp: protected-resource metadata: %w", err)
	}
	if len(prm.AuthorizationServers) == 0 {
		return Metadata{}, errors.New("mcp: protected-resource metadata names no authorization server")
	}
	issuer := normalizeURL(prm.AuthorizationServers[0])
	authURLs := []string{
		issuer + "/.well-known/oauth-authorization-server",
		issuer + "/.well-known/openid-configuration",
	}
	var as struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RegistrationEndpoint  string   `json:"registration_endpoint"`
		RevocationEndpoint    string   `json:"revocation_endpoint"`
		ScopesSupported       []string `json:"scopes_supported"`
		CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	}
	if err := getJSON(ctx, hc, authURLs, &as); err != nil {
		return Metadata{}, fmt.Errorf("mcp: authorization-server metadata: %w", err)
	}
	meta := Metadata{
		Issuer:                      firstNonEmpty(as.Issuer, issuer),
		AuthorizationEndpoint:       as.AuthorizationEndpoint,
		TokenEndpoint:               as.TokenEndpoint,
		RegistrationEndpoint:        as.RegistrationEndpoint,
		RevocationEndpoint:          as.RevocationEndpoint,
		ScopesSupported:             as.ScopesSupported,
		CodeChallengeMethods:        as.CodeChallengeMethods,
		Resource:                    firstNonEmpty(prm.Resource, normalizeURL(serverURL)),
		AuthorizationServerMetadata: true,
	}
	if len(meta.ScopesSupported) == 0 {
		meta.ScopesSupported = prm.ScopesSupported
	}
	if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
		return Metadata{}, errors.New("mcp: authorization metadata is missing an endpoint")
	}
	return meta, nil
}

// getJSON tries each URL in order and decodes the first 2xx answer. A 404
// moves to the next candidate; any other failure is reported.
func getJSON(ctx context.Context, hc *http.Client, urls []string, out any) error {
	var last error
	for _, endpoint := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if readErr != nil {
			last = readErr
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			last = &HTTPError{Status: resp.StatusCode, Body: endpoint}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("mcp: decode %s: %w", endpoint, err)
		}
		return nil
	}
	if last == nil {
		last = errors.New("mcp: no metadata endpoint answered")
	}
	return last
}

// Register performs RFC 7591 dynamic client registration. Call it once per
// installation and keep the returned client id: Soulbeet caps registrations at
// 100 per deployment.
func Register(ctx context.Context, hc *http.Client, endpoint, redirectURI string) (string, error) {
	payload := map[string]any{
		"client_name":                "Flo",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      "soulful offline_access",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("mcp: register client: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	var created struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", fmt.Errorf("mcp: decode registration: %w", err)
	}
	if strings.TrimSpace(created.ClientID) == "" {
		return "", errors.New("mcp: registration returned no client_id")
	}
	return created.ClientID, nil
}

// NewVerifier returns a PKCE code verifier (RFC 7636): 64 random bytes in
// base64url, comfortably inside the 43-128 character range.
func NewVerifier() (string, error) {
	buf := make([]byte, 64)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Challenge derives the S256 code challenge for a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthorizeURL is where the operator is sent to consent. resource binds the
// token to this MCP endpoint; Soulbeet rejects a mismatch with invalid_target.
func AuthorizeURL(meta Metadata, clientID, redirectURI, state, verifier, resource string) (string, error) {
	endpoint, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	query := endpoint.Query()
	query.Set("response_type", "code")
	query.Set("client_id", clientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("scope", "soulful offline_access")
	query.Set("state", state)
	query.Set("code_challenge", Challenge(verifier))
	query.Set("code_challenge_method", "S256")
	if resource != "" {
		query.Set("resource", resource)
	}
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// Exchange trades the authorization code for tokens.
func Exchange(ctx context.Context, hc *http.Client, meta Metadata, clientID, code, verifier, redirectURI, resource string) (Token, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	return tokenRequest(ctx, hc, meta.TokenEndpoint, form)
}

// Refresh trades a refresh token for a new access token. Soulbeet rotates the
// refresh token on every use and treats reuse after 60 s as a compromise, so
// the caller must persist the returned token before answering anything else.
func Refresh(ctx context.Context, hc *http.Client, meta Metadata, clientID, refreshToken, resource string) (Token, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {clientID},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	return tokenRequest(ctx, hc, meta.TokenEndpoint, form)
}

// Revoke asks the server to invalidate a token. Failures are best effort: the
// local grant is deleted regardless.
func Revoke(ctx context.Context, hc *http.Client, meta Metadata, clientID, token string) error {
	if meta.RevocationEndpoint == "" || token == "" {
		return nil
	}
	form := url.Values{
		"token":           {token},
		"token_type_hint": {"refresh_token"},
		"client_id":       {clientID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.RevocationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

// OAuthError is a token-endpoint failure. invalid_grant is the one callers act
// on: it means the grant must be replaced by a new consent.
type OAuthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return "mcp: oauth " + e.Code + ": " + e.Description
	}
	return "mcp: oauth " + e.Code
}

// IsInvalidGrant reports whether the error means the refresh token is dead.
func IsInvalidGrant(err error) bool {
	var oauth *OAuthError
	return errors.As(err, &oauth) && oauth.Code == "invalid_grant"
}

func tokenRequest(ctx context.Context, hc *http.Client, endpoint string, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("mcp: token request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var oauthErr OAuthError
		if json.Unmarshal(raw, &oauthErr) == nil && oauthErr.Code != "" {
			return Token{}, &oauthErr
		}
		return Token{}, &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(raw))}
	}
	var token Token
	if err := json.Unmarshal(raw, &token); err != nil {
		return Token{}, fmt.Errorf("mcp: decode token: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return Token{}, errors.New("mcp: token response has no access_token")
	}
	if token.TokenType == "" {
		token.TokenType = "Bearer"
	}
	return token, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
