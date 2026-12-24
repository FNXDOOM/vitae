package store

import (
	"testing"
	"time"
)

func TestParseTimestamp(t *testing.T) {
	t.Parallel()
	want := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		source any
	}{
		{name: "Prisma ISO", source: "2026-12-19T12:00:00.000+00:00"},
		{name: "SQLite current timestamp", source: "2026-12-19 12:00:00"},
		{name: "SQLite timezone", source: "2026-12-19 12:00:00+00:00"},
		{name: "Unix milliseconds", source: want.UnixMilli()},
		{name: "time value", source: want},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseTimestamp(test.source)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(want) {
				t.Errorf("parseTimestamp() = %s, want %s", got, want)
			}
		})
	}
}

func TestParseTimestampRejectsInvalidValue(t *testing.T) {
	t.Parallel()
	if _, err := parseTimestamp("not-a-time"); err == nil {
		t.Error("invalid timestamp accepted")
	}
}

func TestPrismaTimestamp(t *testing.T) {
	t.Parallel()
	value := time.Date(2026, 12, 19, 12, 0, 0, 123456789, time.UTC)
	if got := prismaTimestamp(value); got != "2026-12-19T12:00:00.123+00:00" {
		t.Errorf("prismaTimestamp() = %q", got)
	}
}
