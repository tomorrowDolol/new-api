package apimart

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

const (
	// InitialPollDelay is the sleep duration before the first poll.
	// APIMart docs recommend 10-20s initial delay; we use 15s.
	InitialPollDelay = 15 * time.Second

	// PollInterval is the interval between polling attempts.
	PollInterval = 4 * time.Second

	// TotalTimeout is the maximum wall-clock time for the entire sync operation
	// (submit + initial delay + all polling rounds). When exceeded, ExecuteSync
	// writes HTTP 504 directly to gin.Context and returns responseWrittenSentinel.
	TotalTimeout = 600 * time.Second
)

// timeoutError is returned when TotalTimeout is exceeded.
// ExecuteSync detects this sentinel and writes a structured 504 response.
var timeoutError = errors.New("apimart task timeout")

// IsTimeoutError returns true if err is the APIMart task timeout sentinel.
func IsTimeoutError(err error) bool {
	return errors.Is(err, timeoutError)
}

// ExecuteSync runs the full submit -> poll -> normalize pipeline synchronously.
//
// Flow:
//  1. Call adaptor.DoRequest() to submit the task and obtain a task_id.
//  2. Sleep InitialPollDelay (15s) before first poll.
//  3. Loop: call adaptor.FetchTask() every PollInterval (4s).
//  4. ParseTaskResult on each response:
//     - completed -> NormalizeSuccessResult and return OpenAI ImageResponse
//     - failed   -> WriteError(502, apimart_failed) to gin.Context, return sentinel
//     - submitted/processing -> continue polling
//  5. If total elapsed time exceeds TotalTimeout:
//     WriteTimeout(504) to gin.Context with task_id and elapsed_seconds, return sentinel.
//
// On any error that writes to gin.Context, this function returns
// responseWrittenSentinel (detectable via IsResponseWritten). The caller must
// check this and NOT write to gin.Context again.
func ExecuteSync(c *gin.Context, info *relaycommon.RelayInfo, adaptor *TaskAdaptor) (*dto.ImageResponse, error) {

	// Determine mode for logging
	mode := "text2img"
	if ShouldRewriteToGenerations(info) {
		mode = "img2img"
	}

	// --- Step 1: Submit task ---
	// startTime anchors the TOTAL timeout window (submit + initial delay + polling).
	// Per PRD, TotalTimeout (600s) is the wall-clock budget for the entire sync
	// operation, so we start the clock BEFORE submit — not after the 15s delay.
	startTime := time.Now()
	submitStart := startTime
	taskID, _, taskErr := doSubmit(c, info, adaptor)
	if taskErr != nil {
		LogAPIMartRequest(c, "", mode, StageSubmit, "error", map[string]any{
			"latency_ms": time.Since(submitStart).Milliseconds(),
		})
		// Client errors (4xx, e.g. oversized reference image) must reach the
		// caller with their original status code — do NOT collapse into 502.
		if taskErr.StatusCode >= 400 && taskErr.StatusCode < 500 {
			return nil, WriteClientError(c, taskErr, StageSubmit)
		}
		return nil, WriteError(c, taskErr.Error, "", StageSubmit)
	}
	LogAPIMartRequest(c, taskID, mode, StageSubmit, "ok", map[string]any{
		"latency_ms": time.Since(submitStart).Milliseconds(),
	})

	// --- Step 2: Initial delay ---
	time.Sleep(InitialPollDelay)

	// --- Step 3-5: Polling loop ---
	// (startTime was set before submit — see Step 1)
	pollBody := map[string]any{
		"task_id": taskID,
		"action":  constant.TaskActionGenerate,
	}

	round := 0
	for {
		round++

		// Check timeout BEFORE fetching (so we don't issue one extra request)
		elapsed := time.Since(startTime)
		if elapsed > TotalTimeout {
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=timeout elapsed_s=%d",
				taskID, mode, round, int(elapsed.Seconds())))
			return nil, WriteTimeout(c, taskID, elapsed)
		}

		// Fetch task status
		fetchStart := time.Now()
		resp, err := adaptor.FetchTask(adaptor.baseURL, adaptor.apiKey, pollBody, "")
		if err != nil {
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=network_error latency_ms=%d err=%s",
				taskID, mode, round, time.Since(fetchStart).Milliseconds(), err.Error()))
			// Network errors are transient — continue polling unless it's a hard failure
			if isHardNetworkError(err) {
				return nil, WriteError(c, err, taskID, StagePoll)
			}
			time.Sleep(PollInterval)
			continue
		}

		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=read_error err=%s",
				taskID, mode, round, readErr.Error()))
			time.Sleep(PollInterval)
			continue
		}

		// MAJOR fix: classify by HTTP status BEFORE parsing body.
		// A 5xx during polling is an upstream error, not a malformed response.
		// 4xx during polling (e.g. 401 key revoked mid-flight) is also terminal.
		// Only explicit error codes (>=300) trigger this; default-zero (synthetic
		// responses) falls through to normal decode.
		if resp.StatusCode >= 300 {
			snippet := truncateSnippet(string(respBody), 200)
			var pollErr error
			if resp.StatusCode >= 500 {
				pollErr = fmt.Errorf("apimart_upstream_error: poll returned HTTP %d | body=%s", resp.StatusCode, snippet)
			} else {
				pollErr = fmt.Errorf("apimart_submit_error: poll rejected with HTTP %d | body=%s", resp.StatusCode, snippet)
			}
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=http_%d",
				taskID, mode, round, resp.StatusCode))
			return nil, WriteError(c, pollErr, taskID, StagePoll)
		}

		// Parse state machine result (defensive: never panic)
		taskInfo, parseErr := adaptor.ParseTaskResult(respBody)
		if parseErr != nil {
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=parse_error err=%s",
				taskID, mode, round, parseErr.Error()))
			// Malformed response — write error and stop
			return nil, WriteError(c, parseErr, taskID, StageParse)
		}

		switch taskInfo.Status {
		case model.TaskStatusSuccess:
			totalElapsed := int(time.Since(startTime).Seconds())
			imageCount := 0
			logger.LogInfo(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=completed images=? total_elapsed_s=%d latency_ms=%d",
				taskID, mode, round, totalElapsed, time.Since(fetchStart).Milliseconds()))
			// Re-parse to get full TaskStatusResponse for normalization
			var taskResp TaskStatusResponse
			if unmarshalErr := common.Unmarshal(respBody, &taskResp); unmarshalErr != nil {
				return nil, WriteError(c, unmarshalErr, taskID, StageParse)
			}
			if taskResp.Data.Result != nil {
				imageCount = len(taskResp.Data.Result.Images)
			}
			LogAPIMartRequest(c, taskID, mode, StagePoll, "completed", map[string]any{
				"round":         round,
				"images":        imageCount,
				"total_elapsed_s": totalElapsed,
				"latency_ms":    time.Since(fetchStart).Milliseconds(),
			})
			imageResp, normErr := NormalizeSuccessResult(&taskResp)
			if normErr != nil {
				// MAJOR fix: completed but no extractable URL — surface as
				// apimart_failed instead of returning 200 with empty data.
				emptyErr := fmt.Errorf("apimart task failed: completed with no image URLs (task_id=%s)", taskID)
				logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=empty_result",
					taskID, mode, round))
				return nil, WriteError(c, emptyErr, taskID, StagePoll)
			}
			return imageResp, nil

		case model.TaskStatusFailure:
			failedErr := fmt.Errorf("apimart task failed: %s (task_id=%s)", taskInfo.Reason, taskID)
			logger.LogWarn(c, fmt.Sprintf("[APIMart] task_id=%s mode=%s stage=poll round=%d status=failed reason=%s",
				taskID, mode, round, taskInfo.Reason))
			return nil, WriteError(c, failedErr, taskID, StagePoll)

		default: // Submitted or InProgress — continue polling
			progress := 0
			// Try to extract progress from raw response for logging
			var partialResp struct {
				Data struct {
					Progress int `json:"progress"`
				} `json:"data"`
			}
			if _ = common.Unmarshal(respBody, &partialResp); partialResp.Data.Progress > 0 {
				progress = partialResp.Data.Progress
			}
			LogAPIMartRequest(c, taskID, mode, StagePoll, "processing", map[string]any{
				"round":    round,
				"progress": progress,
				"latency_ms": time.Since(fetchStart).Milliseconds(),
			})
			time.Sleep(PollInterval)
		}
	}
}

// isHardNetworkError returns true for network errors that are unlikely to recover
// from (DNS failure, connection refused, etc.) vs transient ones (timeout).
func isHardNetworkError(err error) bool {
	msg := strings.ToLower(err.Error())
	hardKeywords := []string{
		"connection refused",
		"dns",
		"no such host",
		"network is unreachable",
		"tls handshake",
	}
	for _, kw := range hardKeywords {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// doSubmit wraps DoRequest + DoResponse to extract task_id cleanly.
//
// Note on error status codes: BuildRequestBody may return a *taskHTTPError for
// CLIENT errors that should reach the caller with a 4xx code (e.g. reference
// image > 20MB → 400). We use errors.As to detect it and preserve its
// StatusCode/Code instead of collapsing everything into a 500 internal error.
// The caller (ExecuteSync) routes taskErr through WriteError, which honors the
// APIMartErrorDetail.StatusCode override for client errors.
func doSubmit(c *gin.Context, info *relaycommon.RelayInfo, adaptor *TaskAdaptor) (string, []byte, *dto.TaskError) {
	// Build request body from context
	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		// Preserve client-error status codes (e.g. 400 for oversized image).
		var httpErr *taskHTTPError
		if errors.As(err, &httpErr) {
			return "", nil, &dto.TaskError{
				Error:      err,
				Code:       httpErr.Code,
				StatusCode: httpErr.StatusCode,
			}
		}
		return "", nil, &dto.TaskError{
			Error:      fmt.Errorf("build request body: %w", err),
			Code:       "build_body_failed",
			StatusCode: http.StatusInternalServerError,
		}
	}

	resp, err := adaptor.DoRequest(c, info, bodyReader)
	if err != nil {
		return "", nil, &dto.TaskError{
			Error:      fmt.Errorf("do request: %w", err),
			Code:       "do_request_failed",
			StatusCode: http.StatusInternalServerError,
		}
	}
	defer resp.Body.Close()

	return adaptor.DoResponse(c, resp, info)
}
