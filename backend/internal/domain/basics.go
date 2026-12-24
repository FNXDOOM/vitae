package domain

import "encoding/json"

type ProfileBasics struct {
	ProfileID string          `json:"profileId"`
	Revision  string          `json:"revision"`
	Basics    json.RawMessage `json:"basics"`
}

type BasicsEdit struct {
	Revision      string                     `json:"revision"`
	ConfirmShared bool                       `json:"confirmShared"`
	Changes       map[string]json.RawMessage `json:"changes"`
}
