package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

// DataKeyLength is the required AES-256 key size.
const DataKeyLength = 32

var (
	// ErrNoDataKey reports that FLO_DATA_KEY was not configured.
	ErrNoDataKey = errors.New("auth: no data key configured")
	// ErrInvalidDataKey reports a key with the wrong length.
	ErrInvalidDataKey = errors.New("auth: data key must be 32 bytes")
	// ErrDecrypt is returned for any authentication-tag failure; it never
	// includes the underlying GCM detail.
	ErrDecrypt = errors.New("auth: decryption failed")
)

// Encrypt seals plaintext with AES-256-GCM using a random 12-byte nonce prefix.
// The returned blob is nonce || ciphertext.
func Encrypt(key, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, ErrDecrypt
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt opens a blob produced by Encrypt. Authentication failures return the
// generic ErrDecrypt so callers cannot distinguish tamper causes.
func Decrypt(key, blob []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(blob) < nonceSize {
		return nil, ErrDecrypt
	}
	nonce, ciphertext := blob[:nonceSize], blob[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) == 0 {
		return nil, ErrNoDataKey
	}
	if len(key) != DataKeyLength {
		return nil, ErrInvalidDataKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrDecrypt
	}
	return cipher.NewGCM(block)
}
