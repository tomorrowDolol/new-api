package apimart

// ============================
// APIMart API Data Transfer Objects
// Field names and JSON tags match docs.apimart.ai official documentation
// ============================

// GenerateRequest is the request body for POST /v1/images/generations
type GenerateRequest struct {
	Model            string   `json:"model"`
	Prompt           string   `json:"prompt"`
	N                int      `json:"n"`
	Size             string   `json:"size,omitempty"`
	Resolution       string   `json:"resolution,omitempty"`
	ImageUrls        []string `json:"image_urls,omitempty"`
	OfficialFallback bool     `json:"official_fallback,omitempty"`
}

// SubmitResponse is the response from POST /v1/images/generations
type SubmitResponse struct {
	Code int              `json:"code"`
	Data []SubmitDataEntry `json:"data"`
}

// SubmitDataEntry represents a single entry in the submit response data array
type SubmitDataEntry struct {
	Status string `json:"status"`
	TaskID string `json:"task_id"`
}

// TaskStatusResponse is the response from GET /v1/tasks/{task_id}
type TaskStatusResponse struct {
	Code int     `json:"code"`
	Data TaskData `json:"data"`
}

// TaskData contains the full task status information
type TaskData struct {
	ID         string        `json:"id"`
	Status     string        `json:"status"` // submitted | processing | completed | failed
	Progress   int           `json:"progress"`
	Created    int64         `json:"created"`
	Completed  int64         `json:"completed,omitempty"`
	ActualTime int           `json:"actual_time,omitempty"`
	Cost       float64       `json:"cost,omitempty"`
	Result     *TaskResult   `json:"result,omitempty"`
	Error      *TaskErrorDetail `json:"error,omitempty"`
}

// TaskResult contains the image results when task is completed
type TaskResult struct {
	Images []TaskImage `json:"images"`
}

// TaskImage represents a single image result with URL array and expiry
type TaskImage struct {
	Url       []string `json:"url"`
	ExpiresAt int64    `json:"expires_at,omitempty"`
}

// TaskErrorDetail contains error information when task fails
type TaskErrorDetail struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}
