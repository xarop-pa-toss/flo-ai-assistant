package gemini

import (
	"errors"
	"strings"

	"google.golang.org/genai"
)

// Typed upstream failure codes and the operator-facing messages that go with
// them. The messages name the environment variable to fix where relevant and
// never include the API key or the raw response body.
const (
	CodeModelRetired  = "model_retired"
	CodeQuotaExceeded = "quota_exceeded"
	CodeRateLimited   = "rate_limited"
	CodeUpstreamError = "upstream_error"

	MessageModelRetired  = "the configured model is no longer available; update FLO_CHAT_MODEL / FLO_TTS_MODEL / FLO_LIVE_MODEL"
	MessageQuotaExceeded = "the Gemini project is out of credit; check AI Studio billing"
	MessageRateLimited   = "the Gemini request was rate limited; retry in a moment"
	MessageUpstreamError = "the Gemini request failed upstream; check the server logs for details"
)

// ClassifyUpstreamError maps a Gemini SDK error to a stable code and an
// operator-actionable message. HTTP status comes from genai.APIError when the
// SDK wrapped one; otherwise the string form is matched so errors that were
// re-wrapped or projected into a websocket close still classify correctly.
func ClassifyUpstreamError(err error) (code, message string) {
	if err == nil {
		return "", ""
	}

	status := 0
	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		status = apiErr.Code
	} else {
		var apiErrPtr *genai.APIError
		if errors.As(err, &apiErrPtr) && apiErrPtr != nil {
			status = apiErrPtr.Code
		}
	}

	text := strings.ToLower(err.Error())
	containsAny := func(needles ...string) bool {
		for _, needle := range needles {
			if strings.Contains(text, needle) {
				return true
			}
		}
		return false
	}

	switch {
	case status == 404 || containsAny("no longer available", "not found", "is not supported"):
		return CodeModelRetired, MessageModelRetired
	case status == 402 || containsAny("resource_exhausted", "prepayment credits are depleted"):
		return CodeQuotaExceeded, MessageQuotaExceeded
	case status == 429 || containsAny("rate limit", "rate-limit", "too many requests"):
		return CodeRateLimited, MessageRateLimited
	default:
		return CodeUpstreamError, MessageUpstreamError
	}
}
