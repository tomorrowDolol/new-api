package apimart_official

import (
	"bytes"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// officialModelName is the single official-channel model. It is also emitted
// from the channel's model list (GetModelList), so the request DTO's Model
// field is populated from the channel config rather than hardcoded at call sites.
const officialModelName = "gpt-image-2-official"

// maxN is the official-channel batch limit (n=1..4). Self-operated is n=1 only.
const maxN = 4

// TaskAdaptor implements channel.TaskAdaptor for the APIMart OFFICIAL channel
// (gpt-image-2-official, type=59). It mirrors the structure of the self-operated
// adaptor (relay/channel/task/apimart/) but owns an independent request DTO
// (12 official fields), n clamp policy ([1,4]), and response normalizer
// (n>1 flatten). The self-operated package is untouched (zero-regression).
type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
}

// Init extracts BaseURL, ApiKey, and ChannelType from RelayInfo.
func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
}

// ValidateRequestAndSetAction validates the request and clamps n to [1,4].
// Unlike the self-operated channel (which forces n=1), the official channel
// supports batch generation up to 4.
func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return &dto.TaskError{
			Error:      fmt.Errorf("invalid request type: expected dto.ImageRequest, got %T", info.Request),
			Code:       "invalid_request",
			StatusCode: http.StatusBadRequest,
		}
	}
	clampN(imageReq)
	return relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionGenerate)
}

// clampN enforces n ∈ [1,4] on the official channel, warning on clamp.
// nil N is left alone (the downstream default applies).
func clampN(imageReq *dto.ImageRequest) {
	if imageReq.N == nil {
		return
	}
	n := int(*imageReq.N)
	if n < 1 {
		common.SysLog(fmt.Sprintf("apimart_official: n=%d clamped to 1", n))
		one := uint(1)
		imageReq.N = &one
	} else if n > maxN {
		common.SysLog(fmt.Sprintf("apimart_official: n=%d clamped to %d", n, maxN))
		four := uint(maxN)
		imageReq.N = &four
	}
}

// BuildRequestURL returns the official generations endpoint.
func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return fmt.Sprintf("%s/v1/images/generations", a.baseURL), nil
}

// BuildRequestHeader sets Content-Type, Authorization (Bearer), and Accept.
func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	return nil
}

// BuildRequestBody converts the OpenAI ImageRequest into the official
// OfficialGenerateRequest, applying size classification via MapOfficialSize.
// Mask/image multipart extraction lives in request_rewriter.go (#14).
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

	genReq := a.convertToOfficialRequest(&taskReq, imageReq)

	// Mask / image-to-image extraction (#14) — when present, fill ImageUrls/MaskUrl.
	if err := applyMultipartFields(c, genReq); err != nil {
		return nil, err
	}

	data, err := common.Marshal(genReq)
	if err != nil {
		return nil, fmt.Errorf("marshal official generate request failed: %w", err)
	}
	return bytes.NewReader(data), nil
}

// convertToOfficialRequest maps the OpenAI request into the 12-field official DTO.
// model is sourced from the channel's model list (not hardcoded) via GetModelList.
func (a *TaskAdaptor) convertToOfficialRequest(taskReq *relaycommon.TaskSubmitReq, imageReq *dto.ImageRequest) *OfficialGenerateRequest {
	n := 1
	if imageReq.N != nil && int(*imageReq.N) >= 1 {
		n = int(*imageReq.N)
	}
	genReq := &OfficialGenerateRequest{
		Model:  a.GetModelList()[0], // gpt-image-2-official, from channel config
		Prompt: taskReq.Prompt,
		N:      n,
	}

	// Official size: classify and pass through (ratio/auto/pixel), no translation.
	if imageReq.Size != "" {
		outSize, resolution, err := MapOfficialSize(imageReq.Size)
		if err == nil {
			genReq.Size = outSize
			genReq.Resolution = resolution // empty for pure ratios; caller/body sets it
		}
	}
	return genReq
}

// DoRequest delegates to the common task API request helper.
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

// DoResponse parses the submit response and extracts task_id.
func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (string, []byte, *dto.TaskError) {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
	}
	if resp.StatusCode >= 300 {
		return "", body, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_official submit HTTP %d", resp.StatusCode),
			"apimart_submit_error",
			http.StatusBadGateway,
		)
	}
	var submitResp SubmitResponse
	if err := common.Unmarshal(body, &submitResp); err != nil {
		return "", nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_official malformed submit response: %w", err),
			"apimart_malformed_response",
			http.StatusBadGateway,
		)
	}
	if submitResp.Code != 200 || len(submitResp.Data) == 0 || submitResp.Data[0].TaskID == "" {
		return "", body, service.TaskErrorWrapperLocal(
			fmt.Errorf("apimart_official submit failed (code=%d)", submitResp.Code),
			"apimart_submit_error",
			http.StatusBadGateway,
		)
	}
	return submitResp.Data[0].TaskID, body, nil
}

// FetchTask polls the task status endpoint.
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
	// NewProxyHttpClient("") falls back to http.DefaultClient when the global
	// service client is uninitialized (e.g. in tests), avoiding a nil-deref.
	client, err := service.NewProxyHttpClient(proxy)
	if err != nil {
		return nil, fmt.Errorf("get http client with proxy failed: %w", err)
	}
	return client.Do(req)
}

// ParseTaskResult is the official task state machine.
//
// #13 baseline: submitted/pending/processing -> continue; completed -> success;
// failed -> failure; unknown -> continue (defensive). cancelled -> #15.
//
// This is the exported interface method; parseTaskResult is the pure helper
// used by tests.
func (a *TaskAdaptor) ParseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	return parseTaskResult(respBody)
}

// parseTaskResult is the pure, testable state machine.
func parseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	var taskResp TaskStatusResponse
	if err := common.Unmarshal(respBody, &taskResp); err != nil {
		return nil, fmt.Errorf("apimart_official malformed task response: %w", err)
	}
	info := &relaycommon.TaskInfo{
		Code:   taskResp.Code,
		TaskID: taskResp.Data.ID,
	}
	switch taskResp.Data.Status {
	case "submitted", "pending", "processing":
		// Continue polling. pending is a real official state (high+2k queues);
		// it is NOT terminal.
		info.Status = model.TaskStatusInProgress
	case "completed":
		info.Status = model.TaskStatusSuccess
	case "failed":
		info.Status = model.TaskStatusFailure
		reason := "unknown error"
		if taskResp.Data.Error != nil && taskResp.Data.Error.Message != "" {
			reason = taskResp.Data.Error.Message
		}
		info.Reason = reason
	case "cancelled":
		// TERMINAL failure — do NOT keep polling. Without this branch, a cancelled
		// task would burn the entire 600s timeout before surfacing (PRD D7).
		info.Status = model.TaskStatusFailure
		info.Reason = "task cancelled by upstream"
	default:
		common.SysLog(fmt.Sprintf("apimart_official: unknown task status %q for task %s, treating as processing",
			taskResp.Data.Status, taskResp.Data.ID))
		info.Status = model.TaskStatusInProgress
	}
	return info, nil
}

func (a *TaskAdaptor) GetModelList() []string {
	return []string{officialModelName}
}

func (a *TaskAdaptor) GetChannelName() string {
	return "apimart_official"
}
