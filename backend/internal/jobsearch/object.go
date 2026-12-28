package jobsearch

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Object preserves field presence and case. A repeated name makes a dispatch
// decision ambiguous, even if the second spelling uses a JSON escape.
type Object map[string]json.RawMessage

func (o *Object) UnmarshalJSON(raw []byte) error {
	invalid := errors.New("invalid portal object")
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	fields := Object{}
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
