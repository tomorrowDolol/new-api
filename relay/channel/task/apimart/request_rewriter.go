package apimart

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"

	"github.com/gin-gonic/gin"
)

// maxImageSize is the APIMart single-image upload limit (20 MB).
const maxImageSize = 20 * 1024 * 1024

// multipartFormMaxMemory limits ParseMultipartForm memory allocation (32 MB).
const multipartFormMaxMemory = 32 << 20 // 32 MB

// ErrImageTooLarge is returned when the uploaded image exceeds the 20 MB limit.
var ErrImageTooLarge = errors.New("apimart: reference image size exceeds 20 MB limit")

// taskHTTPError wraps an error with an HTTP status code so that BuildRequestBody
// can signal client errors (4xx) vs server errors (5xx) through the standard
// error return path. Callers can use errors.As to extract the status code.
type taskHTTPError struct {
	Err        error
	StatusCode int
	Code       string
}

func (e *taskHTTPError) Error() string { return e.Err.Error() }
func (e *taskHTTPError) Unwrap() error { return e.Err }

// extractImagesFromMultipart extracts ALL image files from a multipart form
// request.
//
// Field priority: "image" > "image[]" > "image[0]" — the FIRST candidate key
// that has files wins, and ALL files under that key are collected. Files under
// lower-priority keys are NOT merged in (avoids double-counting when a client
// sends the same image under both "image" and "image[]").
//
// The OpenAI Node SDK serializes an array of images as the SAME field name
// repeated (e.g. multiple "image[]" parts), so collecting all files under the
// winning key is required to support multi-reference image-to-image.
//
// Returns (fileHeaders, error). An empty slice with nil error means no image
// field exists — caller should degrade to pure text-to-image generation.
func extractImagesFromMultipart(c *gin.Context) ([]*multipart.FileHeader, error) {
	mf := c.Request.MultipartForm
	if mf == nil {
		// Only attempt to parse if the request claims to be multipart.
		// Non-multipart requests (e.g. plain JSON) should degrade silently
		// rather than returning an error — this is the "no image field" path.
		ct := c.Request.Header.Get("Content-Type")
		if !strings.Contains(ct, "multipart/form-data") {
			return nil, nil
		}
		if err := c.Request.ParseMultipartForm(multipartFormMaxMemory); err != nil {
			return nil, fmt.Errorf("apimart: parse multipart form failed: %w", err)
		}
		mf = c.Request.MultipartForm
	}
	if mf == nil || len(mf.File) == 0 {
		return nil, nil
	}

	// The first candidate key with files wins; collect ALL files under it.
	for _, key := range []string{"image", "image[]", "image[0]"} {
		if files := mf.File[key]; len(files) > 0 {
			return files, nil
		}
	}
	return nil, nil
}

// readFileHeader opens a FileHeader, validates its size (≤20MB), reads its
// bytes, and determines the MIME type (from the part's Content-Type, falling
// back to extension-based detection).
func readFileHeader(fh *multipart.FileHeader) ([]byte, string, error) {
	if fh.Size > maxImageSize {
		return nil, "", fmt.Errorf("%w: got %d bytes", ErrImageTooLarge, fh.Size)
	}
	file, err := fh.Open()
	if err != nil {
		return nil, "", fmt.Errorf("apimart: failed to open image file: %w", err)
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		return nil, "", fmt.Errorf("apimart: failed to read image file: %w", err)
	}

	mimeType := fh.Header.Get("Content-Type")
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = detectMimeTypeFromFilename(fh.Filename)
	}
	if mimeType == "" {
		mimeType = "image/png" // safe default
	}
	return fileBytes, mimeType, nil
}

// encodeImageToDataURL encodes raw image bytes into a data URL string.
//
// Output format: data:<mime>;base64,<encoded_data>
func encodeImageToDataURL(fileBytes []byte, mimeType string) string {
	encoded := base64.StdEncoding.EncodeToString(fileBytes)
	return fmt.Sprintf("data:%s;base64,%s", mimeType, encoded)
}

// BuildImageToImageRequest builds an APIMart GenerateRequest from an edits-style
// multipart request. When the multipart form contains an image file, it extracts
// the file, base64-encodes it, and places the data URL into ImageUrls.
// When no image is present, it degrades gracefully to pure text-to-image.
func BuildImageToImageRequest(c *gin.Context, info *relaycommon.RelayInfo, baseReq *GenerateRequest) (*GenerateRequest, error) {
	// Start with a copy of baseReq so we never mutate the original
	genReq := &GenerateRequest{
		Model:            baseReq.Model,
		Prompt:           baseReq.Prompt,
		N:                baseReq.N,
		Size:             baseReq.Size,
		Resolution:       baseReq.Resolution,
		OfficialFallback: baseReq.OfficialFallback,
	}

	fileHeaders, err := extractImagesFromMultipart(c)
	if err != nil {
		return nil, fmt.Errorf("apimart: extract images from multipart failed: %w", err)
	}

	// Encode EVERY collected reference image into ImageUrls. Each file is
	// size-validated individually inside readFileHeader so a single oversized
	// image still surfaces a 400 (see ErrImageTooLarge).
	for _, fh := range fileHeaders {
		fileBytes, mimeType, err := readFileHeader(fh)
		if err != nil {
			if errors.Is(err, ErrImageTooLarge) {
				return nil, &taskHTTPError{
					Err:        err,
					StatusCode: http.StatusBadRequest,
					Code:       "image_too_large",
				}
			}
			return nil, err
		}
		dataURL := encodeImageToDataURL(fileBytes, mimeType)
		genReq.ImageUrls = append(genReq.ImageUrls, dataURL)
	}
	// If fileHeaders was empty, ImageUrls stays nil → degrade to text-to-image.

	return genReq, nil
}

// ShouldRewriteToGenerations returns true when the relay mode is ImagesEdits
// and the channel type indicates APIMart, meaning we should rewrite the request
// from /v1/images/edits to /v1/images/generations + image_urls.
func ShouldRewriteToGenerations(info *relaycommon.RelayInfo) bool {
	return info.RelayMode == relayconstant.RelayModeImagesEdits
}

// detectMimeTypeFromFilename maps common image extensions to MIME types.
func detectMimeTypeFromFilename(filename string) string {
	ext := ""
	for i := len(filename) - 1; i >= 0; i-- {
		if filename[i] == '.' {
			ext = filename[i+1:]
			break
		}
	}
	switch ext {
	case "png":
		return "image/png"
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	default:
		return ""
	}
}
