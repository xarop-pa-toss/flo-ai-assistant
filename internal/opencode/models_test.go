package opencode_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
)

// catalogFixture builds 36 entries: 30 chat and 6 non-chat. Chat models
// model-05 and model-07 are featured so sorting is observable.
func catalogFixture(t *testing.T) []byte {
	t.Helper()
	entries := make([]map[string]any, 0, 36)
	for i := 0; i < 36; i++ {
		typ := "chat"
		if i >= 30 {
			typ = "embedding"
		}
		entries = append(entries, map[string]any{
			"id":     fmt.Sprintf("model-%02d", i),
			"name":   fmt.Sprintf("Model %02d", i),
			"type":   typ,
			"family": "test-family",
			"limit": map[string]int{
				"context": 200000 + i,
				"output":  64000,
			},
			"capabilities": map[string]any{
				"tools": map[string]bool{"supported": i%2 == 0},
			},
			"cost": map[string]any{
				"text": map[string]any{
					"input":  map[string]float64{"price": 1.5},
					"output": map[string]float64{"price": 7.5},
				},
			},
			"go": map[string]any{
				"monthly_usage": map[string]float64{"go": 15, "go-plus": 60, "go-teams": 20},
				"featured":      i == 5 || i == 7,
				"training":      false,
				"zdr":           true,
			},
		})
	}
	raw, err := json.Marshal(map[string]any{"object": "list", "data": entries})
	if err != nil {
		t.Fatalf("marshal catalog fixture: %v", err)
	}
	return raw
}

func TestModelsFiltersChatAndMapsFields(t *testing.T) {
	fixture := catalogFixture(t)
	var gotPath string
	var gotAuth string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	})

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models error: %v", err)
	}
	if gotPath != "/v1/models" {
		t.Errorf("path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer "+testAPIKey {
		t.Errorf("Authorization = %q", gotAuth)
	}

	if len(models) != 30 {
		t.Fatalf("len(models) = %d, want 30 chat models", len(models))
	}
	if models[0].ID != "model-05" || models[1].ID != "model-07" {
		t.Errorf("first two IDs = %q, %q; want featured model-05, model-07", models[0].ID, models[1].ID)
	}
	for _, m := range models {
		if m.ID >= "model-30" {
			t.Errorf("non-chat model %q leaked into result", m.ID)
		}
	}
	for i := 1; i < len(models); i++ {
		if models[i-1].Featured == models[i].Featured && models[i-1].ID > models[i].ID {
			t.Errorf("models not sorted by featured then ID: %q before %q", models[i-1].ID, models[i].ID)
		}
	}

	byID := make(map[string]opencode.Model, len(models))
	for _, m := range models {
		byID[m.ID] = m
	}
	featured := byID["model-05"]
	if featured.Name != "Model 05" || featured.Family != "test-family" {
		t.Errorf("featured name/family = %q/%q", featured.Name, featured.Family)
	}
	if featured.ContextLimit != 200005 || featured.OutputLimit != 64000 {
		t.Errorf("featured limits = %d/%d", featured.ContextLimit, featured.OutputLimit)
	}
	if !featured.Featured {
		t.Error("model-05 Featured = false, want true")
	}
	if got := featured.MonthlyUsage["go"]; got != 15 {
		t.Errorf("MonthlyUsage[go] = %v, want 15", got)
	}
	if got := featured.MonthlyUsage["go-plus"]; got != 60 {
		t.Errorf("MonthlyUsage[go-plus] = %v, want 60", got)
	}
	if got := featured.MonthlyUsage["go-teams"]; got != 20 {
		t.Errorf("MonthlyUsage[go-teams] = %v, want 20", got)
	}
	if featured.PricingInput != 1.5 || featured.PricingOutput != 7.5 {
		t.Errorf("pricing = %v/%v, want 1.5/7.5", featured.PricingInput, featured.PricingOutput)
	}

	if !byID["model-00"].ToolsSupported {
		t.Error("model-00 ToolsSupported = false, want true")
	}
	if byID["model-01"].ToolsSupported {
		t.Error("model-01 ToolsSupported = true, want false")
	}
}

func TestModelsCatalogIsPublicWithoutKey(t *testing.T) {
	fixture := catalogFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("catalog request sent Authorization without a configured key: %q", got)
		}
		_, _ = w.Write(fixture)
	}))
	defer srv.Close()

	client := opencode.New(opencode.Config{BaseURL: srv.URL})
	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("Models without key error: %v", err)
	}
	if len(models) != 30 {
		t.Errorf("len(models) = %d, want 30", len(models))
	}
}
