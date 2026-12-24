package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Store) Dashboard(ctx context.Context, profile string, now time.Time) (domain.Dashboard, error) {
	result := domain.Dashboard{ProfileID: profile, Priorities: []domain.Priority{}}
	// One statement keeps the funnel, priorities and contact dates consistent.
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT a."id", a."status", a."furthestStage", a."archivedAt" IS NOT NULL,
		a."createdAt",a."updatedAt",a."sentAt",a."contactedAt",a."deadline",a."nextInterviewAt",o."decideBy",
		(SELECT MAX(e."at") FROM "StatusEvent" e WHERE e."applicationId"=a."id"),
		(SELECT MAX(m."sentAt") FROM "EmailMessage" m WHERE m."applicationId"=a."id" AND m."dismissedAt" IS NULL),
		COALESCE(a."extractedWith",'')='' AND a."match" IS NULL AND NOT EXISTS
			(SELECT 1 FROM "Document" d WHERE d."applicationId"=a."id"),
		COALESCE((SELECT "value" FROM "Setting" WHERE "key"='quietDays'),'7')
		FROM "Application" a LEFT JOIN "Offer" o ON o."applicationId"=a."id"
		WHERE a."profileId"=? AND a."awaitingReview"=?
		ORDER BY a."updatedAt" DESC,a."id" DESC`), profile, false)
	if err != nil {
		return result, fmt.Errorf("dashboard query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r domain.DashboardRow
		var stage sql.NullString
		var created, updated timestamp
		var sent, contact, deadline, interview, decision, event, mail nullTimestamp
		var setting string
		if err := rows.Scan(&r.ID, &r.Status, &stage, &r.Archived, &created, &updated, &sent, &contact, &deadline, &interview, &decision, &event, &mail, &r.Tracked, &setting); err != nil {
			return result, fmt.Errorf("dashboard scan: %w", err)
		}
		if stage.Valid {
			r.Stage, err = domain.ParseFunnelStage(stage.String)
			if err != nil {
				return result, err
			}
		}
		r.Created, r.Updated, r.Sent, r.Contact = created.Time, updated.Time, sent.Time, contact.Time
		r.Deadline, r.Interview, r.DecideBy, r.Event, r.Mail = deadline.Time, interview.Time, decision.Time, event.Time, mail.Time
		days, err := strconv.Atoi(setting)
		if err != nil || days < 1 || days > 60 {
			days = 7
		}
		result.Add(r, now, days)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	result.Sort()
	return result, nil
}
