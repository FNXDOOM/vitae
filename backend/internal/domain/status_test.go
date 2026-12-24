package domain_test

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestAdvance(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-24 * time.Hour)
	sent := domain.StageSent
	screening := domain.StageScreening
	interview := domain.StageInterview

	tests := []struct {
		name          string
		fields        domain.StatusFields
		to            domain.Status
		wantStatus    domain.Status
		wantStage     *domain.FunnelStage
		wantSentAt    *time.Time
		wantUnchanged bool
	}{
		{
			name:       "draft declined stays outside the funnel",
			fields:     domain.StatusFields{Status: domain.StatusDraft},
			to:         domain.StatusDeclined,
			wantStatus: domain.StatusDeclined,
		},
		{
			name:       "draft sent starts the funnel",
			fields:     domain.StatusFields{Status: domain.StatusDraft},
			to:         domain.StatusSent,
			wantStatus: domain.StatusSent,
			wantStage:  &sent,
			wantSentAt: &now,
		},
		{
			name: "screening to interview advances the stage",
			fields: domain.StatusFields{
				Status:        domain.StatusScreening,
				FurthestStage: &screening,
				SentAt:        &earlier,
			},
			to:         domain.StatusInterview,
			wantStatus: domain.StatusInterview,
			wantStage:  &interview,
			wantSentAt: &earlier,
		},
		{
			name: "moving backward never lowers the furthest stage",
			fields: domain.StatusFields{
				Status:        domain.StatusInterview,
				FurthestStage: &interview,
				SentAt:        &earlier,
			},
			to:         domain.StatusScreening,
			wantStatus: domain.StatusScreening,
			wantStage:  &interview,
			wantSentAt: &earlier,
		},
		{
			name:          "same status is unchanged",
			fields:        domain.StatusFields{Status: domain.StatusDraft},
			to:            domain.StatusDraft,
			wantUnchanged: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			change := domain.Advance(test.fields, test.to, now)
			if test.wantUnchanged {
				if change != nil {
					t.Fatalf("Advance() returned a change for an unchanged status")
				}
				return
			}
			if change == nil {
				t.Fatal("Advance() returned nil")
			}
			if change.Fields.Status != test.wantStatus {
				t.Errorf("status = %s, want %s", change.Fields.Status, test.wantStatus)
			}
			if !equalStage(change.Fields.FurthestStage, test.wantStage) {
				t.Errorf("furthest stage = %v, want %v", change.Fields.FurthestStage, test.wantStage)
			}
			if !equalTime(change.Fields.SentAt, test.wantSentAt) {
				t.Errorf("sent at = %v, want %v", change.Fields.SentAt, test.wantSentAt)
			}
			if change.Event.From != test.fields.Status || change.Event.To != test.to {
				t.Errorf("event transition = %s to %s", change.Event.From, change.Event.To)
			}
		})
	}
}

func TestRequiresFirstSend(t *testing.T) {
	t.Parallel()
	now := time.Now()
	tests := []struct {
		name   string
		fields domain.StatusFields
		to     domain.Status
		want   bool
	}{
		{name: "draft to sent", fields: domain.StatusFields{Status: domain.StatusDraft}, to: domain.StatusSent, want: true},
		{name: "draft to declined", fields: domain.StatusFields{Status: domain.StatusDraft}, to: domain.StatusDeclined, want: false},
		{name: "already sent", fields: domain.StatusFields{Status: domain.StatusSent, SentAt: &now}, to: domain.StatusInterview, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := domain.RequiresFirstSend(test.fields, test.to); got != test.want {
				t.Errorf("RequiresFirstSend() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestValidSentVia(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", "GMAIL", "EMAIL", "PORTAL", "OTHER"} {
		if !domain.ValidSentVia(value) {
			t.Errorf("ValidSentVia(%q) = false", value)
		}
	}
	for _, value := range []string{"gmail", "SMS", " PORTAL"} {
		if domain.ValidSentVia(value) {
			t.Errorf("ValidSentVia(%q) = true", value)
		}
	}
}

func equalStage(left, right *domain.FunnelStage) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func equalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Equal(*right)
}
