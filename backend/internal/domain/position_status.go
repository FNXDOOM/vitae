package domain

type ScoreStatus struct {
	Status string `json:"status"`
	Score  *int   `json:"score"`
}

type SearchStatus struct {
	Status string `json:"status"`
	Found  int    `json:"found"`
	More   bool   `json:"more,omitempty"`
}

// The latest score slot is shared across devices. Verify its owner on read.
func PositionScoreSlot(profile, posting string) (string, error) {
	return mobileJSONHash([]string{"position-score", profile, posting})
}

func PortalSearchReceipt(token, profile, key string) (string, error) {
	return mobileJSONHash([]string{"portal-search", token, profile, key})
}
