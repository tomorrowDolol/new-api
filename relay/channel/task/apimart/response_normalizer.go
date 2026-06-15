package apimart

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/dto"
)

// ErrEmptyResult is returned when a completed task has no extractable image URLs.
// This is the regression PRD wants to avoid — a 200 with empty data silently
// breaking ImgX's gallery. Callers must surface it as a structured error.
var ErrEmptyResult = errors.New("apimart: completed task returned no image URLs")

// NormalizeSuccessResult converts an APIMart completed TaskStatusResponse into
// a standard OpenAI-compatible ImageResponse.
//
// APIMart's response has a deeply nested structure:
//
//	data.result.images[0].url[0]  (3-level nested arrays)
//
// This function flattens it to:
//
//	{ created: <unix_ts>, data: [{ url: "..." }, { url: "..." }] }
//
// It supports multi-image results: each images[i] becomes data[i].
//
// MAJOR fix: if the completed response has NO extractable URL (result nil,
// images empty, url array empty), returns (nil, ErrEmptyResult). This prevents
// the silent "200 with empty data" regression that PRD explicitly warns about.
func NormalizeSuccessResult(taskResp *TaskStatusResponse) (*dto.ImageResponse, error) {
	resp := &dto.ImageResponse{
		Created: time.Now().Unix(),
	}

	if taskResp.Data.Result == nil {
		return nil, ErrEmptyResult
	}

	for _, img := range taskResp.Data.Result.Images {
		if len(img.Url) > 0 {
			resp.Data = append(resp.Data, dto.ImageData{
				Url: img.Url[0],
			})
		}
	}

	if len(resp.Data) == 0 {
		return nil, ErrEmptyResult
	}

	return resp, nil
}

