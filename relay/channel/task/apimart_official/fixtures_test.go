package apimart_official

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

// fixture wraps a dry-run golden sample file. The non-underscore fields are
// the real upstream response; _comment/_source/etc are metadata.
type fixture struct {
	Comment               string            `json:"_comment"`
	Source                string            `json:"_source"`
	P0                    bool              `json:"_p0_regression"`
	Synthesized           bool              `json:"_synthesized"`
	ExpectedFlattenCount  int               `json:"_expected_flatten_count"`
	ExpectedStateMachine  string            `json:"_expected_state_machine"`
	Response              json.RawMessage   `json:"response"`
}

func loadFixture(t *testing.T, name string) *fixture {
	t.Helper()
	path := filepath.Join("testfixtures", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", name, err)
	}
	return &f
}

// P0 GOLDEN: the n=4 dry-run sample must flatten to exactly 4 images.
func TestFixture_N4MultiURL_FlattensTo4(t *testing.T) {
	f := loadFixture(t, "official_dryrun_n4_multiurl.json")
	var taskResp TaskStatusResponse
	if err := json.Unmarshal(f.Response, &taskResp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	out, err := NormalizeSuccessResult(&taskResp)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(out.Data) != f.ExpectedFlattenCount {
		t.Fatalf("P0 GOLDEN MISMATCH: fixture says flatten to %d, got %d — regression!",
			f.ExpectedFlattenCount, len(out.Data))
	}
}

// jpeg fixture: output_format=jpeg honored → URL ends in .jpg.
func TestFixture_JpegURL_Honored(t *testing.T) {
	f := loadFixture(t, "official_dryrun_jpeg_url.json")
	var taskResp TaskStatusResponse
	if err := json.Unmarshal(f.Response, &taskResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := NormalizeSuccessResult(&taskResp)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(out.Data) != 1 {
		t.Fatalf("expected 1 image, got %d", len(out.Data))
	}
	url := out.Data[0].Url
	if !endsWith(url, ".jpg") {
		t.Errorf("jpeg fixture URL should end in .jpg, got %q", url)
	}
}

// pending fixture: must be a continue-polling state (not terminal).
func TestFixture_Pending_ContinuesPolling(t *testing.T) {
	f := loadFixture(t, "official_dryrun_pending.json")
	var taskResp TaskStatusResponse
	if err := json.Unmarshal(f.Response, &taskResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Verify credits_cost/estimated_time parse (the billing fields the DTO added).
	if taskResp.Data.CreditsCost != 1.6872 {
		t.Errorf("CreditsCost = %v, want 1.6872", taskResp.Data.CreditsCost)
	}
	if taskResp.Data.EstimatedTime != 60 {
		t.Errorf("EstimatedTime = %v, want 60", taskResp.Data.EstimatedTime)
	}
	info, err := parseTaskResult(f.Response)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status == model.TaskStatusSuccess || info.Status == model.TaskStatusFailure {
		t.Errorf("pending must be continue-polling, got terminal %v", info.Status)
	}
}

// cancelled fixture: must be TERMINAL failure (not continue polling).
func TestFixture_Cancelled_IsTerminalFailure(t *testing.T) {
	f := loadFixture(t, "official_dryrun_cancelled.json")
	info, err := parseTaskResult(f.Response)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Status != model.TaskStatusFailure {
		t.Errorf("cancelled fixture: Status = %v, want FAILURE (terminal)", info.Status)
	}
}

// mask-404 fixture: failed status with build_request_failed, error.code is int.
func TestFixture_Mask404_FailedWithIntCode(t *testing.T) {
	f := loadFixture(t, "official_dryrun_mask_404.json")
	var taskResp TaskStatusResponse
	if err := json.Unmarshal(f.Response, &taskResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if taskResp.Data.Status != "failed" {
		t.Errorf("status = %q, want failed", taskResp.Data.Status)
	}
	if taskResp.Data.Error == nil {
		t.Fatal("Error nil")
	}
	if taskResp.Data.Error.Code != 400 {
		t.Errorf("error.code = %v, want int 400", taskResp.Data.Error.Code)
	}
}

// submit-ack fixture: task_id extraction from submit response.
func TestFixture_SubmitAck_TaskIDExtracted(t *testing.T) {
	f := loadFixture(t, "official_dryrun_submit_ack.json")
	var submitResp SubmitResponse
	if err := json.Unmarshal(f.Response, &submitResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if submitResp.Code != 200 || len(submitResp.Data) != 1 {
		t.Fatalf("submit shape wrong: %+v", submitResp)
	}
	if submitResp.Data[0].TaskID != "task_01KVCJXP3P4RAGQPWXE6A0JZ4G" {
		t.Errorf("task_id = %q", submitResp.Data[0].TaskID)
	}
}

func endsWith(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}
