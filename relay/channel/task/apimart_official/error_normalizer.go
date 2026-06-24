package apimart_official

import (
	"errors"
	"net/http"
	"strings"
)

// Official error-type vocabulary (PRD D9). Mirrors the self-operated channel's
// 6 classes so operators see a consistent taxonomy across both APIMart channels.
const (
	ErrTypeTimeout          = "apimart_timeout"
	ErrTypeFailed           = "apimart_failed"
	ErrTypeSubmitError      = "apimart_submit_error"
	ErrTypeUpstreamError    = "apimart_upstream_error"
	ErrTypeNetworkError     = "apimart_network_error"
	ErrTypeMalformed        = "apimart_malformed_response"
)

// httpStatusForErrorType maps an error type to its HTTP status. timeout -> 504,
// everything else -> 502.
func httpStatusForErrorType(etype string) int {
	if etype == ErrTypeTimeout {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// classifyError inspects an error (by sentinel + message keywords) and returns
// one of the 6 error types. Order matters: more specific checks first.
func classifyError(err error, _ string) string {
	if err == nil {
		return ErrTypeFailed
	}
	// Explicit timeout sentinel.
	if errors.Is(err, timeoutError) {
		return ErrTypeTimeout
	}
	// Empty-result / task-failed (upstream-initiated terminal failures).
	if errors.Is(err, ErrEmptyResult) {
		return ErrTypeFailed
	}
	msg := strings.ToLower(err.Error())

	// Malformed response (JSON decode failures).
	if strings.Contains(msg, "malformed") {
		return ErrTypeMalformed
	}
	// Network errors (connection / DNS).
	for _, kw := range []string{"connection refused", "no such host", "dns", "network is unreachable", "tls handshake", "dial tcp"} {
		if strings.Contains(msg, kw) {
			return ErrTypeNetworkError
		}
	}
	// Upstream HTTP errors during poll (5xx).
	if strings.Contains(msg, "upstream http") {
		return ErrTypeUpstreamError
	}
	// Submit-phase rejections (4xx on submit: auth/bad-request).
	if strings.Contains(msg, "submit http") || strings.Contains(msg, "submit_error") || strings.Contains(msg, "submission") {
		return ErrTypeSubmitError
	}
	// Task failed (including cancelled) and generic fallback.
	return ErrTypeFailed
}
