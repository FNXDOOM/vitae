package store

import (
	"fmt"
	"time"
)

var timestampLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

type timestamp struct {
	Time time.Time
}

func (t *timestamp) Scan(source any) error {
	parsed, err := parseTimestamp(source)
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

type nullTimestamp struct {
	Time  time.Time
	Valid bool
}

func (t *nullTimestamp) Scan(source any) error {
	if source == nil {
		t.Time = time.Time{}
		t.Valid = false
		return nil
	}
	parsed, err := parseTimestamp(source)
	if err != nil {
		return err
	}
	t.Time = parsed
	t.Valid = true
	return nil
}

func (t nullTimestamp) Pointer() *time.Time {
	if !t.Valid {
		return nil
	}
	copy := t.Time
	return &copy
}

func parseTimestamp(source any) (time.Time, error) {
	switch value := source.(type) {
	case time.Time:
		return value, nil
	case string:
		return parseTimestampText(value)
	case []byte:
		return parseTimestampText(string(value))
	case int64:
		// Prisma's SQLite adapter interprets numeric DateTime values as Unix ms.
		return time.UnixMilli(value).UTC(), nil
	case float64:
		return time.UnixMilli(int64(value)).UTC(), nil
	default:
		return time.Time{}, fmt.Errorf("unsupported timestamp type %T", source)
	}
}

func parseTimestampText(value string) (time.Time, error) {
	for _, layout := range timestampLayouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %q", value)
}

// prismaTimestamp matches adapter-better-sqlite3's default ISO-8601 format.
func prismaTimestamp(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}

func timestampArg(dialect Dialect, value time.Time) any {
	if dialect == DialectSQLite {
		return prismaTimestamp(value)
	}
	return value.UTC().Truncate(time.Millisecond)
}

func nullTimestampArg(dialect Dialect, value *time.Time) any {
	if value == nil {
		return nil
	}
	return timestampArg(dialect, *value)
}
