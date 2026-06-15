package apimart

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// ============================
// Test Helpers
// ============================

// setupTestGin creates a gin.Context for testing (writes to httptest.ResponseRecorder).
func setupTestGin() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/test", nil)
	return c, w
}

// parseErrorBody parses the JSON response body into APIMartErrorBody.
func parseErrorBody(body []byte) (*APIMartErrorBody, error) {
	var result APIMartErrorBody
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// ============================
// NormalizeError Tests — 6 error types x 3 stages = 18 core cases
// ============================

func TestNormalizeError_Timeout(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		taskID   string
		stage    ErrorStage
		wantType string
		wantMsg  string
	}{
		{
			name:     "timeout at submit stage",
			err:      fmt.Errorf("%w: task_id=abc123, elapsed=10m0s", timeoutError),
			taskID:   "abc123",
			stage:    StageSubmit,
			wantType: "apimart_timeout",
			wantMsg:  "APIMart task timeout",
		},
		{
			name:     "timeout at poll stage",
			err:      fmt.Errorf("%w: task_id=xyz789, elapsed=5m30s", timeoutError),
			taskID:   "xyz789",
			stage:    StagePoll,
			wantType: "apimart_timeout",
			wantMsg:  "APIMart task timeout",
		},
		{
			name:     "timeout at parse stage",
			err:      fmt.Errorf("%w: task_id=def456, elapsed=1m0s", timeoutError),
			taskID:   "def456",
			stage:    StageParse,
			wantType: "apimart_timeout",
			wantMsg:  "APIMart task timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
			if body.Error.Message != tt.wantMsg {
				t.Errorf("Message = %q, want %q", body.Error.Message, tt.wantMsg)
			}
			if body.Error.TaskID != tt.taskID {
				t.Errorf("TaskID = %q, want %q", body.Error.TaskID, tt.taskID)
			}
			if body.Error.Stage != string(tt.stage) {
				t.Errorf("Stage = %q, want %q", body.Error.Stage, string(tt.stage))
			}
			// Timeout should have elapsed_seconds populated
			if tt.wantType == "apimart_timeout" && body.Error.ElapsedSeconds <= 0 {
				t.Errorf("ElapsedSeconds = %d, want > 0", body.Error.ElapsedSeconds)
			}
		})
	}
}

func TestNormalizeError_NetworkError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		taskID   string
		stage    ErrorStage
		wantType string
	}{
		{
			name:     "connection refused at submit",
			err:      errors.New("dial tcp: connection refused"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_network_error",
		},
		{
			name:     "DNS failure at poll",
			err:      errors.New("lookup apimart.ai: no such host"),
			taskID:   "task_001",
			stage:    StagePoll,
			wantType: "apimart_network_error",
		},
		{
			name:     "I/O timeout at parse",
			err:      errors.New("read: i/o timeout"),
			taskID:   "task_002",
			stage:    StageParse,
			wantType: "apimart_network_error",
		},
		{
			name:     "connection reset at submit",
			err:      errors.New("connection reset by peer"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_network_error",
		},
		{
			name:     "TLS handshake error at poll",
			err:      errors.New("tls handshake failed"),
			taskID:   "task_003",
			stage:    StagePoll,
			wantType: "apimart_network_error",
		},
		{
			name:     "EOF at parse",
			err:      errors.New("unexpected EOF"),
			taskID:   "task_004",
			stage:    StageParse,
			wantType: "apimart_network_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
			if body.Error.TaskID != tt.taskID {
				t.Errorf("TaskID = %q, want %q", body.Error.TaskID, tt.taskID)
			}
			if body.Error.Stage != string(tt.stage) {
				t.Errorf("Stage = %q, want %q", body.Error.Stage, string(tt.stage))
			}
		})
	}
}

func TestNormalizeError_MalformedResponse(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		taskID   string
		stage    ErrorStage
		wantType string
	}{
		{
			name:     "unmarshal error at submit",
			err:      errors.New("apimart_malformed_response: unmarshal task status failed: invalid character 'i' looking for beginning of value"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_malformed_response",
		},
		{
			name:     "invalid JSON at poll",
			err:      errors.New("apimart_malformed_response: unexpected end of JSON input"),
			taskID:   "task_001",
			stage:    StagePoll,
			wantType: "apimart_malformed_response",
		},
		{
			name:     "cannot unmarshal at parse",
			err:      errors.New("apimart_malformed_response: cannot unmarshal string into Go struct field"),
			taskID:   "task_002",
			stage:    StageParse,
			wantType: "apimart_malformed_response",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
			// Malformed response should have raw_snippet populated
			if body.Error.RawSnippet == "" {
				t.Error("RawSnippet should be populated for malformed response")
			}
		})
	}
}

func TestNormalizeError_UpstreamHTTPError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		taskID   string
		stage    ErrorStage
		wantType string
	}{
		{
			name:     "502 bad gateway at submit",
			err:      errors.New("upstream returned 502 Bad Gateway"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_upstream_error",
		},
		{
			name:     "503 service unavailable at poll",
			err:      errors.New("received 503 Service Unavailable from upstream"),
			taskID:   "task_001",
			stage:    StagePoll,
			wantType: "apimart_upstream_error",
		},
		{
			name:     "504 gateway timeout at parse",
			err:      errors.New("upstream 504 Gateway Timeout"),
			taskID:   "task_002",
			stage:    StageParse,
			wantType: "apimart_upstream_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
		})
	}
}

func TestNormalizeError_SubmitError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		taskID   string
		stage    ErrorStage
		wantType string
	}{
		{
			name:     "submit code 401 at submit stage",
			err:      errors.New("apimart_submit_error: submission failed with code 401"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_submit_error",
		},
		{
			name:     "submit code 403 at submit stage",
			err:      errors.New("apimart_submit_error: submission failed with code 403"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_submit_error",
		},
		{
			name:     "rejected at submit stage",
			err:      errors.New("submission rejected by upstream"),
			taskID:   "",
			stage:    StageSubmit,
			wantType: "apimart_submit_error",
		},
		{
			name:     "submit error also classified at poll stage (edge case)",
			err:      errors.New("task_submit_failed: code=500"),
			taskID:   "task_001",
			stage:    StagePoll,
			wantType: "apimart_submit_error",
		},
		{
			name:     "unauthorized at parse stage (edge case)",
			err:      errors.New("401 Unauthorized"),
			taskID:   "task_002",
			stage:    StageParse,
			wantType: "apimart_submit_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
		})
	}
}

func TestNormalizeError_TaskFailed(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		taskID     string
		stage      ErrorStage
		wantType   string
		wantReason bool // check that original reason is in message
	}{
		{
			name:       "content policy violation at poll",
			err:        errors.New("apimart task failed: content policy violated (task_id=t_001)"),
			taskID:     "t_001",
			stage:      StagePoll,
			wantType:   "apimart_failed",
			wantReason: true,
		},
		{
			name:       "insufficient quota at poll",
			err:        errors.New("apimart task failed: insufficient quota (task_id=t_002)"),
			taskID:     "t_002",
			stage:      StagePoll,
			wantType:   "apimart_failed",
			wantReason: true,
		},
		{
			name:       "unknown error at parse stage (edge case)",
			err:        errors.New("apimart task failed: unknown error (task_id=t_003)"),
			taskID:     "t_003",
			stage:      StageParse,
			wantType:   "apimart_failed",
			wantReason: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := NormalizeError(tt.err, tt.taskID, tt.stage)
			if body == nil {
				t.Fatal("NormalizeError returned nil")
			}
			if body.Error.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", body.Error.Type, tt.wantType)
			}
			if tt.wantReason && !contains(body.Error.Message, "failed") {
				t.Errorf("Message %q should contain failure reason", body.Error.Message)
			}
		})
	}
}

// ============================
// HTTP Status Code Mapping Tests
// ============================

func TestHTTPStatusForError(t *testing.T) {
	tests := []struct {
		errType ErrorType
		want    int
	}{
		{ErrTimeout, 504},
		{ErrFailed, 502},
		{ErrSubmitError, 502},
		{ErrUpstreamError, 502},
		{ErrNetworkError, 502},
		{ErrMalformedResponse, 502},
	}

	for _, tt := range tests {
		t.Run(string(tt.errType), func(t *testing.T) {
			got := HTTPStatusForError(tt.errType)
			if got != tt.want {
				t.Errorf("HTTPStatusForError(%s) = %d, want %d", tt.errType, got, tt.want)
			}
		})
	}
}

// ============================
// WriteError / WriteTimeout Integration Tests
// ============================

func TestWriteTimeout_Writes504WithTaskID(t *testing.T) {
	c, w := setupTestGin()

	err := WriteTimeout(c, "task_timeout_test", 600*time.Second)

	// Should return sentinel
	if !IsResponseWritten(err) {
		t.Error("WriteTimeout should return responseWrittenSentinel")
	}

	// Check HTTP status
	if w.Code != http.StatusGatewayTimeout {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusGatewayTimeout)
	}

	// Parse and validate body
	body, parseErr := parseErrorBody(w.Body.Bytes())
	if parseErr != nil {
		t.Fatalf("Failed to parse response body: %v", parseErr)
	}

	if body.Error.Type != "apimart_timeout" {
		t.Errorf("Error.Type = %q, want %q", body.Error.Type, "apimart_timeout")
	}
	if body.Error.Message != "APIMart task timeout" {
		t.Errorf("Error.Message = %q, want %q", body.Error.Message, "APIMart task timeout")
	}
	if body.Error.TaskID != "task_timeout_test" {
		t.Errorf("Error.TaskID = %q, want %q", body.Error.TaskID, "task_timeout_test")
	}
	if body.Error.ElapsedSeconds != 600 {
		t.Errorf("Error.ElapsedSeconds = %d, want %d", body.Error.ElapsedSeconds, 600)
	}
}

func TestWriteError_NetworkError_Writes502(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, errors.New("dial tcp: connection refused"), "task_net", StagePoll)

	if !IsResponseWritten(err) {
		t.Error("WriteError should return responseWrittenSentinel")
	}
	if w.Code != http.StatusBadGateway {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusBadGateway)
	}

	body, parseErr := parseErrorBody(w.Body.Bytes())
	if parseErr != nil {
		t.Fatalf("Failed to parse: %v", parseErr)
	}
	if body.Error.Type != "apimart_network_error" {
		t.Errorf("Type = %q, want %q", body.Error.Type, "apimart_network_error")
	}
}

func TestWriteError_SubmitError_Writes502(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, errors.New("apimart_submit_error: code=401"), "", StageSubmit)

	if !IsResponseWritten(err) {
		t.Error("WriteError should return responseWrittenSentinel")
	}
	if w.Code != http.StatusBadGateway {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusBadGateway)
	}

	body, _ := parseErrorBody(w.Body.Bytes())
	if body.Error.Type != "apimart_submit_error" {
		t.Errorf("Type = %q, want %q", body.Error.Type, "apimart_submit_error")
	}
}

func TestWriteError_TaskFailed_Writes502(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, errors.New("apimart task failed: content policy violated (task_id=tf)"), "tf", StagePoll)

	if !IsResponseWritten(err) {
		t.Error("WriteError should return responseWrittenSentinel")
	}
	if w.Code != http.StatusBadGateway {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusBadGateway)
	}

	body, _ := parseErrorBody(w.Body.Bytes())
	if body.Error.Type != "apimart_failed" {
		t.Errorf("Type = %q, want %q", body.Error.Type, "apimart_failed")
	}
	if body.Error.TaskID != "tf" {
		t.Errorf("TaskID = %q, want %q", body.Error.TaskID, "tf")
	}
}

func TestWriteError_MalformedResponse_Writes502(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, errors.New("apimart_malformed_response: invalid character 'i'"), "task_mal", StageParse)

	if !IsResponseWritten(err) {
		t.Error("WriteError should return responseWrittenSentinel")
	}
	if w.Code != http.StatusBadGateway {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusBadGateway)
	}

	body, _ := parseErrorBody(w.Body.Bytes())
	if body.Error.Type != "apimart_malformed_response" {
		t.Errorf("Type = %q, want %q", body.Error.Type, "apimart_malformed_response")
	}
	if body.Error.RawSnippet == "" {
		t.Error("RawSnippet should be populated for malformed response")
	}
}

func TestWriteError_UpstreamError_Writes502(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, errors.New("upstream returned 502 Bad Gateway"), "task_up", StagePoll)

	if !IsResponseWritten(err) {
		t.Error("WriteError should return responseWrittenSentinel")
	}
	if w.Code != http.StatusBadGateway {
		t.Errorf("Status = %d, want %d", w.Code, http.StatusBadGateway)
	}

	body, _ := parseErrorBody(w.Body.Bytes())
	if body.Error.Type != "apimart_upstream_error" {
		t.Errorf("Type = %q, want %q", body.Error.Type, "apimart_upstream_error")
	}
}

func TestWriteError_NilError_NoOp(t *testing.T) {
	c, w := setupTestGin()

	err := WriteError(c, nil, "", StageSubmit)

	if err != nil {
		t.Errorf("WriteError with nil should return nil, got %v", err)
	}
	if w.Body.Len() > 0 {
		t.Error("WriteError with nil should not write to response")
	}
}

// ============================
// IsTimeoutError / IsResponseWritten Tests
// ============================

func TestIsTimeoutError(t *testing.T) {
	wrapped := fmt.Errorf("%w: task_id=x", timeoutError)
	if !IsTimeoutError(wrapped) {
		t.Error("IsTimeoutError should detect wrapped timeoutError")
	}
	if IsTimeoutError(errors.New("some other error")) {
		t.Error("IsTimeoutError should not match non-timeout errors")
	}
}

func TestIsResponseWritten(t *testing.T) {
	if !IsResponseWritten(responseWrittenSentinel) {
		t.Error("IsResponseWritten should detect sentinel directly")
	}
	wrapped := fmt.Errorf("wrapper: %w", responseWrittenSentinel)
	if !IsResponseWritten(wrapped) {
		t.Error("IsResponseWritten should detect wrapped sentinel")
	}
	if IsResponseWritten(errors.New("other")) {
		t.Error("IsResponseWritten should not match other errors")
	}
}

// ============================
// Edge Case Tests
// ============================

func TestNormalizeError_FallbackClassification(t *testing.T) {
	// An error that doesn't match any known pattern should fall through to upstream_error
	err := errors.New("something completely unexpected happened")
	body := NormalizeError(err, "task_fallback", StagePoll)

	if body == nil {
		t.Fatal("Should not return nil for unknown error")
	}
	if body.Error.Type != "apimart_upstream_error" {
		t.Errorf("Fallback type = %q, want apimart_upstream_error", body.Error.Type)
	}
	if body.Error.Message != "something completely unexpected happened" {
		t.Errorf("Fallback message = %q, want original", body.Error.Message)
	}
}

func TestNormalizeError_NilInput(t *testing.T) {
	body := NormalizeError(nil, "", StageSubmit)
	if body != nil {
		t.Error("NormalizeError(nil) should return nil")
	}
}

func TestTruncateSnippet(t *testing.T) {
	long := string(make([]byte, 300)) // 300 bytes
	result := truncateSnippet(long, 200)
	if len(result) > 203 { // 200 + "..."
		t.Errorf("truncateSnippet should limit to ~203 chars, got %d", len(result))
	}

	short := "hello world"
	result = truncateSnippet(short, 200)
	if result != short {
		t.Errorf("short string should not be truncated, got %q", result)
	}
}

func TestExtractElapsedSeconds(t *testing.T) {
	tests := []struct {
		msg  string
		want int
	}{
		{"apimart task timeout: task_id=abc, elapsed=10m0s", 600},
		{"apimart task timeout: task_id=abc, elapsed=5m30s", 330},
		{"apimart task timeout: task_id=abc, elapsed=1s", 1},
		{"no elapsed here", 0},
	}

	for _, tt := range tests {
		t.Run(tt.msg[:min(20, len(tt.msg))], func(t *testing.T) {
			got := extractElapsedSeconds(errors.New(tt.msg))
			if got != tt.want {
				t.Errorf("extractElapsedSeconds() = %d, want %d", got, tt.want)
			}
		})
	}
}

// ============================
// Utility
// ============================

func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
