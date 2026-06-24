package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
)

// TestChannelType2APIType_APIMart locks in both APIMart channel variants
// routing to distinct API types (self-op 58->39, official 59->40).
func TestChannelType2APIType_APIMart(t *testing.T) {
	tests := []struct {
		name       string
		channel    int
		wantAPI    int
		wantOK     bool
	}{
		{"self-operated 58", constant.ChannelTypeAPIMart, constant.APITypeAPIMart, true},
		{"official 59", constant.ChannelTypeAPIMartOfficial, constant.APITypeAPIMartOfficial, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ChannelType2APIType(tt.channel)
			if ok != tt.wantOK {
				t.Errorf("ok = %v, want %v", ok, tt.wantOK)
			}
			if got != tt.wantAPI {
				t.Errorf("APIType = %v, want %v", got, tt.wantAPI)
			}
		})
	}
}
