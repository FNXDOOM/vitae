package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Schema validators mirror the Zod contracts before the snapshot DTOs apply
// their defaults. Unknown object keys are ignored, as they are by Zod.
type validatedSnapshotCopy struct {
	object map[string]json.RawMessage
	edited []string
	added  []string
}

func validSnapshotCopyJSON(data []byte) (validatedSnapshotCopy, bool) {
	var result validatedSnapshotCopy
	if err := json.Unmarshal(data, &result.object); err != nil {
		return result, false
	}
	root := make(map[string]any, 9)
	for _, key := range []string{
		"profile", "edited", "added", "themes", "paper", "dateFormat",
		"includeReferences", "entrySkills", "followedBase",
	} {
		raw, exists := result.object[key]
		if !exists {
			continue
		}
		value, ok := decodeSnapshotSchemaJSON(raw)
		if !ok {
			return result, false
		}
		root[key] = value
	}
	if !snapshotSchemaRequired(root, "profile", validSnapshotProfileSchema) {
		return result, false
	}
	for _, key := range []string{"edited", "added"} {
		if !snapshotSchemaOptional(root, key, func(value any) bool {
			return snapshotSchemaLimitedStringList(value, 2000, 200)
		}) {
			return result, false
		}
	}
	if !snapshotSchemaOptional(root, "themes", validSnapshotThemesSchema) {
		return result, false
	}
	if !snapshotSchemaOptional(root, "paper", snapshotSchemaEnum("A4", "LETTER")) {
		return result, false
	}
	if !snapshotSchemaOptional(root, "dateFormat", snapshotSchemaEnum("DAY_MONTH_YEAR", "MONTH_DAY_YEAR", "NUMERIC")) {
		return result, false
	}
	for _, key := range []string{"includeReferences", "entrySkills", "followedBase"} {
		if !snapshotSchemaOptional(root, key, snapshotSchemaBoolean) {
			return result, false
		}
	}
	result.edited = snapshotSchemaStringValues(root["edited"])
	result.added = snapshotSchemaStringValues(root["added"])
	return result, true
}

func validSnapshotProfileSchema(value any) bool {
	profile, ok := snapshotSchemaObject(value)
	if !ok || !snapshotSchemaRequired(profile, "basics", snapshotSchemaObjectValue) {
		return false
	}
	lists := []struct {
		key   string
		valid func(map[string]any) bool
	}{
		{key: "skills", valid: validSnapshotSkillSchema},
		{key: "languages", valid: validSnapshotLanguageSchema},
		{key: "experience", valid: validSnapshotExperienceSchema},
		{key: "projects", valid: validSnapshotProjectSchema},
		{key: "education", valid: validSnapshotEducationSchema},
		{key: "certifications", valid: validSnapshotCertificationSchema},
		{key: "publications", valid: validSnapshotPublicationSchema},
		{key: "references", valid: validSnapshotReferenceSchema},
		{key: "customSections", valid: validSnapshotCustomSectionSchema},
		{key: "facts", valid: validSnapshotFactSchema},
	}
	for _, list := range lists {
		if !snapshotSchemaOptional(profile, list.key, func(value any) bool {
			return snapshotSchemaItems(value, list.valid)
		}) {
			return false
		}
	}
	return true
}

func validSnapshotThemesSchema(value any) bool {
	// Each frozenTheme has .catch(null), which also supplies null for an absent
	// key. Only the containing object itself must have the right shape.
	_, ok := snapshotSchemaObject(value)
	return ok
}

func validSnapshotSkillSchema(item map[string]any) bool {
	return snapshotSchemaID(item) && snapshotSchemaOptionalStrings(item, "name", "group")
}

func validSnapshotLanguageSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "name") &&
		snapshotSchemaRequired(item, "level", snapshotSchemaEnum("NATIVE", "C2", "C1", "B2", "B1", "A2", "A1"))
}

func validSnapshotExperienceSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "role", "company", "location", "descriptor", "bullets") &&
		snapshotSchemaOptional(item, "volunteering", snapshotSchemaBoolean) &&
		snapshotSchemaOptional(item, "skillIds", func(value any) bool {
			return snapshotSchemaStringList(value)
		}) &&
		validSnapshotDateSpanSchema(item)
}

func validSnapshotProjectSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "name", "link", "bullets") &&
		snapshotSchemaOptional(item, "skillIds", func(value any) bool {
			return snapshotSchemaStringList(value)
		}) &&
		validSnapshotDateSpanSchema(item)
}

func validSnapshotEducationSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "degree", "school", "notes") &&
		validSnapshotDateSpanSchema(item)
}

func validSnapshotCertificationSchema(item map[string]any) bool {
	if !snapshotSchemaID(item) ||
		!snapshotSchemaOptionalStrings(item, "name", "issuer", "credentialId", "link") ||
		!snapshotSchemaOptional(item, "onResumes", snapshotSchemaBoolean) {
		return false
	}
	for _, key := range []string{"year", "month", "expiryYear", "expiryMonth"} {
		if !snapshotSchemaOptional(item, key, snapshotSchemaNumberOrNull) {
			return false
		}
	}
	return true
}

func validSnapshotPublicationSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "citation", "link") &&
		snapshotSchemaOptional(item, "onResumes", snapshotSchemaBoolean)
}

func validSnapshotReferenceSchema(item map[string]any) bool {
	return snapshotSchemaID(item) && snapshotSchemaOptionalStrings(item, "name", "relation", "company", "email", "phone")
}

func validSnapshotCustomSectionSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "title") &&
		snapshotSchemaRequired(item, "format", snapshotSchemaEnum("ENTRIES", "LINES", "INLINE")) &&
		snapshotSchemaOptional(item, "items", func(value any) bool {
			return snapshotSchemaItems(value, validSnapshotCustomItemSchema)
		})
}

func validSnapshotCustomItemSchema(item map[string]any) bool {
	return snapshotSchemaID(item) &&
		snapshotSchemaOptionalStrings(item, "title", "subtitle", "details", "link") &&
		snapshotSchemaOptional(item, "onResumes", snapshotSchemaBoolean) &&
		validSnapshotDateSpanSchema(item)
}

func validSnapshotFactSchema(item map[string]any) bool {
	return snapshotSchemaID(item) && snapshotSchemaOptionalStrings(item, "text")
}

func validSnapshotDateSpanSchema(item map[string]any) bool {
	for _, key := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if !snapshotSchemaOptional(item, key, snapshotSchemaNumberOrNull) {
			return false
		}
	}
	return snapshotSchemaOptional(item, "current", snapshotSchemaBoolean)
}

func validSnapshotSectionLayoutJSON(data []byte) (snapshotSectionLayout, bool) {
	var result snapshotSectionLayout
	value, ok := decodeSnapshotSchemaJSON(data)
	if !ok {
		return result, false
	}
	layout, ok := snapshotSchemaObject(value)
	if !ok || !snapshotSchemaRequired(layout, "order", func(value any) bool {
		return snapshotSchemaLimitedStringList(value, 200, 100)
	}) {
		return result, false
	}
	if !snapshotSchemaOptional(layout, "off", func(value any) bool {
		return snapshotSchemaLimitedStringList(value, 200, 100)
	}) {
		return result, false
	}
	for _, key := range []string{"withReferences", "entrySkills"} {
		if !snapshotSchemaOptional(layout, key, snapshotSchemaBoolean) {
			return result, false
		}
	}
	if !snapshotSchemaOptional(layout, "links", snapshotSchemaEnum("ADDRESS")) {
		return result, false
	}
	if !snapshotSchemaOptional(layout, "titles", validSnapshotTitlesSchema) {
		return result, false
	}
	if !snapshotSchemaOptional(layout, "skillsOf", validSnapshotSkillsOfSchema) {
		return result, false
	}
	result.Order = snapshotSchemaStringValues(layout["order"])
	result.Off = snapshotSchemaStringValues(layout["off"])
	result.Links, _ = layout["links"].(string)
	result.WithReferences = snapshotSchemaOptionalBool(layout, "withReferences")
	result.EntrySkills = snapshotSchemaOptionalBool(layout, "entrySkills")
	if value, exists := layout["titles"]; exists {
		result.Titles = snapshotSchemaStringMap(value)
	}
	if value, exists := layout["skillsOf"]; exists {
		result.SkillsOf = snapshotSchemaSkillsOfMap(value)
	}
	return result, true
}

func validSnapshotTitlesSchema(value any) bool {
	titles, ok := snapshotSchemaObject(value)
	if !ok {
		return false
	}
	for key, value := range titles {
		text, ok := value.(string)
		if !ok || snapshotSchemaLength(key) > 100 || snapshotSchemaLength(text) > 100 {
			return false
		}
	}
	return true
}

func validSnapshotSkillsOfSchema(value any) bool {
	entries, ok := snapshotSchemaObject(value)
	if !ok {
		return false
	}
	for key, value := range entries {
		if snapshotSchemaLength(key) > 200 || !snapshotSchemaLimitedStringList(value, 200, 200) {
			return false
		}
	}
	return true
}

func decodeSnapshotSchemaJSON(data []byte) (any, bool) {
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

func snapshotSchemaObject(value any) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	return object, ok
}

func snapshotSchemaObjectValue(value any) bool {
	_, ok := snapshotSchemaObject(value)
	return ok
}

func snapshotSchemaRequired(object map[string]any, key string, valid func(any) bool) bool {
	value, exists := object[key]
	return exists && valid(value)
}

func snapshotSchemaOptional(object map[string]any, key string, valid func(any) bool) bool {
	value, exists := object[key]
	return !exists || valid(value)
}

func snapshotSchemaID(object map[string]any) bool {
	_, ok := object["id"].(string)
	return ok
}

func snapshotSchemaOptionalStrings(object map[string]any, keys ...string) bool {
	for _, key := range keys {
		if !snapshotSchemaOptional(object, key, func(value any) bool {
			_, ok := value.(string)
			return ok
		}) {
			return false
		}
	}
	return true
}

func snapshotSchemaBoolean(value any) bool {
	_, ok := value.(bool)
	return ok
}

func snapshotSchemaNumberOrNull(value any) bool {
	if value == nil {
		return true
	}
	_, ok := value.(json.Number)
	return ok
}

func snapshotSchemaEnum(allowed ...string) func(any) bool {
	return func(value any) bool {
		text, ok := value.(string)
		if !ok {
			return false
		}
		for _, candidate := range allowed {
			if text == candidate {
				return true
			}
		}
		return false
	}
}

func snapshotSchemaStringList(value any) bool {
	_, ok := snapshotSchemaStrings(value)
	return ok
}

func snapshotSchemaLimitedStringList(value any, maximumItems, maximumLength int) bool {
	items, ok := snapshotSchemaStrings(value)
	if !ok || len(items) > maximumItems {
		return false
	}
	for _, item := range items {
		if snapshotSchemaLength(item.(string)) > maximumLength {
			return false
		}
	}
	return true
}

func snapshotSchemaStrings(value any) ([]any, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	for _, item := range items {
		if _, ok := item.(string); !ok {
			return nil, false
		}
	}
	return items, true
}

func snapshotSchemaStringValues(value any) []string {
	if value == nil {
		return []string{}
	}
	items := value.([]any)
	values := make([]string, len(items))
	for index, item := range items {
		values[index] = item.(string)
	}
	return values
}

func snapshotSchemaOptionalBool(object map[string]any, key string) *bool {
	value, exists := object[key]
	if !exists {
		return nil
	}
	parsed := value.(bool)
	return &parsed
}

func snapshotSchemaStringMap(value any) *map[string]string {
	object := value.(map[string]any)
	result := make(map[string]string, len(object))
	for key, item := range object {
		result[key] = item.(string)
	}
	return &result
}

func snapshotSchemaSkillsOfMap(value any) *map[string][]string {
	object := value.(map[string]any)
	result := make(map[string][]string, len(object))
	for key, item := range object {
		result[key] = snapshotSchemaStringValues(item)
	}
	return &result
}

func snapshotSchemaItems(value any, valid func(map[string]any) bool) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, value := range items {
		item, ok := snapshotSchemaObject(value)
		if !ok || !valid(item) {
			return false
		}
	}
	return true
}
