package apimart

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"

	"github.com/gin-gonic/gin"
)

// ============================
// Test helpers
// ============================

// createMultipartContext creates a gin.Context with a multipart form containing
// an image file with the given filename, MIME type, and content bytes.
func createMultipartContext(t *testing.T, fieldName, filename, contentType string, imageBytes []byte) *gin.Context {
	t.Helper()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	// Build multipart form in memory
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatalf("failed to create form file: %v", err)
	}
	if _, err := part.Write(imageBytes); err != nil {
		t.Fatalf("failed to write image bytes: %v", err)
	}
	writer.Close()

	// Create fake HTTP request with the multipart body
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	return c
}

// createMultipartContextWithRawHeader is like createMultipartContext but allows
// overriding the part's Content-Type header (simulating browser upload behavior).
func createMultipartContextWithRawHeader(t *testing.T, fieldName, filename string, imageBytes []byte, partContentType string) *gin.Context {
	t.Helper()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="` + fieldName + `"; filename="` + filename + `"`}
	if partContentType != "" {
		h["Content-Type"] = []string{partContentType}
	}
	part, err := writer.CreatePart(h)
	if err != nil {
		t.Fatalf("failed to create form part: %v", err)
	}
	if _, err := part.Write(imageBytes); err != nil {
		t.Fatalf("failed to write image bytes: %v", err)
	}
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	return c
}

// minimalBaseReq returns a valid base GenerateRequest for testing.
func minimalBaseReq() *GenerateRequest {
	return &GenerateRequest{
		Model:  "gpt-image-2",
		Prompt: "a beautiful sunset",
		N:      1,
		Size:   "1:1",
	}
}

// pngSignature is an 8-byte minimal PNG header for test fixtures.
var pngSignature = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

// jpegSignature is a minimal JPEG SOI marker.
var jpegSignature = []byte{0xFF, 0xD8, 0xFF, 0xE0}

// webpSignature is a minimal RIFF/WEBP header.
var webpSignature = []byte{'R', 'I', 'F', 'F', 0x00, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'}

// gifSignature is a minimal GIF89a header.
var gifSignature = []byte{'G', 'I', 'F', '8', '9', 'a'}

// ============================
// Tests: extractImagesFromMultipart + readFileHeader
// ============================

// extractFirst is a test helper: collect all image FileHeaders, read the first,
// and return its (bytes, mime). Mirrors the old single-file extract behavior.
func extractFirst(t *testing.T, c *gin.Context) ([]byte, string) {
	t.Helper()
	headers, err := extractImagesFromMultipart(c)
	if err != nil {
		t.Fatalf("extractImagesFromMultipart: %v", err)
	}
	if len(headers) == 0 {
		return nil, ""
	}
	b, m, err := readFileHeader(headers[0])
	if err != nil {
		t.Fatalf("readFileHeader: %v", err)
	}
	return b, m
}

func TestExtractImagesFromMultipart_PNG(t *testing.T) {
	imageData := append(pngSignature, make([]byte, 256)...)
	c := createMultipartContext(t, "image", "test.png", "image/png", imageData)

	fileBytes, mimeType := extractFirst(t, c)
	if len(fileBytes) != len(imageData) {
		t.Errorf("expected %d bytes, got %d", len(imageData), len(fileBytes))
	}
	if mimeType != "image/png" {
		t.Errorf("expected MIME image/png, got %s", mimeType)
	}
}

func TestExtractImagesFromMultipart_JPEG(t *testing.T) {
	imageData := append(jpegSignature, make([]byte, 128)...)
	c := createMultipartContext(t, "image", "photo.jpg", "image/jpeg", imageData)

	_, mimeType := extractFirst(t, c)
	if mimeType != "image/jpeg" {
		t.Errorf("expected MIME image/jpeg, got %s", mimeType)
	}
}

func TestExtractImagesFromMultipart_WebP(t *testing.T) {
	imageData := append(webpSignature, make([]byte, 64)...)
	c := createMultipartContext(t, "image", "art.webp", "image/webp", imageData)

	_, mimeType := extractFirst(t, c)
	if mimeType != "image/webp" {
		t.Errorf("expected MIME image/webp, got %s", mimeType)
	}
}

func TestExtractImagesFromMultipart_GIF(t *testing.T) {
	imageData := append(gifSignature, make([]byte, 32)...)
	c := createMultipartContext(t, "image", "anim.gif", "image/gif", imageData)

	_, mimeType := extractFirst(t, c)
	if mimeType != "image/gif" {
		t.Errorf("expected MIME image/gif, got %s", mimeType)
	}
}

func TestExtractImagesFromMultipart_FieldPriority(t *testing.T) {
	// Test that "image" field takes priority over "image[]"
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	// Add both "image[]" and "image" fields — "image" should win
	partA, _ := writer.CreateFormFile("image[]", "fallback.png")
	partA.Write([]byte("fallback-data"))
	partB, _ := writer.CreateFormFile("image", "primary.png")
	partB.Write([]byte("primary-data"))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	fileBytes, _ := extractFirst(t, c)
	if string(fileBytes) != "primary-data" {
		t.Errorf("expected primary data from 'image' field, got %q", string(fileBytes))
	}
}

func TestExtractImagesFromMultipart_TooLarge(t *testing.T) {
	// Create a 21 MB payload (exceeds 20MB limit)
	largeData := make([]byte, 21*1024*1024)
	c := createMultipartContext(t, "image", "huge.png", "image/png", largeData)

	headers, err := extractImagesFromMultipart(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, _, err = readFileHeader(headers[0])
	if err == nil {
		t.Fatal("expected error for oversized image, got nil")
	}
	if !strings.Contains(err.Error(), "20 MB") && !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("expected size-related error, got: %v", err)
	}
}

func TestExtractImagesFromMultipart_NoImageField(t *testing.T) {
	// Multipart form with only text fields, no file fields
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	writer.WriteField("prompt", "a cat")
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	headers, err := extractImagesFromMultipart(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(headers) != 0 {
		t.Errorf("expected no file headers when no image field present, got %d", len(headers))
	}
}

func TestExtractImagesFromMultipart_EmptyForm(t *testing.T) {
	// No multipart data at all
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	c.Request = req

	headers, err := extractImagesFromMultipart(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(headers) != 0 {
		t.Errorf("expected no file headers for empty request, got %d", len(headers))
	}
}

// ============================
// Tests: encodeImageToDataURL
// ============================

func TestEncodeImageToDataURL(t *testing.T) {
	data := []byte{0x01, 0x02, 0x03, 0x04}
	result := encodeImageToDataURL(data, "image/png")

	if !strings.HasPrefix(result, "data:image/png;base64,") {
		t.Errorf("expected data URL prefix, got: %s", result[:40])
	}
	// Verify the base64 portion decodes correctly
	b64Part := strings.TrimPrefix(result, "data:image/png;base64,")
	decoded, err := decodeB64(b64Part)
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}
	if !bytes.Equal(decoded, data) {
		t.Errorf("roundtrip mismatch: input=%v, decoded=%v", data, decoded)
	}
}

func TestEncodeImageToDataURL_JPEG(t *testing.T) {
	data := jpegSignature
	result := encodeImageToDataURL(data, "image/jpeg")

	if !strings.HasPrefix(result, "data:image/jpeg;base64,") {
		t.Errorf("expected image/jpeg data URL, got prefix: %s", result[:45])
	}
}

// ============================
// Tests: BuildImageToImageRequest
// ============================

func TestBuildImageToImageRequest_PNGToBase64(t *testing.T) {
	imageData := append(pngSignature, make([]byte, 512)...)
	c := createMultipartContext(t, "image", "ref.png", "image/png", imageData)
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	baseReq := minimalBaseReq()
	genReq, err := BuildImageToImageRequest(c, info, baseReq)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url, got %d", len(genReq.ImageUrls))
	}

	url := genReq.ImageUrls[0]
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Errorf("expected PNG data URL, got prefix: %s", url[:40])
	}

	// Verify prompt is preserved
	if genReq.Prompt != "a beautiful sunset" {
		t.Errorf("prompt not preserved: %s", genReq.Prompt)
	}
}

func TestBuildImageToImageRequest_TooLargeReturns400(t *testing.T) {
	largeData := make([]byte, 21*1024*1024)
	c := createMultipartContext(t, "image", "huge.png", "image/png", largeData)
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	_, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err == nil {
		t.Fatal("expected error for >20MB image")
	}

	// Verify it's a taskHTTPError with status 400
	var httpErr *taskHTTPError
	if errors.As(err, &httpErr) {
		if httpErr.StatusCode != http.StatusBadRequest {
			t.Errorf("expected status 400, got %d", httpErr.StatusCode)
		}
		if httpErr.Code != "image_too_large" {
			t.Errorf("expected code 'image_too_large', got %s", httpErr.Code)
		}
	} else {
		t.Errorf("expected *taskHTTPError, got %T: %v", err, err)
	}
}

func TestBuildImageToImageRequest_NoImageDegrades(t *testing.T) {
	// Multipart form without any image file field
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	writer.WriteField("prompt", "just text")
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)
	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error on degrade: %v", err)
	}

	// Should have no ImageUrls — pure text-to-image degradation
	if len(genReq.ImageUrls) != 0 {
		t.Errorf("expected empty ImageUrls on degrade, got %d entries", len(genReq.ImageUrls))
	}
	// Prompt must still be preserved
	if genReq.Prompt != "a beautiful sunset" {
		t.Errorf("prompt lost during degrade: %s", genReq.Prompt)
	}
}

func TestBuildImageToImageRequest_WebPSupport(t *testing.T) {
	imageData := append(webpSignature, make([]byte, 128)...)
	c := createMultipartContext(t, "image", "ref.webp", "image/webp", imageData)
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url, got %d", len(genReq.ImageUrls))
	}
	if !strings.HasPrefix(genReq.ImageUrls[0], "data:image/webp;base64,") {
		t.Errorf("expected WebP data URL, got: %s", genReq.ImageUrls[0][:45])
	}
}

func TestBuildImageToImageRequest_GIFSupport(t *testing.T) {
	imageData := append(gifSignature, make([]byte, 64)...)
	c := createMultipartContext(t, "image", "anim.gif", "image/gif", imageData)
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url, got %d", len(genReq.ImageUrls))
	}
	if !strings.HasPrefix(genReq.ImageUrls[0], "data:image/gif;base64,") {
		t.Errorf("expected GIF data URL, got: %s", genReq.ImageUrls[0][:44])
	}
}

func TestBuildImageToImageRequest_MIMEFallbackToExtension(t *testing.T) {
	// When Content-Type header is empty or octet-stream, fall back to extension detection
	imageData := append(pngSignature, make([]byte, 64)...)
	c := createMultipartContextWithRawHeader(t, "image", "photo.jpeg", imageData, "")
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("expected 1 image_url, got %d", len(genReq.ImageUrls))
	}
	if !strings.HasPrefix(genReq.ImageUrls[0], "data:image/jpeg;base64,") {
		t.Errorf("expected JPEG MIME from .jpeg extension fallback, got: %s", genReq.ImageUrls[0][:45])
	}
}

// ============================
// Tests: multiple reference images (image[] repeated field)
// ============================

// createMultipartContextMulti builds a multipart form with N files under the
// SAME field name (e.g. "image[]" repeated), mirroring how the OpenAI Node SDK
// serializes an array of images for images.edit. Returns a gin.Context with
// the form parsed.
func createMultipartContextMulti(t *testing.T, fieldName string, images [][]byte) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for i, img := range images {
		part, err := writer.CreateFormFile(fieldName, fmt.Sprintf("ref-%d.png", i))
		if err != nil {
			t.Fatalf("create form file %s[%d]: %v", fieldName, i, err)
		}
		if _, err := part.Write(img); err != nil {
			t.Fatalf("write form file %s[%d]: %v", fieldName, i, err)
		}
	}
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	return c
}

// Multiple images under "image[]" must ALL be encoded into ImageUrls, not just
// the first one. This reproduces the bug where only ref[0] reaches APIMart.
func TestBuildImageToImageRequest_MultipleImagesViaBracketField(t *testing.T) {
	img1 := append(pngSignature, []byte("IMG-ONE")...)
	img2 := append(pngSignature, []byte("IMG-TWO")...)
	img3 := append(pngSignature, []byte("IMG-THREE")...)
	c := createMultipartContextMulti(t, "image[]", [][]byte{img1, img2, img3})
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 3 {
		t.Fatalf("expected 3 image_urls (all refs), got %d — only the first ref reaches APIMart", len(genReq.ImageUrls))
	}
	// Each entry must be a valid PNG data URL
	for i, u := range genReq.ImageUrls {
		if !strings.HasPrefix(u, "data:image/png;base64,") {
			t.Errorf("ImageUrls[%d] not a PNG data URL: %s", i, u[:min(40, len(u))])
		}
	}
}

// Multiple images under plain "image" field (also legal: same key repeated)
// must also all be encoded.
func TestBuildImageToImageRequest_MultipleImagesViaPlainField(t *testing.T) {
	img1 := append(pngSignature, []byte("A")...)
	img2 := append(pngSignature, []byte("B")...)
	c := createMultipartContextMulti(t, "image", [][]byte{img1, img2})
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 2 {
		t.Fatalf("expected 2 image_urls, got %d", len(genReq.ImageUrls))
	}
}

// When both "image" and "image[]" exist, the higher-priority "image" field is
// used and ALL of its files are collected (no mixing across keys).
func TestBuildImageToImageRequest_FieldPriorityWithMultipleFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	// lower priority "image[]" with 1 file
	p, _ := writer.CreateFormFile("image[]", "fallback.png")
	p.Write(append(pngSignature, []byte("FALLBACK")...))
	// higher priority "image" with 2 files
	p, _ = writer.CreateFormFile("image", "primary-a.png")
	p.Write(append(pngSignature, []byte("PRIMARY-A")...))
	p, _ = writer.CreateFormFile("image", "primary-b.png")
	p.Write(append(pngSignature, []byte("PRIMARY-B")...))
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req

	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)
	genReq, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(genReq.ImageUrls) != 2 {
		t.Fatalf("expected 2 image_urls from priority 'image' field, got %d", len(genReq.ImageUrls))
	}
}

// A single oversized image among many must still trigger the 400 error path.
func TestBuildImageToImageRequest_MultipleImagesOneTooLarge(t *testing.T) {
	ok := append(pngSignature, make([]byte, 64)...)
	huge := make([]byte, 21*1024*1024)
	c := createMultipartContextMulti(t, "image[]", [][]byte{ok, huge})
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)

	_, err := BuildImageToImageRequest(c, info, minimalBaseReq())
	if err == nil {
		t.Fatal("expected error when one of multiple images exceeds 20MB")
	}
	var httpErr *taskHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 taskHTTPError, got %T: %v", err, err)
	}
}

// ============================
// Tests: ShouldRewriteToGenerations
// ============================

func TestShouldRewriteToGenerations_EditsMode(t *testing.T) {
	info := mockRelayInfo(relayconstant.RelayModeImagesEdits)
	if !ShouldRewriteToGenerations(info) {
		t.Error("expected true for relayconstant.RelayModeImagesEdits")
	}
}

func TestShouldRewriteToGenerations_GenerationsMode(t *testing.T) {
	info := mockRelayInfo(relayconstant.RelayModeImagesGenerations)
	if ShouldRewriteToGenerations(info) {
		t.Error("expected false for relayconstant.RelayModeImagesGenerations")
	}
}

// ============================
// Internal helpers (test-only)
// ============================

// decodeB64 is a test helper for verifying round-trip encoding.
func decodeB64(s string) ([]byte, error) {
	encoding := base64.StdEncoding
	return encoding.DecodeString(s)
}

// mockRelayInfo creates a minimal RelayInfo stub with the given relay mode.
func mockRelayInfo(relayMode int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayMode: relayMode,
	}
}
