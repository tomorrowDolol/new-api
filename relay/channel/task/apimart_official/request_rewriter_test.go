package apimart_official

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// makeMultipartRequest builds a multipart request with the given fields and
// returns a gin.Context with the form parsed.
func makeMultipartRequest(t *testing.T, fields map[string][][]byte) *gin.Context {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for name, files := range fields {
		for _, content := range files {
			part, err := writer.CreateFormFile(name, name+".png")
			if err != nil {
				t.Fatalf("create form file %s: %v", name, err)
			}
			part.Write(content)
		}
	}
	writer.Close()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, "/", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	c.Request = req
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		t.Fatalf("parse multipart: %v", err)
	}
	return c
}

func decodeDataURLPayload(t *testing.T, dataURL string) []byte {
	t.Helper()
	idx := strings.Index(dataURL, "base64,")
	if idx < 0 {
		t.Fatalf("not a base64 data URL: %q", dataURL)
	}
	dec, err := base64.StdEncoding.DecodeString(dataURL[idx+len("base64,"):])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return dec
}

// ============================
// applyMultipartFields — mask + image extraction
// ============================

// Mask + image present → MaskUrl + ImageUrls both populated as data URLs.
func TestApplyMultipartFields_MaskAndImage(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"image": {[]byte("PNGDATA")},
		"mask":  {[]byte("MASKDATA")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 1 {
		t.Fatalf("ImageUrls len = %d, want 1", len(genReq.ImageUrls))
	}
	if !strings.HasPrefix(genReq.ImageUrls[0], "data:image/") {
		t.Errorf("ImageUrl not a data URL: %q", genReq.ImageUrls[0])
	}
	if genReq.MaskUrl == "" {
		t.Fatal("MaskUrl empty, expected base64 data URL")
	}
	if !strings.HasPrefix(genReq.MaskUrl, "data:image/") {
		t.Errorf("MaskUrl not a data URL: %q", genReq.MaskUrl)
	}
}

func TestApplyMultipartFields_MaskOnly(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"mask": {[]byte("MASKDATA")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if genReq.MaskUrl == "" {
		t.Fatal("MaskUrl should be set even without an image field")
	}
	if len(genReq.ImageUrls) != 0 {
		t.Errorf("ImageUrls should be empty, got %d", len(genReq.ImageUrls))
	}
}

func TestApplyMultipartFields_ImageOnly(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"image": {[]byte("PNGDATA")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 1 {
		t.Errorf("ImageUrls len = %d, want 1", len(genReq.ImageUrls))
	}
	if genReq.MaskUrl != "" {
		t.Errorf("MaskUrl should be empty without a mask, got %q", genReq.MaskUrl)
	}
}

func TestApplyMultipartFields_NoFields_PlainJSON(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"prompt":"p"}`))
	c.Request.Header.Set("Content-Type", "application/json")

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 0 || genReq.MaskUrl != "" {
		t.Errorf("plain JSON: expected no fields, got ImageUrls=%v MaskUrl=%q", genReq.ImageUrls, genReq.MaskUrl)
	}
}

// Field priority: "mask" wins over "mask[]".
func TestApplyMultipartFields_MaskFieldPriority(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	p1, _ := writer.CreateFormFile("mask", "a.png")
	p1.Write([]byte("PRIMARY"))
	p2, _ := writer.CreateFormFile("mask[]", "b.png")
	p2.Write([]byte("ARRAY"))
	writer.Close()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		t.Fatalf("parse: %v", err)
	}

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if genReq.MaskUrl == "" {
		t.Fatal("MaskUrl empty")
	}
	dec := decodeDataURLPayload(t, genReq.MaskUrl)
	if string(dec) != "PRIMARY" {
		t.Errorf("mask field priority: decoded = %q, want \"PRIMARY\"", string(dec))
	}
}

// Mask > 20MB → error.
func TestApplyMultipartFields_MaskTooLarge(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	oversized := bytes.Repeat([]byte("X"), 21*1024*1024)
	c := makeMultipartRequest(t, map[string][][]byte{"mask": {oversized}})

	err := applyMultipartFields(c, genReq)
	if err == nil {
		t.Fatal("expected error for >20MB mask, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "20 mb") {
		t.Errorf("error should mention 20 MB limit, got: %v", err)
	}
}

// Mask > 20MB → error (same for image).
func TestApplyMultipartFields_ImageTooLarge(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	oversized := bytes.Repeat([]byte("X"), 21*1024*1024)
	c := makeMultipartRequest(t, map[string][][]byte{"image": {oversized}})

	err := applyMultipartFields(c, genReq)
	if err == nil {
		t.Fatal("expected error for >20MB image, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "20 mb") {
		t.Errorf("error should mention 20 MB limit, got: %v", err)
	}
}

// ============================
// Multiple reference images (image / image[] repeated)
// ============================

// Multiple images under the same "image[]" key must ALL be collected into
// ImageUrls, not just the first. The OpenAI Node SDK serializes an image
// array as repeated "image[]" parts.
func TestApplyMultipartFields_MultipleImagesViaBracketField(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"image[]": {[]byte("IMG-ONE"), []byte("IMG-TWO"), []byte("IMG-THREE")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 3 {
		t.Fatalf("ImageUrls len = %d, want 3 (only first ref reaches APIMart otherwise)", len(genReq.ImageUrls))
	}
	for i, u := range genReq.ImageUrls {
		dec := decodeDataURLPayload(t, u)
		want := fmt.Sprintf("IMG-%s", []string{"ONE", "TWO", "THREE"}[i])
		if string(dec) != want {
			t.Errorf("ImageUrls[%d] decoded = %q, want %q", i, string(dec), want)
		}
	}
}

// Multiple images under the plain "image" key (same key repeated) must also
// all be collected.
func TestApplyMultipartFields_MultipleImagesViaPlainField(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"image": {[]byte("A"), []byte("B")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 2 {
		t.Fatalf("ImageUrls len = %d, want 2", len(genReq.ImageUrls))
	}
}

// Multiple reference images + a mask: image[] x3 + mask. All 3 images must
// land in ImageUrls and the single mask in MaskUrl.
func TestApplyMultipartFields_MultipleImagesWithMask(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	c := makeMultipartRequest(t, map[string][][]byte{
		"image[]": {[]byte("REF1"), []byte("REF2")},
		"mask":    {[]byte("MASK")},
	})

	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 2 {
		t.Fatalf("ImageUrls len = %d, want 2", len(genReq.ImageUrls))
	}
	if genReq.MaskUrl == "" {
		t.Fatal("MaskUrl empty, expected the single mask data URL")
	}
}

// Field priority with multiple files: "image" with 2 files wins over "image[]"
// with 1 file; only the 2 files under "image" are collected (no cross-key merge).
func TestApplyMultipartFields_FieldPriorityWithMultipleImages(t *testing.T) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	// lower priority image[] with 1 file
	p, _ := writer.CreateFormFile("image[]", "fb.png")
	p.Write([]byte("FALLBACK"))
	// higher priority image with 2 files
	p, _ = writer.CreateFormFile("image", "p1.png")
	p.Write([]byte("PRIMARY-A"))
	p, _ = writer.CreateFormFile("image", "p2.png")
	p.Write([]byte("PRIMARY-B"))
	writer.Close()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		t.Fatalf("parse: %v", err)
	}

	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	if err := applyMultipartFields(c, genReq); err != nil {
		t.Fatalf("applyMultipartFields: %v", err)
	}
	if len(genReq.ImageUrls) != 2 {
		t.Fatalf("expected 2 ImageUrls from priority 'image' field, got %d", len(genReq.ImageUrls))
	}
}

// One oversized image among many must still surface the 20MB error.
func TestApplyMultipartFields_MultipleImagesOneTooLarge(t *testing.T) {
	genReq := &OfficialGenerateRequest{Model: "m", Prompt: "p", N: 1}
	ok := []byte("OK")
	huge := bytes.Repeat([]byte("X"), 21*1024*1024)
	c := makeMultipartRequest(t, map[string][][]byte{"image[]": {ok, huge}})

	err := applyMultipartFields(c, genReq)
	if err == nil {
		t.Fatal("expected error when one of multiple images exceeds 20MB")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "20 mb") {
		t.Errorf("error should mention 20 MB limit, got: %v", err)
	}
}
