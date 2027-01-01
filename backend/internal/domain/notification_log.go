package domain

type NotificationLog struct {
	Items []NotificationLogItem `json:"items"`
}

type NotificationLogItem struct {
	At       string `json:"at"`
	Channel  string `json:"channel"`
	Event    string `json:"event"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
}

// NotificationEventLabel never returns the stored event key, so an
// unrecognized value cannot leak through the delivery log.
func NotificationEventLabel(event string) string {
	if event == "test" {
		return "Send a test"
	}
	for _, item := range NotificationEvents() {
		if item.Key == event {
			return item.Label
		}
	}
	return "Unknown event"
}
