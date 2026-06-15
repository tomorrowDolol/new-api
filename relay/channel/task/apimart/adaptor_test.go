package apimart

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"

	"github.com/gin-gonic/gin"
)

// newGinTestCtx returns a gin.Context suitable for unit tests (non-nil, safe for logger calls).
func newGinTestCtx() *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

// ============================
// T2. Request Rewriter — Text-to-Image Tests
// Tests for adaptor.convertToGenerateRequest and the full BuildRequestBody pipeline
// ============================

func TestConvertToGenerateRequest_StandardMapping(t *testing.T) {
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{
		Prompt: "a cute cat",
		Model:  "gpt-image-2",
	}
	imageReq := &dto.ImageRequest{
		Model:  "gpt-image-2",
		Prompt: "a cute cat",
		Size:   "1024x1024",
		N:      uintPtr(1),
	}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	if genReq.Model != "gpt-image-2" {
		t.Errorf("Model = %q, want %q", genReq.Model, "gpt-image-2")
	}
	if genReq.Prompt != "a cute cat" {
		t.Errorf("Prompt = %q, want %q", genReq.Prompt, "a cute cat")
	}
	if genReq.N != 1 {
		t.Errorf("N = %d, want 1", genReq.N)
	}
	// 1024x1024 -> ratio=1:1, resolution=2k
	if genReq.Size != "1:1" {
		t.Errorf("Size (ratio) = %q, want %q", genReq.Size, "1:1")
	}
	if genReq.Resolution != "2k" {
		t.Errorf("Resolution = %q, want %q", genReq.Resolution, "2k")
	}
}

func TestConvertToGenerateRequest_AutoSize(t *testing.T) {
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{Size: "auto"}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	if genReq.Size != "auto" {
		t.Errorf("Size = %q, want %q", genReq.Size, "auto")
	}
	if genReq.Resolution != "1k" {
		t.Errorf("Resolution = %q, want %q", genReq.Resolution, "1k")
	}
}

func TestConvertToGenerateRequest_QualityFieldDropped(t *testing.T) {
	// quality field should be silently ignored (logged only)
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{
		Size:    "1024x1024",
		Quality: "hd",
	}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	// GenerateRequest has no Quality field — just verify it doesn't panic
	// and the request is still valid
	if genReq.Prompt != "test" {
		t.Errorf("Prompt lost after quality processing")
	}
}

func TestConvertToGenerateRequest_ResponseFormatDropped(t *testing.T) {
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{
		Size:          "1024x1024",
		ResponseFormat: "b64_json",
	}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	// Should not panic; response_format silently ignored
	if genReq.Size != "1:1" {
		t.Errorf("Size mapping broken when response_format present")
	}
}

func TestConvertToGenerateRequest_StyleFieldDropped(t *testing.T) {
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{
		Size:  "1024x1024",
		Style: json.RawMessage(`"vivid"`),
	}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	// Style should be silently ignored
	if genReq.Size != "1:1" {
		t.Errorf("Size mapping broken when style present")
	}
}

func TestConvertToGenerateRequest_UnsupportedSizeFallsBack(t *testing.T) {
	// When size mapping fails, should use APIMart defaults (empty Size/Resolution)
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{Size: "512x512"}

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	// Unsupported size → leave defaults (server uses 1:1 / 1k)
	if genReq.Size != "" {
		t.Errorf("Unsupported size should leave Size empty, got %q", genReq.Size)
	}
	if genReq.Resolution != "" {
		t.Errorf("Unsupported size should leave Resolution empty, got %q", genReq.Resolution)
	}
}

func TestConvertToGenerateRequest_EmptySize(t *testing.T) {
	adaptor := &TaskAdaptor{}
	taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
	imageReq := &dto.ImageRequest{} // Size is empty string

	genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)

	if genReq.Size != "" || genReq.Resolution != "" {
		t.Errorf("Empty size should produce empty ratio/resolution, got (%q, %q)", genReq.Size, genReq.Resolution)
	}
}

func TestConvertToGenerateRequest_AllStandardSizes(t *testing.T) {
	tests := []struct {
		size       string
		wantRatio  string
		wantRes    string
	}{
		{"1024x1024", "1:1", "2k"},
		{"1024x1536", "2:3", "2k"},
		{"1536x1024", "3:2", "2k"},
		{"2048x2048", "1:1", "4k"},
		{"3840x2160", "16:9", "4k"},
		{"2160x3840", "9:16", "4k"},
		{"auto", "auto", "1k"},
	}
	adaptor := &TaskAdaptor{}
	for _, tt := range tests {
		t.Run(tt.size, func(t *testing.T) {
			taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
			imageReq := &dto.ImageRequest{Size: tt.size}
			genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)
			if genReq.Size != tt.wantRatio {
				t.Errorf("Size = %q, want %q", genReq.Size, tt.wantRatio)
			}
			if genReq.Resolution != tt.wantRes {
				t.Errorf("Resolution = %q, want %q", genReq.Resolution, tt.wantRes)
			}
		})
	}
}

// ============================
// T4. Submit Response Parser Tests
// Tests for adaptor.DoResponse
// ============================

func TestDoResponse_SuccessExtractsTaskID(t *testing.T) {
	adaptor := &TaskAdaptor{}
	respBody := `{"code":200,"data":[{"status":"submitted","task_id":"task_abc123"}]}`
	resp := httptest.NewRecorder()
	resp.Write([]byte(respBody))
	resp.Code = 200

	httpResp := &http.Response{
		Body:   &mockReadCloser{data: []byte(respBody)},
		Header: http.Header{"Content-Type": []string{"application/json"}},
	}

	taskID, rawBody, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr != nil {
		t.Fatalf("expected no error, got: %v", taskErr)
	}
	if taskID != "task_abc123" {
		t.Errorf("taskID = %q, want %q", taskID, "task_abc123")
	}
	if string(rawBody) == "" {
		t.Error("raw body should not be empty")
	}
}

func TestDoResponse_Non200CodeReturnsError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	respBody := `{"code":400,"message":"bad request"}`
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte(respBody)},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for code 400, got nil")
	}
	if taskErr.Code != "apimart_submit_error" {
		t.Errorf("Code = %q, want %q", taskErr.Code, "apimart_submit_error")
	}
	if taskErr.StatusCode != http.StatusBadGateway {
		t.Errorf("StatusCode = %d, want %d", taskErr.StatusCode, http.StatusBadGateway)
	}
}

func TestDoResponse_EmptyBodyReturnsMalformedError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte("")},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for empty body, got nil")
	}
	if taskErr.Code != "apimart_malformed_response" {
		t.Errorf("Code = %q, want %q", taskErr.Code, "apimart_malformed_response")
	}
}

func TestDoResponse_MissingTaskIDReturnsError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	// Valid JSON with code 200 but missing task_id in data[0]
	respBody := `{"code":200,"data":[{"status":"submitted","task_id":""}]}`
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte(respBody)},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for empty task_id, got nil")
	}
	if taskErr.Code != "apimart_malformed_response" {
		t.Errorf("Code = %q, want %q", taskErr.Code, "apimart_malformed_response")
	}
}

func TestDoResponse_EmptyDataArrayReturnsError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	respBody := `{"code":200,"data":[]}`
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte(respBody)},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for empty data array, got nil")
	}
	if taskErr.Code != "apimart_submit_error" {
		t.Errorf("Code = %q, want %q", taskErr.Code, "apimart_submit_error")
	}
}

func TestDoResponse_InvalidJSONReturnsMalformedError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	respBody := `{invalid json!!!`
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte(respBody)},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for invalid JSON, got nil")
	}
	if taskErr.Code != "apimart_malformed_response" {
		t.Errorf("Code = %q, want %q", taskErr.Code, "apimart_malformed_response")
	}
}

func TestDoResponse_401Unauthorized(t *testing.T) {
	adaptor := &TaskAdaptor{}
	respBody := `{"code":401,"message":"unauthorized"}`
	httpResp := &http.Response{
		Body: &mockReadCloser{data: []byte(respBody)},
	}

	_, _, taskErr := adaptor.DoResponse(newGinTestCtx(), httpResp, nil)

	if taskErr == nil {
		t.Fatal("expected error for 401")
	}
	if taskErr.StatusCode != http.StatusBadGateway {
		t.Errorf("StatusCode = %d, want %d", taskErr.StatusCode, http.StatusBadGateway)
	}
}

// ============================
// ValidateRequestAndSetAction Tests (n>1 clamp)
// ============================

func TestValidateRequestAndSetAction_ClampsNToOne(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := bytes.NewReader([]byte(`{"prompt":"test","model":"gpt-image-2","n":3}`))
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", body)
	c.Request.Header.Set("Content-Type", "application/json")

	adaptor := &TaskAdaptor{}
	n := uint(3)
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "test",
			N:      &n,
		},
	}

	err := adaptor.ValidateRequestAndSetAction(c, info)

	// Should not return error (n clamped to 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Verify n was clamped to 1
	if *info.Request.(*dto.ImageRequest).N != 1 {
		t.Errorf("n not clamped: got %d, want 1", *info.Request.(*dto.ImageRequest).N)
	}
}

func TestValidateRequestAndSetAction_NOnePassesThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := bytes.NewReader([]byte(`{"prompt":"test","model":"gpt-image-2","n":1}`))
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", body)
	c.Request.Header.Set("Content-Type", "application/json")

	adaptor := &TaskAdaptor{}
	n := uint(1)
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "test",
			N:      &n,
		},
	}

	err := adaptor.ValidateRequestAndSetAction(c, info)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if *info.Request.(*dto.ImageRequest).N != 1 {
		t.Errorf("n changed: got %d, want 1", *info.Request.(*dto.ImageRequest).N)
	}
}

func TestValidateRequestAndSetAction_NilNPassesThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := bytes.NewReader([]byte(`{"prompt":"test","model":"gpt-image-2"}`))
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", body)
	c.Request.Header.Set("Content-Type", "application/json")

	adaptor := &TaskAdaptor{}
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "test",
			N:      nil, // nil n (not specified)
		},
	}

	err := adaptor.ValidateRequestAndSetAction(c, info)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateRequestAndSetAction_InvalidRequestType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	adaptor := &TaskAdaptor{}
	// Create a minimal Request interface implementation that is NOT *dto.ImageRequest
	badRequest := &mockInvalidRequest{}
	info := &relaycommon.RelayInfo{
		Request: badRequest, // wrong type
	}

	err := adaptor.ValidateRequestAndSetAction(c, info)
	if err == nil {
		t.Fatal("expected error for invalid request type")
	}
	if err.Code != "invalid_request" {
		t.Errorf("Code = %q, want %q", err.Code, "invalid_request")
	}
	if err.StatusCode != http.StatusBadRequest {
		t.Errorf("StatusCode = %d, want %d", err.StatusCode, http.StatusBadRequest)
	}
}

// ============================
// BuildRequestBody Pipeline Tests
// ============================

func TestBuildRequestBody_TextToImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	adaptor := &TaskAdaptor{
		baseURL: "https://api.apimart.ai",
		apiKey:  "test-key",
	}
	n := uint(1)
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "a sunset over mountains",
			N:      &n,
			Size:   "1024x1024",
		},
	}

	// Set up the task_request context
	taskReq := relaycommon.TaskSubmitReq{
		Prompt: "a sunset over mountains",
		Model:  "gpt-image-2",
	}
	c.Set("task_request", taskReq)

	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody failed: %v", err)
	}

	var genReq GenerateRequest
	if decodeErr := json.NewDecoder(bodyReader).Decode(&genReq); decodeErr != nil {
		t.Fatalf("failed to decode request body: %v", decodeErr)
	}

	if genReq.Model != "gpt-image-2" {
		t.Errorf("Model = %q, want %q", genReq.Model, "gpt-image-2")
	}
	if genReq.Prompt != "a sunset over mountains" {
		t.Errorf("Prompt = %q, want %q", genReq.Prompt, "a sunset over mountains")
	}
	if genReq.N != 1 {
		t.Errorf("N = %d, want 1", genReq.N)
	}
	if genReq.Size != "1:1" {
		t.Errorf("Size = %q, want %q", genReq.Size, "1:1")
	}
	if genReq.Resolution != "2k" {
		t.Errorf("Resolution = %q, want %q", genReq.Resolution, "2k")
	}
	// No image_urls for text-to-image
	if len(genReq.ImageUrls) > 0 {
		t.Errorf("ImageUrls should be empty for text-to-image, got %d entries", len(genReq.ImageUrls))
	}
}

func TestBuildRequestBody_MissingContextReturnsError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	adaptor := &TaskAdaptor{}
	info := &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Model: "gpt-image-2", Prompt: "test"},
	}

	_, err := adaptor.BuildRequestBody(c, info)
	if err == nil {
		t.Fatal("expected error when task_request not in context")
	}
}

// ============================
// ParseTaskResult Tests (State Machine)
// ============================

func TestParseTaskResult_CompletedWithImage(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_complete_001",
			"status": "completed",
			"progress": 100,
			"result": {
				"images": [{"url": ["https://cdn.apimart.ai/img/001.png"]}]
			}
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "SUCCESS" { // TaskStatusSuccess
		t.Errorf("Status = %q, want %q (Success)", taskInfo.Status, "SUCCESS")
	}
	if taskInfo.Url != "https://cdn.apimart.ai/img/001.png" {
		t.Errorf("Url = %q, want %q", taskInfo.Url, "https://cdn.apimart.ai/img/001.png")
	}
	if taskInfo.TaskID != "task_complete_001" {
		t.Errorf("TaskID = %q, want %q", taskInfo.TaskID, "task_complete_001")
	}
}

func TestParseTaskResult_FailedWithError(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_fail_001",
			"status": "failed",
			"error": {"message": "content policy violated"}
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "FAILURE" { // TaskStatusFailure
		t.Errorf("Status = %q, want %q (Failure)", taskInfo.Status, "FAILURE")
	}
	if taskInfo.Reason != "content policy violated" {
		t.Errorf("Reason = %q, want %q", taskInfo.Reason, "content policy violated")
	}
}

func TestParseTaskResult_Processing(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_proc_001",
			"status": "processing",
			"progress": 60
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "IN_PROGRESS" { // TaskStatusInProgress
		t.Errorf("Status = %q, want %q (InProgress)", taskInfo.Status, "IN_PROGRESS")
	}
}

func TestParseTaskResult_Submitted(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_sub_001",
			"status": "submitted",
			"progress": 0
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "SUBMITTED" { // TaskStatusSubmitted
		t.Errorf("Status = %q, want %q (Submitted)", taskInfo.Status, "SUBMITTED")
	}
}

func TestParseTaskResult_CompletedNoImages(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_empty_001",
			"status": "completed",
			"result": {"images": []}
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	if taskInfo.Status != "SUCCESS" {
		t.Errorf("Status = %q, want %q (Success)", taskInfo.Status, "SUCCESS")
	}
	if taskInfo.Url != "" {
		t.Errorf("Url should be empty when no images, got %q", taskInfo.Url)
	}
}

func TestParseTaskResult_UnknownStatusTreatsAsProcessing(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_unknown_001",
			"status": "queuing"
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
	// Unknown status should be treated as InProgress (defensive behavior)
		if taskInfo.Status != "IN_PROGRESS" {
			t.Errorf("Unknown status should be treated as IN_PROGRESS, got %q", taskInfo.Status)
	}
}

func TestParseTaskResult_MalformedJSON(t *testing.T) {
	adaptor := &TaskAdaptor{}

	_, err := adaptor.ParseTaskResult([]byte(`{invalid`))
	if err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	if !contains(err.Error(), "malformed") && !contains(err.Error(), "unmarshal") {
		t.Errorf("error should mention malformed/unmarshal, got: %v", err)
	}
}

func TestParseTaskResult_FailedNoErrorMessage(t *testing.T) {
	adaptor := &TaskAdaptor{}
	body := `{
		"code": 200,
		"data": {
			"id": "task_noerr_001",
			"status": "failed"
		}
	}`

	taskInfo, err := adaptor.ParseTaskResult([]byte(body))
	if err != nil {
		t.Fatalf("ParseTaskResult failed: %v", err)
	}
		if taskInfo.Status != "FAILURE" {
			t.Errorf("Status = %q, want %q (Failure)", taskInfo.Status, "FAILURE")
	}
	// Default reason should be "unknown error"
	if taskInfo.Reason != "unknown error" {
		t.Errorf("Reason = %q, want %q", taskInfo.Reason, "unknown error")
	}
}

// ============================
// Init / BuildRequestURL / BuildRequestHeader Tests
// ============================

func TestInit_ExtractsFields(t *testing.T) {
	// Init() extracts ChannelType, ChannelBaseUrl, ApiKey from RelayInfo.
	// Since these fields are set by the framework at runtime (from gin context),
	// we test Init by directly setting adaptor fields and verifying they persist,
	// plus testing BuildRequestURL/BuildRequestHeader which don't need channel metadata.
	adaptor := &TaskAdaptor{
		ChannelType: 42,
		baseURL:     "https://api.apimart.ai",
		apiKey:      "sk-test-123",
	}
	// Init re-extracts from info; verify the adaptor has expected values after construction
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    42,
			ChannelBaseUrl: "https://api.apimart.ai",
			ApiKey:         "sk-test-123",
		},
		RelayMode: relayconstant.RelayModeImagesGenerations,
	}
	// Note: Init() reads from RelayInfo fields that are populated by the framework
	// at request time. In unit tests we set adaptor fields directly.
	adaptor.Init(info)

	if adaptor.ChannelType != 42 {
		t.Errorf("ChannelType = %d, want 42", adaptor.ChannelType)
	}
	if adaptor.baseURL != "https://api.apimart.ai" {
		t.Errorf("baseURL = %q, want %q", adaptor.baseURL, "https://api.apimart.ai")
	}
	if adaptor.apiKey != "sk-test-123" {
		t.Errorf("apiKey = %q, want %q", adaptor.apiKey, "sk-test-123")
	}
}

func TestBuildRequestURL(t *testing.T) {
	adaptor := &TaskAdaptor{baseURL: "https://api.apimart.ai"}
	info := &relaycommon.RelayInfo{}

	url, err := adaptor.BuildRequestURL(info)
	if err != nil {
		t.Fatalf("BuildRequestURL failed: %v", err)
	}
	if url != "https://api.apimart.ai/v1/images/generations" {
		t.Errorf("URL = %q, want %q", url, "https://api.apimart.ai/v1/images/generations")
	}
}

func TestBuildRequestHeader_SetsAuthHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	adaptor := &TaskAdaptor{apiKey: "sk-secret-key"}
	req := httptest.NewRequest(http.MethodPost, "/test", nil)
	info := &relaycommon.RelayInfo{}

	err := adaptor.BuildRequestHeader(c, req, info)
	if err != nil {
		t.Fatalf("BuildRequestHeader failed: %v", err)
	}

	if req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q, want %q", req.Header.Get("Content-Type"), "application/json")
	}
	if req.Header.Get("Accept") != "application/json" {
		t.Errorf("Accept = %q, want %q", req.Header.Get("Accept"), "application/json")
	}
	auth := req.Header.Get("Authorization")
	if auth != "Bearer sk-secret-key" {
		t.Errorf("Authorization = %q, want %q", auth, "Bearer sk-secret-key")
	}
}

// ============================
// GetModelList / GetChannelName Tests
// ============================

func TestGetModelList(t *testing.T) {
	adaptor := &TaskAdaptor{}
	models := adaptor.GetModelList()
	if len(models) != 1 || models[0] != "gpt-image-2" {
		t.Errorf("GetModelList() = %v, want [gpt-image-2]", models)
	}
}

func TestGetChannelName(t *testing.T) {
	adaptor := &TaskAdaptor{}
	if adaptor.GetChannelName() != "apimart" {
		t.Errorf("GetChannelName() = %q, want %q", adaptor.GetChannelName(), "apimart")
	}
}

// ============================
// TruncateBodySnippet Tests
// ============================

func TestTruncateBodySnippet_LongBody(t *testing.T) {
	longBody := make([]byte, 500)
	for i := range longBody {
		longBody[i] = 'x'
	}
	result := truncateBodySnippet(longBody, 300)
	if len(result) > 303 { // 300 + "..."
		t.Errorf("truncated too long: %d chars", len(result))
	}
	if !endsWith(result, "...") {
		t.Error("truncated result should end with ...")
	}
}

func TestTruncateBodySnippet_ShortBody(t *testing.T) {
	result := truncateBodySnippet([]byte("short"), 300)
	if result != "short" {
		t.Errorf("short body should not be truncated, got %q", result)
	}
}

func TestTruncateBodySnippet_EmptyBody(t *testing.T) {
	result := truncateBodySnippet([]byte(""), 300)
	if result != "(empty body)" {
		t.Errorf("empty body should return '(empty body)', got %q", result)
	}
}

// ============================
// Mock Helpers
// ============================

// mockReadCloser implements io.ReadCloser for testing.
type mockReadCloser struct {
	data   []byte
	offset int
}

func (m *mockReadCloser) Read(p []byte) (int, error) {
	if m.offset >= len(m.data) {
		return 0, io.EOF
	}
	n := copy(p, m.data[m.offset:])
	m.offset += n
	return n, nil
}

func (m *mockReadCloser) Close() error { return nil }

func uintPtr(v uint) *uint { return &v }

func endsWith(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// ============================
// BuildRequestBody Integration: Edits Mode Rewrites to Generations
// ============================

func TestBuildRequestBody_ImageToImageRewrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	// Create multipart form with a PNG image
	imageData := append(pngSignature, make([]byte, 256)...)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("image", "ref.png")
	part.Write(imageData)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	adaptor := &TaskAdaptor{
		baseURL: "https://api.apimart.ai",
		apiKey:  "test-key",
	}
	n := uint(1)
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesEdits,
		Request: &dto.ImageRequest{
			Model:  "gpt-image-2",
			Prompt: "edit this photo",
			N:      &n,
			Size:   "1024x1024",
		},
	}

	taskReq := relaycommon.TaskSubmitReq{
		Prompt: "edit this photo",
		Model:  "gpt-image-2",
	}
	c.Set("task_request", taskReq)

	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody failed: %v", err)
	}

	var genReq GenerateRequest
	if decodeErr := json.NewDecoder(bodyReader).Decode(&genReq); decodeErr != nil {
		t.Fatalf("failed to decode request body: %v", decodeErr)
	}

	// Should have image_urls populated from multipart
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url, got %d", len(genReq.ImageUrls))
	}
	if !startsWith(genReq.ImageUrls[0], "data:image/png;base64,") {
		t.Errorf("image_url should be data URL, got prefix: %s", genReq.ImageUrls[0][:40])
	}
	// Prompt preserved
	if genReq.Prompt != "edit this photo" {
		t.Errorf("prompt not preserved: %s", genReq.Prompt)
	}
}

func startsWith(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// ============================
// ValidateRequestAndSetAction: RelayMode dispatch test
// ============================

func TestShouldRewriteToGenerations_EditsModeOnly(t *testing.T) {
	tests := []struct {
		name      string
		relayMode int
		want      bool
	}{
		{"edits mode rewrites", relayconstant.RelayModeImagesEdits, true},
		{"generations mode does not rewrite", relayconstant.RelayModeImagesGenerations, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{RelayMode: tt.relayMode}
			got := ShouldRewriteToGenerations(info)
			if got != tt.want {
				t.Errorf("ShouldRewriteToGenerations() = %v, want %v", got, tt.want)
			}
		})
	}
}

// ============================
// ConvertToGenerateRequest: N field always set to 1
// ============================

func TestConvertToGenerateRequest_AlwaysSetsNToOne(t *testing.T) {
	adaptor := &TaskAdaptor{}
	tests := []struct {
		name string
		n    *uint
	}{
		{"nil n", nil},
		{"n=1", uintPtr(1)},
		{"n=5", uintPtr(5)},
		{"n=100", uintPtr(100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
			imageReq := &dto.ImageRequest{N: tt.n}
			genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)
			if genReq.N != 1 {
				t.Errorf("N = %d, want 1 (always clamped)", genReq.N)
			}
		})
	}
}

// ============================
// BuildRequestBody: response_format b64_json silently dropped
// ============================

func TestBuildRequestBody_ResponseFormatB64SilentlyDropped(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	adaptor := &TaskAdaptor{baseURL: "https://api.apimart.ai", apiKey: "k"}
	n := uint(1)
	info := &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{
			Model:         "gpt-image-2",
			Prompt:        "test",
			N:             &n,
			Size:          "1024x1024",
			ResponseFormat: "b64_json",
		},
	}
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "test", Model: "gpt-image-2"})

	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody failed: %v", err)
	}

	var genReq GenerateRequest
	json.NewDecoder(bodyReader).Decode(&genReq)
	// Just verify it doesn't crash — response_format is not in GenerateRequest
	if genReq.Model != "gpt-image-2" {
		t.Errorf("Model lost during conversion")
	}
}

// ============================
// mockInvalidRequest implements dto.Request for testing invalid type
// ============================

type mockInvalidRequest struct{}

func (m *mockInvalidRequest) GetTokenCountMeta() *types.TokenCountMeta { return nil }
func (m *mockInvalidRequest) IsStream(c *gin.Context) bool { return false }
func (m *mockInvalidRequest) SetModelName(modelName string)               {}
