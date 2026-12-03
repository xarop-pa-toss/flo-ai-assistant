package gemini

import (
	"context"
	"fmt"
	"testing"

	"google.golang.org/genai"
)

func TestClassifyUpstreamErrorPrefersHTTPStatus(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"throttle 429 resource exhausted", genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED", Message: "Resource has been exhausted"}, CodeRateLimited},
		{"throttle 429 quota wording", fmt.Errorf("429 RESOURCE_EXHAUSTED: quota exceeded"), CodeRateLimited},
		{"quota 403", genai.APIError{Code: 403, Status: "PERMISSION_DENIED", Message: "quota exceeded"}, CodeQuotaExceeded},
		{"quota text", fmt.Errorf("prepayment credits are depleted"), CodeQuotaExceeded},
		{"deadline", context.DeadlineExceeded, CodeTimeout},
		{"wrapped deadline", fmt.Errorf("generate: %w", context.DeadlineExceeded), CodeTimeout},

		// The upstream status wins even when the body text points elsewhere.
		{"429 whose body says not found", genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED", Message: "model gemini-x is not found"}, CodeRateLimited},
		{"429 whose body says quota", genai.APIError{Code: 429, Status: "RESOURCE_EXHAUSTED", Message: "quota exceeded"}, CodeRateLimited},
		{"404 whose body says quota", genai.APIError{Code: 404, Status: "NOT_FOUND", Message: "quota exceeded for project"}, CodeModelRetired},
		{"404 whose body says rate limit", genai.APIError{Code: 404, Status: "NOT_FOUND", Message: "rate limit reached"}, CodeModelRetired},
		{"500 whose body says quota", genai.APIError{Code: 500, Status: "INTERNAL", Message: "quota backend failed"}, CodeUpstreamError},
		{"500 whose body says not found", genai.APIError{Code: 500, Status: "INTERNAL", Message: "not found"}, CodeUpstreamError},
		{"401", genai.APIError{Code: 401, Status: "UNAUTHENTICATED", Message: "not found"}, CodeQuotaExceeded},
		{"wrapped 429 whose body says not found", fmt.Errorf("generate: %w", genai.APIError{Code: 429, Message: "not found"}), CodeRateLimited},

		// Text-only errors must not invent a status from an arbitrary number.
		{"byte count 403 is not a status", fmt.Errorf("decode failed after 403 bytes"), CodeUpstreamError},
		{"byte count 404 is not a status", fmt.Errorf("read 404 bytes from the stream"), CodeUpstreamError},
		{"byte count 429 is not a status", fmt.Errorf("stream closed after 429 bytes"), CodeUpstreamError},
		{"embedded 1403 is not a status", fmt.Errorf("decode failed after 1403 bytes: not found"), CodeModelRetired},

		// Explicit status wording in text is honoured.
		{"status colon 429", fmt.Errorf("generate: status: 429 (throttled)"), CodeRateLimited},
		{"http 404", fmt.Errorf("HTTP 404: models/gemini-x is gone"), CodeModelRetired},
		{"http slash 503", fmt.Errorf("HTTP/1.1 503 Service Unavailable"), CodeUpstreamError},
		{"code equals 429", fmt.Errorf("rpc error: code = 429 quota"), CodeRateLimited},
		{"status 403 with not found text", fmt.Errorf("status: 403, model not found"), CodeQuotaExceeded},
		{"not found text only", fmt.Errorf("model gemini-x is not found"), CodeModelRetired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, message := ClassifyUpstreamError(tc.err)
			if code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
			if message == "" {
				t.Fatal("message is empty")
			}
		})
	}
}
