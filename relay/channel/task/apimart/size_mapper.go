package apimart

import (
	"errors"
	"fmt"
	"strings"
)

// ============================
// Size Mapper: OpenAI pixel format <-> APIMart ratio + resolution
// Pure functions, no side effects, highly testable
// ============================

var (
	ErrUnsupportedSize = errors.New("unsupported size format for APIMart")
)

// sizeMapping defines the bidirectional mapping between OpenAI pixel sizes
// and APIMart (ratio, resolution) pairs.
var sizeMapping = map[string]struct {
	ratio      string
	resolution string
}{
	"1024x1024": {"1:1", "2k"},
	"1024x1536": {"2:3", "2k"},
	"1536x1024": {"3:2", "2k"},
	"2048x2048": {"1:1", "4k"},
	"3840x2160": {"16:9", "4k"},
	"2160x3840": {"9:16", "4k"},
	"auto":      {"auto", "1k"},
}

// OpenAIToAPIMart converts an OpenAI pixel size string (e.g. "1024x1024")
// into APIMart's ratio and resolution format (e.g. "1:1", "2k").
// Returns error for unsupported sizes.
func OpenAIToAPIMart(size string) (ratio string, resolution string, err error) {
	size = strings.TrimSpace(strings.ToLower(size))
	if size == "" {
		return "", "", fmt.Errorf("%w: empty size", ErrUnsupportedSize)
	}

	mapping, ok := sizeMapping[size]
	if !ok {
		return "", "", fmt.Errorf("%w: %q", ErrUnsupportedSize, size)
	}
	return mapping.ratio, mapping.resolution, nil
}

// APIMartToOpenAI performs a reverse approximate mapping from APIMart's
// ratio and resolution back to an OpenAI pixel size string.
// Used for logging and error messages. Returns "unknown" if no match found.
func APIMartToOpenAI(ratio, resolution string) string {
	ratio = strings.TrimSpace(strings.ToLower(ratio))
	resolution = strings.TrimSpace(strings.ToLower(resolution))

	for openAISize, mapping := range sizeMapping {
		if mapping.ratio == ratio && mapping.resolution == resolution {
			return openAISize
		}
	}
	return "unknown"
}
