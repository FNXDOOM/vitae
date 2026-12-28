package store

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestPDFArchiveNames(t *testing.T) {
	for input, want := range map[string]string{
		"../..": "No company", "A\\B / C": "A B C", "lpt1.foo": "_lpt1.foo", "ＣＯＮ": "_ＣＯＮ",
		"North\u202eSide. ": "North Side", "你好": "你好",
	} {
		if got := archiveComponent(input, "No company"); got != want {
			t.Fatalf("%q -> %q", input, got)
		}
	}
	value := archiveComponent(strings.Repeat("界", 500), "")
	if !utf8.ValidString(value) || len(value) > 235 {
		t.Fatal("invalid truncated name")
	}
	plan := archivePlan{name: pdfName{pattern: "{role}"}}
	taken := make(map[string]bool)
	day := time.Now()
	plan.path(archiveEntry{company: "West", role: "Role"}, day, taken)
	if got := plan.path(archiveEntry{company: "WEST", role: "role"}, day, taken); got != "WEST/role (2).pdf" {
		t.Fatal(got)
	}
}

func TestPDFArchiveLimit(t *testing.T) {
	var buf archiveBuffer
	if _, err := buf.Write(make([]byte, maxArchiveBytes+1)); err != ErrPDFTooLarge || buf.data.Len() != 0 {
		t.Fatal("oversized write accepted")
	}
}
