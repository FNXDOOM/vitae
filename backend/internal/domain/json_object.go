package domain

import (
	"bytes"
	"encoding/json"
	"errors"
)

// JSONObject preserves field presence and case. A repeated name makes a write
// decision ambiguous, even if the second spelling uses a JSON escape.
type JSONObject map[string]json.RawMessage

func (o *JSONObject) UnmarshalJSON(raw []byte) error {
	invalid := errors.New("expected an object with unique field names")
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	fields := JSONObject{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return invalid
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return invalid
		}
		fields[key] = value
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return invalid
	}
	*o = fields
	return nil
}
