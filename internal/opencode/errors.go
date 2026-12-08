package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
)

// Stable failure codes returned by ClassifyError.
const (
	codeModelUnavailable = "model_unavailable"
	codeRateLimited      = "rate_limited"
	codeQuotaExceeded    = "quota_exceeded"
	codeUnauthorized     = "unauthorized"
	codeTimeout          = "timeout"
	codeUpstreamError    = "upstream_error"
)

// Error is an OpenCode request failure. Status is 0 for local and transport
// errors; Body carries the raw upstream response (bounded) so callers can log
// it, but Error() never includes the API key or request headers.
type Error struct {
	Status  int    // HTTP status, 0 for transport errors
	Code    string // see ClassifyError
	Message string
	Body    string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return "opencode: <nil>"
	}
	code := e.Code
	if code == "" {
		code = codeUpstreamError
	}
	msg := e.Message
	if msg == "" {
		msg = "request failed"
	}
	if e.Status != 0 {
		return fmt.Sprintf("opencode: %s (HTTP %d): %s", code, e.Status, msg)
	}
	return fmt.Sprintf("opencode: %s: %s", code, msg)
}

// ClassifyError maps any error returned by this package to a stable code and
// whether retrying (possibly with a different model) is worthwhile.
//
// Codes: "model_unavailable", "rate_limited", "quota_exceeded",
// "unauthorized", "timeout", "upstream_error".
func ClassifyError(err error) (code string, retryable bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return codeTimeout, true
	}
	if errors.Is(err, context.Canceled) {
		return codeUpstreamError, false
	}

	var apiErr *Error
	if errors.As(err, &apiErr) {
		code = apiErr.Code
		if code == "" {
			code = classifyStatus(apiErr.Status, []byte(apiErr.Body))
		}
		return code, retryableCode(code)
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return codeTimeout, true
	}
	return codeUpstreamError, true
}

func retryableCode(code string) bool {
	switch code {
	case codeModelUnavailable, codeRateLimited, codeTimeout, codeUpstreamError:
		return true
	default:
		return false
	}
}

// newHTTPError builds an *Error from a non-2xx response, classifying the
// status and, for 400s, the Go "isn't included" message.
func newHTTPError(status int, body []byte) *Error {
	code := classifyStatus(status, body)
	return &Error{
		Status:  status,
		Code:    code,
		Message: errorMessage(body),
		Body:    truncateBody(body),
	}
}

// classifyStatus maps a status and body to a stable code. A 400 whose body
// says the model is not included in OpenCode Go is the provider's only signal
// for a removed model, so it must win over the generic 400 mapping.
func classifyStatus(status int, body []byte) string {
	switch status {
	case 401, 403:
		return codeUnauthorized
	case 402:
		return codeQuotaExceeded
	case 429:
		return codeRateLimited
	case 408, 504:
		return codeTimeout
	}
	text := strings.ToLower(string(body))
	if strings.Contains(text, "isn't included in opencode go") ||
		strings.Contains(text, "is not included in opencode go") {
		return codeModelUnavailable
	}
	return codeUpstreamError
}

// errorMessage extracts the human-readable message from an OpenAI-compatible
// error body, tolerating both {"error":{"message":...}} and {"message":...}.
func errorMessage(body []byte) string {
	var env struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err == nil {
		if env.Error.Message != "" {
			return env.Error.Message
		}
		if env.Message != "" {
			return env.Message
		}
	}
	if s := truncateBody(body); s != "" {
		return s
	}
	return "request failed"
}

// transportError wraps a failure that never produced an HTTP response.
func transportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: codeTimeout, Message: "request to OpenCode timed out"}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Code: codeTimeout, Message: "request to OpenCode timed out"}
	}
	return &Error{Code: codeUpstreamError, Message: "request to OpenCode failed: " + err.Error()}
}
