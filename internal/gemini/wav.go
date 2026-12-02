package gemini

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"mime"
	"strconv"
	"strings"
)

const (
	// DefaultTTSSampleRate is the default sample rate in Hz for Gemini TTS PCM output.
	DefaultTTSSampleRate = 24000
	// MaxWAVSampleRate is the highest sample rate accepted by the WAV encoder.
	// Larger values would overflow the uint32 byteRate field for wider streams.
	MaxWAVSampleRate = 384000
	wavHeaderSize    = 44
)

// ErrUnsupportedWAVFormat indicates the payload's WAV parameters cannot be
// represented by Flo's mono PCM16 container.
var ErrUnsupportedWAVFormat = errors.New("unsupported wav format")

// IsWAV reports whether data begins with a valid RIFF/WAVE header.
func IsWAV(data []byte) bool {
	return len(data) >= 12 &&
		bytes.Equal(data[0:4], []byte("RIFF")) &&
		bytes.Equal(data[8:12], []byte("WAVE"))
}

// EnsureWAV returns valid WAV bytes from a Gemini TTS audio blob.
// If the payload is already WAV (by MIME type or RIFF/WAVE header), it is returned as-is.
// If the payload is raw PCM16 mono (audio/L16 or audio/pcm), it is wrapped with a 44-byte RIFF/WAVE header.
// Only mono PCM16 is supported: a channels parameter other than "1" is rejected.
func EnsureWAV(data []byte, mimeType string) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty audio payload")
	}

	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(mimeType))
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(mimeType))
	} else {
		mediaType = strings.ToLower(mediaType)
	}

	if IsWAV(data) || mediaType == "audio/wav" || mediaType == "audio/x-wav" {
		if !IsWAV(data) {
			return nil, errors.New("audio/wav payload missing RIFF/WAVE header")
		}
		out := make([]byte, len(data))
		copy(out, data)
		return out, nil
	}

	if mediaType == "audio/l16" || mediaType == "audio/pcm" || mediaType == "" {
		sampleRate := DefaultTTSSampleRate
		if rawRate, ok := params["rate"]; ok && rawRate != "" {
			if parsed, parseErr := strconv.Atoi(strings.TrimSpace(rawRate)); parseErr == nil && parsed > 0 {
				sampleRate = parsed
			}
		}
		if rawChannels, ok := params["channels"]; ok && strings.TrimSpace(rawChannels) != "1" {
			return nil, fmt.Errorf("%w: only mono PCM16 is supported (channels=%q)", ErrUnsupportedWAVFormat, rawChannels)
		}
		return EncodePCM16MonoWAV(data, sampleRate)
	}

	return nil, fmt.Errorf("unsupported TTS audio MIME type %q", mimeType)
}

// EncodePCM16MonoWAV wraps raw little-endian 16-bit mono PCM samples in a
// 44-byte RIFF/WAVE container header.
func EncodePCM16MonoWAV(pcm []byte, sampleRate int) ([]byte, error) {
	if sampleRate <= 0 {
		return nil, fmt.Errorf("invalid sample rate %d", sampleRate)
	}
	if sampleRate > MaxWAVSampleRate {
		return nil, fmt.Errorf("%w: sample rate %d exceeds %d Hz", ErrUnsupportedWAVFormat, sampleRate, MaxWAVSampleRate)
	}
	if uint64(len(pcm)) > math.MaxUint32-36 {
		return nil, errors.New("PCM payload exceeds WAV 4 GiB size limit")
	}

	const (
		numChannels   uint16 = 1
		bitsPerSample uint16 = 16
	)
	dataLen := uint32(len(pcm))
	byteRate := uint32(sampleRate) * uint32(numChannels) * uint32(bitsPerSample/8)
	blockAlign := numChannels * (bitsPerSample / 8)

	buf := make([]byte, wavHeaderSize+len(pcm))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataLen)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)  // AudioFormat: PCM
	binary.LittleEndian.PutUint16(buf[22:24], numChannels)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], byteRate)
	binary.LittleEndian.PutUint16(buf[32:34], blockAlign)
	binary.LittleEndian.PutUint16(buf[34:36], bitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataLen)
	copy(buf[wavHeaderSize:], pcm)
	return buf, nil
}
