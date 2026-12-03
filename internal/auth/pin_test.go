package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestPINHashRoundTripAndWrongPIN(t *testing.T) {
	hash, err := HashPIN("4821")
	if err != nil {
		t.Fatalf("HashPIN: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("hash = %q, want argon2id m=65536,t=3,p=2 prefix", hash)
	}

	ok, err := VerifyPIN(hash, "4821")
	if err != nil || !ok {
		t.Fatalf("VerifyPIN correct = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = VerifyPIN(hash, "4822")
	if err != nil {
		t.Fatalf("VerifyPIN wrong returned error: %v", err)
	}
	if ok {
		t.Fatal("VerifyPIN accepted a wrong PIN")
	}
}

func TestPINValidationBoundsAndDigitsOnly(t *testing.T) {
	for _, pin := range []string{"123", "1234567890123", "12a4", "12 4", ""} {
		if err := ValidatePIN(pin); !errors.Is(err, ErrInvalidPIN) {
			t.Errorf("ValidatePIN(%q) = %v, want ErrInvalidPIN", pin, err)
		}
	}
	for _, pin := range []string{"1234", "123456789012"} {
		if err := ValidatePIN(pin); err != nil {
			t.Errorf("ValidatePIN(%q) = %v, want nil", pin, err)
		}
	}
}

func TestVerifyPINRejectsMalformedHashes(t *testing.T) {
	hashes := []string{
		"",
		"plaintext",
		"$argon2id$v=19$m=65536,t=3,p=2$not-base64$not-base64",
		"$argon2i$v=19$m=65536,t=3,p=2$c2FsdHNhbHRzYWx0c2E=$a2V5",
		"$argon2id$v=19$m=bad,t=3,p=2$c2FsdHNhbHRzYWx0c2E=$a2V5",
		"$argon2id$v=19$m=65536,t=3,p=2$c2FsdA=$a2V5",
	}
	for _, hash := range hashes {
		ok, err := VerifyPIN(hash, "4821")
		if ok {
			t.Errorf("VerifyPIN(%q) accepted malformed hash", hash)
		}
		if !errors.Is(err, ErrInvalidHash) {
			t.Errorf("VerifyPIN(%q) error = %v, want ErrInvalidHash", hash, err)
		}
	}
}
