package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const customHeadingQuery = `SELECT id,title,format,"countsAs" FROM "CustomSection" WHERE "profileId"=?`

func (s *Store) CustomSections(ctx context.Context, profile string) ([]domain.CustomHeading, error) {
	var headings []domain.CustomHeading
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var exists string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&exists); err != nil {
			return notFoundOrWrap("profile", err)
		}
		var err error
		headings, err = querySnapshotRows(ctx, s, tx, customHeadingQuery+` ORDER BY "createdAt",id`, []any{profile},
			func(row rowScanner) (domain.CustomHeading, error) {
				var h domain.CustomHeading
				err := row.Scan(&h.ID, &h.Title, &h.Format, &h.CountsAs)
				return h, err
			})
		return err
	})
	return headings, err
}

func (s *Store) CustomSection(ctx context.Context, profile, id string) (domain.CustomSection, error) {
	var section domain.CustomSection
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		section, _, err = s.loadCustomSection(ctx, tx, profile, id)
		return err
	})
	return section, err
}

const customItemColumns = `title,subtitle,` + spanColumns + `,details,link,"onResumes"`

func scanCustomItem(row rowScanner) (domain.CustomItem, error) {
	var item domain.CustomItem
	err := row.Scan(&item.ID, &item.Title, &item.Subtitle, &item.StartYear, &item.StartMonth,
		&item.EndYear, &item.EndMonth, &item.Current, &item.Details, &item.Link, &item.OnResumes)
	return item, err
}

// Web item writes don't advance the parent clock. Include every field and the
// observed item order so a concurrent edit cannot be lost to a cascade delete.
func (s *Store) loadCustomSection(
	ctx context.Context, tx *sql.Tx, profile, id string,
) (domain.CustomSection, time.Time, error) {
	var section domain.CustomSection
	var clock timestamp
	query := `SELECT id,title,format,"countsAs","updatedAt" FROM "CustomSection"` + entryScope
	err := tx.QueryRowContext(ctx, s.rebind(query), profile, id).Scan(
		&section.ID, &section.Title, &section.Format, &section.CountsAs, &clock)
	if err != nil {
		return section, time.Time{}, notFoundOrWrap("custom section", err)
	}
	rows := `SELECT id,` + customItemColumns + ` FROM "CustomItem" WHERE "sectionId"=? ORDER BY ` + resumeEntryOrder + ` LIMIT ?`
	section.Items, err = querySnapshotRows(ctx, s, tx, rows, []any{id, domain.MaxCustomItems + 1}, scanCustomItem)
	if err != nil {
		return section, time.Time{}, err
	}
	if len(section.Items) > domain.MaxCustomItems {
		return section, time.Time{}, ErrConflict
	}
	raw, err := json.Marshal([]any{profile, clock.Time.UTC(), section})
	if err != nil {
		return section, time.Time{}, err
	}
	// Carry the millisecond clock through deletion so an immediate restore
	// can advance it even when the server clock has not moved.
	section.Revision = fmt.Sprintf("%016x", uint64(clock.Time.UnixMilli())) + auth.HashToken(string(raw))[:48]
	return section, clock.Time, nil
}

func validCustomItem(item *domain.CustomItem) bool {
	if item == nil || item.ID == "" {
		return false
	}
	validYear := func(n *int) bool { return n == nil || *n >= 1900 && *n <= 2100 }
	validMonth := func(n *int) bool { return n == nil || *n >= 1 && *n <= 12 }
	dates := validYear(item.StartYear) && validYear(item.EndYear) && validMonth(item.StartMonth) && validMonth(item.EndMonth)
	titles := validBasicText(item.Title, 3000) && validBasicText(item.Subtitle, 300)
	return dates && titles && validBasicText(item.Details, 10000) && validBasicText(item.Link, 500)
}

func validCustomEdit(c domain.CustomCommand) bool {
	switch c.Action {
	case "CREATE", "SAVE":
		if c.Action == "CREATE" {
			formatOK := c.Format == "ENTRIES" || c.Format == "LINES" || c.Format == "INLINE"
			if !formatOK || strings.TrimSpace(c.Title) == "" {
				return false
			}
		}
		categoryOK := c.CountsAs == "WORK_EXPERIENCE" || c.CountsAs == "EDUCATION" || c.CountsAs == "EXTRA_ACTIVITIES"
		return categoryOK && validBasicText(c.Title, 100)
	case "REMOVE", "RESTORE":
		return c.Section != nil && c.Section.Items != nil && len(c.Section.Items) <= domain.MaxCustomItems
	case "CREATE_ITEM":
		return validBasicText(c.Title, 3000)
	case "SAVE_ITEM":
		return validCustomItem(c.Item)
	case "REMOVE_ITEM", "RESTORE_ITEM":
		return c.Item != nil
	case "REORDER":
		return c.IDs != nil && len(c.IDs) <= domain.MaxCustomItems
	default:
		return false
	}
}

const customNamespace = "customSections"

func (s *Store) ChangeCustomSection(ctx context.Context, w domain.CustomWrite) (string, bool, error) {
	c := w.Command
	if !validCustomEdit(c) {
		return "", false, ErrValidation
	}
	namespace := customNamespace
	restoring := c.Action == "RESTORE" || c.Action == "RESTORE_ITEM"
	if restoring {
		namespace += "Restore"
	}
	var created string
	if c.Action == "CREATE" || c.Action == "CREATE_ITEM" {
		created = "custom_" + auth.HashToken("custom-id\n"+w.Token+"\n"+w.Key)
	}
	apply := func(tx *sql.Tx, _ domain.Application) error {
		if restoring {
			removal := c
			removal.Action = "REMOVE"
			if c.Action == "RESTORE_ITEM" {
				removal.Action = "REMOVE_ITEM"
			}
			if err := s.requireRemoval(ctx, tx, w.Token, w.Profile, w.Key, customNamespace, removal); err != nil {
				return err
			}
		}
		switch c.Action {
		case "CREATE":
			heading := domain.CustomHeading{ID: created, Title: strings.TrimSpace(c.Title), Format: c.Format, CountsAs: c.CountsAs}
			return s.insertCustomSection(ctx, tx, w, domain.CustomSection{CustomHeading: heading})
		case "RESTORE":
			return s.insertCustomSection(ctx, tx, w, *c.Section)
		case "REMOVE":
			return s.removeCustomSection(ctx, tx, w)
		}
		current, clock, err := s.loadCustomSection(ctx, tx, w.Profile, c.SectionID)
		if err != nil {
			return err
		}
		if !restoring && current.Revision != c.Revision {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, nextEntryRevision(w.Now, clock))
		if c.Action == "SAVE" {
			title := strings.TrimSpace(c.Title)
			if title == "" {
				title = current.Title
			}
			query := `UPDATE "CustomSection" SET title=?,"countsAs"=?,"updatedAt"=?` + entryScope
			_, err = tx.ExecContext(ctx, s.rebind(query), title, c.CountsAs, stamp, w.Profile, current.ID)
			return err
		}
		if err := s.changeCustomItems(ctx, tx, current, c, created, stamp); err != nil {
			return err
		}
		query := `UPDATE "CustomSection" SET "updatedAt"=?` + entryScope
		_, err = tx.ExecContext(ctx, s.rebind(query), stamp, w.Profile, current.ID)
		return err
	}
	replay, err := s.applicationWrite(ctx, w.Token, w.Profile, "", w.Key, namespace, c, time.Time{}, w.Now, apply)
	return created, replay, err
}

func (s *Store) removeCustomSection(ctx context.Context, tx *sql.Tx, w domain.CustomWrite) error {
	section := w.Command.Section
	current, _, err := s.loadCustomSection(ctx, tx, w.Profile, section.ID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, *section) {
		return ErrConflict
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "CustomItem" WHERE "sectionId"=?`), section.ID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "CustomSection"`+entryScope), w.Profile, section.ID)
	return err
}

func checkCustomInsert(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) insertCustomSection(
	ctx context.Context, tx *sql.Tx, w domain.CustomWrite, section domain.CustomSection,
) error {
	query := `INSERT INTO "CustomSection" (id,"profileId",title,format,"countsAs","createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`
	stamp := timestampArg(s.dialect, w.Now)
	updated := stamp
	if w.Command.Action == "RESTORE" {
		// The removal receipt has already authenticated the full snapshot.
		if len(section.Revision) != 64 {
			return ErrValidation
		}
		previous, err := strconv.ParseUint(section.Revision[:16], 16, 64)
		if err != nil {
			return ErrValidation
		}
		updated = timestampArg(s.dialect, nextEntryRevision(w.Now, time.UnixMilli(int64(previous))))
	}
	err := checkCustomInsert(tx.ExecContext(ctx, s.rebind(query), section.ID, w.Profile, section.Title,
		section.Format, section.CountsAs, stamp, updated))
	if err != nil {
		return err
	}
	// A collision must roll back the parent and every preceding child.
	for i, item := range section.Items {
		if err := s.insertCustomItem(ctx, tx, section.ID, item, int64(i), stamp); err != nil {
			return err
		}
	}
	return nil
}

func customValues(item domain.CustomItem) []any {
	return []any{item.Title, item.Subtitle, item.StartYear, item.StartMonth, item.EndYear, item.EndMonth,
		item.Current, item.Details, item.Link, item.OnResumes}
}

func (s *Store) insertCustomItem(
	ctx context.Context, tx *sql.Tx, section string, item domain.CustomItem, rank int64, stamp any,
) error {
	query := `INSERT INTO "CustomItem" (` + customItemColumns + `,id,"sectionId",sort,"createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`
	values := append(customValues(item), item.ID, section, rank, stamp, stamp)
	return checkCustomInsert(tx.ExecContext(ctx, s.rebind(query), values...))
}

const customScope = ` WHERE "sectionId"=? AND id=?`

func (s *Store) changeCustomItems(
	ctx context.Context, tx *sql.Tx, current domain.CustomSection, c domain.CustomCommand, created string, stamp any,
) error {
	switch c.Action {
	case "CREATE_ITEM", "RESTORE_ITEM":
		if len(current.Items) >= domain.MaxCustomItems {
			return ErrConflict
		}
		item := domain.CustomItem{ID: created, Title: c.Title, OnResumes: true}
		if c.Action == "RESTORE_ITEM" {
			item = *c.Item
		}
		var last int64
		query := `SELECT COALESCE(MAX(sort),-1) FROM "CustomItem" WHERE "sectionId"=?`
		if err := tx.QueryRowContext(ctx, s.rebind(query), current.ID).Scan(&last); err != nil {
			return err
		}
		if last >= 2147483647 {
			return ErrConflict
		}
		return s.insertCustomItem(ctx, tx, current.ID, item, last+1, stamp)
	case "REORDER":
		if len(current.Items) != len(c.IDs) {
			return ErrConflict
		}
		remaining := make(map[string]bool, len(current.Items))
		for _, item := range current.Items {
			remaining[item.ID] = true
		}
		for _, id := range c.IDs {
			if !remaining[id] {
				return ErrConflict
			}
			delete(remaining, id)
		}
		query := s.rebind(`UPDATE "CustomItem" SET sort=?,"updatedAt"=?` + customScope)
		for i, id := range c.IDs {
			if _, err := tx.ExecContext(ctx, query, i, stamp, current.ID, id); err != nil {
				return err
			}
		}
		return nil
	}
	for _, row := range current.Items {
		if row.ID != c.Item.ID {
			continue
		}
		if c.Action == "REMOVE_ITEM" {
			if !reflect.DeepEqual(row, *c.Item) {
				return ErrConflict
			}
			_, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "CustomItem"`+customScope), current.ID, row.ID)
			return err
		}
		query := `UPDATE "CustomItem" SET ` + strings.ReplaceAll(customItemColumns, ",", "=?,") + `=?,"updatedAt"=?` + customScope
		values := append(customValues(*c.Item), stamp, current.ID, row.ID)
		_, err := tx.ExecContext(ctx, s.rebind(query), values...)
		return err
	}
	return ErrConflict
}
