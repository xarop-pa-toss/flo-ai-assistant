package gemini

import (
	"context"
	"sort"
	"strings"

	"google.golang.org/genai"
)

// ModelInfo is one model the deployment's API key can call. ID is the bare
// model id ("gemini-3.5-flash"), not the resource name ("models/...").
type ModelInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	InputLimit  int32  `json:"inputLimit"`
	OutputLimit int32  `json:"outputLimit"`
}

// ListModels returns every model the API key may use, sorted by id. The
// operator's settings drawer builds its per-function pickers from this, so it
// must never invent ids: an empty key yields an empty list, and an upstream
// error is returned to the caller instead of being swallowed.
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	sdk, err := c.sdkClient(ctx)
	if err != nil {
		return nil, err
	}

	page, err := sdk.Models.List(ctx, &genai.ListModelsConfig{})
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, len(page.Items))
	out := make([]ModelInfo, 0, len(page.Items))
	for {
		for _, model := range page.Items {
			if model == nil {
				continue
			}
			id := strings.TrimPrefix(strings.TrimSpace(model.Name), "models/")
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			name := strings.TrimSpace(model.DisplayName)
			if name == "" {
				name = id
			}
			out = append(out, ModelInfo{
				ID:          id,
				Name:        name,
				InputLimit:  model.InputTokenLimit,
				OutputLimit: model.OutputTokenLimit,
			})
		}
		if page.NextPageToken == "" {
			break
		}
		page, err = page.Next(ctx)
		if err != nil {
			return nil, err
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
