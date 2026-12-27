package jobsearch

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

var legalForms = setOf("gmbh", "ag", "se", "kg", "kgaa", "ug", "ohg", "ev", "mbh", "co", "cie", "inc", "incorporated", "llc", "llp", "lp", "ltd", "limited", "plc", "corp", "corporation", "company", "bv", "nv", "vof", "sa", "sas", "sarl", "srl", "spa", "sl", "sau", "oy", "oyj", "ab", "as", "asa", "aps", "pty", "pte", "kk", "group", "holding", "holdings")
var levelWords = setOf("intern", "internship", "trainee", "praktikum", "praktikant", "praktikantin", "werkstudent", "werkstudentin", "working", "student", "apprentice", "ausbildung", "junior", "jr", "entry", "graduate", "associate", "einsteiger", "mid", "intermediate", "senior", "sr", "lead", "principal", "staff", "head", "director", "chief", "vp", "manager", "teamleiter", "leiter")
var boards = setOf("linkedin", "indeed", "stepstone", "glassdoor", "monster", "xing", "adzuna", "jooble", "ziprecruiter", "careerjet", "kununu", "welcometothejungle", "arbeitsagentur", "freehire", "simplyhired", "jobware", "dice", "wellfound", "otta", "google", "bing")
var genderTags = regexp.MustCompile(`(?i)\(\s*(?:[mwfdxhn]\s*[/|,]\s*){1,3}[mwfdxhn]\s*\)|\b(?:[mwfdxhn]\s*/\s*){1,3}[mwfdxhn]\b|\(\s*all\s+genders?\s*\)|\(\s*gn\s*\)|\*\s*in\b`)
var cityFirst = regexp.MustCompile(`[,/•|(]| - `)
var tracking = regexp.MustCompile(`(?i)^(utm_.*|trackingid|refid|ref|src|source|from|gh_src|lever-source|trk|trkinfo|sid|campaign|cmp|mc_cid|mc_eid|fbclid|gclid|msclkid|originalsubdomain)$`)

func setOf(items ...string) map[string]bool {
	result := map[string]bool{}
	for _, item := range items {
		result[item] = true
	}
	return result
}
func identity(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// Words follows the portal's NFKD/lower-case comparison for company, city,
// title and text overlap. It never invokes a model or fuzzy employer aliases.
func Words(value string) []string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsMark(r) {
			return -1
		}
		return r
	}, norm.NFKD.String(value))
	value = strings.ReplaceAll(value, "&", " and ")
	parts := strings.FieldsFunc(value, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	words := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Map(func(r rune) rune {
			if unicode.IsMark(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, part)
		if part != "" {
			words = append(words, part)
		}
	}
	return words
}
func joined(value string) string { return strings.Join(Words(value), " ") }
func CompanyKey(name string) string {
	words := Words(name)
	for len(words) > 1 && (legalForms[words[len(words)-1]] || words[len(words)-1] == "and") {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}
func TitleKey(title string) string { return joined(genderTags.ReplaceAllString(title, " ")) }
func CityKey(place string) string {
	parts := cityFirst.Split(place, 2)
	words := []string{}
	for _, word := range Words(parts[0]) {
		digits := true
		for _, r := range word {
			if !unicode.IsDigit(r) {
				digits = false
				break
			}
		}
		if !digits {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}
func IsBoardLink(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	labels := strings.Split(strings.ToLower(parsed.Hostname()), ".")
	for _, label := range labels[:max(0, len(labels)-1)] {
		if boards[label] {
			return true
		}
	}
	return false
}
func LinkKey(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	params := parsed.Query()
	for key := range params {
		if tracking.MatchString(key) {
			params.Del(key)
		}
	}
	query := params.Encode()
	// JavaScript's URLSearchParams encodes a space as '+', not Escape's '%20'.
	query = strings.ReplaceAll(query, "%20", "+")
	return strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.") + strings.TrimRight(parsed.EscapedPath(), "/") + func() string {
		if query != "" {
			return "?" + query
		}
		return ""
	}()
}
func SafeLink(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return ""
	}
	return parsed.String()
}
func ExcludedEmployer(company string, names []string) string {
	words := Words(company)
	for _, name := range names {
		wanted := Words(name)
		if len(wanted) == 0 || len(wanted) > len(words) {
			continue
		}
		for start := 0; start+len(wanted) <= len(words); start++ {
			matches := true
			for i, word := range wanted {
				if words[start+i] != word {
					matches = false
					break
				}
			}
			if matches {
				return name
			}
		}
	}
	return ""
}
func TextOverlap(a, b string) float64 {
	one := trigramSet(truncateUTF16(a, 4000))
	other := trigramSet(truncateUTF16(b, 4000))
	if len(one) == 0 || len(other) == 0 {
		return 0
	}
	shared := 0
	for item := range one {
		if other[item] {
			shared++
		}
	}
	return float64(shared) / float64(min(len(one), len(other)))
}
func truncateUTF16(value string, limit int) string {
	units := utf16.Encode([]rune(value))
	if len(units) <= limit {
		return value
	}
	return string(utf16.Decode(units[:limit]))
}
func trigramSet(text string) map[string]bool {
	words := Words(text)
	result := map[string]bool{}
	for i := 0; i+2 < len(words); i++ {
		result[fmt.Sprintf("%s %s %s", words[i], words[i+1], words[i+2])] = true
	}
	return result
}
func levelSet(title string) []string {
	result := []string{}
	for _, word := range Words(title) {
		if levelWords[word] {
			result = append(result, word)
		}
	}
	sort.Strings(result)
	return result
}
func sameStrings(a, b []string) bool { return strings.Join(a, " ") == strings.Join(b, " ") }
func titleWithin(a, b string) bool {
	smaller, larger := a, b
	if len(Words(smaller)) > len(Words(larger)) {
		smaller, larger = larger, smaller
	}
	words := Words(smaller)
	if len(words) == 0 {
		return false
	}
	other := setOf(Words(larger)...)
	for _, word := range words {
		if !other[word] {
			return false
		}
	}
	return true
}

// SameJob is the four-layer conservative source merge. No cross-company,
// cross-city or cross-level match may hide a posting as a duplicate.
func SameJob(a, b FoundPosting) int {
	oneLink, otherLink := LinkKey(a.URL), LinkKey(b.URL)
	oneCompany, otherCompany := CompanyKey(a.Company), CompanyKey(b.Company)
	if oneCompany == "" || oneCompany != otherCompany {
		return 0
	}
	oneCity, otherCity := CityKey(a.Place), CityKey(b.Place)
	if oneCity != "" && otherCity != "" && oneCity != otherCity {
		return 0
	}
	if !sameStrings(levelSet(a.Title), levelSet(b.Title)) {
		return 0
	}
	if oneLink != "" && oneLink == otherLink && titleWithin(TitleKey(a.Title), TitleKey(b.Title)) {
		return 2
	}
	sameCity := oneCity != "" && oneCity == otherCity || oneCity == "" && otherCity == "" && identityBool(a.Remote) && identityBool(b.Remote)
	oneTitle, otherTitle := TitleKey(a.Title), TitleKey(b.Title)
	if oneTitle != "" && oneTitle == otherTitle && sameCity {
		return 3
	}
	if sameCity && titleWithin(oneTitle, otherTitle) && utf16Length(a.Description) >= 200 && utf16Length(b.Description) >= 200 && TextOverlap(a.Description, b.Description) >= 0.8 {
		return 4
	}
	return 0
}
func identityBool(value *bool) bool { return value != nil && *value }
