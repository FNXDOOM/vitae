package secret

import (
	"strings"
	"testing"
)

func TestWebhookEnvelope(t *testing.T) {
	t.Parallel()
	// Synthetic fixtures generated with the legacy Node HKDF and GCM settings.
	const master = "fixture-master"
	const legacy = "v1.BwcHBwcHBwcHBwcH.h4_FO5OMtLxn05ZbTHby80MDGSvxAMJzJv63mMWbHXrHak3zxHGAJiBBEcQAKuSSFH0JpNtXCs9eOXlWXGbos2Y"
	const smtp = "v1.BwcHBwcHBwcHBwcH.g57YKpi2gZRFv6d7fkTE3XAmAOyOR2yMADsRqoI6BlaJ2Q"
	if got, err := ReadWebhookKey(legacy, master); err != nil || got != "whsec_"+strings.Repeat("A", 43) {
		t.Fatal("legacy fixture", err)
	}
	for _, bad := range []string{smtp, legacy[:len(legacy)-2], "", "v2" + legacy[2:]} {
		if got, err := ReadWebhookKey(bad, master); err != ErrUnreadable || got != "" {
			t.Fatal("accepted invalid key")
		}
	}
	var previous string
	for range 2 {
		stored, err := NewWebhookEnvelope(master)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ReadWebhookKey(stored, master)
		if err != nil || got == previous || strings.Contains(stored, got) {
			t.Fatal("key generation", err)
		}
		previous = got
		if _, err := ReadWebhookKey(stored, "other"); err != ErrUnreadable {
			t.Fatal("wrong master")
		}
		if _, err := DecryptAPIKey(stored, master); err != ErrUnreadable {
			t.Fatal("cross-purpose key")
		}
	}
}
