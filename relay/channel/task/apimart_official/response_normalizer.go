package apimart_official

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/dto"
)

// ErrEmptyResult is returned when a completed task has no extractable image URLs.
// Surfacing this (rather than returning 200 with empty data) avoids the silent
// regression where ImgX's gallery shows nothing on a nominally-successful request.
var ErrEmptyResult = errors.New("apimart_official: completed task returned no image URLs")

// NormalizeSuccessResult converts an official-channel completed TaskStatusResponse
// into a standard OpenAI-compatible ImageResponse.
//
// P0 FLATTEN FIX: the official upstream, when n>1, packs multiple URLs into a
// SINGLE image entry's url array (e.g. n=4 -> images:[{url:[u1,u2,u3,u4]}]).
// The self-operated normalizer only takes url[0] and would LOSE images 2-4.
// This implementation FULLY expands images[].url[] — every url of every image
// becomes one data entry. It also correctly handles the multi-image-single-url
// (self-op-style) shape, so both upstream forms work.
func NormalizeSuccessResult(taskResp *TaskStatusResponse) (*dto.ImageResponse, error) {
	resp := &dto.ImageResponse{
		Created: time.Now().Unix(),
	}

	if taskResp.Data.Result == nil {
		return nil, ErrEmptyResult
	}

	for _, img := range taskResp.Data.Result.Images {
		for _, u := range img.Url {
			resp.Data = append(resp.Data, dto.ImageData{Url: u})
		}
	}

	if len(resp.Data) == 0 {
		return nil, ErrEmptyResult
	}

	return resp, nil
}
