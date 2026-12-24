package api

import (
	"testing"
	"time"
)

func TestNormalizePostingLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{name: "empty", value: "", want: ""},
		{name: "adds https", value: "jobs.example/42", want: "https://jobs.example/42"},
		{name: "adds root slash", value: "https://example.com", want: "https://example.com/"},
		{name: "keeps http", value: "http://localhost:3000/job", want: "http://localhost:3000/job"},
		{name: "lowercases scheme", value: "HTTPS://example.com/job", want: "https://example.com/job"},
		{name: "rejects ftp", value: "ftp://example.com/job", wantErr: true},
		{name: "rejects malformed", value: "https://exa mple.com", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizePostingLink(test.value)
			if (err != nil) != test.wantErr {
				t.Fatalf("normalizePostingLink() error = %v, wantErr %v", err, test.wantErr)
			}
			if got != test.want {
				t.Errorf("normalizePostingLink() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseCreateApplication(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	deadline := "2026-12-20"
	command, fields := parseCreateApplication(createApplicationRequest{
		Company:    "Acme",
		Role:       "Designer",
		Status:     "DRAFT",
		PostingURL: "jobs.example/42",
		Deadline:   &deadline,
	}, now)
	if len(fields) != 0 {
		t.Fatalf("valid input fields = %v", fields)
	}
	if command.PostingURL != "https://jobs.example/42" || command.Deadline == nil {
		t.Errorf("command = %+v", command)
	}
	_, fields = parseCreateApplication(createApplicationRequest{Status: "DRAFT"}, now)
	if fields["company"] == "" {
		t.Error("missing company and role was accepted")
	}
	_, fields = parseCreateApplication(createApplicationRequest{Company: "Acme", Status: "SENT"}, now)
	if fields["sentOn"] == "" {
		t.Error("missing sentOn was accepted")
	}
	future := "2027-01-01"
	_, fields = parseCreateApplication(createApplicationRequest{Company: "Acme", Status: "SENT", SentOn: &future}, now)
	if fields["sentOn"] == "" {
		t.Error("future sentOn was accepted")
	}
}

func TestValidIdempotencyKey(t *testing.T) {
	t.Parallel()
	if !validIdempotencyKey("0123456789abcdef") {
		t.Error("valid key rejected")
	}
	for _, value := range []string{"short", "has spaces 1234567890", " 0123456789abcdef", "0123456789abcdef ", "0123456789abc" + string(byte(10)) + "def"} {
		if validIdempotencyKey(value) {
			t.Errorf("invalid key %q accepted", value)
		}
	}
}
