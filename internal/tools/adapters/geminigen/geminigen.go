// Package geminigen wraps the lazy Gemini SDK client used by the generative
// tool adapters. The interface exists so tests can inject a fake without
// network access.
package geminigen

import (
	"context"
	"errors"
	"sync"

	"google.golang.org/genai"
)

// ErrMissingAPIKey is returned before any network call when the server has no
// Gemini key configured.
var ErrMissingAPIKey = errors.New("geminigen: missing api key")

// Generator is the narrow subset of the SDK used by the adapters.
type Generator interface {
	GenerateContent(ctx context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error)
}

// Client lazily constructs the SDK client on first use.
type Client struct {
	apiKey string

	mu  sync.Mutex
	sdk *genai.Client
}

// New returns a lazy SDK-backed generator.
func New(apiKey string) *Client {
	return &Client{apiKey: apiKey}
}

// GenerateContent implements Generator.
func (c *Client) GenerateContent(ctx context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	if c == nil || c.apiKey == "" {
		return nil, ErrMissingAPIKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sdk == nil {
		sdk, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: c.apiKey})
		if err != nil {
			return nil, err
		}
		c.sdk = sdk
	}
	return c.sdk.Models.GenerateContent(ctx, model, contents, config)
}
