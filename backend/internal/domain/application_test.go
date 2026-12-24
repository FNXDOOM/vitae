package domain_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestParseStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		want    domain.Status
		wantErr bool
	}{
		{name: "draft", value: "DRAFT", want: domain.StatusDraft},
		{name: "accepted", value: "ACCEPTED", want: domain.StatusAccepted},
		{name: "lowercase rejected", value: "draft", wantErr: true},
		{name: "unknown rejected", value: "BOGUS", wantErr: true},
		{name: "empty rejected", value: "", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := domain.ParseStatus(test.value)
			if (err != nil) != test.wantErr {
				t.Fatalf("ParseStatus() error = %v, wantErr %v", err, test.wantErr)
			}
			if got != test.want {
				t.Errorf("ParseStatus() = %v, want %v", got, test.want)
			}
		})
	}
}
