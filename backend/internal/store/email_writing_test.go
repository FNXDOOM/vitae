package store

import "testing"

func TestPostedRecipient(t *testing.T) {
	for _, tc := range []struct{ name, address, posting, want string }{
		{"Ariel", "mailto:apply@example.invalid", "Ariel <Apply@example.invalid>", "Ariel <Apply@example.invalid>"},
		{"Unknown", "apply@example.invalid", "Email apply@example.invalid.", "apply@example.invalid"},
		{"", "ply@example.invalid", "apply@example.invalid", ""},
		{"", "apply@example.invalid", "a'apply@example.invalid", ""},
		{"", "apply@example.invalid", "apply@example.invalid@other.invalid", ""},
		{"", "a..b@example.invalid", "a..b@example.invalid", ""},
		{"", "apply@-bad.invalid", "apply@-bad.invalid", ""},
		{"", "apply@example.invalid", "apply@example.invalid.attacker", ""},
		{"", "fake@example.invalid", "apply@example.invalid", ""},
		{"", "apply@example.invalid\r\nBcc:x@example.invalid", "apply@example.invalid", ""},
		{"Ariel <other@example.invalid>", "apply@example.invalid", "Ariel <other@example.invalid> apply@example.invalid", "apply@example.invalid"},
	} {
		if got := postedRecipient(tc.name, tc.address, tc.posting); got != tc.want {
			t.Errorf("%q got %q want %q", tc.address, got, tc.want)
		}
	}
	if got := startupAddress([]byte(`[{"email":"info@example.invalid","label":"General"},{"email":"people@example.invalid","label":"Person"},{"email":"apply@example.invalid","label":"Hiring"}]`)); got != "apply@example.invalid" {
		t.Fatal(got)
	}
	if got := startupAddress([]byte(`[{"email":"info@example.invalid"},{"email":"invalid"}]`)); got != "" {
		t.Fatal("malformed list accepted")
	}
}
