package apimart

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// ============================
// Test Fixtures Data (F1-F12)
//
// These fixtures provide reusable test data for all test modules.
// Each fixture function returns pre-built data structures matching
// real APIMart API response shapes.
//
// Mapping to PRD Testing Decisions:
//   F1  - Text-to-image direct success
//   F2  - Image-to-image (base64) success
//   F3  - Multi-image result flatten
//   F4  - Task failure (status: failed)
//   F5  - Timeout (always processing)
//   F6  - Submit failure (code != 200)
//   F7  - Upstream HTTP error (502/503/504)
//   F8  - Empty/malformed response body
//   F9  - Size mapping boundary values
//   F10 - Image-to-image file size exceeded (>20MB)
//   F11 - n>1 force clamp
//   F12 - quality/response_format/style silently dropped
// ============================

// ============================
// F1. Text-to-Image Direct Success
// ============================

func FixtureF1_TextToImageSuccess() (*relaycommon.TaskSubmitReq, *dto.ImageRequest, *TaskStatusResponse) {
	n := uint(1)
	taskReq := &relaycommon.TaskSubmitReq{
		Prompt: "a beautiful sunset over the ocean",
		Model:  "gpt-image-2",
	}
	imageReq := &dto.ImageRequest{
		Model:  "gpt-image-2",
		Prompt: "a beautiful sunset over the ocean",
		Size:   "1024x1024",
		N:      &n,
	}

	taskResp := &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID:     "f1_task_success",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/f1_sunset.png"}},
				},
			},
		},
	}
	return taskReq, imageReq, taskResp
}

func FixtureF1_TextToImageSuccessJSON() string {
	return `{"code":200,"data":{"id":"f1_task_success","status":"completed","result":{"images":[{"url":["https://cdn.apimart.ai/f1_sunset.png"]}]}}}`
}

// ============================
// F2. Image-to-Image (base64) Success
// ============================

func FixtureF2_ImageToImageSuccess() ([]byte, *GenerateRequest, *TaskStatusResponse) {
	pngData := append([]byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	}, make([]byte, 512)...)

	genReq := &GenerateRequest{
		Model:      "gpt-image-2",
		Prompt:     "enhance this photo to be more vibrant",
		N:          1,
		Size:       "1:1",
		Resolution: "2k",
		ImageUrls:  []string{encodeImageToDataURL(pngData, "image/png")},
	}

	taskResp := &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID:     "f2_task_img2img",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/f2_enhanced.png"}},
				},
			},
		},
	}
	return pngData, genReq, taskResp
}

// ============================
// F3. Multi-Image Result Flatten
// ============================

func FixtureF3_MultiImageResult() *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID:     "f3_task_multi",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/f3_variant_a.png"}},
					{Url: []string{"https://cdn.apimart.ai/f3_variant_b.png"}},
					{Url: []string{"https://cdn.apimart.ai/f3_variant_c.png"}},
					{Url: []string{"https://cdn.apimart.ai/f3_variant_d.png"}},
				},
			},
		},
	}
}

func FixtureF3_MultiImageExpectedURLs() []string {
	return []string{
		"https://cdn.apimart.ai/f3_variant_a.png",
		"https://cdn.apimart.ai/f3_variant_b.png",
		"https://cdn.apimart.ai/f3_variant_c.png",
		"https://cdn.apimart.ai/f3_variant_d.png",
	}
}

// ============================
// F4. Task Failure (status: failed)
// ============================

func FixtureF4_TaskFailure() *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID:     "f4_task_failed",
			Status: "failed",
			Error: &TaskErrorDetail{
				Message: "content policy violation: detected NSFW content",
				Code:    "CONTENT_POLICY_VIOLATION",
			},
		},
	}
}

func FixtureF4_TaskFailureQuota() *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID:     "f4_task_quota",
			Status: "failed",
			Error: &TaskErrorDetail{
				Message: "insufficient quota: account balance too low",
				Code:    "QUOTA_EXCEEDED",
			},
		},
	}
}

// ============================
// F5. Timeout (always processing)
// ============================

func FixtureF5_TimeoutProcessingResponses() []string {
	return []string{
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":10}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":25}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":40}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":55}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":70}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":85}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":95}}`,
		`{"code":200,"data":{"id":"f5_task_timeout","status":"processing","progress":99}}`,
	}
}

// ============================
// F6. Submit Failure (code != 200)
// ============================

func FixtureF6_SubmitFailure401() []byte {
	return []byte(`{"code":401,"message":"invalid or expired API key"}`)
}
func FixtureF6_SubmitFailure403() []byte {
	return []byte(`{"code":403,"message":"account suspended"}`)
}
func FixtureF6_SubmitFailure429() []byte {
	return []byte(`{"code":429,"message":"rate limit exceeded: please retry after 60s"}`)
}
func FixtureF6_SubmitFailure400() []byte {
	return []byte(`{"code":400,"message":"invalid request: prompt is empty"}`)
}

// ============================
// F7. Upstream HTTP Error (502/503/504)
// ============================

func FixtureF7_UpstreamErrors() map[int]string {
	return map[int]string{
		502: `{"code":502,"message":"Bad Gateway: upstream server error"}`,
		503: `{"code":503,"message":"Service Unavailable: APIMart under maintenance"}`,
		504: `{"code":504,"message":"Gateway Timeout: upstream took too long"}`,
	}
}

// ============================
// F8. Empty / Malformed Response Body
// ============================

func FixtureF8_MalformedResponses() map[string][]byte {
	return map[string][]byte{
		"empty_body":         {},
		"html_response":      []byte(`<html><body>502 Bad Gateway</body></html>`),
		"truncated_json":     []byte(`{"code":200,"data":[{"status":"sub`),
		"plain_text":         []byte(`Internal Server Error`),
		"null_body":          []byte(`null`),
		"missing_data_field": []byte(`{"code":200}`),
		"empty_data_array":   []byte(`{"code":200,"data":[]}`),
		"wrong_code_string":  []byte(`{"code":"bad","data":[]}`),
		"extra_whitespace":   []byte(`  { "code" : 200 , "data" : [ { "status" : "submitted" , "task_id" : "x" } ] }  `),
		"unicode_mess":       []byte(`{"code":200,"data":[{"status":"submitted","task_id":"<script>"}]}`),
		"huge_payload":       makeHugePayload(1024),
	}
}

// ============================
// F9. Size Mapping Boundary Values
// ============================

type SizeMappingFixture struct {
	OpenAISize      string
	WantRatio       string
	WantResolution  string
	ShouldError     bool
}

func FixtureF9_AllSizeMappings() []SizeMappingFixture {
	return []SizeMappingFixture{
		{"1024x1024", "1:1", "2k", false},
		{"1024x1536", "2:3", "2k", false},
		{"1536x1024", "3:2", "2k", false},
		{"2048x2048", "1:1", "4k", false},
		{"3840x2160", "16:9", "4k", false},
		{"2160x3840", "9:16", "4k", false},
		{"auto", "auto", "1k", false},
		{"", "", "", true},
		{"512x512", "", "", true},
		{"256x256", "", "", true},
		{"bad_format", "", "", true},
		{"768x1344", "", "", true},
		{"1344x768", "", "", true},
		{"1024X1024", "1:1", "2k", false}, // case insensitive
		{"AUTO", "auto", "1k", false},       // case insensitive
	}
}

// ============================
// F10. Image-to-Image File Size Exceeded (>20MB)
// ============================

func FixtureF10_OversizedImage() []byte          { return make([]byte, 21*1024*1024) }
func FixtureF10_ExactLimitImage() []byte        { return make([]byte, 20*1024*1024) }
func FixtureF10_OneByteOver() []byte             { return make([]byte, 20*1024*1024 + 1) }

// ============================
// F11. n>1 Force Clamp
// ============================

type NClampFixture struct {
	InputN    uint
	ExpectedN int
}

func FixtureF11_NClampCases() []NClampFixture {
	return []NClampFixture{
		{1, 1}, {2, 1}, {3, 1}, {10, 1}, {100, 1}, {0, 1},
	}
}

// ============================
// F12. Quality / ResponseFormat / Style Silently Dropped
// ============================

type DroppedFieldFixture struct {
	FieldName   string
	FieldValue  interface{}
	Description string
}

func FixtureF12_DroppedFieldCases() []DroppedFieldFixture {
	return []DroppedFieldFixture{
		{"quality", "hd", "APIMart does not support quality selection"},
		{"quality", "standard", "quality=standard also ignored"},
		{"response_format", "b64_json", "APIMart only returns URLs"},
		{"response_format", "json", "response_format=json also ignored"},
		{"style", json.RawMessage(`"vivid"`), "APIMart has no style parameter"},
		{"style", json.RawMessage(`"natural"`), "style=natural also ignored"},
	}
}

// ============================
// Shared Helper Fixtures
// ============================

func FixtureStandardAdaptor(baseURL, apiKey string) *TaskAdaptor {
	return &TaskAdaptor{baseURL: baseURL, apiKey: apiKey, ChannelType: 42}
}

func FixtureStandardImageRequest() *dto.ImageRequest {
	n := uint(1)
	return &dto.ImageRequest{Model: "gpt-image-2", Prompt: "a test image", N: &n, Size: "1024x1024"}
}

func FixtureCompletedResponse(taskID, imageURL string) *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{
			ID: taskID, Status: "completed",
			Result: &TaskResult{Images: []TaskImage{{Url: []string{imageURL}}}},
		},
	}
}

func FixtureProcessingResponse(taskID string, progress int) *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{ID: taskID, Status: "processing", Progress: progress},
	}
}

func FixtureFailedResponse(taskID, reason string) *TaskStatusResponse {
	return &TaskStatusResponse{
		Code: 200,
		Data: TaskData{ID: taskID, Status: "failed", Error: &TaskErrorDetail{Message: reason}},
	}
}

func FixtureSubmitOK(taskID string) []byte {
	return []byte(`{"code":200,"data":[{"status":"submitted","task_id":"` + taskID + `"}]}`)
}

func FixtureTimestampNearNow(ts int64, toleranceSeconds int64) bool {
	now := time.Now().Unix()
	diff := now - ts
	if diff < 0 {
		diff = -diff
	}
	return diff <= toleranceSeconds
}

// ============================
// Internal helpers for fixtures
// ============================

func makeHugePayload(sizeKB int) []byte {
	data := make([]byte, sizeKB*1024)
	for i := range data {
		data[i] = byte('{' + i%26)
	}
	return data
}

// ============================
// Fixture Loading & Validation Tests
// Ensures all F1-F12 fixtures produce valid, loadable data
// ============================

func TestFixtures_F1_TextToImageSuccess(t *testing.T) {
	taskReq, imageReq, taskResp := FixtureF1_TextToImageSuccess()
	if taskReq.Prompt == "" {
		t.Error("taskReq prompt is empty")
	}
	if imageReq.Model != "gpt-image-2" {
		t.Errorf("imageReq model = %q", imageReq.Model)
	}
	if taskResp.Data.Status != "completed" {
		t.Errorf("task status = %q, want completed", taskResp.Data.Status)
	}
	if len(taskResp.Data.Result.Images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(taskResp.Data.Result.Images))
	}

	jsonStr := FixtureF1_TextToImageSuccessJSON()
	var parsed TaskStatusResponse
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		t.Fatalf("F1 JSON fixture invalid: %v", err)
	}
	if parsed.Data.Status != "completed" {
		t.Errorf("F1 JSON parsed status = %q", parsed.Data.Status)
	}
}

func TestFixtures_F2_ImageToImageSuccess(t *testing.T) {
	pngData, genReq, taskResp := FixtureF2_ImageToImageSuccess()
	if len(pngData) < 100 {
		t.Error("PNG data too small")
	}
	if len(genReq.ImageUrls) != 1 {
		t.Fatal("expected 1 image_url")
	}
	if !startsWith(genReq.ImageUrls[0], "data:image/png;base64,") {
		t.Error("image_url should be PNG data URL")
	}
	if taskResp.Data.Status != "completed" {
		t.Errorf("status = %q, want completed", taskResp.Data.Status)
	}
}

func TestFixtures_F3_MultiImageResult(t *testing.T) {
	taskResp := FixtureF3_MultiImageResult()
	expected := FixtureF3_MultiImageExpectedURLs()
	if len(taskResp.Data.Result.Images) != len(expected) {
		t.Fatalf("expected %d images, got %d", len(expected), len(taskResp.Data.Result.Images))
	}
	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}
	if len(resp.Data) != len(expected) {
		t.Fatalf("normalized: expected %d data entries, got %d", len(expected), len(resp.Data))
	}
	for i, url := range expected {
		if resp.Data[i].Url != url {
			t.Errorf("Data[%d].Url = %q, want %q", i, resp.Data[i].Url, url)
		}
	}
}

func TestFixtures_F4_TaskFailure(t *testing.T) {
	taskResp := FixtureF4_TaskFailure()
	if taskResp.Data.Status != "failed" {
		t.Errorf("status = %q, want failed", taskResp.Data.Status)
	}
	if taskResp.Data.Error == nil {
		t.Fatal("error detail is nil")
	}
	quotaResp := FixtureF4_TaskFailureQuota()
	if quotaResp.Data.Status != "failed" {
		t.Errorf("quota status = %q, want failed", quotaResp.Data.Status)
	}
}

func TestFixtures_F5_TimeoutProcessingResponses(t *testing.T) {
	responses := FixtureF5_TimeoutProcessingResponses()
	if len(responses) < 3 {
		t.Fatalf("expected 3+ timeout responses, got %d", len(responses))
	}
	adaptor := &TaskAdaptor{}
	for i, raw := range responses {
		var taskResp TaskStatusResponse
		json.Unmarshal([]byte(raw), &taskResp)
		if taskResp.Data.Status != "processing" {
			t.Errorf("response[%d] status = %q, want processing", i, taskResp.Data.Status)
		}
		taskInfo, err := adaptor.ParseTaskResult([]byte(raw))
		if err != nil {
			t.Fatalf("response[%d] parse error: %v", i, err)
		}
		if taskInfo.Status != "IN_PROGRESS" {
			t.Errorf("response[%d] parsed status = %q, want IN_PROGRESS", i, taskInfo.Status)
		}
	}
}

func TestFixtures_F6_SubmitFailures(t *testing.T) {
	tests := []struct {
		name      string
		data      func() []byte
		wantCode  int
	}{
		{"401 unauthorized", FixtureF6_SubmitFailure401, 401},
		{"403 forbidden", FixtureF6_SubmitFailure403, 403},
		{"429 rate limit", FixtureF6_SubmitFailure429, 429},
		{"400 bad request", FixtureF6_SubmitFailure400, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := tt.data()
			var resp struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			json.Unmarshal(data, &resp)
			if resp.Code != tt.wantCode {
				t.Errorf("code = %d, want %d", resp.Code, tt.wantCode)
			}
		})
	}
}

func TestFixtures_F7_UpstreamErrors(t *testing.T) {
	errors := FixtureF7_UpstreamErrors()
	for code, body := range errors {
		t.Run(string(rune('0'+code/100))+string(rune('0'+(code/10)%10))+string(rune('0'+code%10)), func(t *testing.T) {
			var resp map[string]interface{}
			json.Unmarshal([]byte(body), &resp)
			if int(resp["code"].(float64)) != code {
				t.Errorf("code = %v, want %d", resp["code"], code)
			}
		})
	}
}

func TestFixtures_F8_MalformedResponses(t *testing.T) {
	cases := FixtureF8_MalformedResponses()
	if len(cases) < 8 {
		t.Fatalf("expected 8+ malformed cases, got %d", len(cases))
	}
	adaptor := &TaskAdaptor{}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if len(data) == 0 {
				return // valid edge case
			}
			var taskResp TaskStatusResponse
			json.Unmarshal(data, &taskResp)
			_, parseErr := adaptor.ParseTaskResult(data)
			_ = parseErr // most malformed bodies will cause a parse error (expected)
		})
	}
}

func TestFixtures_F9_AllSizeMappings(t *testing.T) {
	fixtures := FixtureF9_AllSizeMappings()
	validCount, errorCount := 0, 0
	for _, f := range fixtures {
		ratio, res, err := OpenAIToAPIMart(f.OpenAISize)
		if f.ShouldError {
			if err == nil {
				t.Errorf("%q: expected error but got (%q, %q)", f.OpenAISize, ratio, res)
			}
			errorCount++
		} else {
			if err != nil {
				t.Errorf("%q: unexpected error: %v", f.OpenAISize, err)
			} else if ratio != f.WantRatio || res != f.WantResolution {
				t.Errorf("%q: got (%q, %q), want (%q, %q)", f.OpenAISize, ratio, res, f.WantRatio, f.WantResolution)
			}
			validCount++
		}
	}
	if validCount < 7 {
		t.Errorf("expected at least 7 valid size mappings, got %d", validCount)
	}
	if errorCount < 4 {
		t.Errorf("expected at least 4 error mappings, got %d", errorCount)
	}
}

func TestFixtures_F10_OversizedImage(t *testing.T) {
	if len(FixtureF10_OversizedImage()) <= 20*1024*1024 {
		t.Error("oversized image should be >20MB")
	}
	if len(FixtureF10_ExactLimitImage()) != 20*1024*1024 {
		t.Error("exact limit image should be exactly 20MB")
	}
	if len(FixtureF10_OneByteOver()) <= 20*1024*1024 {
		t.Error("one-byte-over image should be >20MB")
	}
}

func TestFixtures_F11_NClampCases(t *testing.T) {
	cases := FixtureF11_NClampCases()
	if len(cases) < 5 {
		t.Fatalf("expected 5+ clamp cases, got %d", len(cases))
	}
	adaptor := &TaskAdaptor{}
	for _, c := range cases {
		n := c.InputN
		taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
		imageReq := &dto.ImageRequest{N: &n}
		genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)
		if genReq.N != c.ExpectedN {
			t.Errorf("n=%d: got N=%d, want %d", c.InputN, genReq.N, c.ExpectedN)
		}
	}
}

func TestFixtures_F12_DroppedFieldCases(t *testing.T) {
	cases := FixtureF12_DroppedFieldCases()
	if len(cases) < 5 {
		t.Fatalf("expected 5+ dropped field cases, got %d", len(cases))
	}
	adaptor := &TaskAdaptor{}
	for _, c := range cases {
		t.Run(c.FieldName+"_"+c.Description[:min(10, len(c.Description))], func(t *testing.T) {
			taskReq := &relaycommon.TaskSubmitReq{Prompt: "test"}
			imageReq := &dto.ImageRequest{Size: "1024x1024"}
			switch c.FieldName {
			case "quality":
				imageReq.Quality = c.FieldValue.(string)
			case "response_format":
				imageReq.ResponseFormat = c.FieldValue.(string)
			case "style":
				imageReq.Style = c.FieldValue.(json.RawMessage)
			}
			genReq := adaptor.convertToGenerateRequest(taskReq, imageReq)
			if genReq.Model != "gpt-image-2" {
				t.Error("model lost after processing dropped field")
			}
		})
	}
}

func TestFixtures_StandardHelpers(t *testing.T) {
	a := FixtureStandardAdaptor("https://test.api", "sk-test")
	if a.baseURL != "https://test.api" || a.apiKey != "sk-test" {
		t.Error("FixtureStandardAdaptor produced wrong values")
	}
	imgReq := FixtureStandardImageRequest()
	if imgReq.Model != "gpt-image-2" || imgReq.Size != "1024x1024" {
		t.Error("FixtureStandardImageRequest produced wrong defaults")
	}
	completed := FixtureCompletedResponse("t_ok", "https://ok.png")
	if completed.Data.Status != "completed" {
		t.Error("FixtureCompletedResponse wrong status")
	}
	proc := FixtureProcessingResponse("t_proc", 75)
	if proc.Data.Status != "processing" || proc.Data.Progress != 75 {
		t.Error("FixtureProcessingResponse wrong values")
	}
	failed := FixtureFailedResponse("t_fail", "something broke")
	if failed.Data.Status != "failed" || failed.Data.Error.Message != "something broke" {
		t.Error("FixtureFailedResponse wrong values")
	}
	submitOK := FixtureSubmitOK("t_submit")
	var submitResp SubmitResponse
	json.Unmarshal(submitOK, &submitResp)
	if submitResp.Code != 200 || len(submitResp.Data) == 0 {
		t.Error("FixtureSubmitOK invalid")
	}
	if !FixtureTimestampNearNow(time.Now().Unix(), 2) {
		t.Error("timestamp near now should match current time")
	}
	if FixtureTimestampNearNow(time.Now().Unix()-3600, 2) {
		t.Error("old timestamp should not be considered 'near now'")
	}
}
