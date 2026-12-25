package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const referenceQuery = `SELECT id,"updatedAt",name,relation,company,email,phone FROM "Reference" WHERE "profileId"=?`

func scanReference(row rowScanner) (domain.Reference, error) {
	var ref domain.Reference
	var revision timestamp
	err := row.Scan(&ref.ID, &revision, &ref.Name, &ref.Relation, &ref.Company, &ref.Email, &ref.Phone)
	ref.Revision = revision.Time.UTC()
	return ref, err
}

func (s *Store) ProfileReferences(ctx context.Context, profile, after string) (domain.ReferencePage, error) {
	return orderedEntryPage(ctx, s, profile, after, `"Reference"`, referenceQuery, scanReference, func(ref domain.Reference) string { return ref.ID })
}

func validReference(r *domain.Reference) bool {
	return r != nil && r.ID != "" && !r.Revision.IsZero() &&
		validBasicText(r.Name, 200) && validBasicText(r.Relation, 200) && validBasicText(r.Company, 200) &&
		validBasicText(r.Email, 320) && validBasicText(r.Phone, 60)
}

func (s *Store) ChangeReference(ctx context.Context, w domain.ReferenceWrite) (string, bool, error) {
	const namespace = "references"
	scope := namespace
	c := w.Command
	var created string
	switch c.Action {
	case "CREATE":
		if c.Entry != nil {
			return "", false, ErrValidation
		}
		created = "reference_" + auth.HashToken("reference-id\n"+w.Token+"\n"+w.Key)
	case "SAVE", "REMOVE", "RESTORE":
		if !validReference(c.Entry) {
			return "", false, ErrValidation
		}
		if c.Action == "RESTORE" {
			scope += "Restore"
		}
	default:
		return "", false, ErrValidation
	}
	apply := func(tx *sql.Tx, _ domain.Application) error {
		if c.Action == "CREATE" {
			return s.appendReference(ctx, tx, w, domain.Reference{ID: created})
		}
		ref := *c.Entry
		if c.Action == "RESTORE" {
			removal := c
			removal.Action = "REMOVE"
			if err := s.requireRemoval(ctx, tx, w.Token, w.Profile, w.Key, namespace, removal); err != nil {
				return err
			}
			return s.appendReference(ctx, tx, w, ref)
		}
		current, err := scanReference(tx.QueryRowContext(ctx, s.rebind(referenceQuery+` AND id=?`), w.Profile, ref.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !current.Revision.Equal(ref.Revision) {
			return ErrConflict
		}
		if c.Action == "REMOVE" {
			if current != ref {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "Reference"`+entryScope), w.Profile, ref.ID)
			return err
		}
		stamp := timestampArg(s.dialect, nextEntryRevision(w.Now, ref.Revision))
		query := `UPDATE "Reference" SET name=?,relation=?,company=?,email=?,phone=?,"updatedAt"=?` + entryScope
		_, err = tx.ExecContext(ctx, s.rebind(query), ref.Name, ref.Relation, ref.Company, ref.Email, ref.Phone, stamp, w.Profile, ref.ID)
		return err
	}
	replay, err := s.applicationWrite(ctx, w.Token, w.Profile, "", w.Key, scope, c, time.Time{}, w.Now, apply)
	return created, replay, err
}

// Both Add and Undo append, matching the browser's nextSort behavior.
func (s *Store) appendReference(ctx context.Context, tx *sql.Tx, w domain.ReferenceWrite, ref domain.Reference) error {
	var last int64
	bounds := `SELECT COALESCE(MAX(sort),-1) FROM "Reference" WHERE "profileId"=?`
	if err := tx.QueryRowContext(ctx, s.rebind(bounds), w.Profile).Scan(&last); err != nil {
		return err
	}
	if last >= 2147483647 {
		return ErrConflict
	}
	query := `INSERT INTO "Reference" (id,"profileId",name,relation,company,email,phone,sort,"createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`
	return checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), ref.ID, w.Profile, ref.Name, ref.Relation, ref.Company,
		ref.Email, ref.Phone, last+1, timestampArg(s.dialect, w.Now), timestampArg(s.dialect, nextEntryRevision(w.Now, ref.Revision))))
}
