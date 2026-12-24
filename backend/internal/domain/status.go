package domain

import (
	"fmt"
	"time"
)

// FunnelStage is the furthest stage an application has reached.
type FunnelStage int

const (
	StageUnknown FunnelStage = iota
	StageSent
	StageScreening
	StageInterview
	StageOffer
	StageAccepted
)

var stageNames = [...]string{"UNKNOWN", "SENT", "SCREENING", "INTERVIEW", "OFFER", "ACCEPTED"}

func (s FunnelStage) String() string {
	if s <= StageUnknown || int(s) >= len(stageNames) {
		return stageNames[0]
	}
	return stageNames[s]
}

func ParseFunnelStage(value string) (FunnelStage, error) {
	for index := 1; index < len(stageNames); index++ {
		if value == stageNames[index] {
			return FunnelStage(index), nil
		}
	}
	return StageUnknown, fmt.Errorf("unknown funnel stage %q", value)
}

func stageRank(stage *FunnelStage) int {
	if stage == nil || *stage <= StageUnknown || int(*stage) >= len(stageNames) {
		return -1
	}
	return int(*stage) - 1
}

func higherStage(current *FunnelStage, candidate FunnelStage) *FunnelStage {
	if stageRank(current) >= stageRank(&candidate) && current != nil {
		copy := *current
		return &copy
	}
	return &candidate
}

func copyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func copyStage(value *FunnelStage) *FunnelStage {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// StatusFields are the application fields changed by a transition.
type StatusFields struct {
	Status        Status
	FurthestStage *FunnelStage
	SentAt        *time.Time
}

// StatusEvent preserves enough state to undo one transition later.
type StatusEvent struct {
	ID                    string
	ApplicationID         string
	From                  Status
	To                    Status
	At                    time.Time
	PreviousFurthestStage *FunnelStage
	PreviousSentAt        *time.Time
	PreviousBoardSort     *int
}

// StatusChange is a transition and its corresponding history event.
type StatusChange struct {
	Fields StatusFields
	Event  StatusEvent
}

// RequiresFirstSend reports whether a transition creates the first send.
func RequiresFirstSend(fields StatusFields, to Status) bool {
	return fields.SentAt == nil && to != StatusDraft && to != StatusDeclined
}

// ValidSentVia reports whether value is empty or a Prisma SentVia enum value.
func ValidSentVia(value string) bool {
	switch value {
	case "", "GMAIL", "EMAIL", "PORTAL", "OTHER":
		return true
	default:
		return false
	}
}

// Advance applies the same funnel rules as src/lib/status.ts. A nil result
// means the requested status is already current.
func Advance(fields StatusFields, to Status, now time.Time) *StatusChange {
	if fields.Status == to {
		return nil
	}

	updated := StatusFields{
		Status:        to,
		FurthestStage: copyStage(fields.FurthestStage),
		SentAt:        copyTime(fields.SentAt),
	}
	if to != StatusDraft && to != StatusDeclined {
		if updated.SentAt == nil {
			updated.SentAt = &now
		}
		updated.FurthestStage = higherStage(updated.FurthestStage, StageSent)
	}
	if to >= StatusSent && to <= StatusAccepted {
		stage := FunnelStage(to - 1) // Status includes Draft; FunnelStage starts at Sent.
		updated.FurthestStage = higherStage(updated.FurthestStage, stage)
	}

	return &StatusChange{
		Fields: updated,
		Event: StatusEvent{
			From:                  fields.Status,
			To:                    to,
			At:                    now,
			PreviousFurthestStage: copyStage(fields.FurthestStage),
			PreviousSentAt:        copyTime(fields.SentAt),
		},
	}
}
