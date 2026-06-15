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

// extractImageFromMultipart extracts the image file from a multipart form request.
//
// Field priority: "image" > "image[]" > "image[0]"
//
// Returns (fileBytes, mimeType, error).
// If no image field exists, returns (nil, "", nil) — caller should degrade to
// pure text-to-image generation.
func extractImageFromMultipart(c *gin.Context) ([]byte, string, error) {
	mf := c.Request.MultipartForm
	if mf == nil {
		// Only attempt to parse if the request claims to be multipart.
		// Non-multipart requests (e.g. plain JSON) should degrade silently
		// rather than returning an error — this is the "no image field" path.
		ct := c.Request.Header.Get("Content-Type")
		if !strings.Contains(ct, "multipart/form-data") {
			return nil, "", nil
		}
		if err := c.Request.ParseMultipartForm(multipartFormMaxMemory); err != nil {
			return nil, "", fmt.Errorf("apimart: parse multipart form failed: %w", err)
		}
		mf = c.Request.MultipartForm
	}
	if mf == nil || len(mf.File) == 0 {
		return nil, "", nil
	}

	// Try field candidates in priority order
	var fileHeader *multipart.FileHeader
	for _, key := range []string{"image", "image[]", "image[0]"} {
		if files := mf.File[key]; len(files) > 0 {
			fileHeader = files[0]
			break
		}
	}
	if fileHeader == nil {
		return nil, "", nil
	}

	// Validate file size <= 20MB before reading
	if fileHeader.Size > maxImageSize {
		return nil, "", fmt.Errorf("%w: got %d bytes", ErrImageTooLarge, fileHeader.Size)
	}

	file, err := fileHeader.Open()
	if err != nil {
		return nil, "", fmt.Errorf("apimart: failed to open image file: %w", err)
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		return nil, "", fmt.Errorf("apimart: failed to read image file: %w", err)
	}

	// Determine MIME type from Content-Type header; fallback to extension-based detection
	mimeType := fileHeader.Header.Get("Content-Type")
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = detectMimeTypeFromFilename(fileHeader.Filename)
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

	fileBytes, mimeType, err := extractImageFromMultipart(c)
	if err != nil {
		// Size errors: return HTTP 400 so the caller can respond appropriately
		if errors.Is(err, ErrImageTooLarge) {
			return nil, &taskHTTPError{
				Err:        err,
				StatusCode: http.StatusBadRequest,
				Code:       "image_too_large",
			}
		}
		return nil, fmt.Errorf("apimart: extract image from multipart failed: %w", err)
	}

	if len(fileBytes) > 0 {
		dataURL := encodeImageToDataURL(fileBytes, mimeType)
		genReq.ImageUrls = []string{dataURL}
	}
	// else: no image field → degrade to text-to-image (genReq.ImageUrls stays nil)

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
