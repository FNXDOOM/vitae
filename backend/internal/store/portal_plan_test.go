package store

import "testing"

func TestPortalSettingsRequireExplicitSelection(t *testing.T) {
	enabled := func(string) string { return "freehire" }
	for _, raw := range []string{
		`null`, `[]`, `{}`, `{"FREEHIRE":null}`, `{"FREEHIRE":{"on":"true"}}`,
		`{"FREEHIRE":{"on":false,"on":true}}`,
		`{"FREEHIRE":{"on":false},"FREEHIRE":{"on":true}}`,
		`{"FREEHIRE":{"ON":true}}`, `{"FREEHIRE":{"on":true},"OTHER":{"on":true}}`,
	} {
		if freehireEnabled(map[string]string{"portals": raw}, enabled) {
			t.Errorf("unexpected dispatch with %s", raw)
		}
	}
	if !freehireEnabled(map[string]string{"portals": `{"FREEHIRE":{"on":true},"JSEARCH":{"on":false}}`, "jobSource": "OFF"}, nil) ||
		!freehireEnabled(map[string]string{"jobSource": "FREEHIRE"}, nil) {
		t.Fatal("valid selection refused")
	}
	for _, raw := range []string{`null`, `[{}]`, `[{"id":"FREEHIRE","withdrawnAt":"invalid"}]`, `[{"id":"FREEHIRE","withdrawnAt":""}]`} {
		if freehireAllowed([]byte(raw), `{"FREEHIRE":"invalid"}`) {
			t.Errorf("malformed withdrawal accepted: %s", raw)
		}
	}
}
