package notification

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type fieldCheck func(json.RawMessage) bool
type eventShape map[string]fieldCheck

func (shape eventShape) valid(raw json.RawMessage) bool {
	var fields domain.JSONObject
	if json.Unmarshal(raw, &fields) != nil || len(fields) != len(shape) {
		return false
	}
	for key, check := range shape {
		if fields[key] == nil || !check(fields[key]) {
			return false
		}
	}
	return true
}

func arrayOf(check fieldCheck) fieldCheck {
	return func(raw json.RawMessage) bool {
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || items == nil || len(items) > 10000 {
			return false
		}
		for _, item := range items {
			if !check(item) {
				return false
			}
		}
		return true
	}
}

func optionalValue(check fieldCheck) fieldCheck {
	return func(raw json.RawMessage) bool { return string(raw) == "null" || check(raw) }
}

func queuedString(raw json.RawMessage) bool {
	var s string
	return len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil && !strings.ContainsAny(s, "\x00\ufffd")
}

func queuedURL(raw json.RawMessage) bool {
	var s string
	if !queuedString(raw) || json.Unmarshal(raw, &s) != nil || !validHeader(s) || strings.ContainsAny(s, " \\#") {
		return false
	}
	_, ok := httpsURL(s)
	return ok
}

func countField(raw json.RawMessage) bool {
	var n uint32
	return string(raw) != "null" && json.Unmarshal(raw, &n) == nil
}

func boolField(raw json.RawMessage) bool { return string(raw) == "true" || string(raw) == "false" }

func scoreField(raw json.RawMessage) bool {
	var n float64
	return string(raw) != "null" && json.Unmarshal(raw, &n) == nil
}

// Keep this allowlist aligned with EventData in src/lib/notifications/events.ts.
// Webhooks carry the entire data object, including nested posting arrays.
var coverageField = optionalValue(eventShape{"hit": countField, "total": countField}.valid)
var queuedEvents = map[string]eventShape{
	"agent.run.finished": {
		"newCount": countField, "path": queuedString,
		"searches": arrayOf(eventShape{"name": queuedString, "newCount": countField,
			"best": optionalValue(eventShape{"title": queuedString, "company": queuedString, "profile": queuedString, "coverage": coverageField}.valid)}.valid),
		"failed": arrayOf(eventShape{"portal": queuedString, "why": queuedString}.valid),
		"postings": arrayOf(eventShape{"title": queuedString, "company": queuedString, "place": queuedString, "url": queuedString,
			"portals": arrayOf(queuedString), "scores": arrayOf(eventShape{"profile": queuedString, "score": scoreField}.valid)}.valid),
	},
	"portal.withdrawn":   {"portal": queuedString, "why": queuedString},
	"portal.updated":     {"portal": queuedString, "changes": arrayOf(queuedString), "newHosts": arrayOf(queuedString)},
	"draft.ready":        {"applicationId": queuedString, "title": queuedString, "company": queuedString, "coverage": coverageField},
	"documents.written":  {"applicationId": queuedString, "title": queuedString, "company": queuedString, "resume": boolField, "letter": boolField},
	"reply.arrived":      {"applicationId": queuedString, "title": queuedString, "company": queuedString, "from": queuedString},
	"interview.tomorrow": {"applicationId": queuedString, "title": queuedString, "company": queuedString, "time": queuedString},
	"followup.due":       {"applications": arrayOf(eventShape{"id": queuedString, "title": queuedString, "company": queuedString, "days": countField}.valid)},
	"version.new":        {"version": queuedString, "url": queuedURL},
}

// ParseQueued accepts only complete legacy envelopes. Never include queued
// content in an error, and never forward an unreviewed event or extra field.
func ParseQueued(event string, raw []byte) (Message, error) {
	invalid := errors.New("invalid queued notification")
	shape, ok := queuedEvents[event]
	if !ok || len(raw) > 1<<20 || !utf8.Valid(raw) {
		return Message{}, invalid
	}
	envelope := eventShape{"event": queuedString, "title": queuedString, "text": queuedString, "link": optionalValue(queuedURL), "at": queuedString, "data": shape.valid}
	var data json.RawMessage
	msg := Message{Data: &data}
	if !envelope.valid(raw) || json.Unmarshal(raw, &msg) != nil || msg.Event != event ||
		strings.TrimSpace(msg.Title) == "" || !validHeader(msg.Title) || strings.ContainsRune(msg.Text, '\r') {
		return Message{}, invalid
	}
	if at, err := time.Parse(atLayout, msg.At); err != nil || at.Format(atLayout) != msg.At {
		return Message{}, invalid
	}
	msg.Data = data
	return msg, nil
}
