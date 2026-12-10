package mcp

import (
	"errors"
	"fmt"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

// Vault seals the bearer tokens and the PKCE verifier at rest with the
// deployment data key. The store only ever sees ciphertext.
type Vault struct {
	key []byte
}

// NewVault returns a vault for the 32-byte deployment data key.
func NewVault(key []byte) (*Vault, error) {
	if len(key) != auth.DataKeyLength {
		return nil, errors.New("mcp: vault requires the 32-byte data key")
	}
	return &Vault{key: append([]byte(nil), key...)}, nil
}

// Seal encrypts plaintext. An empty plaintext yields no blob.
func (v *Vault) Seal(plaintext string) ([]byte, error) {
	if v == nil || len(v.key) == 0 {
		return nil, errors.New("mcp: vault is not configured")
	}
	if plaintext == "" {
		return nil, nil
	}
	sealed, err := auth.Encrypt(v.key, []byte(plaintext))
	if err != nil {
		return nil, fmt.Errorf("mcp: seal: %w", err)
	}
	return sealed, nil
}

// Open decrypts a sealed blob. An empty blob yields an empty string.
func (v *Vault) Open(sealed []byte) (string, error) {
	if v == nil || len(v.key) == 0 {
		return "", errors.New("mcp: vault is not configured")
	}
	if len(sealed) == 0 {
		return "", nil
	}
	plaintext, err := auth.Decrypt(v.key, sealed)
	if err != nil {
		return "", fmt.Errorf("mcp: open: %w", err)
	}
	return string(plaintext), nil
}
