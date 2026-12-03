package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 64 * 1024 // KiB (64 MiB)
	argonTime    = 3
	argonThreads = 2
	argonSaltLen = 16
	argonKeyLen  = 32

	minPINLength = 4
	maxPINLength = 12
)

var (
	// ErrInvalidPIN reports a PIN that is not 4-12 digits.
	ErrInvalidPIN = errors.New("auth: PIN must be 4 to 12 digits")
	// ErrInvalidHash reports a malformed or unsupported PIN hash.
	ErrInvalidHash = errors.New("auth: invalid PIN hash")
)

var pinPattern = regexp.MustCompile(`^[0-9]+$`)

// ValidatePIN enforces the household PIN shape: digits only, 4-12 characters.
func ValidatePIN(pin string) error {
	if len(pin) < minPINLength || len(pin) > maxPINLength || !pinPattern.MatchString(pin) {
		return ErrInvalidPIN
	}
	return nil
}

// HashPIN derives an argon2id hash encoded as
// $argon2id$v=19$m=65536,t=3,p=2$<std-b64 salt>$<std-b64 key>.
func HashPIN(pin string) (string, error) {
	if err := ValidatePIN(pin); err != nil {
		return "", err
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate PIN salt: %w", err)
	}
	key := argon2.IDKey([]byte(pin), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.StdEncoding.EncodeToString(salt),
		base64.StdEncoding.EncodeToString(key),
	), nil
}

// PINHash derives an argon2id hash for pin. It is the contract name for
// HashPIN and shares the same 4-12 digit validation.
func PINHash(pin string) (string, error) {
	return HashPIN(pin)
}

// VerifyPIN reports whether pin matches hash. A malformed hash returns
// ErrInvalidHash; a well-formed hash with the wrong PIN returns (false, nil).
// Comparison is constant time.
func VerifyPIN(hash, pin string) (bool, error) {
	if err := ValidatePIN(pin); err != nil {
		return false, err
	}
	memory, timeCost, threads, salt, want, err := decodePINHash(hash)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pin), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func decodePINHash(hash string) (memory, timeCost uint32, threads uint8, salt, key []byte, err error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}
	if parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}

	if _, scanErr := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); scanErr != nil {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}
	if memory == 0 || timeCost == 0 || threads == 0 {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}

	salt, err = base64.StdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}
	key, err = base64.StdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 {
		return 0, 0, 0, nil, nil, ErrInvalidHash
	}
	return memory, timeCost, threads, salt, key, nil
}
