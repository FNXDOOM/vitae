package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestChannelDestination(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, raw, kind string }{
		{"local TLS", `{"url":"https://[::1]:4443/events"}`, "WEBHOOK"},
		{"ntfy", `{"server":"https://notify.example.invalid/","topic":"team_1"}`, "NTFY"},
		{"mail", `{"host":"smtp.example.invalid","port":465,"user":"","from":"test@example.invalid","to":"target@example.invalid"}`, "EMAIL"},
		{"embedded credentials", `{"url":"https://user@example.invalid/"}`, ""},
		{"insecure", `{"server":"http://example.invalid","topic":"name"}`, ""},
		{"invalid port", `{"url":"https://example.invalid:65536/"}`, ""},
		{"fragment", `{"url":"https://example.invalid/#private"}`, ""},
		{"topic", `{"server":"https://example.invalid","topic":"two/topics"}`, ""},
		{"ambiguous", `{"url":"https://one.invalid","u\u0072l":"https://two.invalid"}`, ""},
		{"malformed Unicode", `{"url":"https://example.invalid/\ud800"}`, ""},
		{"extra", `{"url":"https://example.invalid","secret":"private"}`, ""},
		{"multiple recipients", `{"host":"smtp.example.invalid","port":465,"user":"","from":"test@example.invalid","to":"a@example.invalid,b@example.invalid"}`, ""},
		{"header control", `{"host":"smtp.example.invalid","port":465,"user":"a\r\nb","from":"test@example.invalid","to":"target@example.invalid"}`, ""},
		{"port as text", `{"host":"smtp.example.invalid","port":"465","user":"","from":"test@example.invalid","to":"target@example.invalid"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, _, err := channelDestination(json.RawMessage(tc.raw))
			if kind != tc.kind || (err == nil) != (tc.kind != "") {
				t.Fatal("wrong destination decision", kind, err)
			}
		})
	}
}

func TestChannelCredentialInput(t *testing.T) {
	t.Parallel()
	fields := domain.JSONObject{
		"action": json.RawMessage(`"update"`), "confirm": json.RawMessage(`true`),
		"id": json.RawMessage(`"fixture"`), "name": json.RawMessage(`"Alerts"`),
		"revision": json.RawMessage(`"` + strings.Repeat("a", 64) + `"`),
		"secret":   json.RawMessage(`{"action":"set","value":"fixture"}`),
	}
	if _, err := parseChannelEdit(fields); err != ErrValidation {
		t.Fatal("accepted new token without reviewing destination")
	}
	fields["config"] = json.RawMessage(`{"server":"https://example.invalid","topic":"updates"}`)
	fields["secret"] = json.RawMessage(`{"action":"set","value":"` + strings.Repeat("😀", 500) + `"}`)
	if _, err := parseChannelEdit(fields); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"action":"keep","value":"unused"}`, `{"action":"clear","action":"keep"}`, `{"action":"set","value":"\udfff"}`, `{"action":"set","value":"` + strings.Repeat("😀", 501) + `"}`} {
		fields["secret"] = json.RawMessage(bad)
		if _, err := parseChannelEdit(fields); err != ErrValidation {
			t.Fatal("accepted invalid credential change")
		}
	}
}
