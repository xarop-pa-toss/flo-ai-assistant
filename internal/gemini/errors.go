package gemini

import (
	"context"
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
	CodeTimeout       = "timeout"
	CodeUpstreamError = "upstream_error"

	MessageModelRetired  = "the configured model is no longer available; update FLO_CHAT_MODEL / FLO_TTS_MODEL / FLO_LIVE_MODEL"
	MessageQuotaExceeded = "the Gemini project is out of credit; check AI Studio billing"
	MessageRateLimited   = "the Gemini request was rate limited; retry in a moment"
	MessageTimeout       = "the Gemini request timed out; retry in a moment"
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
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeTimeout, MessageTimeout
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
	if status == 0 {
		status = statusFromText(text)
	}
	containsAny := func(needles ...string) bool {
		for _, needle := range needles {
			if strings.Contains(text, needle) {
				return true
			}
		}
		return false
	}

	// A status the upstream actually returned always wins over the body text:
	// "model not found" on a 429 is throttling, and "quota" on a 404 is a
	// retired model. Google's 403 PERMISSION_DENIED is the billing/quota signal.
	switch {
	case status == 401 || status == 402 || status == 403:
		return CodeQuotaExceeded, MessageQuotaExceeded
	case status == 429:
		return CodeRateLimited, MessageRateLimited
	case status == 404:
		return CodeModelRetired, MessageModelRetired
	case status != 0:
		return CodeUpstreamError, MessageUpstreamError
	}

	// No status was parsed, so the message text is all there is.
	switch {
	case containsAny("no longer available", "not found", "is not supported"):
		return CodeModelRetired, MessageModelRetired
	case containsAny("resource_exhausted", "quota", "prepayment credits are depleted"):
		return CodeQuotaExceeded, MessageQuotaExceeded
	case containsAny("rate limit", "rate-limit", "too many requests"):
		return CodeRateLimited, MessageRateLimited
	default:
		return CodeUpstreamError, MessageUpstreamError
	}
}

// knownHTTPStatuses are the numeric statuses statusFromText may recover.
var knownHTTPStatuses = map[string]int{
	"400": 400, "401": 401, "402": 402, "403": 403, "404": 404,
	"408": 408, "409": 409, "429": 429, "500": 500, "502": 502,
	"503": 503, "504": 504,
}

// statusFromText recovers an HTTP status from an error flattened to a string,
// but only when the number is actually presented as one: "status: 429",
// "HTTP 404", "code = 429", or Google's "429 RESOURCE_EXHAUSTED". A bare
// number such as the byte count in "decode failed after 403 bytes" is ignored,
// so text alone never invents a status it does not have.
func statusFromText(text string) int {
	lower := strings.ToLower(text)
	for i := 0; i+3 <= len(lower); i++ {
		status, ok := knownHTTPStatuses[lower[i:i+3]]
		if !ok {
			continue
		}
		// Only a standalone three-digit token counts, not part of a longer
		// number such as 1403 or 4030.
		if i > 0 && isASCIIDigit(lower[i-1]) {
			continue
		}
		if i+3 < len(lower) && isASCIIDigit(lower[i+3]) {
			continue
		}
		if statusWordBefore(lower[:i]) || statusWordAfter(lower[i+3:]) {
			return status
		}
	}
	return 0
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// statusWordBefore reports whether prefix ends with an explicit status word
// (and its separators) directly in front of a number.
func statusWordBefore(prefix string) bool {
	trimmed := strings.TrimRight(prefix, " \t\r\n:=#-/([{\"'")
	if trimmed == "" {
		return false
	}
	last := trimmed
	if idx := strings.LastIndexAny(trimmed, " \t\r\n,;|"); idx >= 0 {
		last = trimmed[idx+1:]
	}
	if strings.HasPrefix(last, "http/") {
		return true
	}
	switch last {
	case "status", "status_code", "code", "http", "http_status", "error":
		return true
	}
	return false
}

// statusWordAfter reports whether suffix starts with a gRPC status name, which
// is how Google presents a flattened error ("429 RESOURCE_EXHAUSTED").
func statusWordAfter(suffix string) bool {
	trimmed := strings.TrimLeft(suffix, " \t\r\n:=#-/([{\"'")
	word := trimmed
	if idx := strings.IndexAny(trimmed, " \t\r\n,;:.)]}"); idx >= 0 {
		word = trimmed[:idx]
	}
	switch word {
	case "resource_exhausted", "permission_denied", "not_found", "unavailable",
		"internal", "deadline_exceeded", "invalid_argument", "unauthenticated",
		"failed_precondition", "aborted", "canceled":
		return true
	}
	return false
}
