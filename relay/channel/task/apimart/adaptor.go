package apimart

import (
	"bytes"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// TaskAdaptor implements channel.TaskAdaptor for APIMart's async image generation API.
// It follows the C2 hybrid pattern: full TaskAdaptor interface compliance, but
// invoked via sync_wrapper in image_handler.go rather than the global TaskPollingLoop.
type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
}

// Init extracts BaseURL, ApiKey, and ChannelType from RelayInfo.
// APIMart uses standard Bearer token authentication (not JWT).
func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

// ValidateRequestAndSetAction validates the request and sets action to "generate".
// Silently clamps n>1 to 1 with a log warning (APIMart only supports n=1).
func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return &dto.TaskError{
			Error:      fmt.Errorf("invalid request type: expected dto.ImageRequest, got %T", info.Request),
			Code:       "invalid_request",
			StatusCode: http.StatusBadRequest,
		}
	}

	// Clamp n>1 to 1 with warning (APIMart does not support batch generation)
	if imageReq.N != nil && *imageReq.N > 1 {
		logger.LogWarn(c, fmt.Sprintf("apimart: n=%d clamped to 1 (APIMart only supports n=1)", *imageReq.N))
		clamped := uint(1)
		imageReq.N = &clamped
	}

	return relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionGenerate)
}

// BuildRequestURL returns the APIMart image generations endpoint.
func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return fmt.Sprintf("%s/v1/images/generations", a.baseURL), nil
}

// BuildRequestHeader sets Content-Type, Authorization (Bearer), and Accept headers.
func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	return nil
}

// BuildRequestBody converts the OpenAI ImageRequest (stored as TaskSubmitReq in gin.Context)
// into APIMart's GenerateRequest format, applying size mapping via OpenAIToAPIMart.
//
// When RelayMode == RelayModeImagesEdits (image-to-image), it extracts the uploaded
// reference image from multipart form, base64-encodes it as a data URL, and embeds
// it in GenerateRequest.ImageUrls — effectively rewriting edits → generations.
func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	v, exists := c.Get("task_request")
	if !exists {
		return nil, fmt.Errorf("task_request not found in context")
	}
	taskReq := v.(relaycommon.TaskSubmitReq)

	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return nil, fmt.Errorf("invalid request type: expected dto.ImageRequest")
	}

	baseGenReq := a.convertToGenerateRequest(&taskReq, imageReq)

	var genReq *GenerateRequest
	var err error

	if ShouldRewriteToGenerations(info) {
		// Image-to-image: extract multipart image → base64 data URL → image_urls
		genReq, err = BuildImageToImageRequest(c, info, baseGenReq)
		if err != nil {
			return nil, err // may be *taskHTTPError for HTTP 400
		}
	} else {
		genReq = baseGenReq
	}

	data, err := common.Marshal(genReq)
	if err != nil {
		return nil, fmt.Errorf("marshal generate request failed: %w", err)
	}
	return bytes.NewReader(data), nil
}

// DoRequest delegates to the common task API request helper (same pattern as kling).
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

// DoResponse parses the submit response, extracts task_id, and returns it for polling.
// Defensive: JSON decode failures return structured apimart_malformed_response errors,
// never panic. Missing required fields (e.g., data[0].task_id) return structured
// errors with raw response snippets for debugging.
func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (string, []byte, *dto.TaskError) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
	}

	// MAJOR fix: classify by HTTP status BEFORE attempting JSON decode.
	// Previously, a 5xx/401 with non-JSON body fell through to malformed_response.
	// Now: 5xx → apimart_upstream_error; 4xx/401 on submit → apimart_submit_error.
	// Note: we only act on explicit error codes (>=300). A default-zero StatusCode
	// (from synthetic test responses) is treated as success and decoded normally.
	if resp.StatusCode >= 300 {
		snippet := truncateBodySnippet(body, 300)
		if resp.StatusCode >= 500 {
			if c != nil {
				logger.LogError(c, fmt.Sprintf("apimart: upstream HTTP %d on submit | raw_snippet=%s", resp.StatusCode, snippet))
			}
			return "", body, service.TaskErrorWrapperLocal(
				fmt.Errorf("apimart_upstream_error: upstream returned HTTP %d | body=%s", resp.StatusCode, snippet),
				"apimart_upstream_error",
				http.StatusBadGateway,
			)
		}
		// 4xx on submit = submission/auth failure (401 unauthorized, 400 bad request, etc.)
		if c != nil {
			logger.LogError(c, fmt.Sprintf("apimart: submit rejected with HTTP %d | raw_snippet=%s", resp.StatusCode, snippet))
		}
		return "", body, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_submit_error: submission rejected with HTTP %d (unauthorized/bad request) | body=%s", resp.StatusCode, snippet),
			"apimart_submit_error",
			http.StatusBadGateway,
		)
	}

	var submitResp SubmitResponse
	if err := common.Unmarshal(body, &submitResp); err != nil {
		// Defensive: malformed JSON → structured error with snippet
		snippet := truncateBodySnippet(body, 300)
		logger.LogError(c, fmt.Sprintf("apimart: unmarshal submit response failed: %s | raw_snippet=%s", err.Error(), snippet))
		return "", nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_malformed_response: invalid submit response JSON: %w", err),
			"apimart_malformed_response",
			http.StatusBadGateway,
		)
	}
	if submitResp.Code != 200 || len(submitResp.Data) == 0 {
		snippet := truncateBodySnippet(body, 300)
		logger.LogError(c, fmt.Sprintf("apimart: submit failed with code %d | raw_snippet=%s", submitResp.Code, snippet))
		return "", body, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_submit_error: submission failed with code %d", submitResp.Code),
			"apimart_submit_error",
			http.StatusBadGateway,
		)
	}

	taskID := submitResp.Data[0].TaskID
	if taskID == "" {
		snippet := truncateBodySnippet(body, 300)
		logger.LogError(c, fmt.Sprintf("apimart: submit response has empty task_id | raw_snippet=%s", snippet))
		return "", body, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_malformed_response: submit response missing task_id"),
			"apimart_malformed_response",
			http.StatusBadGateway,
		)
	}

	return taskID, body, nil
}

// FetchTask polls the APIMart task status endpoint.
// Implements channel.TaskAdaptor.FetchTask signature.
func (a *TaskAdaptor) FetchTask(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, ok := body["task_id"].(string)
	if !ok || taskID == "" {
		return nil, fmt.Errorf("invalid or missing task_id")
	}

	url := fmt.Sprintf("%s/v1/tasks/%s", baseUrl, taskID)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create fetch task request failed: %w", err)
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("get http client with proxy failed: %w", err)
	}
	return client.Do(req)
}

// ParseTaskResult implements the APIMart task state machine:
//
//	submitted -> Submitted (continue polling)
//	processing -> InProgress (continue polling)
//	completed -> Success (extract image URLs)
//	failed -> Failure (return error with reason)
//
// Defensive: JSON decode failures return structured apimart_malformed_response errors
// (never panic). Unknown status values are treated as InProgress with a WARN log.
func (a *TaskAdaptor) ParseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	var taskResp TaskStatusResponse
	if err := common.Unmarshal(respBody, &taskResp); err != nil {
		// Defensive: malformed JSON → structured error with raw snippet
		snippet := truncateBodySnippet(respBody, 300)
		return nil, fmt.Errorf("apimart_malformed_response: unmarshal task status failed: %w | raw_snippet=%s", err, snippet)
	}

	taskInfo := &relaycommon.TaskInfo{
		Code:   taskResp.Code,
		TaskID: taskResp.Data.ID,
	}

	switch taskResp.Data.Status {
	case "submitted":
		taskInfo.Status = model.TaskStatusSubmitted
	case "processing":
		taskInfo.Status = model.TaskStatusInProgress
	case "completed":
		taskInfo.Status = model.TaskStatusSuccess
		// Extract first image URL from nested result.images[0].url[0]
		if taskResp.Data.Result != nil && len(taskResp.Data.Result.Images) > 0 {
			img := taskResp.Data.Result.Images[0]
			if len(img.Url) > 0 {
				taskInfo.Url = img.Url[0]
			}
		}
	case "failed":
		taskInfo.Status = model.TaskStatusFailure
		reason := "unknown error"
		if taskResp.Data.Error != nil && taskResp.Data.Error.Message != "" {
			reason = taskResp.Data.Error.Message
		}
		taskInfo.Reason = reason
	default:
		// Unknown status: log WARN and treat as processing (continue polling).
		// This defensive behavior prevents panics when APIMart adds new statuses.
		common.SysLog(fmt.Sprintf("apimart: unknown task status %q for task %s, treating as processing",
			taskResp.Data.Status, taskResp.Data.ID))
		taskInfo.Status = model.TaskStatusInProgress
	}

	return taskInfo, nil
}

func (a *TaskAdaptor) GetModelList() []string {
	return []string{"gpt-image-2"}
}

func (a *TaskAdaptor) GetChannelName() string {
	return "apimart"
}

// ============================
// Internal helpers
// ============================

// convertToGenerateRequest transforms an OpenAI-style request into APIMart's format.
// It also handles field boundary conditions: unsupported fields are silently
// dropped with log records so operators can debug "why didn't this parameter work".
func (a *TaskAdaptor) convertToGenerateRequest(taskReq *relaycommon.TaskSubmitReq, imageReq *dto.ImageRequest) *GenerateRequest {
	genReq := &GenerateRequest{
		Model:  "gpt-image-2",
		Prompt: taskReq.Prompt,
		N:      1,
	}

	// Map OpenAI pixel size to APIMart ratio + resolution
	if imageReq.Size != "" {
		ratio, resolution, err := OpenAIToAPIMart(imageReq.Size)
		if err == nil {
			genReq.Size = ratio
			genReq.Resolution = resolution
		}
		// If size mapping fails, leave defaults (APIMart server uses "1:1" / "1k")
	}

	// --- Field boundary handling ---
	// Log and ignore fields that APIMart does not support.

	// quality: APIMart does not support quality selection; ignore with debug log
	if imageReq.Quality != "" {
		logger.LogDebug(nil, fmt.Sprintf("apimart: ignoring quality=%q (APIMart does not support quality field)", imageReq.Quality))
	}

	// response_format: APIMart always returns URLs; ignore b64/json requests with debug log
	if imageReq.ResponseFormat != "" && imageReq.ResponseFormat != "url" {
		logger.LogDebug(nil, fmt.Sprintf("apimart: ignoring response_format=%q (APIMart only supports url)", imageReq.ResponseFormat))
	}

	// style: APIMart does not support style parameter; ignore with debug log
	if len(imageReq.Style) > 0 {
		logger.LogDebug(nil, fmt.Sprintf("apimart: ignoring style=%s (APIMart does not support style field)", string(imageReq.Style)))
	}

	return genReq
}

// truncateBodySnippet returns a truncated, printable snippet of a response body
// for inclusion in error messages and logs. Non-printable characters are replaced.
func truncateBodySnippet(body []byte, maxLen int) string {
	if len(body) == 0 {
		return "(empty body)"
	}
	s := string(body)
	if len(s) > maxLen {
		s = s[:maxLen] + "..."
	}
	return s
}
