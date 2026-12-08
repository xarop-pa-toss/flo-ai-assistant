package testutil

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
)

// ValidDataKey returns a deterministic 32-byte standard base64 key for tests.
func ValidDataKey() string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, config.DataKeyLength))
}

// TestConfig returns a valid Config pointing at webDir with safe test defaults.
func TestConfig(webDir string) config.Config {
	return config.Config{
		Addr:           ":3000",
		DBPath:         ":memory:",
		WebDir:         webDir,
		AuthTTL:        config.DefaultAuthTTL,
		ChatModel:      config.DefaultChatModel,
		GuestModel:     config.DefaultGuestModel,
		GuestLiveModel: config.DefaultGuestLiveModel,
		TTSModel:       config.DefaultTTSModel,
		LiveModel:      config.DefaultLiveModel,
		TTSVoice:       config.DefaultTTSVoice,
		TTSEnabled:     config.DefaultTTSEnabled,
		LiveGrounding:  config.DefaultLiveGrounding,
		LiveTools:      config.DefaultLiveTools,
		DataKey:        bytes.Repeat([]byte{0x42}, config.DataKeyLength),
	}
}

// NewTempWebDir creates a temporary web asset directory populated with files.
func NewTempWebDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	return dir
}
