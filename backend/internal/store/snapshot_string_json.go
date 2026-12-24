package store

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// snapshotDecodeJSONString decodes a JSON string without losing lone UTF-16
// surrogates. encoding/json into a Go string would replace them with U+FFFD.
func snapshotDecodeJSONString(raw json.RawMessage) ([]uint16, bool) {
	data := bytes.TrimSpace(raw)
	if len(data) < 2 || data[0] != '"' || data[len(data)-1] != '"' || !json.Valid(data) {
		return nil, false
	}
	units := make([]uint16, 0, len(data)-2)
	for index := 1; index < len(data)-1; {
		current := data[index]
		if current == '"' {
			return nil, false
		}
		if current == '\\' {
			index++
			if index >= len(data)-1 {
				return nil, false
			}
			escape := data[index]
			index++
			switch escape {
			case '"', '\\', '/':
				units = append(units, uint16(escape))
			case 'b':
				units = append(units, '\b')
			case 'f':
				units = append(units, '\f')
			case 'n':
				units = append(units, '\n')
			case 'r':
				units = append(units, '\r')
			case 't':
				units = append(units, '\t')
			case 'u':
				if index+4 > len(data)-1 {
					return nil, false
				}
				value, err := strconv.ParseUint(string(data[index:index+4]), 16, 16)
				if err != nil {
					return nil, false
				}
				units = append(units, uint16(value))
				index += 4
			default:
				return nil, false
			}
			continue
		}
		if current < 0x20 {
			return nil, false
		}
		value, size := utf8.DecodeRune(data[index : len(data)-1])
		if value == utf8.RuneError && size == 1 {
			return nil, false
		}
		if value > 0xffff {
			value -= 0x10000
			units = append(
				units,
				uint16(0xd800+(value>>10)),
				uint16(0xdc00+(value&0x3ff)),
			)
		} else {
			units = append(units, uint16(value))
		}
		index += size
	}
	return units, true
}

func snapshotTrimJSONUnits(units []uint16) []uint16 {
	start := 0
	for start < len(units) && snapshotJSONSpace(units[start]) {
		start++
	}
	end := len(units)
	for end > start && snapshotJSONSpace(units[end-1]) {
		end--
	}
	return units[start:end]
}

func snapshotJSONSpace(unit uint16) bool {
	return unit == 0xfeff || unicode.IsSpace(rune(unit))
}

func snapshotTruncateJSONUnits(units []uint16, maximum int) (string, []uint16) {
	if maximum <= 0 {
		return "", units[:0]
	}
	if len(units) <= maximum {
		return snapshotJSONUnitsText(units), units
	}
	truncated := units[:maximum]
	return snapshotJSONUnitsText(truncated), truncated
}

func snapshotJSONUnitsText(units []uint16) string {
	return string(utf16.Decode(units))
}
