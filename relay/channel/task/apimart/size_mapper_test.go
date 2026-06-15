package apimart

import (
	"strings"
	"testing"
)

// ============================
// OpenAIToAPIMart tests
// ============================

func TestOpenAIToAPIMart_StandardMappings(t *testing.T) {
	tests := []struct {
		name       string
		size       string
		wantRatio  string
		wantRes    string
		wantErr    bool
	}{
		// 7 standard mappings from PRD
		{"1024x1024 square 2k", "1024x1024", "1:1", "2k", false},
		{"1024x1536 portrait 2k", "1024x1536", "2:3", "2k", false},
		{"1536x1024 landscape 2k", "1536x1024", "3:2", "2k", false},
		{"2048x2048 square 4k", "2048x2048", "1:1", "4k", false},
		{"3840x2160 widescreen 4k", "3840x2160", "16:9", "4k", false},
		{"2160x3840 portrait 4k", "2160x3840", "9:16", "4k", false},
		{"auto default", "auto", "auto", "1k", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotRatio, gotRes, err := OpenAIToAPIMart(tt.size)
			if (err != nil) != tt.wantErr {
				t.Errorf("OpenAIToAPIMart() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if gotRatio != tt.wantRatio || gotRes != tt.wantRes {
				t.Errorf("OpenAIToAPIMart() = (%q, %q), want (%q, %q)", gotRatio, gotRes, tt.wantRatio, tt.wantRes)
			}
		})
	}
}

func TestOpenAIToAPIMart_CaseInsensitive(t *testing.T) {
	tests := []struct {
		name      string
		size      string
		wantRatio string
		wantRes   string
	}{
		{"uppercase", "1024X1024", "1:1", "2k"},
		{"mixed case", "Auto", "auto", "1k"},
		{"mixed case pixels", "1024x1536", "2:3", "2k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotRatio, gotRes, err := OpenAIToAPIMart(tt.size)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if gotRatio != tt.wantRatio || gotRes != tt.wantRes {
				t.Errorf("got (%q, %q), want (%q, %q)", gotRatio, gotRes, tt.wantRatio, tt.wantRes)
			}
		})
	}
}

func TestOpenAIToAPIMart_WhitespaceTrimmed(t *testing.T) {
	gotRatio, gotRes, err := OpenAIToAPIMart("  1024x1024  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotRatio != "1:1" || gotRes != "2k" {
		t.Errorf("got (%q, %q), want (\"1:1\", \"2k\")", gotRatio, gotRes)
	}
}

func TestOpenAIToAPIMart_UnsupportedSizes(t *testing.T) {
	tests := []struct {
		name    string
		size    string
		wantErr bool
	}{
		{"empty string", "", true},
		{"512x512 small", "512x512", true},
		{"256x256 tiny", "256x256", true},
		{"bad format no x", "bad_format", true},
		{"bad format extra x", "1024x1024x1024", true},
		{"non-numeric", "abcxdef", true},
		{"just spaces", "   ", true},
		{"768x1344 unsupported", "768x1344", true},
		{"1344x768 unsupported", "1344x768", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := OpenAIToAPIMart(tt.size)
			if (err != nil) != tt.wantErr {
				t.Errorf("OpenAIToAPIMart() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "unsupported size format") {
				t.Errorf("error should contain 'unsupported size format', got: %v", err)
			}
		})
	}
}

// ============================
// APIMartToOpenAI tests (reverse mapping)
// ============================

func TestAPIMartToOpenAI_StandardReverseMappings(t *testing.T) {
	tests := []struct {
		name         string
		ratio        string
		resolution   string
		wantOpenAISize string
	}{
		{"square 2k", "1:1", "2k", "1024x1024"},
		{"portrait 2k", "2:3", "2k", "1024x1536"},
		{"landscape 2k", "3:2", "2k", "1536x1024"},
		{"square 4k", "1:1", "4k", "2048x2048"},
		{"widescreen 4k", "16:9", "4k", "3840x2160"},
		{"portrait 4k", "9:16", "4k", "2160x3840"},
		{"auto default", "auto", "1k", "auto"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := APIMartToOpenAI(tt.ratio, tt.resolution)
			if got != tt.wantOpenAISize {
				t.Errorf("APIMartToOpenAI() = %q, want %q", got, tt.wantOpenAISize)
			}
		})
	}
}

func TestAPIMartToOpenAI_UnknownCombination(t *testing.T) {
	tests := []struct {
		name      string
		ratio     string
		resolution string
	}{
		{"unknown ratio+res", "4:3", "2k"},
		{"empty ratio", "", "2k"},
		{"empty resolution", "1:1", ""},
		{"both empty", "", ""},
		{"nonexistent combo", "21:9", "8k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := APIMartToOpenAI(tt.ratio, tt.resolution)
			if got != "unknown" {
				t.Errorf("APIMartToOpenAI() = %q, want \"unknown\"", got)
			}
		})
	}
}

func TestAPIMartToOpenAI_CaseInsensitive(t *testing.T) {
	got := APIMartToOpenAI("16:9", "4K")
	if got != "3840x2160" {
		t.Errorf("case insensitive reverse mapping failed: got %q, want \"3840x2160\"", got)
	}
}

// ============================
// Roundtrip consistency test
// ============================

func TestSizeMapping_Roundtrip(t *testing.T) {
	// All standard sizes should survive a roundtrip: OpenAI -> APIMart -> OpenAI
	standardSizes := []string{
		"1024x1024", "1024x1536", "1536x1024",
		"2048x2048", "3840x2160", "2160x3840",
		"auto",
	}
	for _, size := range standardSizes {
		t.Run(size+" roundtrip", func(t *testing.T) {
			ratio, res, err := OpenAIToAPIMart(size)
			if err != nil {
				t.Fatalf("forward mapping failed: %v", err)
			}
			back := APIMartToOpenAI(ratio, res)
			if back != size {
				t.Errorf("roundtrip mismatch: %s -> (%s,%s) -> %s", size, ratio, res, back)
			}
		})
	}
}
