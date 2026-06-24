package apimart_official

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

// Poll timings mirror the self-operated channel (15s initial delay, 4s interval,
// 600s total). They are package-level vars (not consts) so tests can inject
// fast timings via setTestTimings without sleeping for real.
var (
	InitialPollDelay = 15 * time.Second
	PollInterval     = 4 * time.Second
	TotalTimeout     = 600 * time.Second
)

// setTestTimings overrides poll timings; tests call it then defer-restore.
// Not exported — test-only.
func setTestTimings(initial, interval, total time.Duration) {
	InitialPollDelay = initial
	PollInterval = interval
	TotalTimeout = total
}

// timeoutError is returned when TotalTimeout is exceeded.
var timeoutError = errors.New("apimart_official: task timeout")

// IsTimeoutError returns true if err is the official timeout sentinel.
func IsTimeoutError(err error) bool {
	return errors.Is(err, timeoutError)
}

// responseWrittenSentinel marks that ExecuteSync already wrote an HTTP response
// to gin.Context, so the caller must not write again.
var responseWrittenSentinel = errors.New("apimart_official: response already written to context")

// IsResponseWritten returns true if err is the response-written sentinel.
func IsResponseWritten(err error) bool {
	return errors.Is(err, responseWrittenSentinel)
}

// wrapResponseWritten wraps err with responseWrittenSentinel (test helper).
func wrapResponseWritten(err error) error {
	return fmt.Errorf("%w: %s", responseWrittenSentinel, err.Error())
}

// ExecuteSync runs the full submit -> poll -> normalize pipeline synchronously
// for the official channel. Structurally parallel to the self-operated
// sync_wrapper but calls this package's own adaptor + normalizer.
//
// #13 scope: happy path + n>1 flatten + basic state machine + timeout(504) +
// failed/upstream-error responses (basic 502 envelope). The full 6-class
// error normalization + cancelled terminal state lands in #15.
func ExecuteSync(c *gin.Context, info *relaycommon.RelayInfo, adaptor *TaskAdaptor) (*dto.ImageResponse, error) {
	startTime := time.Now()

	// --- Submit ---
	taskID, _, taskErr := doSubmit(c, info, adaptor)
	if taskErr != nil {
		return nil, writeError(c, taskErr.Error, "", http.StatusBadGateway, "apimart_submit_error")
	}

	// --- Initial delay ---
	if InitialPollDelay > 0 {
		time.Sleep(InitialPollDelay)
	}

	pollBody := map[string]any{
		"task_id": taskID,
		"action":  constant.TaskActionGenerate,
	}

	for round := 1; ; round++ {
		elapsed := time.Since(startTime)
		if elapsed > TotalTimeout {
			logger.LogWarn(c, fmt.Sprintf("[APIMartOfficial] task_id=%s round=%d status=timeout elapsed_s=%d",
				taskID, round, int(elapsed.Seconds())))
			return nil, writeTimeout(c, taskID, elapsed)
		}

		resp, err := adaptor.FetchTask(adaptor.baseURL, adaptor.apiKey, pollBody, "")
		if err != nil {
			if isHardNetworkError(err) {
				return nil, writeError(c, err, taskID, http.StatusBadGateway, "apimart_network_error")
			}
			time.Sleep(PollInterval)
			continue
		}

		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			time.Sleep(PollInterval)
			continue
		}

		if resp.StatusCode >= 300 {
			pollErr := fmt.Errorf("upstream HTTP %d during poll", resp.StatusCode)
			etype := "apimart_upstream_error"
			if resp.StatusCode < 500 {
				etype = "apimart_submit_error"
			}
			return nil, writeError(c, pollErr, taskID, http.StatusBadGateway, etype)
		}

		taskInfo, parseErr := adaptor.ParseTaskResult(respBody)
		if parseErr != nil {
			return nil, writeError(c, parseErr, taskID, http.StatusBadGateway, "apimart_malformed_response")
		}

		switch taskInfo.Status {
		case model.TaskStatusSuccess:
			var taskResp TaskStatusResponse
			if err := common.Unmarshal(respBody, &taskResp); err != nil {
				return nil, writeError(c, err, taskID, http.StatusBadGateway, "apimart_malformed_response")
			}
			imageResp, normErr := NormalizeSuccessResult(&taskResp)
			if normErr != nil {
				return nil, writeError(c, normErr, taskID, http.StatusBadGateway, "apimart_failed")
			}
			return imageResp, nil

		case model.TaskStatusFailure:
			failedErr := fmt.Errorf("task failed: %s", taskInfo.Reason)
			return nil, writeError(c, failedErr, taskID, http.StatusBadGateway, "apimart_failed")

		default: // submitted / processing / pending / unknown -> keep polling
			time.Sleep(PollInterval)
		}
	}
}

// doSubmit wraps BuildRequestBody + DoRequest + DoResponse.
func doSubmit(c *gin.Context, info *relaycommon.RelayInfo, adaptor *TaskAdaptor) (string, []byte, *dto.TaskError) {
	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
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

// writeError classifies the error (PRD D9 — 6 types), writes a structured JSON
// body to gin.Context with the right HTTP status (timeout→504, else→502), and
// returns responseWrittenSentinel wrapping the original error.
// When errTypeOverride is non-empty it is used as-is (callers that already know
// the type, e.g. malformed parse); otherwise classifyError decides.
func writeError(c *gin.Context, err error, taskID string, _ int, errTypeOverride string) error {
	etype := errTypeOverride
	if etype == "" {
		etype = classifyError(err, taskID)
	}
	httpStatus := httpStatusForErrorType(etype)
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		body := gin.H{
			"type":    etype,
			"message": err.Error(),
		}
		if taskID != "" {
			body["task_id"] = taskID
		}
		c.JSON(httpStatus, body)
	}
	return fmt.Errorf("%w: %s", responseWrittenSentinel, err.Error())
}

// writeTimeout writes a 504 with task_id + elapsed_seconds and returns an error
// that wraps BOTH responseWrittenSentinel (so IsResponseWritten is true) and
// timeoutError (so IsTimeoutError is true). Callers check either.
func writeTimeout(c *gin.Context, taskID string, elapsed time.Duration) error {
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		c.JSON(http.StatusGatewayTimeout, gin.H{
			"type":            "apimart_timeout",
			"task_id":         taskID,
			"elapsed_seconds": int(elapsed.Seconds()),
			"message":         "task polling exceeded total timeout",
		})
	}
	// Chain both sentinels: outer = responseWritten, inner (via %w on timeoutError)
	// = timeout. errors.Is matches either.
	return fmt.Errorf("%w: %w", responseWrittenSentinel, timeoutError)
}

// isHardNetworkError returns true for unrecoverable network errors.
func isHardNetworkError(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"connection refused", "dns", "no such host", "network is unreachable", "tls handshake"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}
