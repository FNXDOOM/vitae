package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
)

// ParseDocumentUnits reads unitsSchema. Nil means invalid content; a valid empty
// array returns a non-nil empty slice. Unknown object keys are ignored by Zod too.
func ParseDocumentUnits(data []byte) []DocumentUnit {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	value, ok := decodeDocumentJSON(data)
	if !ok {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	units := make([]DocumentUnit, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, value := range items {
		unit, ok := parseDocumentUnit(value)
		if !ok {
			return nil
		}
		if _, exists := seen[unit.ID]; exists {
			return nil
		}
		seen[unit.ID] = struct{}{}
		units = append(units, unit)
	}
	return units
}

func parseDocumentUnit(value any) (DocumentUnit, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return DocumentUnit{}, false
	}
	id, idOK := object["id"].(string)
	label, labelOK := object["label"].(string)
	text, textOK := object["text"].(string)
	if !idOK || id == "" || !labelOK || !textOK {
		return DocumentUnit{}, false
	}
	unit := DocumentUnit{ID: id, Label: label, Text: text}
	if value, exists := object["unverified"]; exists {
		values, ok := documentStringSlice(value)
		if !ok {
			return DocumentUnit{}, false
		}
		unit.Unverified = &values
	}
	if value, exists := object["serves"]; exists {
		entries, ok := value.([]any)
		if !ok {
			return DocumentUnit{}, false
		}
		serves := make([]DocumentUnitServes, 0, len(entries))
		for _, value := range entries {
			entry, ok := value.(map[string]any)
			if !ok {
				return DocumentUnit{}, false
			}
			line, ok := entry["line"].(string)
			if !ok {
				return DocumentUnit{}, false
			}
			requirements, ok := documentStringSlice(entry["requirements"])
			if !ok {
				return DocumentUnit{}, false
			}
			serves = append(serves, DocumentUnitServes{Line: line, Requirements: requirements})
		}
		unit.Serves = &serves
	}
	return unit, true
}

// ParseTrimmedEntries reads trimmedSchema. Null, invalid, and empty input all
// return nil because loadDocuments omits empty trimming data.
func ParseTrimmedEntries(data []byte) []TrimmedEntry {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	value, ok := decodeDocumentJSON(data)
	if !ok {
		return nil
	}
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	entries := make([]TrimmedEntry, 0, len(items))
	for _, value := range items {
		entry, ok := parseTrimmedEntry(value)
		if !ok {
			return nil
		}
		entries = append(entries, entry)
	}
	return entries
}

func parseTrimmedEntry(value any) (TrimmedEntry, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return TrimmedEntry{}, false
	}
	kind, ok := object["kind"].(string)
	if !ok {
		return TrimmedEntry{}, false
	}
	switch kind {
	case "unit":
		unit, ok := parseDocumentUnit(object["unit"])
		if !ok {
			return TrimmedEntry{}, false
		}
		index, ok := documentIndex(object["index"])
		if !ok {
			return TrimmedEntry{}, false
		}
		entry := TrimmedEntry{Kind: kind, Unit: &unit, Index: &index}
		for _, key := range []string{"byHand", "lessRelevant"} {
			value, exists := object[key]
			if !exists {
				continue
			}
			enabled, ok := value.(bool)
			if !ok || !enabled {
				return TrimmedEntry{}, false
			}
			if key == "byHand" {
				entry.ByHand = documentBoolPointer(true)
			} else {
				entry.LessRelevant = documentBoolPointer(true)
			}
		}
		return entry, true
	case "bullets":
		unitID, idOK := object["unitId"].(string)
		label, labelOK := object["label"].(string)
		lines, linesOK := documentStringSlice(object["lines"])
		if !idOK || unitID == "" || !labelOK || !linesOK || len(lines) == 0 {
			return TrimmedEntry{}, false
		}
		return TrimmedEntry{
			Kind:   kind,
			UnitID: &unitID,
			Label:  &label,
			Lines:  &lines,
		}, true
	default:
		return TrimmedEntry{}, false
	}
}

func documentStringSlice(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		values = append(values, text)
	}
	return values, true
}

func documentIndex(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Float64()
	if err != nil || math.Trunc(parsed) != parsed || parsed < 0 || parsed > 9007199254740991 {
		return 0, false
	}
	converted := int(parsed)
	if converted < 0 || float64(converted) != parsed {
		return 0, false
	}
	return converted, true
}

func documentBoolPointer(value bool) *bool {
	return &value
}

func decodeDocumentJSON(data []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return value, true
}
