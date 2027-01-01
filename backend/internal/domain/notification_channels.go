package domain

// Destination URLs and topics may themselves contain private tokens.
type ChannelSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Revision   string `json:"revision"`
	HasSecret  bool   `json:"hasSecret"`
	Deliveries int    `json:"deliveries"`
	Active     int    `json:"active"`
}

type ChannelList struct {
	Revision string           `json:"revision"`
	Channels []ChannelSummary `json:"channels"`
}
