package domain

import "time"

const (
	Roles             EntryKind = "experience"
	MaxOrderedEntries           = 1000
)

// Match clocks against the independently paginated list before displaying
// an order or saving a permutation.
type EntryClock struct {
	ID       string    `json:"id"`
	Revision time.Time `json:"revision"`
}

type EntryOrder struct {
	ProfileID string       `json:"profileId"`
	Section   EntryKind    `json:"section"`
	Order     string       `json:"order"`
	Revision  string       `json:"revision"`
	Items     []EntryClock `json:"items"`
}

type EntryOrderEdit struct {
	Section  EntryKind `json:"section"`
	Revision string    `json:"revision"`
	Order    string    `json:"order"`
	IDs      []string  `json:"ids,omitempty"`
}
