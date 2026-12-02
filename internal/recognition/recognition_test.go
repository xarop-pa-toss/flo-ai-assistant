package recognition

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
)

func TestResolveHint(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name          string
		result        RecognitionResult
		minConfidence float64
		want          string
	}{
		{
			name: "consented_high_confidence",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      0.92,
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.80,
			want:          "u_owner",
		},
		{
			name: "low_confidence_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      0.65,
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.80,
			want:          auth.RoleGuest,
		},
		{
			name: "unconsented_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      0.99,
				Modality:        ModalityFace,
				CapturedAt:      now,
				Consented:       false,
			},
			minConfidence: 0.80,
			want:          auth.RoleGuest,
		},
		{
			name: "empty_candidate_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "",
				Confidence:      0.99,
				Modality:        ModalityUnknown,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.50,
			want:          auth.RoleGuest,
		},
		{
			name: "whitespace_candidate_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "   ",
				Confidence:      0.99,
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.50,
			want:          auth.RoleGuest,
		},
		{
			name: "nan_confidence_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      math.NaN(),
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.50,
			want:          auth.RoleGuest,
		},
		{
			name: "pos_inf_confidence_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      math.Inf(1),
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.50,
			want:          auth.RoleGuest,
		},
		{
			name: "neg_inf_confidence_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      math.Inf(-1),
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: 0.50,
			want:          auth.RoleGuest,
		},
		{
			name: "nan_min_confidence_falls_back_to_guest",
			result: RecognitionResult{
				CandidateUserID: "u_owner",
				Confidence:      0.99,
				Modality:        ModalityVoice,
				CapturedAt:      now,
				Consented:       true,
			},
			minConfidence: math.NaN(),
			want:          auth.RoleGuest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.result.ResolveHint(tc.minConfidence); got != tc.want {
				t.Fatalf("ResolveHint() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecognitionNeverAuthorizesPrivateAccess(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	hint := RecognitionResult{
		CandidateUserID: "u_owner",
		Confidence:      0.99,
		Modality:        ModalityVoice,
		CapturedAt:      now,
		Consented:       true,
	}

	candidate := hint.ResolveHint(0.80)
	if candidate != "u_owner" {
		t.Fatalf("expected hint candidate u_owner, got %q", candidate)
	}

	// A session seeded only from recognition has zero AuthorizedAt.
	hintOnlySession := auth.AuthSession{
		ID:        "sess_hint",
		UserID:    candidate,
		Role:      auth.RoleOwner,
		DeviceID:  "tablet-1",
		Mode:      auth.ModeDialogue,
		ExpiresAt: now.Add(time.Hour),
	}

	if hintOnlySession.AllowsAt(true, now) {
		t.Fatal("recognition hint alone must never authorize private data access")
	}
}

func TestRecognitionResultJSONContract(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	r := RecognitionResult{
		CandidateUserID: "u_wife",
		Confidence:      0.88,
		Modality:        ModalityVoice,
		CapturedAt:      now,
		Consented:       true,
	}

	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	want := `{"candidateUserId":"u_wife","confidence":0.88,"modality":"voice","capturedAt":"2026-12-02T12:00:00Z","consented":true}`
	if string(raw) != want {
		t.Fatalf("json = %s, want %s", string(raw), want)
	}
}
