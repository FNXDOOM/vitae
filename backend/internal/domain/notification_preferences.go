package domain

type NotificationEvent struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Hint    string `json:"hint"`
	Default bool   `json:"-"`
}

type NotificationChannel struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Revision string          `json:"revision"`
	Paused   bool            `json:"paused"`
	Failures int             `json:"failures"`
	OnlyNew  bool            `json:"onlyNew"`
	Events   map[string]bool `json:"events"`
}

type NotificationPreferences struct {
	Channels []NotificationChannel `json:"channels"`
	Events   []NotificationEvent   `json:"events"`
}

type WebhookReview struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Confirm  bool   `json:"confirm"`
}

type NotificationEdit struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Confirm  bool   `json:"confirm"`
	Action   string `json:"action"`
	Event    string `json:"event,omitempty"`
	On       *bool  `json:"on,omitempty"`
	OnlyNew  *bool  `json:"onlyNew,omitempty"`
}

// Match the legacy delivery worker's defaults, including missing event keys.
func NotificationEvents() []NotificationEvent {
	return []NotificationEvent{
		{"agent.run.finished", "Agent run finished", "After each scheduled run: what's new for each search, and the portals that failed.", true},
		{"portal.withdrawn", "A portal you use was withdrawn", "The catalog took it back. It's paused until you look at it.", true},
		{"portal.updated", "An update for a portal you use", "The catalog has a newer version of it.", false},
		{"draft.ready", "A draft is ready", "When the job agent prepares a draft on its own. Prepare draft never sends it.", false},
		{"documents.written", "Documents written", "When New application has written the resume and cover letter you asked for. You can leave the page while it writes.", true},
		{"reply.arrived", "A reply arrived", "When the Gmail check finds a reply: who, about which application, never what it says.", false},
		{"interview.tomorrow", "An interview tomorrow", "At 18:00 the evening before, in your time zone.", false},
		{"followup.due", "A follow-up is due", "Applications with no news for a while, as the dashboard counts them.", false},
		{"version.new", "A new Vitae version", "Once per version, while Check for updates daily is on.", false},
	}
}
