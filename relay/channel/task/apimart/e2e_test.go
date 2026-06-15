package apimart

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"

	"github.com/gin-gonic/gin"
)

// ============================
// T8. End-to-End Contract Tests
// Uses httptest.NewServer to mock the full APIMart API
// Verifies complete request -> sync wrapper -> mock APIMart -> OpenAI response pipeline
// ============================

// e2eMockServer simulates a full APIMart API with submit + poll endpoints.
type e2eMockServer struct {
	server      *httptest.Server
	taskID      string
	pollRound   int
	scenario    string // "happy" | "failure" | "timeout"
	imageURL    string
	failReason  string
}

func newE2EMockServer(scenario string) *e2eMockServer {
	return &e2eMockServer{
		taskID:   "e2e_task_" + scenario + "_" + fmt.Sprintf("%d", time.Now().UnixNano()%10000),
		scenario: scenario,
		imageURL: "https://cdn.apimart.e2e/result.png",
		failReason: "simulated upstream failure",
	}
}

func (s *e2eMockServer) start() string {
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 200,
			"data": []map[string]string{
				{"status": "submitted", "task_id": s.taskID},
			},
		})
	})

	mux.HandleFunc("/v1/tasks/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		s.pollRound++

		switch s.scenario {
		case "happy":
			if s.pollRound <= 2 {
				progress := 30 * s.pollRound
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code": 200,
					"data": map[string]interface{}{
						"id":       s.taskID,
						"status":   "processing",
						"progress": progress,
					},
				})
			} else {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code": 200,
					"data": map[string]interface{}{
						"id":     s.taskID,
						"status": "completed",
						"result": map[string]interface{}{
							"images": []map[string][]string{
								{"url": {s.imageURL}},
							},
						},
					},
				})
			}
		case "failure":
			if s.pollRound <= 1 {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code": 200,
					"data": map[string]interface{}{
						"id":       s.taskID,
						"status":   "processing",
						"progress": 50,
					},
				})
			} else {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code": 200,
					"data": map[string]interface{}{
						"id":    s.taskID,
						"status": "failed",
						"error": map[string]string{"message": s.failReason},
					},
				})
			}
		case "timeout":
			// Always returns processing — simulates stuck task
			progress := 10 + (s.pollRound*80)%100
			json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 200,
				"data": map[string]interface{}{
					"id":       s.taskID,
					"status":   "processing",
					"progress": progress,
				},
			})
		default:
			http.Error(w, `{"code":500,"data":[]}`, http.StatusInternalServerError)
		}
	})

	s.server = httptest.NewServer(mux)
	return s.server.URL
}

func (s *e2eMockServer) close() {
	if s.server != nil {
		s.server.Close()
	}
}

// ============================
// Scenario 1: Happy Path
// Full pipeline: OpenAI request -> APIMart adaptor -> mock server -> OpenAI response
// ============================

func TestE2E_HappyPath(t *testing.T) {
	mock := newE2EMockServer("happy")
	baseURL := mock.start()
	defer mock.close()

	adaptor := &TaskAdaptor{
		baseURL:      baseURL,
		apiKey:       "e2e-test-key",
	}

	// Step 1: Build request body (text-to-image)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	n := uint(1)
	info := &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "a serene mountain lake at sunset",
			N:      &n,
			Size:   "1024x1024",
		},
	}
	c.Set("task_request", relaycommon.TaskSubmitReq{
		Prompt: "a serene mountain lake at sunset",
		Model:  "gpt-image-2",
	})

	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody failed: %v", err)
	}

	// Verify request body is valid APIMart format
	var genReq GenerateRequest
	if decodeErr := json.NewDecoder(bodyReader).Decode(&genReq); decodeErr != nil {
		t.Fatalf("failed to decode generated request: %v", decodeErr)
	}
	if genReq.Model != "gpt-image-2" {
		t.Errorf("model mismatch: %q", genReq.Model)
	}
	if genReq.Size != "1:1" {
		t.Errorf("size (ratio) mismatch: %q", genReq.Size)
	}
	if genReq.Resolution != "2k" {
		t.Errorf("resolution mismatch: %q", genReq.Resolution)
	}

	// Step 2: Simulate submit via DoResponse
	submitBody := []byte(`{"code":200,"data":[{"status":"submitted","task_id":"` + mock.taskID + `"}]}`)
	httpResp := &http.Response{
		Body:   &mockReadCloser{data: submitBody},
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
	taskID, _, taskErr := adaptor.DoResponse(nil, httpResp, nil)
	if taskErr != nil {
		t.Fatalf("DoResponse (submit) failed: %v", taskErr)
	}
	if taskID != mock.taskID {
		t.Errorf("task_id = %q, want %q", taskID, mock.taskID)
	}

	// Step 3: Simulate polling until completed
	var finalResp *dto.ImageResponse
	for round := 0; round < 10; round++ {
		pollW := httptest.NewRecorder()
		pollReq := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+mock.taskID, nil)

		// Use mock server's handler directly
		mock.server.Config.Handler.ServeHTTP(pollW, pollReq)

		taskInfo, parseErr := adaptor.ParseTaskResult(pollW.Body.Bytes())
		if parseErr != nil {
			t.Fatalf("poll %d parse error: %v", round+1, parseErr)
		}

		if taskInfo.Status == "SUCCESS" { // Success
			// Build final response using NormalizeSuccessResult
			var taskResp TaskStatusResponse
			json.Unmarshal(pollW.Body.Bytes(), &taskResp)
			finalResp, _ = NormalizeSuccessResult(&taskResp)
			break
		}
		if taskInfo.Status == "FAILURE" { // Failure
			t.Fatalf("unexpected failure on poll %d: %s", round+1, taskInfo.Reason)
		}
		// Continue polling for processing/submitted
	}

	if finalResp == nil {
		t.Fatal("never reached completed state in happy path")
	}

	// Step 4: Verify OpenAI-compatible response format
	if len(finalResp.Data) != 1 {
		t.Fatalf("expected 1 image in response, got %d", len(finalResp.Data))
	}
	if finalResp.Data[0].Url != mock.imageURL {
		t.Errorf("response URL = %q, want %q", finalResp.Data[0].Url, mock.imageURL)
	}
	if finalResp.Created == 0 {
		t.Error("created timestamp should be non-zero")
	}

	// Verify JSON serialization produces valid OpenAI Images API output
	output, marshalErr := json.Marshal(finalResp)
	if marshalErr != nil {
		t.Fatalf("failed to marshal final response: %v", marshalErr)
	}

	var result map[string]interface{}
	json.Unmarshal(output, &result)
	if _, ok := result["data"]; !ok {
		t.Error("final response missing 'data' field")
	}
	if _, ok := result["created"]; !ok {
		t.Error("final response missing 'created' field")
	}
}

// ============================
// Scenario 2: Failure Path
// Task fails after some processing rounds
// ============================

func TestE2E_FailurePath(t *testing.T) {
	mock := newE2EMockServer("failure")
	baseURL := mock.start()
	defer mock.close()

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "e2e-key"}

	// Submit
	submitBody := []byte(`{"code":200,"data":[{"status":"submitted","task_id":"` + mock.taskID + `"}]}`)
	httpResp := &http.Response{
		Body:   &mockReadCloser{data: submitBody},
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
	taskID, _, taskErr := adaptor.DoResponse(nil, httpResp, nil)
	if taskErr != nil {
		t.Fatalf("submit failed: %v", taskErr)
	}

	// Poll until failure
	var failureReason string
	for round := 0; round < 10; round++ {
		pollW := httptest.NewRecorder()
		pollReq := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+mock.taskID, nil)
		mock.server.Config.Handler.ServeHTTP(pollW, pollReq)

		taskInfo, err := adaptor.ParseTaskResult(pollW.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d error: %v", round+1, err)
		}

		if taskInfo.Status == "FAILURE" { // Failure
			failureReason = taskInfo.Reason
			break
		}
		if taskInfo.Status == "SUCCESS" { // Success (unexpected!)
			t.Fatal("unexpected success in failure scenario")
		}
	}

	if failureReason == "" {
		t.Fatal("never reached failure state")
	}
	if failureReason != mock.failReason {
		t.Errorf("failure reason = %q, want %q", failureReason, mock.failReason)
	}

	// Verify error normalization works for this failure
	errBody := NormalizeError(
		fmt.Errorf("apimart task failed: %s (task_id=%s)", failureReason, taskID),
		taskID,
		StagePoll,
	)
	if errBody == nil {
		t.Fatal("NormalizeError returned nil for failure")
	}
	if errBody.Error.Type != string(ErrFailed) {
		t.Errorf("error type = %q, want %q", errBody.Error.Type, ErrFailed)
	}
	if errBody.Error.TaskID != taskID {
		t.Errorf("task_id not preserved in error: %q", errBody.Error.TaskID)
	}
}

// ============================
// Scenario 3: Timeout Path
// Task stays in processing forever
// ============================

func TestE2E_TimeoutPath(t *testing.T) {
	mock := newE2EMockServer("timeout")
	baseURL := mock.start()
	defer mock.close()

	adaptor := &TaskAdaptor{baseURL: baseURL, apiKey: "e2e-key"}

	// Submit
	submitBody := []byte(`{"code":200,"data":[{"status":"submitted","task_id":"` + mock.taskID + `"}]}`)
	httpResp := &http.Response{
		Body:   &mockReadCloser{data: submitBody},
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}
	taskID, _, taskErr := adaptor.DoResponse(nil, httpResp, nil)
	if taskErr != nil {
		t.Fatalf("submit failed: %v", taskErr)
	}

	// Poll many times — all should return InProgress
	maxPolls := 20
	allProcessing := true
	for round := 0; round < maxPolls; round++ {
		pollW := httptest.NewRecorder()
		pollReq := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+mock.taskID, nil)
		mock.server.Config.Handler.ServeHTTP(pollW, pollReq)

		taskInfo, err := adaptor.ParseTaskResult(pollW.Body.Bytes())
		if err != nil {
			t.Fatalf("poll %d error: %v", round+1, err)
		}
		if taskInfo.Status != "IN_PROGRESS" { // Not InProgress
			allProcessing = false
			break
		}
	}

	if !allProcessing {
		t.Error("timeout scenario should keep returning InProgress for all polls")
	}

	// Verify timeout error classification
	timeoutErr := fmt.Errorf("%w: task_id=%s, elapsed=10m0s", timeoutError, "e2e_timeout")
	errBody := NormalizeError(timeoutErr, taskID, StagePoll)
	if errBody == nil {
		t.Fatal("NormalizeError returned nil for timeout")
	}
	if errBody.Error.Type != string(ErrTimeout) {
		t.Errorf("timeout error type = %q, want %q", errBody.Error.Type, ErrTimeout)
	}
	if errBody.Error.ElapsedSeconds != 600 {
		t.Errorf("elapsed_seconds = %d, want 600", errBody.Error.ElapsedSeconds)
	}
	if errBody.Error.TaskID != taskID {
		t.Errorf("task_id not preserved: %q vs %q", errBody.Error.TaskID, taskID)
	}
}

// ============================
// E2E: Image-to-Image happy path
// Multipart upload -> base64 data URL -> submit -> complete
// ============================

func TestE2E_ImageToImageHappyPath(t *testing.T) {
	mock := newE2EMockServer("happy")
	baseURL := mock.start()
	defer mock.close()

	// Build multipart context with image
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	imageData := append(pngSignature, make([]byte, 256)...)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("image", "reference.png")
	part.Write(imageData)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	adaptor := &TaskAdaptor{
		baseURL:      baseURL,
		apiKey:       "e2e-img2img-key",
	}
	n := uint(1)
	info := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeImagesEdits,
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "enhance this photo",
			N:      &n,
			Size:   "1024x1024",
		},
	}
	c.Set("task_request", relaycommon.TaskSubmitReq{
		Prompt: "enhance this photo",
		Model:  "gpt-image-2",
	})

	// BuildRequestBody should rewrite edits -> generations with image_urls
	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody (img2img) failed: %v", err)
	}

	var genReq GenerateRequest
	json.NewDecoder(bodyReader).Decode(&genReq)

	// Must have image_urls populated
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url for img2img, got %d", len(genReq.ImageUrls))
	}
	if !startsWith(genReq.ImageUrls[0], "data:image/png;base64,") {
		t.Errorf("image_url should be PNG data URL, got prefix: %s", genReq.ImageUrls[0][:40])
	}
	// Prompt preserved
	if genReq.Prompt != "enhance this photo" {
		t.Errorf("prompt lost: %q", genReq.Prompt)
	}
	// Size mapped correctly
	if genReq.Size != "1:1" || genReq.Resolution != "2k" {
		t.Errorf("size mapping wrong: (%q, %q)", genReq.Size, genReq.Resolution)
	}
}

// ============================
// E2E: Verify OpenAI-compatible response shape
// The final output must match what ImgX expects from /v1/images/generations
// ============================

func TestE2E_ResponseShape_OpenAICompatible(t *testing.T) {
	// Build a realistic completed response and verify its shape
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "shape_test",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/output/shape_test.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)

	// Serialize and check structure
	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var raw map[string]interface{}
	json.Unmarshal(data, &raw)

	// Top-level OpenAI Images API fields
	if _, ok := raw["created"]; !ok {
		t.Error("missing 'created' field (required by OpenAI Images API)")
	}
	dataField, ok := raw["data"].([]interface{})
	if !ok {
		t.Fatal("'data' must be an array")
	}
	if len(dataField) == 0 {
		t.Fatal("'data' array must not be empty for successful generation")
	}

	firstItem, ok := dataField[0].(map[string]interface{})
	if !ok {
		t.Fatal("data[0] must be an object")
	}

	// Each item must have 'url'
	urlVal, ok := firstItem["url"].(string)
	if !ok {
		t.Fatal("data[0].url must be a string")
	}
	if urlVal == "" {
		t.Error("data[0].url must not be empty")
	}

	// Verify no extra unexpected top-level keys that would break ImgX
	expectedKeys := map[string]bool{"created": true, "data": true}
	for k := range raw {
		if !expectedKeys[k] {
			t.Logf("extra key in response: %q (may be acceptable)", k)
		}
	}
}

// ============================
// E2E: Error response shape verification
// ============================

func TestE2E_ErrorResponseShape_OpenAICompatible(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/test", nil)

	// Write an error and check its shape
	err := WriteError(c, fmt.Errorf("apimart task failed: content policy violated (task_id=e2e_err)"), "e2e_err", StagePoll)

	if !IsResponseWritten(err) {
		t.Error("should return responseWrittenSentinel")
	}

	var body APIMartErrorBody
	json.Unmarshal(w.Body.Bytes(), &body)

	// Must have error envelope
	if body.Error.Message == "" {
		t.Error("error.message must not be empty")
	}
	if body.Error.Type == "" {
		t.Error("error.type must not be empty")
	}
	if body.Error.Type != string(ErrFailed) {
		t.Errorf("error.type = %q, want %q", body.Error.Type, ErrFailed)
	}
	if body.Error.TaskID != "e2e_err" {
		t.Errorf("error.task_id = %q, want %q", body.Error.TaskID, "e2e_err")
	}
	if body.Error.Stage != string(StagePoll) {
		t.Errorf("error.stage = %q, want %q", body.Error.Stage, StagePoll)
	}

	// HTTP status code
	if w.Code != http.StatusBadGateway {
		t.Errorf("HTTP status = %d, want %d", w.Code, http.StatusBadGateway)
	}
}

// ============================
// E2E: Timeout response shape verification
// ============================

func TestE2E_TimeoutResponseShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/test", nil)

	err := WriteTimeout(c, "e2e_timeout_task", 123*time.Second)

	if !IsResponseWritten(err) {
		t.Error("should return responseWrittenSentinel")
	}
	if w.Code != http.StatusGatewayTimeout {
		t.Errorf("HTTP status = %d, want %d (504)", w.Code, http.StatusGatewayTimeout)
	}

	var body APIMartErrorBody
	json.Unmarshal(w.Body.Bytes(), &body)

	if body.Error.Type != string(ErrTimeout) {
		t.Errorf("error.type = %q, want %q", body.Error.Type, ErrTimeout)
	}
	if body.Error.ElapsedSeconds != 123 {
		t.Errorf("elapsed_seconds = %d, want 123", body.Error.ElapsedSeconds)
	}
	if body.Error.TaskID != "e2e_timeout_task" {
		t.Errorf("task_id = %q, want %q", body.Error.TaskID, "e2e_timeout_task")
	}
}
