package apimart_official

// ============================
// APIMart Official channel (gpt-image-2-official) Data Transfer Objects.
// Field names and JSON tags match the official OpenAI-channel contract
// (docs.apimart.ai/.../gpt-image-2/official). Distinct from the self-operated
// channel DTO in relay/channel/task/apimart/: 12 body fields set, *int
// OutputCompression, numeric TaskErrorDetail.Code, extra TaskData fields.
// ============================

// OfficialGenerateRequest is the request body for POST /v1/images/generations
// on the official channel. Mirrors the 12 official body fields exactly.
type OfficialGenerateRequest struct {
	Model             string   `json:"model"`
	Prompt            string   `json:"prompt"`
	N                 int      `json:"n"`
	Size              string   `json:"size,omitempty"`
	Resolution        string   `json:"resolution,omitempty"`
	Quality           string   `json:"quality,omitempty"`
	Background        string   `json:"background,omitempty"`
	Moderation        string   `json:"moderation,omitempty"`
	OutputFormat      string   `json:"output_format,omitempty"`
	OutputCompression *int     `json:"output_compression,omitempty"` // 0-100, only jpeg/webp; *int so 0 is distinct from unset
	ImageUrls         []string `json:"image_urls,omitempty"`
	MaskUrl           string   `json:"mask_url,omitempty"`
}

// SubmitResponse is the response from POST /v1/images/generations.
type SubmitResponse struct {
	Code int                `json:"code"`
	Data []SubmitDataEntry  `json:"data"`
}

// SubmitDataEntry is a single entry in the submit response data array.
type SubmitDataEntry struct {
	Status string `json:"status"`
	TaskID string `json:"task_id"`
}

// TaskStatusResponse is the response from GET /v1/tasks/{task_id}.
type TaskStatusResponse struct {
	Code int      `json:"code"`
	Data TaskData `json:"data"`
}

// TaskData contains the full task status information.
// Adds CreditsCost and EstimatedTime (official response fields the
// self-operated DTO does not surface); Code uses int on TaskErrorDetail.
type TaskData struct {
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	Progress     int             `json:"progress"`
	Created      int64           `json:"created"`
	Completed    int64           `json:"completed,omitempty"`
	ActualTime   int             `json:"actual_time,omitempty"`
	Cost         float64         `json:"cost,omitempty"`
	CreditsCost  float64         `json:"credits_cost,omitempty"`
	EstimatedTime int            `json:"estimated_time,omitempty"`
	Result       *TaskResult     `json:"result,omitempty"`
	Error        *TaskErrorDetail `json:"error,omitempty"`
}

// TaskResult contains the image results when the task is completed.
// The official upstream packs multiple URLs for n>1 into a single image
// entry's Url array; the response normalizer fully expands images[].url[].
type TaskResult struct {
	Images []TaskImage `json:"images"`
}

// TaskImage represents a single image result with a URL array and expiry.
type TaskImage struct {
	Url      []string `json:"url"`
	ExpiresAt int64   `json:"expires_at,omitempty"`
}

// TaskErrorDetail holds failure information. Official channel returns a
// NUMERIC code (unlike the self-operated channel's string code).
type TaskErrorDetail struct {
	Message string `json:"message"`
	Code    int    `json:"code,omitempty"`
}
