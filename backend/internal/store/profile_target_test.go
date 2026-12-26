package store

import (
	"strings"
	"testing"
)

func TestStoredWorkplace(t *testing.T) {
	const answers = `{"modes":["REMOTE"],"radiusKm":25,"otherPlaces":["  Québec "],"remoteOpenTo":"country","remoteCountries":["zz"],"relocate":false,"relocatePlaces":["Lyon"]}`
	for _, invalid := range []string{
		`null`, `{}`, strings.Replace(answers, `"relocate":false`, `"relocate":null`, 1),
		strings.Replace(answers, `"modes"`, `"Modes"`, 1),
		strings.Replace(answers, `"relocate":false,`, "", 1),
		strings.Replace(answers, `"Lyon"`, `""`, 1),
	} {
		w := storedWorkplace([]byte(invalid))
		if len(w.Modes) != 3 || w.RadiusKM != 50 || w.OtherPlaces == nil || w.RemoteCountries == nil || w.RelocatePlaces == nil {
			t.Fatalf("invalid workplace did not fall back to web defaults: %s", invalid)
		}
	}
	// Web reads ignore extra properties, including differently cased ones.
	withExtra := strings.TrimSuffix(answers, "}") + `,"RadiusKm":10,"legacy":true}`
	w := storedWorkplace([]byte(withExtra))
	if w.RadiusKM != 25 || w.OtherPlaces[0] != "Québec" || w.RemoteCountries[0] != "zz" || w.Relocate || w.RelocatePlaces[0] != "Lyon" {
		t.Fatalf("lost existing answers: %+v", w)
	}
}
