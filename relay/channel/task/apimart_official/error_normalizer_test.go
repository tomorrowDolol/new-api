package apimart_official

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// ============================
// classifyError — 6 error types (PRD D9), mirrors self-op vocabulary.
// ============================

func TestHTTPStatusForErrorType(t *testing.T) {
	tests := []struct {
		etype string
		want  int
	}{
		{"apimart_timeout", http.StatusGatewayTimeout},
		{"apimart_failed", http.StatusBadGateway},
		{"apimart_submit_error", http.StatusBadGateway},
		{"apimart_upstream_error", http.StatusBadGateway},
		{"apimart_network_error", http.StatusBadGateway},
		{"apimart_malformed_response", http.StatusBadGateway},
		{"unknown_type", http.StatusBadGateway}, // default
	}
	for _, tt := range tests {
		t.Run(tt.etype, func(t *testing.T) {
			got := httpStatusForErrorType(tt.etype)
			if got != tt.want {
				t.Errorf("httpStatusForErrorType(%q) = %d, want %d", tt.etype, got, tt.want)
			}
		})
	}
}

// classifyError inspects an error's message and classifies it into one of the
// 6 types. The timeout sentinel is recognized explicitly.
func TestClassifyError_Timeout(t *testing.T) {
	et := classifyError(timeoutError, "")
	if et != "apimart_timeout" {
		t.Errorf("timeout -> %q, want apimart_timeout", et)
	}
}

func TestClassifyError_ByMessage(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		want    string
	}{
		{"malformed", fmt.Errorf("apimart_official malformed task response: bad json"), "apimart_malformed_response"},
		{"submit rejected", fmt.Errorf("apimart_official submit HTTP 401"), "apimart_submit_error"},
		{"upstream 5xx", fmt.Errorf("upstream HTTP 502 during poll"), "apimart_upstream_error"},
		{"network connection refused", fmt.Errorf("dial tcp: connection refused"), "apimart_network_error"},
		{"network dns", fmt.Errorf("no such host"), "apimart_network_error"},
		{"task failed", fmt.Errorf("task failed: content filter"), "apimart_failed"},
		{"empty result", errors.Join(ErrEmptyResult, fmt.Errorf("no urls")), "apimart_failed"},
		{"generic fallback", fmt.Errorf("something unexpected"), "apimart_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyError(tt.err, "")
			if got != tt.want {
				t.Errorf("classifyError(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

// cancelled-task failures classify as apimart_failed (upstream-initiated).
func TestClassifyError_CancelledTask(t *testing.T) {
	err := fmt.Errorf("task failed: task cancelled by upstream")
	got := classifyError(err, "")
	if got != "apimart_failed" {
		t.Errorf("cancelled -> %q, want apimart_failed", got)
	}
}
