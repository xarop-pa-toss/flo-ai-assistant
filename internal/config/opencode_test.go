package config

import (
	"strings"
	"testing"
	"time"
)

func TestProviderDefaults(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{"FLO_DATA_KEY": keyB64}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.AIProvider != "gemini" {
		t.Errorf("AIProvider = %q, want gemini", cfg.AIProvider)
	}
	if cfg.OpenCodeBaseURL != DefaultOpenCodeBaseURL {
		t.Errorf("OpenCodeBaseURL = %q, want %q", cfg.OpenCodeBaseURL, DefaultOpenCodeBaseURL)
	}
	if cfg.OpenCodePlan != "go" {
		t.Errorf("OpenCodePlan = %q, want go", cfg.OpenCodePlan)
	}
	if cfg.OpenCodeFallbackModel != "" {
		t.Errorf("OpenCodeFallbackModel = %q, want empty", cfg.OpenCodeFallbackModel)
	}
	if cfg.OpenCodeAPIKey != "" {
		t.Errorf("OpenCodeAPIKey = %q, want empty", cfg.OpenCodeAPIKey)
	}
	if cfg.AdminElevationTTL != 15*time.Minute {
		t.Errorf("AdminElevationTTL = %s, want 15m", cfg.AdminElevationTTL)
	}
}

func TestProviderCustomValues(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":                keyB64,
		"FLO_AI_PROVIDER":             "OpenCode",
		"FLO_OPENCODE_BASE_URL":       "https://example.test/inference/go/",
		"FLO_OPENCODE_PLAN":           "Go-Plus",
		"FLO_OPENCODE_FALLBACK_MODEL": "claude-haiku-4",
		"FLO_OPENCODE_API_KEY":        "sk-opencode-test",
		"FLO_ADMIN_ELEVATION_TTL":     "30m",
	}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.AIProvider != "opencode" {
		t.Errorf("AIProvider = %q, want opencode", cfg.AIProvider)
	}
	if cfg.OpenCodeBaseURL != "https://example.test/inference/go" {
		t.Errorf("OpenCodeBaseURL = %q, want trailing slash trimmed", cfg.OpenCodeBaseURL)
	}
	if cfg.OpenCodePlan != "go-plus" {
		t.Errorf("OpenCodePlan = %q, want go-plus", cfg.OpenCodePlan)
	}
	if cfg.OpenCodeFallbackModel != "claude-haiku-4" {
		t.Errorf("OpenCodeFallbackModel = %q, want claude-haiku-4", cfg.OpenCodeFallbackModel)
	}
	if cfg.OpenCodeAPIKey != "sk-opencode-test" {
		t.Errorf("OpenCodeAPIKey not loaded")
	}
	if cfg.AdminElevationTTL != 30*time.Minute {
		t.Errorf("AdminElevationTTL = %s, want 30m", cfg.AdminElevationTTL)
	}
}

func TestAdminElevationTTLClamping(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"10s", time.Minute},
		{"59s", time.Minute},
		{"1m", time.Minute},
		{"3h", time.Hour},
		{"24h", time.Hour},
		{"1h", time.Hour},
		{"", 15 * time.Minute},
	}
	for _, tc := range cases {
		values := map[string]string{"FLO_DATA_KEY": keyB64}
		if tc.raw != "" {
			values["FLO_ADMIN_ELEVATION_TTL"] = tc.raw
		}
		cfg, err := LoadFrom(makeLookup(values))
		if err != nil {
			t.Fatalf("LoadFrom(%q): %v", tc.raw, err)
		}
		if cfg.AdminElevationTTL != tc.want {
			t.Errorf("FLO_ADMIN_ELEVATION_TTL=%q → %s, want %s", tc.raw, cfg.AdminElevationTTL, tc.want)
		}
	}
}

func TestInvalidAIProviderFailsLoad(t *testing.T) {
	keyB64, _ := validKeyBase64()
	_, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":    keyB64,
		"FLO_AI_PROVIDER": "openai",
	}))
	if err == nil {
		t.Fatal("LoadFrom accepted FLO_AI_PROVIDER=openai")
	}
	if !strings.Contains(err.Error(), "FLO_AI_PROVIDER") || !strings.Contains(err.Error(), "openai") {
		t.Fatalf("error %q should name the variable and the bad value", err.Error())
	}
}

func TestInvalidOpenCodePlanFailsLoad(t *testing.T) {
	keyB64, _ := validKeyBase64()
	_, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":      keyB64,
		"FLO_OPENCODE_PLAN": "go-ultra",
	}))
	if err == nil {
		t.Fatal("LoadFrom accepted FLO_OPENCODE_PLAN=go-ultra")
	}
	if !strings.Contains(err.Error(), "FLO_OPENCODE_PLAN") {
		t.Fatalf("error %q should name FLO_OPENCODE_PLAN", err.Error())
	}
}

func TestOpenCodeKeyRedaction(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":         keyB64,
		"FLO_OPENCODE_API_KEY": "sk-opencode-secret-value",
	}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	out := cfg.String()
	if strings.Contains(out, "sk-opencode-secret-value") {
		t.Fatalf("String() leaked the OpenCode key: %s", out)
	}
	if !strings.Contains(out, "OpenCodeAPIKey:set") {
		t.Errorf("String() = %s, want OpenCodeAPIKey:set", out)
	}

	cfg.OpenCodeAPIKey = ""
	if out := cfg.String(); !strings.Contains(out, "OpenCodeAPIKey:unset") {
		t.Errorf("String() = %s, want OpenCodeAPIKey:unset", out)
	}
}
