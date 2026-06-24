package apimart_official

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"strings"

	"github.com/gin-gonic/gin"
)

// maxImageSize is the APIMart single-image/mask upload limit (20 MB).
const maxImageSize = 20 * 1024 * 1024

// multipartFormMaxMemory limits ParseMultipartForm memory allocation (32 MB).
const multipartFormMaxMemory = 32 << 20

// ErrUploadTooLarge is returned when an uploaded image or mask exceeds 20 MB.
var ErrUploadTooLarge = errors.New("apimart_official: uploaded file exceeds 20 MB limit")

// taskHTTPError wraps an error with an HTTP status code so BuildRequestBody can
// signal client errors (4xx) through the standard error return path.
type taskHTTPError struct {
	Err        error
	StatusCode int
	Code       string
}

func (e *taskHTTPError) Error() string { return e.Err.Error() }
func (e *taskHTTPError) Unwrap() error { return e.Err }

// applyMultipartFields extracts multipart `image` and `mask` fields and populates
// the request DTO's ImageUrls and MaskUrl. Implements the official channel's
// image-to-image + inpainting support (PRD D6).
//
// Field priority: "image" > "image[]" > "image[0]"; "mask" > "mask[]" > "mask[0]".
// Each file is base64-encoded as a data URL.
//
// When no multipart form is present (plain JSON text-to-image), this is a no-op.
// A mask without an image is allowed here — the upstream rejects it with
// build_request_failed (verified), and the caller's error handling surfaces that.
func applyMultipartFields(c *gin.Context, genReq *OfficialGenerateRequest) error {
	mf := c.Request.MultipartForm
	if mf == nil {
		ct := c.Request.Header.Get("Content-Type")
		if !strings.Contains(ct, "multipart/form-data") {
			return nil // plain JSON → text-to-image, nothing to do
		}
		if err := c.Request.ParseMultipartForm(multipartFormMaxMemory); err != nil {
			return fmt.Errorf("apimart_official: parse multipart form failed: %w", err)
		}
		mf = c.Request.MultipartForm
	}
	if mf == nil || len(mf.File) == 0 {
		return nil
	}

	// image → ImageUrls (collect ALL files under the winning key — the OpenAI
	// Node SDK serializes an image array as repeated "image[]" parts)
	if imgHeaders, err := extractFiles(mf, []string{"image", "image[]", "image[0]"}); err != nil {
		return err
	} else {
		for _, fh := range imgHeaders {
			imgBytes, mime, err := readFileHeader(fh)
			if err != nil {
				return err
			}
			genReq.ImageUrls = append(genReq.ImageUrls, encodeToDataURL(imgBytes, mime))
		}
	}

	// mask → MaskUrl (single file: a mask is one PNG, not an array)
	if maskHeaders, err := extractFiles(mf, []string{"mask", "mask[]", "mask[0]"}); err != nil {
		return err
	} else if len(maskHeaders) > 0 {
		maskBytes, mime, err := readFileHeader(maskHeaders[0])
		if err != nil {
			return err
		}
		genReq.MaskUrl = encodeToDataURL(maskBytes, mime)
	}

	return nil
}

// extractFiles collects ALL files under the FIRST candidate key that has files.
// Field priority is preserved (first key with files wins), and files under
// lower-priority keys are NOT merged in — this avoids double-counting when a
// client sends the same image under both "image" and "image[]".
//
// Returns an empty slice (nil error) when no candidate field is present.
func extractFiles(mf *multipart.Form, candidates []string) ([]*multipart.FileHeader, error) {
	for _, key := range candidates {
		if files := mf.File[key]; len(files) > 0 {
			return files, nil
		}
	}
	return nil, nil
}

// readFileHeader opens a FileHeader, validates its size (≤20MB), reads it, and
// returns (bytes, mimeType). MIME is taken from the part's Content-Type with
// extension-based fallback.
func readFileHeader(fh *multipart.FileHeader) ([]byte, string, error) {
	if fh.Size > maxImageSize {
		return nil, "", &taskHTTPError{
			Err:        fmt.Errorf("%w: got %d bytes", ErrUploadTooLarge, fh.Size),
			StatusCode: 400,
			Code:       "file_too_large",
		}
	}
	f, err := fh.Open()
	if err != nil {
		return nil, "", fmt.Errorf("apimart_official: open multipart file failed: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, "", fmt.Errorf("apimart_official: read multipart file failed: %w", err)
	}
	mime := fh.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = detectMimeFromFilename(fh.Filename)
	}
	if mime == "" {
		mime = "image/png"
	}
	return data, mime, nil
}

// encodeToDataURL returns "data:<mime>;base64,<encoded>".
func encodeToDataURL(data []byte, mime string) string {
	return fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(data))
}

// detectMimeFromFilename maps common image extensions to MIME types.
func detectMimeFromFilename(filename string) string {
	ext := ""
	for i := len(filename) - 1; i >= 0; i-- {
		if filename[i] == '.' {
			ext = filename[i+1:]
			break
		}
	}
	switch strings.ToLower(ext) {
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
