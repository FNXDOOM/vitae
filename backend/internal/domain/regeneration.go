package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// UnitRegenerationJobType is the existing runner's unit rewrite job type.
const UnitRegenerationJobType = "regenerate-unit"

type DocumentJobScope struct {
	JobID, ApplicationID, ProfileID, TokenID string
	Kind                                     DocumentKind
}

// Only public metadata can leave the status reader. The original job also
// contains private text, undo information and potentially raw provider errors.
type UnitRegenerationStatus struct {
	Status, LatestVersionID                          string
	Step, Failure, Outcome                           *string
	OutcomeUnknown                                   bool
	JobRevision, DocumentRevision, LatestVersionTime time.Time
}

// UnitRewriteOutcome validates both versions without returning their text.
func UnitRewriteOutcome(raw []byte) (string, bool) {
	value, ok := decodeDocumentJSON(raw)
	if !ok {
		return "", false
	}
	result, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	switch result["outcome"] {
	case "changed":
		return "changed", true
	case "rewritten":
		_, before := parseDocumentUnit(result["previous"])
		_, after := parseDocumentUnit(result["unit"])
		if before && after {
			return "rewritten", true
		}
	}
	return "", false
}

// UnitRegenerationScope identifies one mobile job and its verified identity.
type UnitRegenerationScope struct {
	JobID         string
	ProfileID     string
	ApplicationID string
	TokenID       string
	UnitID        string
	Kind          DocumentKind
}

// MobileOperation is the logical payload bound to a mobile request.
type MobileOperation struct {
	ProfileID                string
	ApplicationID            string
	UnitID                   string
	ExpectedDocumentRevision string
	Kind                     DocumentKind
}

// UnitRegenerationJobKey returns the runner key for an application's unit jobs.
func UnitRegenerationJobKey(applicationID string) string {
	return "units:" + applicationID
}

// MobileOperationHash hashes the same compact, fixed-order JSON as JSON.stringify.
func MobileOperationHash(input MobileOperation) (string, error) {
	payload := struct {
		Profile                  string       `json:"profile"`
		Application              string       `json:"application"`
		Kind                     DocumentKind `json:"kind"`
		Unit                     string       `json:"unit"`
		ExpectedDocumentRevision string       `json:"expectedDocumentRevision"`
	}{
		Profile:                  input.ProfileID,
		Application:              input.ApplicationID,
		Kind:                     input.Kind,
		Unit:                     input.UnitID,
		ExpectedDocumentRevision: input.ExpectedDocumentRevision,
	}
	return mobileJSONHash(payload)
}

// CanonicalMobileJSONHash hashes the legacy compact JSON form shared by
// mobile operation bindings. Property order remains explicit in each payload.
func CanonicalMobileJSONHash(payload any) (string, error) {
	return mobileJSONHash(payload)
}

func mobileJSONHash(payload any) (string, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return "", fmt.Errorf("encode mobile operation: %w", err)
	}
	// Encoder.Encode terminates its value with a newline; JSON.stringify does not.
	canonical := bytes.TrimSuffix(encoded.Bytes(), []byte{'\n'})
	canonical = normalizeMobileOperationJSON(canonical)
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:]), nil
}

// normalizeMobileOperationJSON bridges the one relevant difference between
// Go 1.27's encoder and JavaScript JSON.stringify: Go escapes U+2028/U+2029
// even with SetEscapeHTML(false), while JSON.stringify emits them literally.
// Only active Unicode escapes are decoded; literal "\\u2028" text is preserved.
func normalizeMobileOperationJSON(encoded []byte) []byte {
	normalized := make([]byte, 0, len(encoded))
	inString := false
	for index := 0; index < len(encoded); {
		current := encoded[index]
		if !inString {
			normalized = append(normalized, current)
			index++
			if current == '"' {
				inString = true
			}
			continue
		}
		if current == '"' {
			normalized = append(normalized, current)
			index++
			inString = false
			continue
		}
		if current != '\\' {
			normalized = append(normalized, current)
			index++
			continue
		}

		start := index
		for index < len(encoded) && encoded[index] == '\\' {
			index++
		}
		backslashes := index - start
		if backslashes%2 == 1 && index+5 <= len(encoded) {
			escape := encoded[index : index+5]
			if string(escape) == "u2028" || string(escape) == "u2029" {
				normalized = append(normalized, encoded[start:index-1]...)
				if escape[4] == '8' {
					normalized = append(normalized, "\u2028"...)
				} else {
					normalized = append(normalized, "\u2029"...)
				}
				index += 5
				continue
			}
		}
		normalized = append(normalized, encoded[start:index]...)
		// An odd run escapes a following quote; an even run leaves it as the
		// closing delimiter. Handling it here keeps the string state accurate.
		if index < len(encoded) && encoded[index] == '"' {
			normalized = append(normalized, encoded[index])
			index++
			if backslashes%2 == 0 {
				inString = false
			}
		}
	}
	return normalized
}

var documentRevisionPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T(?:[01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](?:\.[0-9]+)?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])$`)

var errInvalidDocumentRevision = errors.New("invalid document revision")

// ParseDocumentRevision accepts the qualified ISO datetime form used by the
// regeneration schema: seconds and either Z or a numeric offset are required.
func ParseDocumentRevision(value string) (time.Time, error) {
	if !documentRevisionPattern.MatchString(value) {
		return time.Time{}, errInvalidDocumentRevision
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, errInvalidDocumentRevision
	}
	return parsed.UTC(), nil
}
