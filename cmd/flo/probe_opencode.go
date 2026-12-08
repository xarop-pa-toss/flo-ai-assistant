// Command flo: -probe-models support for the OpenCode provider. It mirrors the
// Gemini probe (one row per model, never the API key) but answers the questions
// the household actually asks after pasting a key: which models did the
// provider offer, what did Flo resolve for chat and guest, and does one tiny
// turn complete end to end.
package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/opencode"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
)

// runOpenCodeProbes prints the effective OpenCode selection and probes one
// tiny text turn per resolved model. It returns false only when OpenCode is the
// selected provider and something failed; a Gemini household sees a skip line.
func runOpenCodeProbes(cfg config.Config) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		fmt.Printf("opencode SKIP store: %v\n", err)
		return true
	}
	defer func() { _ = db.Close() }()

	settings := provider.NewSettings(store.New(db), cfg.DataKey, cfg)
	selections := make(map[string]provider.Selection, 2)
	selected := false
	for _, role := range []string{"chat", "guest"} {
		selection, err := settings.Resolve(ctx, role)
		if err != nil {
			fmt.Printf("%-8s %-34s FAIL resolve: %v\n", role, "-", err)
			return false
		}
		fmt.Printf("%-8s %-34s provider=%s\n", role, selection.Model, selection.Provider)
		selections[role] = selection
		if selection.Provider == "opencode" {
			selected = true
		}
	}
	if !selected {
		fmt.Println("opencode SKIP no role resolves to the OpenCode provider")
		return true
	}

	key, err := settings.Key(ctx)
	if err != nil {
		fmt.Printf("opencode FAIL key: %v\n", err)
		return false
	}
	if strings.TrimSpace(key) == "" {
		fmt.Println("opencode FAIL no key available")
		return false
	}
	client := opencode.New(opencode.Config{BaseURL: cfg.OpenCodeBaseURL, APIKey: key})

	models, err := client.Models(ctx)
	if err != nil {
		code, retryable := opencode.ClassifyError(err)
		fmt.Printf("opencode FAIL catalog %s (retryable=%v): %v\n", code, retryable, err)
		return false
	}
	fmt.Printf("opencode catalog %d chat models\n", len(models))
	for _, model := range models {
		if !model.Featured {
			continue
		}
		fmt.Printf("  featured %-34s go-monthly %.2f usd  in/out %.2f/%.2f per 1M\n",
			model.ID, model.MonthlyUsage["go"], model.PricingInput, model.PricingOutput)
	}

	seen := map[string]bool{}
	ok := true
	for _, role := range []string{"chat", "guest"} {
		selection := selections[role]
		if selection.Provider != "opencode" || seen[selection.Model] {
			continue
		}
		seen[selection.Model] = true
		if !probeOpenCodeTurn(ctx, client, role, selection.Model) {
			ok = false
		}
	}
	return ok
}

// probeOpenCodeTurn runs one minimal completion and prints latency and the
// allowance the provider reported.
func probeOpenCodeTurn(ctx context.Context, client *opencode.Client, role, model string) bool {
	start := time.Now()
	reply, err := client.Complete(ctx, opencode.Request{
		Model:     model,
		SessionID: "flo-probe",
		Messages:  []opencode.Message{{Role: "user", Content: "Responda apenas: ok"}},
	})
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		code, retryable := opencode.ClassifyError(err)
		fmt.Printf("%-8s %-34s FAIL %s (retryable=%v): %v\n", role, model, code, retryable, err)
		return false
	}
	text := strings.TrimSpace(reply.Text)
	if len(text) > 40 {
		text = text[:40] + "…"
	}
	fmt.Printf("%-8s %-34s OK (%dms) list=%.6f allowance=%.6f %q\n",
		role, model, elapsed, reply.Usage.ListCost, reply.Usage.Allowance, text)
	return true
}
