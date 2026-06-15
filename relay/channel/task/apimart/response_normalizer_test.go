package apimart

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// ============================
// T6. Response Normalizer Tests
// Tests for NormalizeSuccessResult: single/multi/empty/malformed flatten correctness
//
// MAJOR fix: NormalizeSuccessResult now returns (*dto.ImageResponse, error).
// Empty/nil results return (nil, ErrEmptyResult) instead of a 200 with empty data.
// ============================

func TestNormalizeSuccessResult_SingleImage(t *testing.T) {
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_001",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/img/a.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected 1 image, got %d", len(resp.Data))
	}
	if resp.Data[0].Url != "https://cdn.apimart.ai/img/a.png" {
		t.Errorf("Url = %q, want %q", resp.Data[0].Url, "https://cdn.apimart.ai/img/a.png")
	}
}

func TestNormalizeSuccessResult_MultipleImages(t *testing.T) {
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_002",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://cdn.apimart.ai/img/a.png"}},
					{Url: []string{"https://cdn.apimart.ai/img/b.png"}},
					{Url: []string{"https://cdn.apimart.ai/img/c.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}
	if len(resp.Data) != 3 {
		t.Fatalf("expected 3 images, got %d", len(resp.Data))
	}
}

// MAJOR fix: empty images array now returns error (was silent 200 with empty data).
func TestNormalizeSuccessResult_EmptyImagesArray_ReturnsError(t *testing.T) {
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_003",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err == nil {
		t.Fatal("expected error for empty images array, got nil")
	}
	if !errors.Is(err, ErrEmptyResult) {
		t.Errorf("expected ErrEmptyResult, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response on error, got %+v", resp)
	}
}

// MAJOR fix: nil result now returns error (was silent 200 with empty data).
func TestNormalizeSuccessResult_NilResult_ReturnsError(t *testing.T) {
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_004",
			Status: "completed",
			Result: nil, // no result at all
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err == nil {
		t.Fatal("expected error for nil result, got nil")
	}
	if !errors.Is(err, ErrEmptyResult) {
		t.Errorf("expected ErrEmptyResult, got %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response on error, got %+v", resp)
	}
}

func TestNormalizeSuccessResult_ImageWithEmptyURL(t *testing.T) {
	// Image entry exists but url array is empty — that entry is skipped;
	// but the OTHER entry is valid, so overall it succeeds with 1 image.
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_005",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{}},           // empty URL array → skipped
					{Url: []string{"valid.png"}}, // valid entry
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected 1 image (empty-URL one skipped), got %d", len(resp.Data))
	}
	if resp.Data[0].Url != "valid.png" {
		t.Errorf("Url = %q, want %q", resp.Data[0].Url, "valid.png")
	}
}

// MAJOR fix: when ALL image entries have empty url arrays, returns error.
func TestNormalizeSuccessResult_AllEmptyURLs_ReturnsError(t *testing.T) {
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_005b",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{}},
					{Url: []string{}},
				},
			},
		},
	}

	_, err := NormalizeSuccessResult(taskResp)
	if err == nil {
		t.Fatal("expected error when all url arrays are empty, got nil")
	}
	if !errors.Is(err, ErrEmptyResult) {
		t.Errorf("expected ErrEmptyResult, got %v", err)
	}
}

func TestNormalizeSuccessResult_MultipleURLsInOneImage_TakesFirst(t *testing.T) {
	// APIMart returns url[] array per image; we take url[0]
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_006",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"primary.png", "thumbnail.png", "preview.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected 1 image, got %d", len(resp.Data))
	}
	if resp.Data[0].Url != "primary.png" {
		t.Errorf("should take first URL, got %q", resp.Data[0].Url)
	}
}

func TestNormalizeSuccessResult_CreatedTimestampWithinTolerance(t *testing.T) {
	before := time.Now().Unix()

	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_007",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"test.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}

	after := time.Now().Unix()

	if resp.Created < before || resp.Created > after {
		t.Errorf("Created = %d, expected between %d and %d", resp.Created, before, after)
	}
}

func TestNormalizeSuccessResult_JSONRoundtrip(t *testing.T) {
	// Verify the output can be serialized to valid OpenAI-compatible JSON
	taskResp := &TaskStatusResponse{
		Data: TaskData{
			ID:     "task_rt",
			Status: "completed",
			Result: &TaskResult{
				Images: []TaskImage{
					{Url: []string{"https://example.com/img.png"}},
				},
			},
		},
	}

	resp, err := NormalizeSuccessResult(taskResp)
	if err != nil {
		t.Fatalf("NormalizeSuccessResult failed: %v", err)
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("failed to marshal normalized response: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}

	// Check top-level fields exist
	if _, ok := parsed["created"]; !ok {
		t.Error("'created' field missing from output")
	}
	if _, ok := parsed["data"]; !ok {
		t.Error("'data' field missing from output")
	}

	// Check data is an array
	dataArr, ok := parsed["data"].([]interface{})
	if !ok {
		t.Fatal("'data' should be an array")
	}
	if len(dataArr) != 1 {
		t.Fatalf("expected 1 image in data array, got %d", len(dataArr))
	}
}
