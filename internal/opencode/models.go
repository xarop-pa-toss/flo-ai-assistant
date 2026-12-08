package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
)

// Model is one chat model from the public catalog.
type Model struct {
	ID             string
	Name           string
	Family         string
	ContextLimit   int
	OutputLimit    int
	MonthlyUsage   map[string]float64 // plan -> USD allowance, from go.monthly_usage
	Featured       bool
	ToolsSupported bool
	PricingInput   float64 // cost.text.input.price, USD per 1M tokens
	PricingOutput  float64
}

// Models fetches the public catalog, keeps only type=="chat" entries, and
// sorts featured models first, then by ID.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/models", nil)
	if err != nil {
		return nil, &Error{Code: codeUpstreamError, Message: "build catalog request: " + err.Error()}
	}
	c.authorize(httpReq)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, transportError(err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newHTTPError(resp.StatusCode, raw)
	}

	var wire catalogResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, &Error{
			Status:  resp.StatusCode,
			Code:    codeUpstreamError,
			Message: "decode catalog: " + err.Error(),
			Body:    truncateBody(raw),
		}
	}

	models := make([]Model, 0, len(wire.Data))
	for _, entry := range wire.Data {
		if entry.Type != "chat" {
			continue
		}
		in, out := parseCost(entry.Cost)
		models = append(models, Model{
			ID:             entry.ID,
			Name:           entry.Name,
			Family:         entry.Family,
			ContextLimit:   entry.Limit.Context,
			OutputLimit:    entry.Limit.Output,
			MonthlyUsage:   entry.Go.MonthlyUsage,
			Featured:       entry.Go.Featured,
			ToolsSupported: entry.Capabilities.Tools.Supported,
			PricingInput:   in,
			PricingOutput:  out,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Featured != models[j].Featured {
			return models[i].Featured
		}
		return models[i].ID < models[j].ID
	})
	return models, nil
}

type catalogResponse struct {
	Object string             `json:"object"`
	Data   []catalogModelWire `json:"data"`
}

type catalogModelWire struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Family string `json:"family"`
	Limit  struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Capabilities struct {
		Tools struct {
			Supported bool `json:"supported"`
		} `json:"tools"`
	} `json:"capabilities"`
	Cost json.RawMessage `json:"cost"`
	Go   struct {
		MonthlyUsage map[string]float64 `json:"monthly_usage"`
		Training     bool               `json:"training"`
		ZDR          bool               `json:"zdr"`
		Featured     bool               `json:"featured"`
	} `json:"go"`
}

type catalogCost struct {
	Text struct {
		Input  json.RawMessage `json:"input"`
		Output json.RawMessage `json:"output"`
	} `json:"text"`
	Input  json.RawMessage `json:"input"`
	Output json.RawMessage `json:"output"`
}

// parseCost reads cost.text.input.price and cost.text.output.price, falling
// back to a flattened cost.input/cost.output when the catalog omits "text".
func parseCost(raw json.RawMessage) (in, out float64) {
	if len(raw) == 0 {
		return 0, 0
	}
	var cost catalogCost
	if err := json.Unmarshal(raw, &cost); err != nil {
		return 0, 0
	}
	in = priceValue(cost.Text.Input)
	out = priceValue(cost.Text.Output)
	if in == 0 && out == 0 {
		in = priceValue(cost.Input)
		out = priceValue(cost.Output)
	}
	return in, out
}

// priceValue accepts both a bare number and an object with a "price" field.
func priceValue(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return number
	}
	var obj struct {
		Price float64 `json:"price"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Price
	}
	return 0
}
