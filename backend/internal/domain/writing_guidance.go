package domain

import "encoding/json"

type GuidanceOverride struct {
	Text string `json:"text"`
	From int    `json:"from"`
}

type GuidanceItem struct {
	Key     string            `json:"key"`
	Name    string            `json:"name"`
	About   string            `json:"about"`
	Group   string            `json:"group"`
	Version int               `json:"version"`
	Own     string            `json:"own"`
	Mine    *GuidanceOverride `json:"mine"`
}

type WritingGuidance struct {
	Revision string         `json:"revision"`
	Items    []GuidanceItem `json:"items"`
}

type GuidanceEdit struct {
	Revision string          `json:"revision"`
	Key      string          `json:"key"`
	Text     json.RawMessage `json:"text"`
	Confirm  bool            `json:"confirm"`
}
