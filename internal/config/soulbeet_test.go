package config

import (
	"strings"
	"testing"
)

func TestSoulbeetMCPURLOffByDefault(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{"FLO_DATA_KEY": keyB64}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.SoulbeetMCPURL != "" {
		t.Errorf("SoulbeetMCPURL = %q, want empty", cfg.SoulbeetMCPURL)
	}
}

func TestSoulbeetMCPURLTrimsTheTrailingSlash(t *testing.T) {
	keyB64, _ := validKeyBase64()
	cfg, err := LoadFrom(makeLookup(map[string]string{
		"FLO_DATA_KEY":         keyB64,
		"FLO_SOULBEET_MCP_URL": "  https://music.home/mcp/  ",
	}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.SoulbeetMCPURL != "https://music.home/mcp" {
		t.Errorf("SoulbeetMCPURL = %q, want the trailing slash trimmed", cfg.SoulbeetMCPURL)
	}
}

func TestSoulbeetMCPURLRejectsRelativeEndpoints(t *testing.T) {
	cases := map[string]string{
		"no scheme":    "music.home/mcp",
		"no host":      "https:///mcp",
		"wrong scheme": "ftp://music.home/mcp",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			keyB64, _ := validKeyBase64()
			_, err := LoadFrom(makeLookup(map[string]string{
				"FLO_DATA_KEY":         keyB64,
				"FLO_SOULBEET_MCP_URL": value,
			}))
			if err == nil {
				t.Fatalf("LoadFrom accepted FLO_SOULBEET_MCP_URL=%q", value)
			}
			if !strings.Contains(err.Error(), "FLO_SOULBEET_MCP_URL") {
				t.Fatalf("error %q should name FLO_SOULBEET_MCP_URL", err.Error())
			}
		})
	}
}

func TestSoulbeetMCPURLIsRestartScoped(t *testing.T) {
	for _, def := range policyDefinitions() {
		if def.env != "FLO_SOULBEET_MCP_URL" {
			continue
		}
		if def.class != ClassRestart {
			t.Fatalf("class = %q, want restart (the caller is built once at boot)", def.class)
		}
		if def.kind != KindString {
			t.Fatalf("kind = %q, want string", def.kind)
		}
		return
	}
	t.Fatal("FLO_SOULBEET_MCP_URL is missing from the policy table")
}
