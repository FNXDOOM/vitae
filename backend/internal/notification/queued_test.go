package notification

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestQueuedEvents(t *testing.T) {
	cases := map[string]string{
		"agent.run.finished": `{"newCount":1,"path":"/positions","searches":[{"name":"Jobs","newCount":1,"best":{"title":"Role","company":"","profile":"Work","coverage":{"hit":1,"total":2}}}],"failed":[{"portal":"Fixture","why":"Unavailable"}],"postings":[{"title":"Role","company":"","place":"","url":"","portals":["Fixture"],"scores":[{"profile":"Work","score":0.5}]}]}`,
		"portal.withdrawn":   `{"portal":"Fixture","why":"Unavailable"}`,
		"portal.updated":     `{"portal":"Fixture","changes":["Change"],"newHosts":[]}`,
		"draft.ready":        `{"applicationId":"id","title":"Role","company":"","coverage":null}`,
		"documents.written":  `{"applicationId":"id","title":"Role","company":"","resume":true,"letter":false}`,
		"reply.arrived":      `{"applicationId":"id","title":"Role","company":"","from":"Fixture"}`,
		"interview.tomorrow": `{"applicationId":"id","title":"Role","company":"","time":"18:45"}`,
		"followup.due":       `{"applications":[{"id":"id","title":"Role","company":"","days":5}]}`,
		"version.new":        `{"version":"1","url":"https://fixture.invalid"}`,
	}
	wrap := func(event string) string {
		return fmt.Sprintf(`{"event":%q,"title":"Hello","text":"First\nSecond","link":"https://fixture.invalid/path","at":"2026-12-01T00:00:00.000Z","data":%s}`, event, cases[event])
	}
	for _, event := range domain.NotificationEvents() {
		raw := wrap(event.Key)
		msg, err := ParseQueued(event.Key, []byte(raw))
		if err != nil || msg.Event != event.Key || msg.Link == nil {
			t.Fatal(event.Key, err)
		}
		if encoded, ok := marshalJSON(msg); !ok || !strings.Contains(encoded, cases[event.Key]) {
			t.Fatal("changed data", event.Key)
		}
	}
	const name = "agent.run.finished"
	base := wrap(name)
	for _, pair := range [][2]string{
		{"Hello", `Hello\nHeader`}, {"Hello", `\ud800`}, {"Hello", string([]byte{0xff})},
		{"2026-12", "2026-13"}, {"https://", "http://"}, {"https://", "https://user@"},
		{`"score":0.5`, `"score":null`}, {`"score":0.5`, `"score":1,"sc\u006fre":2`},
		{`"hit":1`, `"private":"marker","hit":1`}, {`"failed"`, `"Failed"`},
		{`"link":`, `"link":null,"link":`}, {`"newCount":1`, `"newCount":"1"`},
		{name, "test"}, {`"data":`, `"extra":null,"data":`}, {"Hello", strings.Repeat("a", 1<<20)},
	} {
		if _, err := ParseQueued(name, []byte(strings.Replace(base, pair[0], pair[1], 1))); err == nil || strings.Contains(err.Error(), "marker") {
			t.Fatal("accepted or exposed invalid field", pair[0])
		}
	}
	if _, err := ParseQueued("test", []byte(strings.Replace(base, name, "test", 1))); err == nil {
		t.Fatal("test event dispatched")
	}
}
