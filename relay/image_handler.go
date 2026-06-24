package relay

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	apimarttask "github.com/QuantumNous/new-api/relay/channel/task/apimart"
	apimartofficialtask "github.com/QuantumNous/new-api/relay/channel/task/apimart_official"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func ImageHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return types.NewErrorWithStatusCode(fmt.Errorf("invalid request type, expected dto.ImageRequest, got %T", info.Request), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(imageReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to ImageRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	// APIMart C2 hybrid path: use sync wrapper instead of standard adaptor pipeline.
	// APIMart is an async task model; the sync wrapper handles submit->poll->normalize
	// transparently so ImgX sees a standard synchronous OpenAI ImageResponse.
	// NOTE: must short-circuit BEFORE GetAdaptor, because APIMart has no entry in
	// GetAdaptor's apiType switch (it is a task adaptor, routed via sync wrapper).
	if info.ApiType == constant.APITypeAPIMart {
		return handleAPIMartSync(c, info)
	}
	if info.ApiType == constant.APITypeAPIMartOfficial {
		return handleAPIMartOfficialSync(c, info)
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}

	adaptor.Init(info)

	var requestBody io.Reader

	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		requestBody = common.ReaderOnly(storage)
	} else {
		convertedRequest, err := adaptor.ConvertImageRequest(c, info, *request)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed)
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

		switch convertedRequest.(type) {
		case *bytes.Buffer:
			requestBody = convertedRequest.(io.Reader)
		default:
			jsonData, err := common.Marshal(convertedRequest)
			if err != nil {
				return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}

			// apply param override
			if len(info.ParamOverride) > 0 {
				jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
				if err != nil {
					return newAPIErrorFromParamOverride(err)
				}
			}

			if common.DebugEnabled {
				logger.LogDebug(c, fmt.Sprintf("image request body: %s", string(jsonData)))
			}
			requestBody = bytes.NewBuffer(jsonData)
		}
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		info.IsStream = info.IsStream || strings.HasPrefix(httpResp.Header.Get("Content-Type"), "text/event-stream")
		if httpResp.StatusCode != http.StatusOK {
			if httpResp.StatusCode == http.StatusCreated && info.ApiType == constant.APITypeReplicate {
				// replicate channel returns 201 Created when using Prefer: wait, treat it as success.
				httpResp.StatusCode = http.StatusOK
			} else {
				newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
				// reset status code 重置状态码
				service.ResetStatusCode(newAPIError, statusCodeMappingStr)
				return newAPIError
			}
		}
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	imageN := uint(1)
	if request.N != nil {
		imageN = *request.N
	}

	// n is handled via OtherRatio so it is applied exactly once in quota
	// calculation (both price-based and ratio-based paths).
	// Adaptors may have already set a more accurate count from the
	// upstream response; only set the default when they haven't.
	if _, hasN := info.PriceData.OtherRatios["n"]; !hasN {
		info.PriceData.AddOtherRatio("n", float64(imageN))
	}

	if usage.(*dto.Usage).TotalTokens == 0 {
		usage.(*dto.Usage).TotalTokens = 1
	}
	if usage.(*dto.Usage).PromptTokens == 0 {
		usage.(*dto.Usage).PromptTokens = 1
	}

	quality := "standard"
	if request.Quality == "hd" {
		quality = "hd"
	}

	var logContent []string

	if len(request.Size) > 0 {
		logContent = append(logContent, fmt.Sprintf("大小 %s", request.Size))
	}
	if len(quality) > 0 {
		logContent = append(logContent, fmt.Sprintf("品质 %s", quality))
	}
	if imageN > 0 {
		logContent = append(logContent, fmt.Sprintf("生成数量 %d", imageN))
	}

	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), logContent)
	return nil
}

// handleAPIMartSync handles APIMart image requests via the C2 hybrid sync wrapper.
// This is an early-return path that bypasses the standard adaptor pipeline entirely.
// The sync wrapper manages submit -> poll -> normalize internally and returns
// a standard OpenAI ImageResponse.
//
// Error handling (HTTP status codes, structured error bodies) is handled by
// Slice #004. For now, timeout errors return 504; other errors return 500.
func handleAPIMartSync(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	// APIMart reuses the image relay path but runs a task adaptor internally.
	// The image path (GenRelayInfoImage) does NOT initialize TaskRelayInfo (only
	// RelayFormatTask/MjProxy do), yet the task adaptor pipeline reads/writes
	// info.Action which is a promoted field of *TaskRelayInfo. Initialize it here
	// to avoid nil-pointer dereference in storeTaskRequest.
	if info.TaskRelayInfo == nil {
		info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	}
	adaptor := &apimarttask.TaskAdaptor{}
	adaptor.Init(info)

	// Validate request (includes n>1 clamp + task_request context population)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return types.NewErrorWithStatusCode(taskErr.Error, types.ErrorCodeInvalidRequest, taskErr.StatusCode)
	}

	// Execute sync pipeline: submit -> sleep(15s) -> poll@4s -> normalize.
	// ExecuteSync writes ALL error responses (timeout/failed/upstream/network/malformed)
	// directly to gin.Context and returns responseWrittenSentinel. We must detect
	// that sentinel and NOT let the controller defer write a second response
	// (would cause "headers already written" + inconsistent status/body).
	imageResp, err := apimarttask.ExecuteSync(c, info, adaptor)
	if err != nil {
		if apimarttask.IsResponseWritten(err) {
			// Response already written by ExecuteSync (504 timeout or 502 error).
			return nil
		}
		// Fallback for unexpected errors that did NOT write a response.
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	// Write OpenAI-compatible image response
	c.JSON(http.StatusOK, imageResp)

	// Consume quota (minimal: 1 token for image generation)
	usage := &dto.Usage{TotalTokens: 1, PromptTokens: 1}
	service.PostTextConsumeQuota(c, info, usage, []string{"apimart image generation"})

	return nil
}

// handleAPIMartOfficialSync handles OFFICIAL APIMart channel (type=59,
// gpt-image-2-official) image requests via the official sync wrapper. Mirrors
// handleAPIMartSync's structure but invokes apimart_official.ExecuteSync, which
// owns the official request DTO (12 fields), n clamp [1,4], and the n>1 flatten
// normalizer. The self-operated channel (58) is untouched.
func handleAPIMartOfficialSync(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if info.TaskRelayInfo == nil {
		info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	}
	adaptor := &apimartofficialtask.TaskAdaptor{}
	adaptor.Init(info)

	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return types.NewErrorWithStatusCode(taskErr.Error, types.ErrorCodeInvalidRequest, taskErr.StatusCode)
	}

	imageResp, err := apimartofficialtask.ExecuteSync(c, info, adaptor)
	if err != nil {
		if apimartofficialtask.IsResponseWritten(err) {
			return nil
		}
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	c.JSON(http.StatusOK, imageResp)

	usage := &dto.Usage{TotalTokens: 1, PromptTokens: 1}
	service.PostTextConsumeQuota(c, info, usage, []string{"apimart official image generation"})

	return nil
}
