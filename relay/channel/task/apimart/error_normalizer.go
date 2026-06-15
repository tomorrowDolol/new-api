package apimart

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"

	"github.com/gin-gonic/gin"
)

// ============================
// Error Classification Constants
// ============================

// ErrorStage identifies which phase the error occurred in.
type ErrorStage string

const (
	StageSubmit ErrorStage = "submit"
	StagePoll   ErrorStage = "poll"
	StageParse  ErrorStage = "parse"
)

// ErrorType is the machine-readable error classification for APIMart errors.
type ErrorType string

const (
	ErrTimeout           ErrorType = "apimart_timeout"
	ErrFailed            ErrorType = "apimart_failed"
	ErrSubmitError       ErrorType = "apimart_submit_error"
	ErrUpstreamError     ErrorType = "apimart_upstream_error"
	ErrNetworkError      ErrorType = "apimart_network_error"
	ErrMalformedResponse ErrorType = "apimart_malformed_response"
)

// HTTPStatusForError maps error types to their canonical HTTP status codes.
func HTTPStatusForError(et ErrorType) int {
	switch et {
	case ErrTimeout:
		return http.StatusGatewayTimeout // 504
	default:
		return http.StatusBadGateway // 502
	}
}

// ============================
// Structured Error Body Types
// ============================

// APIMartErrorBody is the standardized error response body written to clients.
// It follows OpenAI-compatible {error: {...}} envelope so ImgX (Slice #5)
// can classify and display errors appropriately.
type APIMartErrorBody struct {
	Error APIMartErrorDetail `json:"error"`
}

// APIMartErrorDetail contains machine-readable error metadata.
type APIMartErrorDetail struct {
	Message        string `json:"message"`
	Type           string `json:"type"`
	TaskID         string `json:"task_id,omitempty"`
	ElapsedSeconds int    `json:"elapsed_seconds,omitempty"`
	Stage          string `json:"stage,omitempty"`
	RawSnippet     string `json:"raw_snippet,omitempty"` // truncated raw response for debugging
}

// ============================
// Sentinel Errors
// ============================

// responseWrittenSentinel is returned by WriteError and WriteTimeout to signal
// to callers that the gin.Context has already been written to. Callers should
// return this error upstream without writing again.
var responseWrittenSentinel = errors.New("apimart: response already written to context")

// IsResponseWritten returns true if err indicates the response was already
// written to gin.Context. Callers must NOT write again when this is true.
func IsResponseWritten(err error) bool {
	return errors.Is(err, responseWrittenSentinel)
}

// ============================
// Public API — NormalizeError
// ============================

// NormalizeError constructs a standardized *APIMartErrorBody from a raw error,
// classifying it into one of the 6 known types based on heuristics and the stage.
//
// Parameters:
//   - err: the original error (may wrap timeout, network, parse, or upstream errors)
//   - taskID: the APIMart task ID (empty if error occurred before task creation)
//   - stage: which phase the error occurred in ("submit", "poll", "parse")
func NormalizeError(err error, taskID string, stage ErrorStage) *APIMartErrorBody {
	if err == nil {
		return nil
	}

	detail := APIMartErrorDetail{
		TaskID: taskID,
		Stage:  string(stage),
	}

	// Classify by sentinel / wrapped error type.
	// Order matters: more specific classifications must come first.
	// 1. Timeout (sentinel) — most specific
	// 2. Task failed (upstream business logic error)
	// 3. Submit error (submission rejected / auth failure)
	// 4. Malformed response (JSON parse failure)
	// 5. Network error (transport-level: DNS, connection, TLS)
	// 6. Upstream HTTP error (5xx from upstream server)
	// 7. Fallback → upstream error
	switch {
	case IsTimeoutError(err):
		detail.Type = string(ErrTimeout)
		detail.Message = "APIMart task timeout"
		// Extract elapsed time from wrapped error message
		if elapsed := extractElapsedSeconds(err); elapsed > 0 {
			detail.ElapsedSeconds = elapsed
		}
	case isTaskFailedError(err):
		detail.Type = string(ErrFailed)
		detail.Message = err.Error()
	case isSubmitError(err):
		detail.Type = string(ErrSubmitError)
		detail.Message = fmt.Sprintf("APIMart submission failed: %s", extractSubmitMessage(err))
	case isMalformedResponseError(err):
		detail.Type = string(ErrMalformedResponse)
		detail.Message = "Invalid response from APIMart"
		detail.RawSnippet = truncateSnippet(err.Error(), 200)
	case isNetworkError(err):
		detail.Type = string(ErrNetworkError)
		detail.Message = "Network error reaching APIMart"
	case isUpstreamHTTPError(err):
		detail.Type = string(ErrUpstreamError)
		detail.Message = fmt.Sprintf("APIMart upstream error: %s", extractUpstreamMessage(err))
	default:
		// Fallback: treat as upstream error with original message
		detail.Type = string(ErrUpstreamError)
		detail.Message = err.Error()
	}

	return &APIMartErrorBody{Error: detail}
}

// ============================
// Public API — WriteError / WriteTimeout
// ============================

// WriteError classifies err, writes the appropriate JSON response to gin.Context,
// logs the error, and returns responseWrittenSentinel.
//
// This function handles all non-timeout error cases. For timeouts, use WriteTimeout.
func WriteError(c *gin.Context, err error, taskID string, stage ErrorStage) error {
	body := NormalizeError(err, taskID, stage)
	if body == nil {
		return nil
	}

	statusCode := HTTPStatusForError(ErrorType(body.Error.Type))
	logLevelForError(c, body.Error.Type, body.Error.Message, taskID, stage)

	c.JSON(statusCode, body)
	return responseWrittenSentinel
}

// WriteTimeout writes a 504 Gateway Timeout response with structured timeout info.
// It always returns responseWrittenSentinel.
func WriteTimeout(c *gin.Context, taskID string, elapsed time.Duration) error {
	body := &APIMartErrorBody{
		Error: APIMartErrorDetail{
			Message:        "APIMart task timeout",
			Type:           string(ErrTimeout),
			TaskID:         taskID,
			ElapsedSeconds: int(elapsed.Seconds()),
			Stage:          string(StagePoll),
		},
	}

	logger.LogWarn(c, structuredLogLine(taskID, "", StagePoll, "timeout",
		map[string]any{"elapsed_s": int(elapsed.Seconds())}))

	c.JSON(http.StatusGatewayTimeout, body)
	return responseWrittenSentinel
}

// WriteClientError writes a 4xx client error response, preserving the original
// status code (e.g. 400 for oversized reference image). Unlike WriteError which
// forces 502 for all non-timeout errors, this honors the client-facing status.
// It always returns responseWrittenSentinel.
//
// Used for errors where the REQUEST itself is invalid (not an upstream failure),
// so retrying with the same payload would fail the same way — the client should
// fix its input, not retry blindly.
func WriteClientError(c *gin.Context, taskErr *dto.TaskError, stage ErrorStage) error {
	body := &APIMartErrorBody{
		Error: APIMartErrorDetail{
			Message: taskErr.Error.Error(),
			Type:    "apimart_client_error",
			Stage:   string(stage),
		},
	}

	logger.LogWarn(c, structuredLogLine("", "", stage, "client_error",
		map[string]any{"code": taskErr.Code, "status": taskErr.StatusCode}))

	c.JSON(taskErr.StatusCode, body)
	return responseWrittenSentinel
}

// ============================
// Error Classification Heuristics
// ============================

// isNetworkError returns true if err indicates a network-level failure
// (connection refused, DNS failure, connection reset, TLS error, etc.).
// NOTE: "timeout" alone is excluded here because it's ambiguous — could be
// upstream gateway timeout (504). Only transport-level timeouts like
// "i/o timeout" / "connection timed out" are classified as network errors.
func isNetworkError(err error) bool {
	msg := err.Error()
	networkKeywords := []string{
		"connection refused",
		"connection reset",
		"dns",
		"no such host",
		"i/o timeout",          // Go net transport timeout
		"connection timed out", // OS-level timeout
		"network is unreachable",
		"tls handshake",
		"eof",
	}
	lower := strings.ToLower(msg)
	for _, kw := range networkKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// isMalformedResponseError returns true if err indicates a JSON parsing failure
// or missing required fields in the response body.
func isMalformedResponseError(err error) bool {
	msg := strings.ToLower(err.Error())
	malformedKeywords := []string{
		"unmarshal",
		"invalid character",
		"unexpected end of json",
		"cannot unmarshal",
		"json decode",
		"missing field",
		"invalid response",
	}
	for _, kw := range malformedKeywords {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// isUpstreamHTTPError returns true if err indicates an HTTP-level error from
// the upstream server (5xx status codes, unexpected status codes).
func isUpstreamHTTPError(err error) bool {
	msg := strings.ToLower(err.Error())
	upstreamKeywords := []string{
		"status: 502",
		"status: 503",
		"status: 504",
		"500",
		"502",
		"503",
		"504",
		"upstream",
		"bad gateway",
		"service unavailable",
	}
	// Only match if not already classified as network/malformed
	if isNetworkError(err) || isMalformedResponseError(err) {
		return false
	}
	for _, kw := range upstreamKeywords {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// isSubmitError returns true if err originated from the submit phase
// (code != 200, submission rejected).
func isSubmitError(err error) bool {
	msg := strings.ToLower(err.Error())
	submitKeywords := []string{
		"submit failed",
		"task_submit_failed",
		"submission failed",
		"code=",
		"rejected",
		"unauthorized",
		"forbidden",
		"401",
		"403",
	}
	for _, kw := range submitKeywords {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// isTaskFailedError returns true if err indicates the APIMart task itself
// failed (status=failed from polling).
func isTaskFailedError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "task failed") ||
		strings.Contains(msg, "apimart task failed")
}

// ============================
// Extraction Helpers
// ============================

// extractElapsedSeconds parses elapsed time from timeout error messages like
// "apimart task timeout: task_id=xxx, elapsed=10m0s"
func extractElapsedSeconds(err error) int {
	msg := err.Error()
	// Look for "elapsed=" pattern
	idx := strings.Index(msg, "elapsed=")
	if idx < 0 {
		return 0
	}
	remaining := msg[idx+8:]
	// Parse duration string
	d, parseErr := time.ParseDuration(remaining)
	if parseErr != nil {
		return 0
	}
	return int(d.Seconds())
}

// extractUpstreamMessage extracts the meaningful part from an upstream error.
func extractUpstreamMessage(err error) string {
	msg := err.Error()
	// Truncate to reasonable length
	if len(msg) > 200 {
		return msg[:200] + "..."
	}
	return msg
}

// extractSubmitMessage extracts the meaningful part from a submit error.
func extractSubmitMessage(err error) string {
	msg := err.Error()
	// Try to extract code=XXX portion
	if idx := strings.Index(msg, "code "); idx >= 0 {
		remaining := msg[idx:]
		if len(remaining) > 80 {
			return remaining[:80]
		}
		return remaining
	}
	if len(msg) > 120 {
		return msg[:120] + "..."
	}
	return msg
}

// truncateSnippet truncates a string for inclusion in error responses.
func truncateSnippet(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// ============================
// Logging Helpers
// ============================

// logLevelForError logs at the appropriate level based on error type.
func logLevelForError(c *gin.Context, errType, message, taskID string, stage ErrorStage) {
	extra := map[string]any{}
	switch ErrorType(errType) {
	case ErrTimeout:
		logger.LogWarn(c, structuredLogLine(taskID, "", stage, "timeout", extra))
	case ErrFailed:
		logger.LogWarn(c, structuredLogLine(taskID, "", stage, "failed", extra))
	default:
		logger.LogError(c, structuredLogLine(taskID, "", stage, "error", extra))
	}
	// Always include the full message in a second line for debugging
	logger.LogError(c, fmt.Sprintf("[APIMart] error type=%s task_id=%s stage=%s msg=%s",
		errType, taskID, stage, message))
}

// structuredLogLine builds a structured log line in the format:
// [APIMart] task_id=xxx mode=text2img|img2img stage=... status=... [key=value ...]
func structuredLogLine(taskID, mode string, stage ErrorStage, status string, extra map[string]any) string {
	parts := []string{
		fmt.Sprintf("[APIMart] task_id=%s", taskID),
	}
	if mode != "" {
		parts = append(parts, fmt.Sprintf("mode=%s", mode))
	}
	parts = append(parts,
		fmt.Sprintf("stage=%s", stage),
		fmt.Sprintf("status=%s", status),
	)
	for k, v := range extra {
		parts = append(parts, fmt.Sprintf("%s=%v", k, v))
	}
	return strings.Join(parts, " ")
}

// LogAPIMartRequest is the convenience function for logging APIMart request lifecycle events.
// Callers pass the relevant fields; omitted fields are simply not printed.
func LogAPIMartRequest(c *gin.Context, taskID, mode string, stage ErrorStage, status string, extra map[string]any) {
	line := structuredLogLine(taskID, mode, stage, status, extra)
	switch status {
	case "ok", "completed":
		logger.LogInfo(c, line)
	case "processing":
		logger.LogDebug(c, line)
	case "timeout", "failed", "error":
		logger.LogWarn(c, line)
	default:
		logger.LogInfo(c, line)
	}
}
