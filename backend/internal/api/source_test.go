package api

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceLicenseValidation(t *testing.T) {
	for _, tc := range []struct{ name, license string }{
		{"missing", ""}, {"oversize", strings.Repeat("a", 1<<20+1)}, {"invalid", "\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "source.zip")
			out, err := os.Create(file)
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			w := zip.NewWriter(out)
			for name, text := range map[string]string{"vitae/NOTICE.md": "notice", "vitae/LICENSE": tc.license} {
				if text == "" {
					continue
				}
				f, err := w.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.Write([]byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := readSourceLicense(file); err == nil {
				t.Fatal("invalid archive accepted")
			}
		})
	}
}
