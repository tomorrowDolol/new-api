package apimart_official

import (
	"errors"
	"testing"
)

// ============================
// NormalizeSuccessResult — official channel n>1 flatten
// ============================

// P0 REGRESSION PROTECTION: official channel n=4 packs 4 URLs into a SINGLE
// image entry's url array. The self-operated normalizer takes only url[0],
// LOSING images 2-4. The official normalizer must FULLY expand images[].url[].
func TestNormalizeSuccessResult_N4MultiURLSingleImage(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{
		Images: []TaskImage{
			{Url: []string{"u1", "u2", "u3", "u4"}}, // single image, 4 urls
		},
	}
	out, err := NormalizeSuccessResult(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Data) != 4 {
		t.Fatalf("P0 REGRESSION: expected 4 flattened images, got %d — images 2-4 would be LOST", len(out.Data))
	}
	want := []string{"u1", "u2", "u3", "u4"}
	for i, w := range want {
		if out.Data[i].Url != w {
			t.Errorf("Data[%d].Url = %q, want %q", i, out.Data[i].Url, w)
		}
	}
}

// Also handles the self-op-style multi-image-single-url shape correctly.
func TestNormalizeSuccessResult_MultiImageSingleURL(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{
		Images: []TaskImage{
			{Url: []string{"u1"}},
			{Url: []string{"u2"}},
		},
	}
	out, err := NormalizeSuccessResult(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Data) != 2 {
		t.Fatalf("expected 2 images, got %d", len(out.Data))
	}
}

// Mixed shape: image[0] has 3 urls, image[1] has 1 url → 4 total.
func TestNormalizeSuccessResult_MixedShape(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{
		Images: []TaskImage{
			{Url: []string{"u1", "u2", "u3"}},
			{Url: []string{"u4"}},
		},
	}
	out, err := NormalizeSuccessResult(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Data) != 4 {
		t.Fatalf("expected 4 flattened images, got %d", len(out.Data))
	}
}

func TestNormalizeSuccessResult_SingleImage(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{
		Images: []TaskImage{{Url: []string{"only"}}},
	}
	out, err := NormalizeSuccessResult(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Data) != 1 || out.Data[0].Url != "only" {
		t.Errorf("got %+v, want single {only}", out.Data)
	}
}

func TestNormalizeSuccessResult_NilResult(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = nil
	_, err := NormalizeSuccessResult(resp)
	if !errors.Is(err, ErrEmptyResult) {
		t.Errorf("nil Result: expected ErrEmptyResult, got %v", err)
	}
}

func TestNormalizeSuccessResult_EmptyImages(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{Images: []TaskImage{}}
	_, err := NormalizeSuccessResult(resp)
	if !errors.Is(err, ErrEmptyResult) {
		t.Errorf("empty Images: expected ErrEmptyResult, got %v", err)
	}
}

// An image entry with an empty url array contributes nothing (no panic, no empty slot).
func TestNormalizeSuccessResult_EmptyURLArraySkipped(t *testing.T) {
	resp := &TaskStatusResponse{}
	resp.Data.Status = "completed"
	resp.Data.Result = &TaskResult{
		Images: []TaskImage{
			{Url: []string{}},
			{Url: []string{"u1"}},
		},
	}
	out, err := NormalizeSuccessResult(resp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Data) != 1 || out.Data[0].Url != "u1" {
		t.Errorf("got %+v, want single {u1} (empty url array skipped)", out.Data)
	}
}
