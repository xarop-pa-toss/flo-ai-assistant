package gemini

import (
	"context"

	"google.golang.org/genai"
)

// FunctionCaller is an optional capability implemented by clients that expose
// raw GenerateContent so the chat handler can run a function-calling loop. It
// is separate from ChatClient so simpler fakes and callers remain compatible.
type FunctionCaller interface {
	GenerateContent(ctx context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error)
}

// GenerateContent implements FunctionCaller.
func (c *Client) GenerateContent(ctx context.Context, model string, contents []*genai.Content, config *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	sdk, err := c.sdkClient(ctx)
	if err != nil {
		return nil, err
	}
	return sdk.Models.GenerateContent(ctx, model, contents, config)
}
