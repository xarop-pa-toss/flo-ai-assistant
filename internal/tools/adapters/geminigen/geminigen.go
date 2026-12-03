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

	mu     sync.Mutex
	sdk    Generator
	newSDK func(context.Context, string) (Generator, error)
}

// New returns a lazy SDK-backed generator.
func New(apiKey string) *Client {
	return &Client{apiKey: apiKey, newSDK: newSDKClient}
}

func newSDKClient(ctx context.Context, apiKey string) (Generator, error) {
	sdk, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: apiKey})
	if err != nil {
		return nil, err
	}
	return sdk.Models, nil
}

// GenerateContent implements Generator. The mutex only guards lazy client
// construction; the network call runs outside it so search/maps/image calls can
// overlap.
func (c *Client) GenerateContent(ctx context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	if c == nil || c.apiKey == "" {
		return nil, ErrMissingAPIKey
	}

	c.mu.Lock()
	sdk := c.sdk
	if sdk == nil {
		factory := c.newSDK
		if factory == nil {
			factory = newSDKClient
		}
		built, err := factory(ctx, c.apiKey)
		if err != nil {
			c.mu.Unlock()
			return nil, err
		}
		c.sdk = built
		sdk = built
	}
	c.mu.Unlock()

	return sdk.GenerateContent(ctx, model, contents, config)
}
