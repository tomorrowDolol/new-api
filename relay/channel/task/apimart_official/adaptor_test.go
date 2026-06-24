package apimart_official

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// helper: build an ImageRequest with n
func imgReqWithN(n int) *dto.ImageRequest {
	un := uint(n)
	return &dto.ImageRequest{Prompt: "p", N: &un}
}

// ============================
// n clamp — official channel allows n in [1,4] (D3)
// ============================

func TestClampN_OfficialRange(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want int
	}{
		{"zero -> 1", 0, 1},
		{"negative -> 1", -3, 1},
		{"one stays", 1, 1},
		{"two stays", 2, 2},
		{"three stays", 3, 3},
		{"four stays", 4, 4},
		{"five clamps to 4", 5, 4},
		{"ten clamps to 4", 10, 4},
		{"hundred clamps to 4", 100, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := imgReqWithN(tt.in)
			clampN(req)
			if req.N == nil {
				t.Fatalf("N nil after clamp")
			}
			got := int(*req.N)
			if got != tt.want {
				t.Errorf("n=%d -> %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestClampN_NilIsSafe(t *testing.T) {
	req := &dto.ImageRequest{Prompt: "p", N: nil}
	clampN(req) // must not panic
	if req.N != nil {
		t.Errorf("nil N should stay nil, got %d", *req.N)
	}
}

// ============================
// ParseTaskResult — basic state machine (completed/failed/processing/submitted)
// pending/cancelled come in #15; here only the #13 baseline.
// ============================

func TestParseTaskResult_CompletedExtractsAllURLs(t *testing.T) {
	// completed with n=4 shape: ParseTaskResult sets Status=Success and the
	// sync wrapper re-normalizes the full body; here we just assert the status
	// transition + that the data is parseable (URL flattening is NormalizeSuccessResult's job).
	body := []byte(`{"code":200,"data":{"id":"t1","status":"completed","result":{"images":[{"url":["u1","u2","u3","u4"]}]}}}`)
	info, err := parseTaskResult(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusSuccess {
		t.Errorf("Status = %v, want success", info.Status)
	}
	if info.TaskID != "t1" {
		t.Errorf("TaskID = %q, want t1", info.TaskID)
	}
}

func TestParseTaskResult_FailedExtractsReason(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"t1","status":"failed","error":{"message":"content filter","code":400}}}`)
	info, err := parseTaskResult(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusFailure {
		t.Errorf("Status = %v, want failure", info.Status)
	}
	if info.Reason != "content filter" {
		t.Errorf("Reason = %q, want \"content filter\"", info.Reason)
	}
}

func TestParseTaskResult_SubmittedContinues(t *testing.T) {
	for _, st := range []string{"submitted", "processing", "pending"} {
		t.Run(st, func(t *testing.T) {
			body := []byte(`{"code":200,"data":{"id":"t1","status":"` + st + `"}}`)
			info, err := parseTaskResult(body)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if info.Status != model.TaskStatusInProgress && info.Status != model.TaskStatusSubmitted {
				t.Errorf("status %q -> %v, want continue-polling", st, info.Status)
			}
		})
	}
}

func TestParseTaskResult_MalformedJSON(t *testing.T) {
	body := []byte(`{not json`)
	_, err := parseTaskResult(body)
	if err == nil {
		t.Errorf("malformed JSON: expected error, got nil")
	}
}

// #15: cancelled is a TERMINAL failure state — must NOT be treated as
// "keep polling" (which would burn the full 600s timeout).
func TestParseTaskResult_CancelledIsTerminalFailure(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"t1","status":"cancelled"}}`)
	info, err := parseTaskResult(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusFailure {
		t.Errorf("cancelled -> Status = %v, want FAILURE (terminal)", info.Status)
	}
	if info.Reason == "" {
		t.Errorf("cancelled should carry a non-empty reason")
	}
	if !strings.Contains(strings.ToLower(info.Reason), "cancel") {
		t.Errorf("cancelled reason should mention cancel, got %q", info.Reason)
	}
}

// #15: explicit pending continues polling (defensive — already covered by
// SubmittedContinues, but lock it in as a named case).
func TestParseTaskResult_PendingContinues(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"t1","status":"pending"}}`)
	info, err := parseTaskResult(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusInProgress && info.Status != model.TaskStatusSubmitted {
		t.Errorf("pending -> %v, want continue-polling", info.Status)
	}
}

func TestParseTaskResult_UnknownStatusDefaultsPending(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"t1","status":"weird-new-state"}}`)
	info, err := parseTaskResult(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusInProgress && info.Status != model.TaskStatusSubmitted {
		t.Errorf("unknown status should default to continue-polling, got %v", info.Status)
	}
}

// buildRequestURL sanity
func TestBuildRequestURL(t *testing.T) {
	a := &TaskAdaptor{baseURL: "https://api.example.com"}
	c, _ := gin.CreateTestContext(nil)
	_ = c
	url, err := a.BuildRequestURL(nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if url != "https://api.example.com/v1/images/generations" {
		t.Errorf("url = %q", url)
	}
}

// buildRequestHeader sanity
func TestBuildRequestHeader(t *testing.T) {
	a := &TaskAdaptor{apiKey: "secret"}
	req, _ := http.NewRequest("POST", "https://x", nil)
	err := a.BuildRequestHeader(nil, req, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if req.Header.Get("Authorization") != "Bearer secret" {
		t.Errorf("auth header = %q", req.Header.Get("Authorization"))
	}
	if req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("content-type = %q", req.Header.Get("Content-Type"))
	}
}

// GetModelList / GetChannelName
func TestAdaptor_Metadata(t *testing.T) {
	a := &TaskAdaptor{}
	if a.GetChannelName() != "apimart_official" {
		t.Errorf("channel name = %q", a.GetChannelName())
	}
	ml := a.GetModelList()
	if len(ml) != 1 || ml[0] != "gpt-image-2-official" {
		t.Errorf("model list = %v", ml)
	}
}
