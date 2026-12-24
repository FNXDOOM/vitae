package domain_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestUnitRegenerationJobIdentity(t *testing.T) {
	t.Parallel()
	if domain.UnitRegenerationJobType != "regenerate-unit" {
		t.Fatalf("job type = %q", domain.UnitRegenerationJobType)
	}
	if got := domain.UnitRegenerationJobKey("app-1"); got != "units:app-1" {
		t.Fatalf("job key = %q", got)
	}
}

func TestMobileOperationHashKnownAnswers(t *testing.T) {
	t.Parallel()
	// Payloads are independent JavaScript JSON.stringify results. Digests are
	// checked below directly from those bytes, never through MobileOperationHash.
	tests := []struct {
		name    string
		input   domain.MobileOperation
		payload string
		want    string
	}{
		{
			name: "fixed order and no trailing newline",
			input: domain.MobileOperation{
				ProfileID:                "profile-1",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123Z",
			},
			payload: `{"profile":"profile-1","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`,
			want:    "deea0e6a740c4f4c6d8e202805f75c5ea542d25b31d066cb694d57b160bfcece",
		},
		{
			name: "HTML characters remain literal",
			input: domain.MobileOperation{
				ProfileID:                "<profile>&",
				ApplicationID:            "app<1>&",
				Kind:                     domain.DocumentKindCoverLetter,
				UnitID:                   "unit?<>&",
				ExpectedDocumentRevision: "2026-12-20T11:15:30.123+01:00",
			},
			payload: `{"profile":"<profile>&","application":"app<1>&","kind":"COVER_LETTER","unit":"unit?<>&","expectedDocumentRevision":"2026-12-20T11:15:30.123+01:00"}`,
			want:    "2768dfbd7ebd218b4e1671332f24c4b482274bb21ca18394d67b678a14e6c5c4",
		},
		{
			name: "original offset and fractional revision is hashed",
			input: domain.MobileOperation{
				ProfileID:                "profile-1",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T11:15:30.123456789+01:00",
			},
			payload: `{"profile":"profile-1","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T11:15:30.123456789+01:00"}`,
			want:    "35b55815fc964bf7c1db9d171a1578ae8b3a1121d85157aaaecab0b2a9bbd5ba",
		},
		{
			name: "normalized revision is a different known answer",
			input: domain.MobileOperation{
				ProfileID:                "profile-1",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123456789Z",
			},
			payload: `{"profile":"profile-1","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123456789Z"}`,
			want:    "fa49ac7576668ae0a1ac6057a4ce698292127d7b9e4ae1618b8f3853140cd86a",
		},
		{
			name: "U+2028 matches JavaScript JSON.stringify",
			input: domain.MobileOperation{
				ProfileID:                "profile\u2028",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123Z",
			},
			payload: `{"profile":"profile` + "\u2028" + `","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`,
			want:    "d969f5cf93297c57d4434866485a94ab8d9ca9a6d2845fa2614025313da0187e",
		},
		{
			name: "U+2029 matches JavaScript JSON.stringify",
			input: domain.MobileOperation{
				ProfileID:                "profile\u2029",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123Z",
			},
			payload: `{"profile":"profile` + "\u2029" + `","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`,
			want:    "a65f1f6073297c0641dc96b5168ac00a5df5bd79e699b950ffbdebf7a4a927f9",
		},
		{
			name: "escaped quotes and backslashes match JavaScript",
			input: domain.MobileOperation{
				ProfileID:                "quote\"\\" + "\u2028" + "literal\\u2029" + "\u2029",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123Z",
			},
			payload: `{"profile":"quote\"\\` + "\u2028" + `literal\\u2029` + "\u2029" + `","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`,
			want:    "17a2e7cafb2ed5c89848ae65bd7551f1932018cd4332a56737c3a73d9aedb4f0",
		},
		{
			name: "literal Unicode escape text is not rewritten",
			input: domain.MobileOperation{
				ProfileID:                "profile\\u2028",
				ApplicationID:            "app-sent",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-20T10:15:30.123Z",
			},
			payload: `{"profile":"profile\\u2028","application":"app-sent","kind":"RESUME","unit":"summary","expectedDocumentRevision":"2026-12-20T10:15:30.123Z"}`,
			want:    "397d12a67da75bd83eae1c2426ecc9d0256176492b8b091b3ac89a0f548ce1f3",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Compute the known answer independently from the implementation.
			digest := sha256.Sum256([]byte(test.payload))
			if independent := hex.EncodeToString(digest[:]); independent != test.want {
				t.Fatalf("independent test vector = %s, want %s", independent, test.want)
			}
			got, err := domain.MobileOperationHash(test.input)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Errorf("MobileOperationHash() = %s, want %s", got, test.want)
			}
		})
	}
}

func TestParseDocumentRevision(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name  string
		value string
		want  time.Time
	}{
		{
			name:  "Zulu with seconds",
			value: "2026-12-20T10:15:30Z",
			want:  time.Date(2026, 12, 20, 10, 15, 30, 0, time.UTC),
		},
		{
			name:  "numeric offset and fractional seconds",
			value: "2026-12-20T11:15:30.123+01:00",
			want:  time.Date(2026, 12, 20, 10, 15, 30, 123000000, time.UTC),
		},
		{
			name:  "fraction is truncated to nanoseconds",
			value: "2026-12-20T10:15:30.123456789123Z",
			want:  time.Date(2026, 12, 20, 10, 15, 30, 123456789, time.UTC),
		},
		{
			name:  "leap day and negative offset",
			value: "2024-02-29T23:59:59-05:30",
			want:  time.Date(2024, 3, 1, 5, 29, 59, 0, time.UTC),
		},
		{
			name:  "maximum numeric offset",
			value: "2026-12-20T10:15:30+23:59",
			want:  time.Date(2026, 12, 19, 10, 16, 30, 0, time.UTC),
		},
	}
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			got, err := domain.ParseDocumentRevision(test.value)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(test.want) || got.Location() != time.UTC {
				t.Errorf("ParseDocumentRevision(%q) = %s (%s), want %s UTC", test.value, got, got.Location(), test.want)
			}
		})
	}

	invalid := []string{
		"",
		"2026-12-20",
		"2026-12-20T10:15Z",
		"2026-12-20T10:15:30",
		"2026-12-20 10:15:30Z",
		"2026-12-20t10:15:30z",
		"2026-12-20T10:15:30+0100",
		"2026-12-20T10:15:30+01",
		"2026-12-20T10:15:30,123Z",
		"2026-12-20T10:15:30.Z",
		"2026-00-01T10:15:30Z",
		"2026-13-01T10:15:30Z",
		"2026-01-00T10:15:30Z",
		"2026-01-32T10:15:30Z",
		"2026-02-29T10:15:30Z",
		"2026-04-31T10:15:30Z",
		"2026-12-20T24:00:00Z",
		"2026-12-20T10:60:00Z",
		"2026-12-20T10:15:60Z",
		"2026-12-20T10:15:30+24:00",
		"2026-12-20T10:15:30+01:60",
		" 2026-12-20T10:15:30Z",
		"2026-12-20T10:15:30Z\n",
	}
	for _, value := range invalid {
		t.Run("invalid_"+value, func(t *testing.T) {
			if _, err := domain.ParseDocumentRevision(value); err == nil {
				t.Errorf("ParseDocumentRevision(%q) accepted an invalid revision", value)
			}
		})
	}
}
