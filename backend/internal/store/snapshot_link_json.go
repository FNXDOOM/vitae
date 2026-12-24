package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf16"
)

// snapshotUTF16String preserves lone surrogates that encoding/json would
// otherwise replace when given a Go string.
type snapshotUTF16String []uint16

func (units snapshotUTF16String) MarshalJSON() ([]byte, error) {
	var output bytes.Buffer
	output.WriteByte('"')
	for index := 0; index < len(units); index++ {
		unit := units[index]
		hasNext := index+1 < len(units)
		paired := hasNext && snapshotLowSurrogate(units[index+1])
		if snapshotHighSurrogate(unit) && paired {
			decoded := utf16.DecodeRune(rune(unit), rune(units[index+1]))
			if err := writeSnapshotRune(&output, decoded); err != nil {
				return nil, err
			}
			index++
			continue
		}
		if snapshotHighSurrogate(unit) || snapshotLowSurrogate(unit) {
			output.WriteString(fmt.Sprintf(`\u%04x`, unit))
			continue
		}
		if err := writeSnapshotRune(&output, rune(unit)); err != nil {
			return nil, err
		}
	}
	output.WriteByte('"')
	return output.Bytes(), nil
}

func writeSnapshotRune(output *bytes.Buffer, value rune) error {
	encoded, err := json.Marshal(string(value))
	if err != nil {
		return err
	}
	output.Write(encoded[1 : len(encoded)-1])
	return nil
}

func snapshotHighSurrogate(unit uint16) bool {
	return unit >= 0xd800 && unit <= 0xdbff
}

func snapshotLowSurrogate(unit uint16) bool {
	return unit >= 0xdc00 && unit <= 0xdfff
}

func (link snapshotLink) MarshalJSON() ([]byte, error) {
	label := any(link.Label)
	if link.labelUnits != nil {
		label = snapshotUTF16String(link.labelUnits)
	}
	url := any(link.URL)
	if link.urlUnits != nil {
		url = snapshotUTF16String(link.urlUnits)
	}
	return json.Marshal(struct {
		Label any `json:"label"`
		URL   any `json:"url"`
	}{
		Label: label,
		URL:   url,
	})
}

func (link *snapshotLink) UnmarshalJSON(data []byte) error {
	*link = snapshotLink{}
	trimmed := bytes.TrimSpace(data)
	if !json.Valid(trimmed) {
		return fmt.Errorf("invalid snapshot link JSON")
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		link.skip = true
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return err
	}
	urlUnits, ok := snapshotDecodeJSONString(fields["url"])
	if !ok {
		link.skip = true
		return nil
	}
	urlUnits = snapshotTrimJSONUnits(urlUnits)
	if len(urlUnits) == 0 {
		link.skip = true
		return nil
	}
	var labelUnits []uint16
	if raw, exists := fields["label"]; exists {
		if decoded, ok := snapshotDecodeJSONString(raw); ok {
			labelUnits = snapshotTrimJSONUnits(decoded)
		}
	}
	if len(labelUnits) == 0 {
		labelUnits = utf16.Encode([]rune(snapshotLinkLabel(snapshotJSONUnitsText(urlUnits))))
	}
	labelText, labelUnits := snapshotTruncateJSONUnits(labelUnits, 40)
	urlText, urlUnits := snapshotTruncateJSONUnits(urlUnits, 500)
	*link = snapshotLink{
		Label:      labelText,
		URL:        urlText,
		labelUnits: labelUnits,
		urlUnits:   urlUnits,
	}
	return nil
}

func snapshotLinksFromJSON(fields map[string]json.RawMessage) []snapshotLink {
	if raw, exists := fields["links"]; exists && !snapshotRawNull(raw) {
		var text string
		if err := json.Unmarshal(raw, &text); err == nil {
			if snapshotJSONArray(json.RawMessage(text)) {
				var links []snapshotLink
				if err := json.Unmarshal([]byte(text), &links); err == nil {
					return normalizeSnapshotLinks(links)
				}
			}
		} else if snapshotJSONArray(raw) {
			var links []snapshotLink
			if err := json.Unmarshal(raw, &links); err == nil {
				return normalizeSnapshotLinks(links)
			}
		}
	}
	links := make([]snapshotLink, 0, 2)
	for _, entry := range []struct {
		key   string
		label string
	}{{"website", "Website"}, {"linkedin", "LinkedIn"}} {
		units, ok := snapshotDecodeJSONString(fields[entry.key])
		if !ok {
			continue
		}
		units = snapshotTrimJSONUnits(units)
		if len(units) == 0 {
			continue
		}
		links = append(links, snapshotLink{
			Label:    entry.label,
			URL:      snapshotJSONUnitsText(units),
			urlUnits: units,
		})
	}
	return links
}

func normalizeSnapshotLinks(links []snapshotLink) []snapshotLink {
	normalized := make([]snapshotLink, 0, len(links))
	for _, link := range links {
		if link.skip {
			continue
		}
		normalized = append(normalized, link)
		if len(normalized) == 8 {
			break
		}
	}
	return normalized
}

func snapshotJSONArray(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '['
}

func snapshotRawNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
