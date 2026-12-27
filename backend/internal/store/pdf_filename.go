package store

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"golang.org/x/text/unicode/norm"
)

const defaultPDFPattern = "{name} – {company} – {doc}"

var (
	pdfToken    = regexp.MustCompile(`\{[a-z]+\}`)
	pdfReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

type pdfName struct {
	pattern, name, company, role string
}

func pdfSeparator(r rune) bool {
	return documentSpace(r) || strings.ContainsRune("-–—_·,.", r)
}

func (n pdfName) resolve(kind domain.DocumentKind, date time.Time) string {
	label := "Resume"
	if kind == domain.DocumentKindCoverLetter {
		label = "Cover letter"
	}
	name := documentTrim(n.name)
	first := name
	if i := strings.IndexFunc(name, documentSpace); i >= 0 {
		first = name[:i]
	}
	values := map[string]string{
		"{name}": name, "{first}": first, "{company}": documentTrim(n.company),
		"{role}": documentTrim(n.role), "{date}": date.Format(time.DateOnly), "{doc}": label,
	}
	// Keep literal separators distinct from values; never interpret a token
	// inside a person's name. Missing values consume one adjacent separator.
	var parts []string
	from := 0
	for _, span := range pdfToken.FindAllStringIndex(n.pattern, -1) {
		parts = append(parts, n.pattern[from:span[0]], n.pattern[span[0]:span[1]])
		from = span[1]
	}
	parts = append(parts, n.pattern[from:])
	for i := 1; i < len(parts); i += 2 {
		value, ok := values[parts[i]]
		if !ok {
			continue
		}
		parts[i] = value
		if value != "" {
			continue
		}
		for _, j := range []int{i + 1, i - 1} {
			if parts[j] != "" && strings.TrimFunc(parts[j], pdfSeparator) == "" {
				parts[j] = ""
				break
			}
		}
	}
	base := pdfBase(parts)
	if base == "" {
		base = "untitled"
	}
	if pdfReserved.MatchString(base) {
		base += "_"
	}
	return base + ".pdf"
}

// Keep only the first 120 code points. A long trailing separator run does
// not count as overflow unless another word actually follows.
func pdfBase(parts []string) string {
	const limit = 120
	var prefix []rune
	space := false
	for _, part := range parts {
		for _, r := range part {
			if r < 32 || r == 127 || documentSpace(r) || strings.ContainsRune(`\/:*?"<>|`, r) {
				space = len(prefix) > 0
				continue
			}
			if len(prefix) == 0 && pdfSeparator(r) {
				continue
			}
			if space && len(prefix) < limit {
				prefix = append(prefix, ' ')
			}
			space = false
			if len(prefix) < limit {
				prefix = append(prefix, r)
			} else if !pdfSeparator(r) {
				// The legacy word-boundary comparison counts UTF-16 units.
				cut := string(prefix)
				if i := strings.LastIndexByte(cut, ' '); i >= 0 && len(utf16.Encode([]rune(cut[:i])))*2 > len(utf16.Encode(prefix)) {
					cut = cut[:i]
				}
				return strings.TrimFunc(cut, pdfSeparator)
			}
		}
	}
	return strings.TrimFunc(string(prefix), pdfSeparator)
}

func pdfDisposition(filename string) string {
	var ascii, encoded strings.Builder
	for _, r := range norm.NFKD.String(filename) {
		switch {
		case unicode.IsMark(r):
			continue
		case r == '–' || r == '—':
			ascii.WriteByte('-')
		case r > 0xffff:
			ascii.WriteString("__")
		case r < 32 || r > 126 || r == '"' || r == '\\':
			ascii.WriteByte('_')
		default:
			ascii.WriteByte(byte(r))
		}
	}
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(filename); i++ {
		b := filename[i]
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("!~-._", rune(b)) {
			encoded.WriteByte(b)
		} else {
			encoded.WriteByte('%')
			encoded.WriteByte(hex[b>>4])
			encoded.WriteByte(hex[b&15])
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + encoded.String()
}
