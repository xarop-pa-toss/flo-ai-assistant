package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

// ErrCredentialMissing means no stored credential exists for that user and
// provider.
var ErrCredentialMissing = errors.New("tools: credential missing")

// ErrCredentialUnreadable is deliberately generic: it must not reveal whether
// the stored ciphertext was corrupt, truncated, or encrypted with a different
// data key.
var ErrCredentialUnreadable = errors.New("tools: credential unreadable")

// CredentialStore is the narrow persistence dependency used by Resolver.
type CredentialStore interface {
	GetCredential(ctx context.Context, userID, provider string) ([]byte, error)
}

// Resolver decrypts per-user credentials on demand. The plaintext is returned
// only to the adapter that requested it; callers must never place it in a
// ToolResult, log line, or spoken summary.
type Resolver struct {
	store CredentialStore
	key   []byte
}

// NewResolver returns a resolver using the supplied data key.
func NewResolver(store CredentialStore, key []byte) *Resolver {
	return &Resolver{store: store, key: append([]byte(nil), key...)}
}

// Resolve returns the plaintext credential for userID/provider.
func (r *Resolver) Resolve(ctx context.Context, userID, provider string) (string, error) {
	if r == nil || r.store == nil || len(r.key) == 0 {
		return "", ErrCredentialMissing
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(provider) == "" {
		return "", ErrCredentialMissing
	}
	blob, err := r.store.GetCredential(ctx, userID, provider)
	if err != nil {
		if errors.Is(err, auth.ErrDecrypt) {
			return "", ErrCredentialUnreadable
		}
		return "", fmt.Errorf("%w: %s/%s", ErrCredentialMissing, userID, provider)
	}
	if len(blob) == 0 {
		return "", ErrCredentialMissing
	}
	plaintext, err := auth.Decrypt(r.key, blob)
	if err != nil {
		return "", ErrCredentialUnreadable
	}
	if len(bytes.TrimSpace(plaintext)) == 0 {
		return "", ErrCredentialMissing
	}
	return string(plaintext), nil
}
