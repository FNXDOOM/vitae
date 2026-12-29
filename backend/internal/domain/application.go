package domain

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

type InterviewDateChange struct {
	Revision time.Time
	Previous *time.Time
	At       *time.Time
}

// Status is an application's position in the tracking funnel.
type Status int

const (
	StatusUnknown Status = iota
	StatusDraft
	StatusSent
	StatusScreening
	StatusInterview
	StatusOffer
	StatusAccepted
	StatusRejected
	StatusDeclined
)

var statusNames = [...]string{
	"UNKNOWN",
	"DRAFT",
	"SENT",
	"SCREENING",
	"INTERVIEW",
	"OFFER",
	"ACCEPTED",
	"REJECTED",
	"DECLINED",
}

func (s Status) String() string {
	if s <= StatusUnknown || int(s) >= len(statusNames) {
		return statusNames[0]
	}
	return statusNames[s]
}

func ParseStatus(value string) (Status, error) {
	for index := 1; index < len(statusNames); index++ {
		if value == statusNames[index] {
			return Status(index), nil
		}
	}
	return StatusUnknown, fmt.Errorf("unknown application status %q", value)
}

func (s Status) MarshalJSON() ([]byte, error) {
	if s <= StatusUnknown || int(s) >= len(statusNames) {
		return nil, fmt.Errorf("invalid application status %d", s)
	}
	return json.Marshal(s.String())
}

func (s *Status) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	parsed, err := ParseStatus(value)
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// Profile is the explicit ownership scope for mobile application queries.
type Profile struct {
	ID       string
	Name     string
	Headline string
}

// Application is the public mobile representation of a tracked application.
type Application struct {
	ID              string
	ProfileID       *string
	Title           string
	Company         string
	Role            string
	Location        string
	Mode            string
	Salary          string
	PostingURL      string
	Status          Status
	FurthestStage   *FunnelStage
	SentAt          *time.Time
	SentVia         *string
	NextInterviewAt *time.Time
	Deadline        *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	BoardSort       *int
}

type DetailEdit struct {
	Revision time.Time         `json:"revision"`
	Changes  map[string]string `json:"changes"`
}

// ApplicationPage is one stable cursor page.
type ApplicationPage struct {
	Items      []Application
	NextCursor *string
}

// ApplicationCursor identifies the last row returned to the client.
type ApplicationCursor struct {
	UpdatedAt time.Time `json:"updatedAt"`
	ID        string    `json:"id"`
}

// ApplicationFilter scopes and paginates application queries.
type ApplicationFilter struct {
	ProfileID string
	Status    *Status
	Search    string
	Cursor    *ApplicationCursor
	Limit     int
}

// TrackedApplication is a manual "Just track it" creation command.
type TrackedApplication struct {
	PostingID        string `json:",omitempty"`
	StartupID        string `json:",omitempty"`
	LinkRevision     string `json:",omitempty"`
	PositionID       string `json:",omitempty"`
	PositionRevision string `json:",omitempty"`
	TokenID          string
	IdempotencyKey   string
	ProfileID        string
	Posting          string
	PostingURL       string
	Company          string
	Role             string
	Location         string
	Mode             string
	Salary           string
	Status           Status
	SentOn           *time.Time
	Deadline         *time.Time
	Note             string
}

type Position struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Company     string     `json:"company"`
	Location    string     `json:"location"`
	Source      string     `json:"source"`
	Salary      string     `json:"salary"`
	Description string     `json:"description"`
	Complete    bool       `json:"complete"`
	URL         string     `json:"url"`
	Remote      *bool      `json:"remote"`
	Score       *int       `json:"score"`
	PostedAt    *time.Time `json:"postedAt"`
	Revision    time.Time  `json:"revision"`
}

// StatusChangeInput is a revision-checked status command.
type StatusChangeInput struct {
	ApplicationID     string
	ProfileID         string
	To                Status
	ExpectedUpdatedAt time.Time
	Now               time.Time
	// SentVia is recorded only when this transition is the first send.
	SentVia string
}

// EncodeCursor opaquely encodes a keyset position for a client.
func EncodeCursor(cursor ApplicationCursor) (string, error) {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return "", fmt.Errorf("encode cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

// DecodeCursor validates an opaque keyset position supplied by a client.
func DecodeCursor(value string) (ApplicationCursor, error) {
	if value == "" || len(value) > 512 {
		return ApplicationCursor{}, fmt.Errorf("invalid cursor")
	}
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return ApplicationCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	var cursor ApplicationCursor
	if err := json.Unmarshal(payload, &cursor); err != nil {
		return ApplicationCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	if cursor.ID == "" || cursor.UpdatedAt.IsZero() {
		return ApplicationCursor{}, fmt.Errorf("invalid cursor")
	}
	return cursor, nil
}
