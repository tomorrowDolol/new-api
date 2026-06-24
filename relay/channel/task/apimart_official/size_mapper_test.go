package apimart_official

import (
	"strings"
	"testing"
)

// ============================
// MapOfficialSize tests
// ============================

// TestMapOfficialSize_KnownRatiosPassthrough — official mapper does NOT translate
// known ratios to pixels; it passes them through verbatim and leaves resolution
// to be set by the request body separately.
func TestMapOfficialSize_KnownRatiosPassthrough(t *testing.T) {
	ratios := []string{
		"16:9", "9:16", "4:3", "3:4", "5:4", "4:5",
		"2:1", "1:2", "3:1", "1:3", "21:9", "9:21",
		"1:1", "3:2", "2:3",
	}
	for _, in := range ratios {
		t.Run("ratio_"+in, func(t *testing.T) {
			gotSize, gotRes, err := MapOfficialSize(in)
			if err != nil {
				t.Fatalf("ratio %q: unexpected error: %v", in, err)
			}
			if gotSize != in {
				t.Errorf("ratio %q: size not passed through, got %q", in, gotSize)
			}
			if gotRes != "" {
				t.Errorf("ratio %q: resolution should be empty for a pure ratio, got %q", in, gotRes)
			}
		})
	}
}

func TestMapOfficialSize_Auto(t *testing.T) {
	gotSize, gotRes, err := MapOfficialSize("auto")
	if err != nil {
		t.Fatalf("auto: unexpected error: %v", err)
	}
	if gotSize != "auto" {
		t.Errorf("auto: size = %q, want \"auto\"", gotSize)
	}
	if gotRes != "" {
		t.Errorf("auto: resolution should be empty, got %q", gotRes)
	}
}

func TestMapOfficialSize_PixelStringPassthrough(t *testing.T) {
	tests := []struct {
		name    string
		size    string
		wantRes string
	}{
		{"1k pixel", "1024x1024", "1k"},
		{"~1k landscape", "1881x836", "1k"},
		{"2k pixel long edge 2048", "2048x2048", "2k"},
		{"2k landscape", "2560x1440", "2k"},
		{"4k pixel long edge 3840", "3840x2160", "4k"},
		{"4k portrait", "2160x3840", "4k"},
		{"8k", "7680x4320", "4k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotSize, gotRes, err := MapOfficialSize(tt.size)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tt.name, err)
			}
			if gotSize != tt.size {
				t.Errorf("%s: size = %q, want passthrough %q", tt.name, gotSize, tt.size)
			}
			if gotRes != tt.wantRes {
				t.Errorf("%s: resolution = %q, want %q", tt.name, gotRes, tt.wantRes)
			}
		})
	}
}

func TestMapOfficialSize_CaseInsensitive(t *testing.T) {
	gotSize, _, err := MapOfficialSize("AUTO")
	if err != nil {
		t.Fatalf("AUTO: unexpected error: %v", err)
	}
	if gotSize != "auto" {
		t.Errorf("AUTO: size = %q, want normalized \"auto\"", gotSize)
	}
}

func TestMapOfficialSize_WhitespaceTrimmed(t *testing.T) {
	gotSize, _, err := MapOfficialSize("  16:9  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotSize != "16:9" {
		t.Errorf("size = %q, want \"16:9\"", gotSize)
	}
}

func TestMapOfficialSize_InvalidFormats(t *testing.T) {
	tests := []string{
		"",          // empty
		"   ",       // whitespace only
		"bad",       // not a ratio or pixel string
		"1024",      // single number
		"abcxdef",   // non-numeric pixels
		"1024x1024x1024", // too many parts
		"63x63",    // below 64 minimum
		"8193x8193", // above 8192 maximum
	}
	for _, in := range tests {
		t.Run("invalid_"+in, func(t *testing.T) {
			_, _, err := MapOfficialSize(in)
			if err == nil {
				t.Errorf("input %q: expected error, got nil", in)
			}
			if err != nil && !strings.Contains(err.Error(), "unsupported") {
				t.Errorf("input %q: error should mention 'unsupported', got: %v", in, err)
			}
		})
	}
}
