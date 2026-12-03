package auth

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func testDataKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, DataKeyLength)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	return key
}

func TestAESGCMRoundTripAndFreshNonce(t *testing.T) {
	key := testDataKey(t)
	plaintext := []byte("per-user tool credential")

	a, err := Encrypt(key, plaintext)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	b, err := Encrypt(key, plaintext)
	if err != nil {
		t.Fatalf("Encrypt second: %v", err)
	}
	if bytes.Equal(a[:12], b[:12]) {
		t.Fatal("two encryptions reused the same nonce")
	}

	got, err := Decrypt(key, a)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("Decrypt = %q, want %q", got, plaintext)
	}
}

func TestAESGCMTamperAndWrongKeyReturnGenericError(t *testing.T) {
	key := testDataKey(t)
	blob, err := Encrypt(key, []byte("secret"))
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := Decrypt(key, tampered); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("tampered Decrypt error = %v, want ErrDecrypt", err)
	}

	nonceTampered := append([]byte(nil), blob...)
	nonceTampered[0] ^= 0x01
	if _, err := Decrypt(key, nonceTampered); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("nonce-tampered Decrypt error = %v, want ErrDecrypt", err)
	}

	if _, err := Decrypt(testDataKey(t), blob); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong-key Decrypt error = %v, want ErrDecrypt", err)
	}

	if _, err := Decrypt(key, blob[:11]); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("short Decrypt error = %v, want ErrDecrypt", err)
	}
}

func TestAESGCMRequires32ByteKey(t *testing.T) {
	if _, err := Encrypt(nil, []byte("x")); !errors.Is(err, ErrNoDataKey) {
		t.Fatalf("nil key error = %v, want ErrNoDataKey", err)
	}
	if _, err := Encrypt([]byte("short"), []byte("x")); !errors.Is(err, ErrInvalidDataKey) {
		t.Fatalf("short key error = %v, want ErrInvalidDataKey", err)
	}
	if _, err := Decrypt(make([]byte, 31), []byte("x")); !errors.Is(err, ErrInvalidDataKey) {
		t.Fatalf("short decrypt key error = %v, want ErrInvalidDataKey", err)
	}
}
