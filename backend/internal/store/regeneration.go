package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// VerifyUnitRegeneration verifies the complete mobile ownership and idempotency
// path before the API asks the internal runner for job metadata.
func (s *Store) VerifyUnitRegeneration(ctx context.Context, scope domain.UnitRegenerationScope) error {
	if !validUnitRegenerationScope(scope) {
		return ErrNotFound
	}
	row, err := s.loadUnitRegenerationRow(ctx, scope)
	if err != nil {
		return err
	}
	if !row.matches(scope) {
		return ErrNotFound
	}
	stored, ok := parseUnitRegenerationInput(row.Input)
	if !ok || !stored.matches(scope) {
		return ErrNotFound
	}

	operationHash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID:                stored.mobileScope.profileID,
		ApplicationID:            stored.applicationID,
		UnitID:                   stored.unitID,
		ExpectedDocumentRevision: stored.mobileScope.documentRevision,
		Kind:                     stored.kind,
	})
	if err != nil {
		return fmt.Errorf("hash unit regeneration operation: %w", err)
	}
	operation := domain.UnitRegenerationJobType + ":" + operationHash
	bound, err := s.hasUnitRegenerationBinding(ctx, scope.JobID, scope.TokenID, operation)
	if err != nil {
		return err
	}
	if !bound {
		return ErrNotFound
	}
	return nil
}

func (s *Store) hasUnitRegenerationBinding(
	ctx context.Context,
	jobID string,
	tokenID string,
	expectedOperation string,
) (found bool, err error) {
	rows, err := s.db.QueryContext(
		ctx,
		s.rebind(`SELECT "operation" FROM "MobileRequest"
			WHERE "resourceId" = ? AND "tokenId" = ?`),
		jobID,
		tokenID,
	)
	if err != nil {
		return false, fmt.Errorf("load unit regeneration requests: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close unit regeneration requests: %w", closeErr))
		}
	}()
	for rows.Next() {
		var operation sql.NullString
		if scanErr := rows.Scan(&operation); scanErr != nil {
			return false, fmt.Errorf("scan unit regeneration request: %w", scanErr)
		}
		if operation.Valid && operation.String == expectedOperation {
			found = true
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return false, fmt.Errorf("read unit regeneration requests: %w", rowsErr)
	}
	return found, nil
}

func validUnitRegenerationScope(scope domain.UnitRegenerationScope) bool {
	if !validRegenerationID(scope.JobID, 100) ||
		!validRegenerationID(scope.ProfileID, 100) ||
		!validRegenerationID(scope.ApplicationID, 100) ||
		!validRegenerationID(scope.TokenID, 100) ||
		!validRegenerationID(scope.UnitID, 200) {
		return false
	}
	if _, err := domain.ParseDocumentKind(string(scope.Kind)); err != nil {
		return false
	}
	// Email regeneration is browser-only in the existing mobile command.
	return scope.Kind != domain.DocumentKindEmail
}

func validRegenerationID(value string, maximum int) bool {
	if value == "" || !utf8.ValidString(value) {
		return false
	}
	// Zod's string length is measured in UTF-16 code units, not UTF-8 bytes.
	units := 0
	for _, character := range value {
		units++
		if character > 0xffff {
			units++
		}
		if units > maximum {
			return false
		}
	}
	return true
}

type unitRegenerationRow struct {
	ID            sql.NullString
	Type          sql.NullString
	Key           sql.NullString
	ApplicationID sql.NullString
	Input         jsonColumn
	ProfileID     sql.NullString
	DocumentID    sql.NullString
	DocumentKind  sql.NullString
}

func (s *Store) loadUnitRegenerationRow(
	ctx context.Context,
	scope domain.UnitRegenerationScope,
) (unitRegenerationRow, error) {
	query := `SELECT j."id", j."type", j."key", j."applicationId", j."input",
		a."profileId", d."id", d."kind"
		FROM "Job" j
		JOIN "Application" a ON a."id" = j."applicationId"
		JOIN "Document" d ON d."applicationId" = a."id" AND d."kind" = ?
		WHERE j."id" = ? AND a."id" = ? AND a."profileId" = ?
		AND a."archivedAt" IS NULL AND a."awaitingReview" = false`
	var row unitRegenerationRow
	err := s.db.QueryRowContext(
		ctx,
		s.rebind(query),
		string(scope.Kind),
		scope.JobID,
		scope.ApplicationID,
		scope.ProfileID,
	).Scan(
		&row.ID,
		&row.Type,
		&row.Key,
		&row.ApplicationID,
		&row.Input,
		&row.ProfileID,
		&row.DocumentID,
		&row.DocumentKind,
	)
	if err != nil {
		return unitRegenerationRow{}, notFoundOrWrap("unit regeneration job", err)
	}
	return row, nil
}

func (row unitRegenerationRow) matches(scope domain.UnitRegenerationScope) bool {
	if !row.ID.Valid || row.ID.String != scope.JobID {
		return false
	}
	if !row.Type.Valid || row.Type.String != domain.UnitRegenerationJobType {
		return false
	}
	if !row.Key.Valid || row.Key.String != domain.UnitRegenerationJobKey(scope.ApplicationID) {
		return false
	}
	if !row.ApplicationID.Valid || row.ApplicationID.String != scope.ApplicationID {
		return false
	}
	if !row.ProfileID.Valid || row.ProfileID.String != scope.ProfileID {
		return false
	}
	if !row.DocumentID.Valid || !row.DocumentKind.Valid || row.DocumentKind.String != string(scope.Kind) {
		return false
	}
	return true
}

type unitRegenerationInput struct {
	applicationID string
	kind          domain.DocumentKind
	unitID        string
	mobileScope   unitRegenerationMobileScope
}

type unitRegenerationMobileScope struct {
	profileID        string
	tokenID          string
	documentRevision string
}

func parseUnitRegenerationInput(column jsonColumn) (unitRegenerationInput, bool) {
	var result unitRegenerationInput
	if !column.Valid || !utf8.Valid(column.Raw) {
		return result, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(column.Raw, &fields); err != nil || fields == nil {
		return result, false
	}
	applicationID, ok := regenerationStringField(fields, "applicationId")
	if !ok || !validRegenerationID(applicationID, 100) {
		return result, false
	}
	document, ok := regenerationStringField(fields, "document")
	if !ok {
		return result, false
	}
	kind, err := domain.ParseDocumentKind(document)
	if err != nil {
		return result, false
	}
	unitID, ok := regenerationStringField(fields, "unitId")
	if !ok || !validRegenerationID(unitID, 200) {
		return result, false
	}
	// The runner schema requires from to be a string, including when it is empty.
	if _, ok := regenerationStringField(fields, "from"); !ok {
		return result, false
	}
	mobileJSON, exists := fields["mobileScope"]
	if !exists {
		return result, false
	}
	var mobileFields map[string]json.RawMessage
	if err := json.Unmarshal(mobileJSON, &mobileFields); err != nil || mobileFields == nil {
		return result, false
	}
	profileID, ok := regenerationStringField(mobileFields, "profileId")
	if !ok || !validRegenerationID(profileID, 100) {
		return result, false
	}
	tokenID, ok := regenerationStringField(mobileFields, "tokenId")
	if !ok || !validRegenerationID(tokenID, 100) {
		return result, false
	}
	revision, ok := regenerationStringField(mobileFields, "documentRevision")
	if !ok {
		return result, false
	}
	if _, err := domain.ParseDocumentRevision(revision); err != nil {
		return result, false
	}
	result = unitRegenerationInput{
		applicationID: applicationID,
		kind:          kind,
		unitID:        unitID,
		mobileScope: unitRegenerationMobileScope{
			profileID:        profileID,
			tokenID:          tokenID,
			documentRevision: revision,
		},
	}
	return result, true
}

func regenerationStringField(fields map[string]json.RawMessage, key string) (string, bool) {
	raw, exists := fields[key]
	if !exists {
		return "", false
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return "", false
	}
	return *value, true
}

func (input unitRegenerationInput) matches(scope domain.UnitRegenerationScope) bool {
	if input.applicationID != scope.ApplicationID || input.kind != scope.Kind || input.unitID != scope.UnitID {
		return false
	}
	if input.mobileScope.profileID != scope.ProfileID || input.mobileScope.tokenID != scope.TokenID {
		return false
	}
	return true
}
