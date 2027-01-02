package domain

import (
	"sort"
	"time"
)

type Funnel struct {
	Sent       int `json:"sent"`
	HeardBack  int `json:"heardBack"`
	Interviews int `json:"interviews"`
	Offers     int `json:"offers"`
}

func (f *Funnel) count(stage FunnelStage) {
	if stage >= StageSent {
		f.Sent++
	}
	if stage >= StageScreening {
		f.HeardBack++
	}
	if stage >= StageInterview {
		f.Interviews++
	}
	if stage >= StageOffer {
		f.Offers++
	}
}

type Priority struct {
	ID     string     `json:"id"`
	Action string     `json:"action"`
	Day    string     `json:"day,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	order  int
	due    time.Time
}

type Dashboard struct {
	ProfileID  string     `json:"profileId"`
	All        Funnel     `json:"all"`
	Month      Funnel     `json:"30d"`
	Quarter    Funnel     `json:"90d"`
	Priorities []Priority `json:"priorities"`
}

type DashboardRow struct {
	ID, Status                                                                  string
	Stage                                                                       FunnelStage
	Archived, Tracked                                                           bool
	Created, Updated, Sent, Event, Contact, Mail, Deadline, Interview, DecideBy time.Time
}

// QuietSince is shared by dashboard priorities and daily follow-up reminders.
func (row DashboardRow) QuietSince() time.Time {
	since := row.Event
	if since.IsZero() {
		since = row.Sent
	}
	if since.IsZero() {
		since = row.Updated
	}
	for _, contact := range []time.Time{row.Contact, row.Mail} {
		if contact.After(since) {
			since = contact
		}
	}
	return since
}

// Add counts reached stages even after rejection or archival. Only visible
// applications contribute actions. Calendar dates are never converted to instants.
func (d *Dashboard) Add(row DashboardRow, now time.Time, quietDays int) {
	d.All.count(row.Stage)
	if !row.Created.Before(now.Add(-90 * 24 * time.Hour)) {
		d.Quarter.count(row.Stage)
	}
	if !row.Created.Before(now.Add(-30 * 24 * time.Hour)) {
		d.Month.count(row.Stage)
	}
	if row.Archived {
		return
	}
	p := Priority{ID: row.ID}
	switch row.Status {
	case "DRAFT":
		p.Action, p.due, p.order = "FINISH", row.Deadline, 3
		if row.Tracked {
			p.Action = "SEND"
		}
	case "OFFER":
		p.Action, p.due, p.order = "REVIEW", row.DecideBy, 1
	case "INTERVIEW":
		p.Action, p.due, p.order = "SCHEDULE", row.Interview, 2
		if !p.due.IsZero() {
			p.Action = "PREPARE"
			if p.due.Before(now) {
				p.Action = "UPDATE"
			}
		}
	case "SENT", "SCREENING":
		p.Action, p.due = "FOLLOW_UP", row.QuietSince().Add(time.Duration(quietDays)*24*time.Hour)
		if p.due.After(now) {
			return
		}
	default:
		return
	}
	if !p.due.IsZero() {
		p.order = 0
		if row.Status == "OFFER" || row.Status == "DRAFT" {
			p.Day = p.due.UTC().Format("2006-01-02")
		} else {
			at := p.due.UTC()
			p.At = &at
		}
	}
	d.Priorities = append(d.Priorities, p)
}

// Retain newest update first for undated ties, matching the query order.
func (d *Dashboard) Sort() {
	sort.SliceStable(d.Priorities, func(i, j int) bool {
		a, b := d.Priorities[i], d.Priorities[j]
		if a.order != b.order {
			return a.order < b.order
		}
		return a.due.Before(b.due)
	})
}
