package domain

import (
	"testing"
	"time"
)

func TestDashboardQuietClockAndInterview(t *testing.T) {
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	boundary := now.Add(-7 * 24 * time.Hour)
	var d Dashboard
	for _, row := range []DashboardRow{
		{ID: "exact", Status: "SENT", Event: boundary, Updated: now},
		{ID: "contact", Status: "SENT", Event: boundary, Contact: boundary.Add(time.Second)},
		{ID: "mail", Status: "SCREENING", Event: boundary, Mail: now},
		{ID: "overdue", Status: "INTERVIEW", Interview: now.Add(-time.Hour)},
		{ID: "later", Status: "INTERVIEW", Interview: now.Add(time.Hour)},
		{ID: "undated", Status: "INTERVIEW"},
		{ID: "tracked", Status: "DRAFT", Tracked: true, Deadline: now},
	} {
		d.Add(row, now, 7)
	}
	d.Sort()
	if len(d.Priorities) != 5 {
		t.Fatal(d.Priorities)
	}
	for i, action := range []string{"UPDATE", "FOLLOW_UP", "SEND", "PREPARE", "SCHEDULE"} {
		if d.Priorities[i].Action != action {
			t.Fatal(d.Priorities)
		}
	}
	if d.Priorities[2].Day != "2026-12-21" || d.Priorities[2].At != nil {
		t.Fatal("deadline lost its calendar date")
	}
}

func TestDashboardPrioritiesAndFunnel(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	var d Dashboard
	for _, row := range []DashboardRow{
		{ID: "draft", Status: "DRAFT", Created: now},
		{ID: "offer", Status: "OFFER", Stage: StageOffer, Created: now.Add(-30 * 24 * time.Hour)},
		{ID: "sent", Status: "SENT", Stage: StageSent, Created: now.Add(-90 * 24 * time.Hour), Sent: now.Add(-8 * 24 * time.Hour)},
		{ID: "quiet", Status: "SCREENING", Stage: StageScreening, Created: now, Event: now.Add(-10 * 24 * time.Hour), Mail: now},
		{ID: "archived", Status: "INTERVIEW", Stage: StageInterview, Created: now, Archived: true},
		{ID: "closed", Status: "REJECTED", Stage: StageInterview, Created: now.Add(-91 * 24 * time.Hour)},
	} {
		d.Add(row, now, 7)
	}
	d.Sort()
	if d.All != (Funnel{5, 4, 3, 1}) || d.Month.Sent != 3 || d.Quarter.Sent != 4 {
		t.Fatalf("incorrect totals %+v", d)
	}
	if len(d.Priorities) != 3 || d.Priorities[0].ID != "sent" || d.Priorities[1].ID != "offer" || d.Priorities[2].ID != "draft" {
		t.Fatalf("wrong priority order %+v", d.Priorities)
	}
}
