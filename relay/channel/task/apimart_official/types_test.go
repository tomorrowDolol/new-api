package apimart_official

import (
	"encoding/json"
	"strings"
	"testing"
)

// ============================
// OfficialGenerateRequest serialization
// ============================

func TestOfficialGenerateRequest_FullFields(t *testing.T) {
	comp := 80
	req := OfficialGenerateRequest{
		Model:            "gpt-image-2-official",
		Prompt:           "a cat",
		Size:             "16:9",
		Resolution:       "2k",
		Quality:          "high",
		Background:       "transparent",
		Moderation:       "low",
		OutputFormat:     "jpeg",
		OutputCompression: &comp,
		N:                4,
		ImageUrls:        []string{"data:image/png;base64,AAA"},
		MaskUrl:          "data:image/png;base64,BBB",
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	mustContain := []string{
		`"model":"gpt-image-2-official"`,
		`"prompt":"a cat"`,
		`"size":"16:9"`,
		`"resolution":"2k"`,
		`"quality":"high"`,
		`"background":"transparent"`,
		`"moderation":"low"`,
		`"output_format":"jpeg"`,
		`"output_compression":80`,
		`"n":4`,
		`"image_urls":["data:image/png;base64,AAA"]`,
		`"mask_url":"data:image/png;base64,BBB"`,
	}
	for _, want := range mustContain {
		if !strings.Contains(s, want) {
			t.Errorf("serialized body missing %s\nfull: %s", want, s)
		}
	}
}

// P0: OutputCompression is *int with omitempty — nil must NOT serialize to 0.
func TestOfficialGenerateRequest_OutputCompressionNilOmitted(t *testing.T) {
	req := OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	b, _ := json.Marshal(req)
	s := string(b)
	if strings.Contains(s, "output_compression") {
		t.Errorf("nil OutputCompression must be omitted; got: %s", s)
	}
}

func TestOfficialGenerateRequest_OptionalFieldsOmittedWhenEmpty(t *testing.T) {
	req := OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	b, _ := json.Marshal(req)
	s := string(b)
	// These all have omitempty and should not appear when zero
	omit := []string{"size", "resolution", "quality", "background", "moderation", "output_format", "image_urls", "mask_url"}
	for _, key := range omit {
		if strings.Contains(s, `"`+key+`"`) {
			t.Errorf("empty %q must be omitted; got: %s", key, s)
		}
	}
}

// ============================
// TaskStatusResponse — credits_cost / estimated_time / int error code
// ============================

func TestTaskStatusResponse_CreditsAndEstimatedTime(t *testing.T) {
	raw := `{
		"code": 200,
		"data": {
			"id": "task_1",
			"status": "completed",
			"credits_cost": 0.169,
			"estimated_time": 12,
			"result": {"images": [{"url": ["https://x/a.jpg"]}]}
		}
	}`
	var resp TaskStatusResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.CreditsCost != 0.169 {
		t.Errorf("CreditsCost = %v, want 0.169", resp.Data.CreditsCost)
	}
	if resp.Data.EstimatedTime != 12 {
		t.Errorf("EstimatedTime = %v, want 12", resp.Data.EstimatedTime)
	}
	if resp.Data.Result == nil || len(resp.Data.Result.Images) != 1 {
		t.Fatalf("Result/Images not parsed: %+v", resp.Data.Result)
	}
	if len(resp.Data.Result.Images[0].Url) != 1 || resp.Data.Result.Images[0].Url[0] != "https://x/a.jpg" {
		t.Errorf("Url array not parsed: %+v", resp.Data.Result.Images[0].Url)
	}
}

func TestTaskErrorDetail_CodeIsInt(t *testing.T) {
	raw := `{"code":200,"data":{"status":"failed","error":{"message":"bad","code":400}}}`
	var resp TaskStatusResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Error == nil {
		t.Fatalf("Error nil")
	}
	if resp.Data.Error.Code != 400 {
		t.Errorf("Code = %v (type %T), want int 400", resp.Data.Error.Code, resp.Data.Error.Code)
	}
	if resp.Data.Error.Message != "bad" {
		t.Errorf("Message = %q, want \"bad\"", resp.Data.Error.Message)
	}
}

// ============================
// SubmitResponse
// ============================

func TestSubmitResponse_TaskIDExtraction(t *testing.T) {
	raw := `{"code":200,"data":[{"status":"submitted","task_id":"task_xyz"}]}`
	var resp SubmitResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Code != 200 {
		t.Errorf("Code = %v, want 200", resp.Code)
	}
	if len(resp.Data) != 1 || resp.Data[0].TaskID != "task_xyz" {
		t.Errorf("task_id not extracted: %+v", resp.Data)
	}
}
