package apimart_official

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ============================
// Official channel size mapper
// Pure functions, no side effects. Unlike the self-operated channel mapper
// (which TRANSLATES OpenAI pixels -> ratio+resolution), the official channel
// mapper CLASSIFIES the input and passes it through verbatim. The upstream
// accepts 15 known ratios, "auto", and arbitrary pixel strings directly.
// ============================

var (
	ErrUnsupportedOfficialSize = errors.New("unsupported size format for APIMart official")
)

// knownRatios is the set of aspect ratios the official upstream accepts verbatim.
// Resolution for a ratio is left empty — the request body carries it separately.
var knownRatios = map[string]bool{
	"16:9": true, "9:16": true,
	"4:3": true, "3:4": true,
	"5:4": true, "4:5": true,
	"2:1": true, "1:2": true,
	"3:1": true, "1:3": true,
	"21:9": true, "9:21": true,
	"1:1": true,
	"3:2": true, "2:3": true,
}

const (
	pixelMin = 64
	pixelMax = 8192
)

// MapOfficialSize classifies an incoming size string for the official channel.
//
// - "auto" or a known ratio  -> returned verbatim, resolution = "" (caller sets it).
// - A pixel string WxH        -> returned verbatim, resolution inferred from long edge
//                                (>=3840 -> "4k", >=2048 -> "2k", else "1k").
// - anything else            -> error.
func MapOfficialSize(size string) (outSize string, resolution string, err error) {
	size = strings.TrimSpace(size)
	lower := strings.ToLower(size)
	if lower == "" {
		return "", "", fmt.Errorf("%w: empty size", ErrUnsupportedOfficialSize)
	}

	// auto
	if lower == "auto" {
		return "auto", "", nil
	}

	// known ratio (compare case-insensitively)
	if knownRatios[lower] {
		return lower, "", nil
	}

	// pixel string?
	w, h, ok := parsePixelString(lower)
	if !ok {
		return "", "", fmt.Errorf("%w: %q", ErrUnsupportedOfficialSize, size)
	}
	if w < pixelMin || h < pixelMin || w > pixelMax || h > pixelMax {
		return "", "", fmt.Errorf("%w: %q (each side must be %d-%d)", ErrUnsupportedOfficialSize, size, pixelMin, pixelMax)
	}

	longEdge := w
	if h > longEdge {
		longEdge = h
	}
	switch {
	case longEdge >= 3840:
		return lower, "4k", nil
	case longEdge >= 2048:
		return lower, "2k", nil
	default:
		return lower, "1k", nil
	}
}

// parsePixelString parses "WxH" returning (width, height, true) on success.
func parsePixelString(s string) (int, int, bool) {
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	h, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return w, h, true
}
