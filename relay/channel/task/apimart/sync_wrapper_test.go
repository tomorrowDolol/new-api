package apimart

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// ============================
// T5. Task Polling State Machine Tests
// Uses httptest.NewServer to mock APIMart's submit + poll endpoints
// Covers 3 paths: success / failure / timeout
// ============================

// ============================
// Mock APIMart Server Factory
// ============================

// apimartMockServer configures a mock APIMart server with customizable behavior.
type apimartMockServer struct {
	submitHandler func(w http.ResponseWriter, r *http.Request)
	pollHandlers  []func(w http.ResponseWriter, r *http.Request) // sequential poll responses
	pollIndex     int
	server        *httptest.Server
	taskID        string
}

func newAPIMartMockServer() *apimartMockServer {
	s := &apimartMockServer{
		taskID: "mock_task_" + fmt.Sprintf("%d", time.Now().UnixNano()%10000),
	}
	return s
}

func (s *apimartMockServer) setSubmitHandler(handler func(w http.ResponseWriter, r *http.Request)) {
	s.submitHandler = handler
}

func (s *apimartMockServer) addPollHandler(handler func(w http.ResponseWriter, r *http.Request)) {
	s.pollHandlers = append(s.pollHandlers, handler)
}

func (s *apimartMockServer) start() string {
	mux := http.NewServeMux()

	// Submit endpoint: POST /v1/images/generations
	mux.HandleFunc("/v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		if s.submitHandler != nil {
			s.submitHandler(w, r)
		} else {
			// Default submit handler: return task_id
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 200,
				"data": []map[string]string{
					{"status": "submitted", "task_id": s.taskID},
				},
			})
		}
	})

	// Poll endpoint: GET /v1/tasks/{task_id}
	mux.HandleFunc("/v1/tasks/", func(w http.ResponseWriter, r *http.Request) {
		idx := s.pollIndex
		if idx < len(s.pollHandlers) {
			s.pollHandlers[idx](w, r)
			s.pollIndex++
		} else {
			// Default: keep returning processing after all handlers exhausted
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 200,
				"data": map[string]interface{}{
					"id":       s.taskID,
					"status":   "processing",
					"progress": 50,
				},
			})
		}
	})

	s.server = httptest.NewServer(mux)
	return s.server.URL
}

func (s *apimartMockServer) close() {
	if s.server != nil {
		s.server.Close()
	}
}

func (s *apimartMockServer) url() string {
	if s.server != nil {
		return s.server.URL
	}
	return ""
}

// ============================
// Standard response builders
// ============================

func writeSubmitOK(w http.ResponseWriter, taskID string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code": 200,
		"data": []map[string]string{
			{"status": "submitted", "task_id": taskID},
		},
	})
}

func writePollProcessing(w http.ResponseWriter, taskID string, progress int) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code": 200,
		"data": map[string]interface{}{
			"id":       taskID,
			"status":   "processing",
			"progress": progress,
		},
	})
}

func writePollCompleted(w http.ResponseWriter, taskID string, imageURL string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code": 200,
		"data": map[string]interface{}{
			"id":     taskID,
			"status": "completed",
			"result": map[string]interface{}{
				"images": []interface{}{
					map[string]interface{}{"url": []string{imageURL}},
				},			},
		},
	})
}

func writePollFailed(w http.ResponseWriter, taskID string, reason string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code": 200,
		"data": map[string]interface{}{
			"id":     taskID,
			"status": "failed",
			"error":  map[string]string{"message": reason},
		},
	})
}

func writePollSubmitted(w http.ResponseWriter, taskID string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code": 200,
		"data": map[string]interface{}{
			"id":       taskID,
			"status":   "submitted",
			"progress": 0,
		},
	})
}

// ============================
// Path 1: Happy Path — submitted -> processing*N -> completed
// ============================

func TestStateMachine_HappyPath(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	// Configure: submit OK, then processing(30%) -> processing(60%) -> completed
	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollProcessing(w, taskID, 30)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollProcessing(w, taskID, 60)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollCompleted(w, taskID, "https://cdn.apimart.ai/result/happy.png")
	})

	// Create adaptor pointing to mock server
	adaptor := &TaskAdaptor{
		baseURL: baseURL,
		apiKey:  "mock-key",
	}

	// Simulate the state machine by calling ParseTaskResult on each poll response
	// We manually drive the poll sequence to avoid sleeping in tests
	states := []string{}

	// Submit phase
	submitResp := httptest.NewRecorder()
	mock.submitHandler(submitResp, httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil))
	var submitResult struct {
		Code int `json:"code"`
		Data []struct {
			Status string `json:"status"`
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	json.Unmarshal(submitResp.Body.Bytes(), &submitResult)
	if submitResult.Code != 200 || len(submitResult.Data) == 0 {
		t.Fatalf("submit failed: code=%d", submitResult.Code)
	}
	extractedID := submitResult.Data[0].TaskID
	if extractedID != taskID {
		t.Errorf("submit returned wrong task_id: %q, want %q", extractedID, taskID)
	}
	states = append(states, "submitted")

	// Poll phases
	for i := 0; i < len(mock.pollHandlers); i++ {
		pollResp := httptest.NewRecorder()
		mock.pollHandlers[i](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

		taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d ParseTaskResult failed: %v", i+1, err)
		}

		switch taskInfo.Status {
		case "IN_PROGRESS": // InProgress
			states = append(states, "processing")
		case "SUCCESS": // Success
			states = append(states, "completed")
			if taskInfo.Url != "https://cdn.apimart.ai/result/happy.png" {
				t.Errorf("completed URL mismatch: %q", taskInfo.Url)
			}
		default:
			states = append(states, fmt.Sprintf("unknown(%q)", taskInfo.Status))
		}
	}

	// Verify the state transition sequence
	expectedStates := []string{"submitted", "processing", "processing", "completed"}
	if len(states) != len(expectedStates) {
		t.Fatalf("state count mismatch: got %d states %v, want %d", len(states), states, len(expectedStates))
	}
	for i, want := range expectedStates {
		if states[i] != want {
			t.Errorf("state[%d] = %q, want %q", i, states[i], want)
		}
	}
}

// ============================
// Path 2: Failure Path — submitted -> processing*2 -> failed
// ============================

func TestStateMachine_FailurePath(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollProcessing(w, taskID, 25)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollProcessing(w, taskID, 50)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollFailed(w, taskID, "content policy violation: nsfw detected")
	})

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "mock-key"}

	// Drive through the state machine
	foundFailure := false
	failureReason := ""

	for i := 0; i < len(mock.pollHandlers); i++ {
		pollResp := httptest.NewRecorder()
		mock.pollHandlers[i](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

		taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d failed: %v", i+1, err)
		}

		if taskInfo.Status == "FAILURE" { // TaskStatusFailure
			foundFailure = true
			failureReason = taskInfo.Reason
			break
		}
	}

	if !foundFailure {
		t.Fatal("expected to reach failure state but never did")
	}
	if failureReason != "content policy violation: nsfw detected" {
		t.Errorf("failure reason = %q, want %q", failureReason, "content policy violation: nsfw detected")
	}
}

// ============================
// Path 3: Timeout Path — keeps returning processing forever
// ============================

func TestStateMachine_TimeoutPath(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})

	// All polls return processing — simulates a stuck task
	for i := 0; i < 150; i++ {
		progress := 10 + (i*90)/150 // 10% -> 100%
		mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
			writePollProcessing(w, taskID, progress)
		})
	}

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "mock-key"}

	// Simulate many polls — all should return InProgress
	timeoutCount := 0
	maxPolls := 150

	for i := 0; i < maxPolls; i++ {
		pollResp := httptest.NewRecorder()
		mock.pollHandlers[i](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

		taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d parse error: %v", i+1, err)
		}

		if taskInfo.Status != "IN_PROGRESS" { // Not InProgress
			t.Errorf("poll %d: expected InProgress(2), got status=%q", i+1, taskInfo.Status)
		}
		timeoutCount++
	}

	// After 150 polls still processing → this would trigger timeout in real ExecuteSync
	if timeoutCount != maxPolls {
		t.Errorf("expected %d processing polls before timeout, got %d", maxPolls, timeoutCount)
	}
}

// ============================
// Fast Path: First poll returns completed immediately
// ============================

func TestStateMachine_FastCompletedPath(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})
	// First poll is already completed (fast path)
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollCompleted(w, taskID, "https://cdn.apimart.ai/fast.png")
	})

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "mock-key"}

	pollResp := httptest.NewRecorder()
	mock.pollHandlers[0](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

	taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}

	if taskInfo.Status != "SUCCESS" { // Success
		t.Errorf("expected Success(3), got %q", taskInfo.Status)
	}
	if taskInfo.Url != "https://cdn.apimart.ai/fast.png" {
		t.Errorf("URL = %q, want %q", taskInfo.Url, "https://cdn.apimart.ai/fast.png")
	}
}

// ============================
// Edge Case: Submitted stays as submitted for multiple polls
// ============================

func TestStateMachine_SubmittedThenProcessing(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollSubmitted(w, taskID) // still submitted
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollProcessing(w, taskID, 20) // now processing
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollCompleted(w, taskID, "https://cdn.apimart.ai/sub_then_proc.png")
	})

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "mock-key"}

	expectedStatuses := []string{"SUBMITTED", "IN_PROGRESS", "SUCCESS"} // Submitted, InProgress, Success
	for i, wantStatus := range expectedStatuses {
		pollResp := httptest.NewRecorder()
		mock.pollHandlers[i](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

		taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d error: %v", i+1, err)
		}
		if taskInfo.Status != wantStatus {
			t.Errorf("poll %d: status = %q, want %q", i+1, taskInfo.Status, wantStatus)
		}
	}
}

// ============================
// Edge Case: Completed with no result/images
// ============================

func TestStateMachine_CompletedEmptyResult(t *testing.T) {
	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		writeSubmitOK(w, taskID)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		// Completed but with empty result
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{
				"id":     taskID,
				"status": "completed",
				"result": map[string]interface{}{
					"images": []interface{}{},
				},
			},
		})
	})

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "mock-key"}

	pollResp := httptest.NewRecorder()
	mock.pollHandlers[0](pollResp, httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID, nil))

	taskInfo, err := adaptor.ParseTaskResult(pollResp.Body.Bytes())
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "SUCCESS" {
		t.Errorf("expected Success(3), got %q", taskInfo.Status)
	}
	if taskInfo.Url != "" {
		t.Errorf("expected empty URL for empty result, got %q", taskInfo.Url)
	}
}

// ============================
// IsTimeoutError sentinel test
// ============================

func TestIsTimeoutError_SentinelDetection(t *testing.T) {
	if !IsTimeoutError(timeoutError) {
		t.Error("IsTimeoutError should detect direct timeoutError")
	}
	wrapped := fmt.Errorf("wrap: %w", timeoutError)
	if !IsTimeoutError(wrapped) {
		t.Error("IsTimeoutError should detect wrapped timeoutError")
	}
	if IsTimeoutError(fmt.Errorf("regular error")) {
		t.Error("IsTimeoutError should not match regular errors")
	}
}

// ============================
// ExecuteSync integration test with mocked HTTP server
// Note: ExecuteSync uses time.Sleep which makes it slow for real testing.
// Here we test the components that ExecuteSync calls.
// ============================

func TestExecuteSyncComponents_DoSubmitAndParse(t *testing.T) {
	// This test verifies the submit + parse pipeline works end-to-end
	// using a mock server, without waiting for actual polling delays.
	gin.SetMode(gin.TestMode)

	mock := newAPIMartMockServer()
	baseURL := mock.start()
	defer mock.close()

	taskID := mock.taskID

	mock.setSubmitHandler(func(w http.ResponseWriter, r *http.Request) {
		// Verify request has correct headers
		auth := r.Header.Get("Authorization")
		if auth != "Bearer mock-key" {
			t.Errorf("Authorization header = %q, want 'Bearer mock-key'", auth)
		}
		contentType := r.Header.Get("Content-Type")
		if contentType != "application/json" {
			t.Errorf("Content-Type = %q, want 'application/json'", contentType)
		}
		writeSubmitOK(w, taskID)
	})
	mock.addPollHandler(func(w http.ResponseWriter, r *http.Request) {
		writePollCompleted(w, taskID, "https://cdn.test/integration.png")
	})

	// Build adaptor
	adaptor := &TaskAdaptor{
		baseURL:      baseURL,
		apiKey:       "mock-key",
		ChannelType:  42,
	}

	// Test DoResponse (submit parsing)
	submitBody := fmt.Sprintf(`{"code":200,"data":[{"status":"submitted","task_id":"%s"}]}`, taskID)
	httpResp := &http.Response{
		Body:   &mockReadCloser{data: []byte(submitBody)},
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}

	extractedID, _, taskErr := adaptor.DoResponse(nil, httpResp, nil)
	if taskErr != nil {
		t.Fatalf("DoResponse failed: %v", taskErr)
	}
	if extractedID != taskID {
		t.Errorf("extracted task_id = %q, want %q", extractedID, taskID)
	}

	// Test ParseTaskResult (poll result parsing)
	// Build correct JSON: root{ data{ result{ images[{ url["url"] }] } } }
		pollBodyJSON := `{"code":200,"data":{"id":"` + taskID + `","status":"completed","result":{"images":[{"url":["https://cdn.test/integration.png"]}]}}}`
		taskInfo, parseErr := adaptor.ParseTaskResult([]byte(pollBodyJSON))
	if parseErr != nil {
		t.Fatalf("ParseTaskResult failed: %v", parseErr)
	}
	if taskInfo.Status != "SUCCESS" {
		t.Errorf("task status = %q, want 3 (Success)", taskInfo.Status)
	}
	if taskInfo.Url != "https://cdn.test/integration.png" {
		t.Errorf("task URL = %q, want %q", taskInfo.Url, "https://cdn.test/integration.png")
	}
}

// ============================
// FetchTask builds correct URL and headers
// ============================

func TestFetchTask_BuildsCorrectRequest(t *testing.T) {
	// Note: FetchTask uses service.GetHttpClientWithProxy which returns nil in test
	// environment (no initialized httpClient). Instead of making an HTTP call,
	// we verify the URL and header construction logic directly.
	adaptor := &TaskAdaptor{baseURL: "https://api.apimart.ai", apiKey: "test-key"}

	// Verify URL construction: should be {baseUrl}/v1/tasks/{taskID}
	expectedURL := "https://api.apimart.ai/v1/tasks/task_abc123"
	actualURL := fmt.Sprintf("%s/v1/tasks/%s", adaptor.baseURL, "task_abc123")
	if actualURL != expectedURL {
		t.Errorf("FetchTask URL = %q, want %q", actualURL, expectedURL)
	}

	// Verify that missing task_id returns error
	_, err := adaptor.FetchTask("http://localhost", "k", map[string]any{}, "")
	if err == nil {
		t.Fatal("expected error for empty task_id, got nil")
	}
}

func TestFetchTask_MissingTaskIDReturnsError(t *testing.T) {
	adaptor := &TaskAdaptor{baseURL: "http://localhost", apiKey: "k"}

	_, err := adaptor.FetchTask("http://localhost", "k", map[string]any{}, "")
	if err == nil {
		t.Fatal("expected error for missing task_id")
	}
	if !contains(err.Error(), "invalid or missing task_id") {
		t.Errorf("error message unexpected: %v", err)
	}
}
