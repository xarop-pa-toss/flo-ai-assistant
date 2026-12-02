package recognition

import (
	"math"
	"strings"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

const (
	ModalityVoice   = "voice"
	ModalityFace    = "face"
	ModalityPTT     = "ptt"
	ModalityUnknown = "unknown"
)

// RecognitionResult is an untrusted hint produced by local recognition.
// It never grants authorization for private data.
type RecognitionResult struct {
	CandidateUserID string    `json:"candidateUserId,omitempty"`
	Confidence      float64   `json:"confidence"`
	Modality        string    `json:"modality"` // voice | face | ptt | unknown
	CapturedAt      time.Time `json:"capturedAt"`
	Consented       bool      `json:"consented"`
}

// ResolveHint resolves a recognition hint to either the candidate user ID or
// "guest" when consent is absent, candidate ID is empty, or confidence is below
// minConfidence.
func (r RecognitionResult) ResolveHint(minConfidence float64) string {
	if !r.Consented ||
		strings.TrimSpace(r.CandidateUserID) == "" ||
		math.IsNaN(r.Confidence) ||
		math.IsInf(r.Confidence, 0) ||
		math.IsNaN(minConfidence) ||
		math.IsInf(minConfidence, 0) ||
		r.Confidence < minConfidence {
		return auth.RoleGuest
	}
	return r.CandidateUserID
}
