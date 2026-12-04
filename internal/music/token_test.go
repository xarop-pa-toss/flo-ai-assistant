package music_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
)

func testTokenKey() []byte {
	return musiclib.TrackTokenKey([]byte("0123456789abcdef0123456789abcdef"))
}

func TestTrackTokenRoundTrip(t *testing.T) {
	key := testTokenKey()
	expiry := time.Now().Add(musiclib.TrackTokenTTL)
	token, err := musiclib.SignTrackToken(key, "trk_1", "u_owner", "dev_owner", expiry)
	if err != nil {
		t.Fatalf("SignTrackToken: %v", err)
	}
	if err := musiclib.VerifyTrackToken(key, token, "trk_1", "u_owner", "dev_owner", time.Now()); err != nil {
		t.Fatalf("VerifyTrackToken(valid) = %v", err)
	}
}

func TestTrackTokenRejectsEverythingElse(t *testing.T) {
	key := testTokenKey()
	expiry := time.Now().Add(musiclib.TrackTokenTTL)
	token, err := musiclib.SignTrackToken(key, "trk_1", "u_owner", "dev_owner", expiry)
	if err != nil {
		t.Fatalf("SignTrackToken: %v", err)
	}

	cases := []struct {
		name     string
		token    string
		trackID  string
		userID   string
		deviceID string
		now      time.Time
	}{
		{"wrong track", token, "trk_2", "u_owner", "dev_owner", time.Now()},
		{"wrong user", token, "trk_1", "u_wife", "dev_owner", time.Now()},
		{"wrong device", token, "trk_1", "u_owner", "dev_wife", time.Now()},
		{"expired", token, "trk_1", "u_owner", "dev_owner", expiry},
		{"tampered payload", "A" + token[1:], "trk_1", "u_owner", "dev_owner", time.Now()},
		{"tampered signature", token[:len(token)-1] + differentLastByte(token), "trk_1", "u_owner", "dev_owner", time.Now()},
		{"truncated", token[:len(token)/2], "trk_1", "u_owner", "dev_owner", time.Now()},
		{"empty", "", "trk_1", "u_owner", "dev_owner", time.Now()},
		{"oversized", strings.Repeat("a", 2048), "trk_1", "u_owner", "dev_owner", time.Now()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := musiclib.VerifyTrackToken(key, tc.token, tc.trackID, tc.userID, tc.deviceID, tc.now)
			if !errors.Is(err, musiclib.ErrTrackToken) {
				t.Fatalf("VerifyTrackToken(%s) = %v, want ErrTrackToken", tc.name, err)
			}
		})
	}
}

func TestTrackTokenFailsClosedWithoutAKey(t *testing.T) {
	var empty []byte
	if key := musiclib.TrackTokenKey(empty); key != nil {
		t.Fatalf("TrackTokenKey(nil) = %v, want nil", key)
	}
	if _, err := musiclib.SignTrackToken(nil, "trk_1", "u_owner", "dev_owner", time.Now().Add(time.Minute)); err == nil {
		t.Fatal("SignTrackToken accepted a nil key")
	}
	if err := musiclib.VerifyTrackToken(nil, "v1.x.y.z.1.sig", "trk_1", "u_owner", "dev_owner", time.Now()); !errors.Is(err, musiclib.ErrTrackToken) {
		t.Fatalf("VerifyTrackToken(nil key) = %v, want ErrTrackToken", err)
	}
}

func TestTrackTokenKeyIsDomainSeparated(t *testing.T) {
	dataKey := []byte("0123456789abcdef0123456789abcdef")
	key := musiclib.TrackTokenKey(dataKey)
	if len(key) != 32 {
		t.Fatalf("TrackTokenKey length = %d, want 32", len(key))
	}
	if string(key) == string(dataKey) {
		t.Fatal("TrackTokenKey returned the data key itself")
	}
	if string(key) != string(testTokenKey()) {
		t.Fatal("TrackTokenKey is not deterministic for the same data key")
	}
}

// differentLastByte flips the final signature character so the HMAC no longer
// matches while the token stays well-formed.
func differentLastByte(token string) string {
	last := token[len(token)-1]
	if last == 'A' {
		return "B"
	}
	return "A"
}
