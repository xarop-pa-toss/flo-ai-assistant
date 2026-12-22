package music

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// TrackTokenTTL bounds how long one play URL stays valid. The browser
	// starts the stream within seconds of music.play, so five minutes is
	// generous without leaving a replayable private URL in history.
	TrackTokenTTL = 5 * time.Minute
	// AlbumTrackTokenTTL bounds the signed URLs of an album queue. Later
	// tracks start many minutes after music.play, so the album URLs need a
	// longer life; they are still bound to one track, member and device, and
	// tool details are never restored from history.
	AlbumTrackTokenTTL = 2 * time.Hour
	// trackTokenLabel separates the playlist signing key from the other
	// FLO_DATA_KEY uses (credential encryption) so one key never serves two
	// cryptographic purposes.
	trackTokenLabel = "flo/music-track-token/v1"
	// trackTokenVersion allows a future format change to fail closed.
	trackTokenVersion  byte = 1
	maxTrackTokenBytes      = 1024
)

var (
	// ErrTrackToken reports any token that does not prove the requested
	// track: malformed, tampered, bound to someone else, or expired. Callers
	// must answer with the same error they use for an unauthenticated
	// request, so a probe learns nothing about why it failed.
	ErrTrackToken = errors.New("music: invalid track token")
)

// TrackTokenKey derives the signing key from the deployment data key. An
// empty data key yields no key at all, and signing then fails closed.
func TrackTokenKey(dataKey []byte) []byte {
	if len(dataKey) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, dataKey)
	mac.Write([]byte(trackTokenLabel))
	return mac.Sum(nil)
}

// SignTrackToken returns the query token for one remote track and one actor.
// The payload binds the track, user, and device so a copied URL cannot be
// replayed on another track, by another member, or from another device.
func SignTrackToken(key []byte, trackID, userID, deviceID string, expiry time.Time) (string, error) {
	if len(key) == 0 {
		return "", ErrTrackToken
	}
	if strings.TrimSpace(trackID) == "" {
		return "", ErrTrackToken
	}
	payload := encodeTrackTokenPayload(trackID, userID, deviceID, expiry.Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// VerifyTrackToken checks the token against the request the server received.
// It is constant-time on the signature and returns ErrTrackToken for every
// mismatch, so callers answer with one 401 shape.
func VerifyTrackToken(key []byte, token, trackID, userID, deviceID string, now time.Time) error {
	if len(key) == 0 || len(token) > maxTrackTokenBytes {
		return ErrTrackToken
	}
	sep := strings.LastIndexByte(token, '.')
	if sep <= 0 || sep == len(token)-1 {
		return ErrTrackToken
	}
	payload, signature := token[:sep], token[sep+1:]
	want, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || len(want) != sha256.Size {
		return ErrTrackToken
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	if !hmac.Equal(want, mac.Sum(nil)) {
		return ErrTrackToken
	}
	gotTrack, gotUser, gotDevice, expiry, err := decodeTrackTokenPayload(payload)
	if err != nil {
		return ErrTrackToken
	}
	if gotTrack != trackID || gotUser != userID || gotDevice != deviceID {
		return ErrTrackToken
	}
	if now.Unix() >= expiry {
		return ErrTrackToken
	}
	return nil
}

// encodeTrackTokenPayload builds a field-delimited, versioned payload. Each
// free-form field is base64url so the separators cannot be forged.
func encodeTrackTokenPayload(trackID, userID, deviceID string, expiry int64) string {
	fields := []string{
		strconv.Itoa(int(trackTokenVersion)),
		base64.RawURLEncoding.EncodeToString([]byte(trackID)),
		base64.RawURLEncoding.EncodeToString([]byte(userID)),
		base64.RawURLEncoding.EncodeToString([]byte(deviceID)),
		strconv.FormatInt(expiry, 10),
	}
	return strings.Join(fields, ".")
}

func decodeTrackTokenPayload(payload string) (trackID, userID, deviceID string, expiry int64, err error) {
	fields := strings.Split(payload, ".")
	if len(fields) != 5 {
		return "", "", "", 0, ErrTrackToken
	}
	version, convErr := strconv.Atoi(fields[0])
	if convErr != nil || byte(version) != trackTokenVersion {
		return "", "", "", 0, ErrTrackToken
	}
	decoded := make([]string, 3)
	for i := range decoded {
		raw, decodeErr := base64.RawURLEncoding.DecodeString(fields[1+i])
		if decodeErr != nil {
			return "", "", "", 0, ErrTrackToken
		}
		decoded[i] = string(raw)
	}
	expiry, convErr = strconv.ParseInt(fields[4], 10, 64)
	if convErr != nil {
		return "", "", "", 0, ErrTrackToken
	}
	return decoded[0], decoded[1], decoded[2], expiry, nil
}
