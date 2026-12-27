//go:build integration

package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestPDFFileNameParity(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_NEXT_FULLSTACK") != "1" {
		t.Skip("requires the original file name module")
	}
	cmd := exec.CommandContext(t.Context(), "node", "--import", "tsx", "--input-type=module", "-e", `
		import * as lib from './src/lib/file-name.ts';
		const {resolveFileName,contentDisposition}=lib.default??lib;
		const cases=[];
		for (const name of ['','Zoë – آیین', '東京 😀', 'CON', 'a'.repeat(79)+' '+'a'.repeat(80),'😀'.repeat(45)+' '+'b'.repeat(110),"Ångström's (work)!",'../<A>:\n"']) {
			for (const pattern of ['{name} – {company} – {doc}', '{first} {role} {date}', '{name}', '...{company}_{name}, {role} – {team}', '{company} – {name}...']) {
				for (const doc of ['RESUME','COVER_LETTER']) {
					const company=doc==='RESUME'?'':'Téam / 東京', role=doc==='RESUME'?'Dev':'';
					const file=resolveFileName(pattern,{name,company,role,doc,date:new Date(2026,8,27)});
					cases.push({name,company,role,pattern,doc,file,header:contentDisposition(file)});
				}
			}
		}
		console.log(JSON.stringify(cases))`)
	cmd.Dir = filepath.Join("..", "..", "..")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Company, Role, Pattern, File, Header string
		Doc                                        domain.DocumentKind
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) != 80 {
		t.Fatalf("name fixtures: %d (%v)", len(cases), err)
	}
	for _, tc := range cases {
		n := pdfName{name: tc.Name, company: tc.Company, role: tc.Role, pattern: tc.Pattern}
		file := n.resolve(tc.Doc, time.Date(2026, 9, 27, 0, 0, 0, 0, time.UTC))
		if file != tc.File || pdfDisposition(file) != tc.Header || strings.ContainsAny(file, "\r\n") {
			t.Errorf("%s %q: got %q, want %q", tc.Doc, tc.Pattern, pdfDisposition(file), tc.Header)
		}
	}
}
