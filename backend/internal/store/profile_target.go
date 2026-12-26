package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func profileLevels(from, to string) *domain.ProfileLevels {
	steps := []string{"intern", "junior", "mid", "senior", "lead"}
	a, b := slices.Index(steps, from), slices.Index(steps, to)
	if a < 0 || b < 0 {
		return nil
	}
	return &domain.ProfileLevels{From: steps[min(a, b)], To: steps[max(a, b)]}
}

// Validate even the currently hidden choices. Toggling remote work or
// relocation back on must recover the user's previous answers.
func normalizedWorkplace(w domain.Workplace) (domain.Workplace, bool) {
	if len(w.Modes) < 1 || len(w.Modes) > 3 || !slices.Contains([]int{10, 25, 50, 100, 200}, w.RadiusKM) ||
		!slices.Contains([]string{"country", "countries", "anywhere"}, w.RemoteOpenTo) ||
		w.RemoteCountries == nil || len(w.RemoteCountries) > 60 {
		return w, false
	}
	for _, mode := range w.Modes {
		if mode != "ONSITE" && mode != "HYBRID" && mode != "REMOTE" {
			return w, false
		}
	}
	for _, code := range w.RemoteCountries {
		if len(code) != 2 || code[0] < 'a' || code[0] > 'z' || code[1] < 'a' || code[1] > 'z' {
			return w, false
		}
	}
	for _, places := range []*[]string{&w.OtherPlaces, &w.RelocatePlaces} {
		if *places == nil || len(*places) > 20 {
			return w, false
		}
		*places = slices.Clone(*places)
		for i, text := range *places {
			place := documentTrim(text)
			if place == "" || !validBasicText(place, 100) {
				return w, false
			}
			(*places)[i] = place
		}
	}
	return w, true
}

func storedWorkplace(raw []byte) domain.Workplace {
	// Web schemas pick exact property names and ignore unrelated keys.
	// Decoding into a struct directly would also accept case variants.
	var fields map[string]json.RawMessage
	var w domain.Workplace
	if json.Unmarshal(raw, &fields) == nil &&
		json.Unmarshal(fields["modes"], &w.Modes) == nil &&
		json.Unmarshal(fields["radiusKm"], &w.RadiusKM) == nil &&
		json.Unmarshal(fields["otherPlaces"], &w.OtherPlaces) == nil &&
		json.Unmarshal(fields["remoteOpenTo"], &w.RemoteOpenTo) == nil &&
		json.Unmarshal(fields["remoteCountries"], &w.RemoteCountries) == nil &&
		string(fields["relocate"]) != "null" && json.Unmarshal(fields["relocate"], &w.Relocate) == nil &&
		json.Unmarshal(fields["relocatePlaces"], &w.RelocatePlaces) == nil {
		if answers, ok := normalizedWorkplace(w); ok {
			return answers
		}
	}
	return domain.Workplace{
		Modes: []string{"ONSITE", "HYBRID", "REMOTE"}, RadiusKM: 50,
		OtherPlaces: []string{}, RemoteOpenTo: "country",
		RemoteCountries: []string{}, RelocatePlaces: []string{},
	}
}

func (s *Store) readProfileTarget(ctx context.Context, tx *sql.Tx, profile string) (domain.ProfileTarget, time.Time, error) {
	state := domain.ProfileTarget{ProfileID: profile}
	var from, to sql.NullString
	var raw jsonColumn
	var seen nullTimestamp
	var updated timestamp
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT "levelFrom","levelTo",workplace,"workplaceSeenAt","updatedAt" FROM "Profile" WHERE id=?`), profile).Scan(&from, &to, &raw, &seen, &updated)
	if err != nil {
		return state, time.Time{}, notFoundOrWrap("profile", err)
	}
	state.Levels = profileLevels(from.String, to.String)
	state.Workplace = storedWorkplace(raw.Raw)
	state.Seen = seen.Valid
	// Bind raw values too: distinct legacy values may have identical defaults.
	payload, err := json.Marshal([]any{profile, from, to, raw.Raw, seen.Pointer(), updated.Time.UTC()})
	if err != nil {
		return state, time.Time{}, err
	}
	state.Revision = auth.HashToken("profile-target:" + string(payload))
	return state, updated.Time, nil
}

func (s *Store) ProfileTarget(ctx context.Context, profile string) (domain.ProfileTarget, error) {
	var state domain.ProfileTarget
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		state, _, err = s.readProfileTarget(ctx, tx, profile)
		return err
	})
	return state, err
}

func (s *Store) ChangeProfileTarget(ctx context.Context, token, profile, key string, edit domain.ProfileTargetEdit, now time.Time) (bool, error) {
	if (edit.Action == "LEVELS") != (edit.Levels != nil) || (edit.Action == "WORKPLACE") != (edit.Workplace != nil) {
		return false, ErrValidation
	}
	var levels *domain.ProfileLevels
	var workplace []byte
	switch edit.Action {
	case "LEVELS":
		levels = profileLevels(edit.Levels.From, edit.Levels.To)
		if levels == nil {
			return false, ErrValidation
		}
	case "WORKPLACE":
		answers, ok := normalizedWorkplace(*edit.Workplace)
		if !ok {
			return false, ErrValidation
		}
		var err error
		workplace, err = json.Marshal(answers)
		if err != nil {
			return false, err
		}
	case "SEEN":
	default:
		return false, ErrValidation
	}
	// The receipt covers the submitted answers before sorting or trimming.
	return s.applicationWrite(ctx, token, profile, "", key, "profileTarget", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		state, previous, err := s.readProfileTarget(ctx, tx, profile)
		if err != nil {
			return err
		}
		if state.Revision != edit.Revision {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, nextEntryRevision(now, previous))
		switch edit.Action {
		case "LEVELS":
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET "levelFrom"=?,"levelTo"=?,"updatedAt"=? WHERE id=?`), levels.From, levels.To, stamp, profile))
		case "WORKPLACE":
			query := `UPDATE "Profile" SET workplace=` + s.jsonPlaceholder() + `,"workplaceSeenAt"=?,"updatedAt"=? WHERE id=?`
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), string(workplace), timestampArg(s.dialect, now), stamp, profile))
		case "SEEN":
			if state.Seen {
				return nil
			}
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET "workplaceSeenAt"=?,"updatedAt"=? WHERE id=? AND "workplaceSeenAt" IS NULL`), timestampArg(s.dialect, now), stamp, profile))
		}
		return ErrValidation
	})
}
