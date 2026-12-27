package ai

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type factSources struct {
	text    string
	words   map[string]bool
	numbers map[float64]bool
}

var numberWordValues = map[string]float64{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7,
	"eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13,
	"fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18,
	"nineteen": 19, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "hundred": 100,
}

var notNames = map[string]bool{"i": true, "i'm": true, "i’m": true, "i've": true, "i’ve": true, "i'd": true, "i’d": true, "i'll": true, "i’ll": true, "ok": true}
var notClaims = func() map[string]bool {
	values := make(map[string]bool)
	for _, word := range []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december", "jan", "feb", "mar", "apr", "jun", "jul", "aug", "sep", "sept", "oct", "nov", "dec", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
		values[word] = true
	}
	return values
}()

var (
	wordPattern       = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}&'’.+#-]*`)
	asciiNumberWord   = regexp.MustCompile(`(?i)\b[a-z]+\b`)
	capitalPattern    = regexp.MustCompile(`[\p{Lu}][\p{L}\p{N}&'’+#-]*`)
	upperPattern      = regexp.MustCompile(`[\p{Lu}]`)
	credentialPattern = regexp.MustCompile(`(?i)\b(certified|certification|certificate|licensed|license|accredited|chartered)\b`)
	numberPattern     = regexp.MustCompile(`([0-9]{1,3}([,. \x{00A0}\x{202F}][0-9]{3})+|[0-9]+([.,][0-9]+)?)\s*([kKmM])?%?`)
	thousandsPattern  = regexp.MustCompile(`^[0-9]{1,3}([,. \x{00A0}\x{202F}][0-9]{3})+$`)
	digitPattern      = regexp.MustCompile(`[^0-9]`)
)

type factNumber struct {
	raw   string
	value float64
}

func trimEnd(word, marks string) string {
	for word != "" {
		last := word[len(word)-1]
		if !strings.ContainsRune(marks, rune(last)) {
			break
		}
		word = word[:len(word)-1]
	}
	return word
}

func numbersIn(text string) []factNumber {
	found := []factNumber{}
	for _, matches := range numberPattern.FindAllStringSubmatchIndex(text, -1) {
		before, after := rune(0), rune(0)
		if matches[0] > 0 {
			before, _ = lastRune(text[:matches[0]])
		}
		if matches[1] < len(text) {
			after, _ = firstRune(text[matches[1]:])
		}
		if unicode.IsLetter(before) || unicode.IsDigit(before) || unicode.IsLetter(after) || unicode.IsDigit(after) {
			continue
		}
		digits, suffix := text[matches[2]:matches[3]], ""
		if matches[8] >= 0 {
			suffix = text[matches[8]:matches[9]]
		}
		var value float64
		if thousandsPattern.MatchString(digits) {
			value, _ = strconv.ParseFloat(digitPattern.ReplaceAllString(digits, ""), 64)
		} else {
			value, _ = strconv.ParseFloat(strings.ReplaceAll(digits, ",", "."), 64)
		}
		switch strings.ToLower(suffix) {
		case "k":
			value *= 1000
		case "m":
			value *= 1000000
		}
		found = append(found, factNumber{raw: trim(text[matches[0]:matches[1]]), value: value})
	}
	for _, word := range asciiNumberWord.FindAllString(text, -1) {
		if value, ok := numberWordValues[strings.ToLower(word)]; ok {
			found = append(found, factNumber{raw: word, value: value})
		}
	}
	return found
}

func firstRune(text string) (rune, int) {
	for _, r := range text {
		return r, len(string(r))
	}
	return 0, 0
}
func lastRune(text string) (rune, int) {
	var last rune
	for _, r := range text {
		last = r
	}
	return last, len(string(last))
}

func factsForParts(parts []string) factSources {
	text := strings.ToLower(strings.Join(parts, "\n"))
	words := map[string]bool{}
	for _, word := range wordPattern.FindAllString(text, -1) {
		words[trimEnd(word, ".'’")] = true
	}
	numbers := map[float64]bool{}
	for _, number := range numbersIn(text) {
		numbers[number.value] = true
	}
	return factSources{text: text, words: words, numbers: numbers}
}

func guardSources(profile *Profile, extracted *Extracted, posting string, facts []string, today time.Time) factSources {
	parts := []string{profile.Basics.Name, profile.Basics.Headline, profile.Basics.City, profile.Basics.Country, profile.Basics.Summary}
	for _, skill := range profile.Skills {
		parts = append(parts, skill.Name)
	}
	for _, language := range profile.Languages {
		parts = append(parts, language.Name+" "+levelName(language.Level))
	}
	for _, entry := range profile.Experience {
		parts = append(parts, entry.Role, entry.Company, entry.Location, entry.Descriptor, dateRange(entry.DateSpan), store.PlainCitation(entry.Bullets))
	}
	for _, entry := range profile.Projects {
		parts = append(parts, entry.Name, entry.Link, dateRange(entry.DateSpan), store.PlainCitation(entry.Bullets))
	}
	for _, entry := range profile.Education {
		parts = append(parts, entry.Degree, entry.School, dateRange(entry.DateSpan), entry.Notes)
	}
	for _, entry := range profile.Certifications {
		parts = append(parts, entry.Name, entry.Issuer, datePart(entry.Year, entry.Month), datePart(entry.ExpiryYear, entry.ExpiryMonth))
	}
	for _, entry := range profile.Publications {
		parts = append(parts, store.PlainCitation(entry.Citation))
	}
	for _, section := range profile.CustomSections {
		parts = append(parts, section.Title)
		for _, entry := range section.Items {
			parts = append(parts, store.PlainCitation(entry.Title), entry.Subtitle, dateRange(entry.DateSpan), entry.Details)
		}
	}
	for _, reference := range profile.References {
		parts = append(parts, reference.Name, reference.Relation, reference.Company)
	}
	for _, fact := range profile.Facts {
		parts = append(parts, fact.Text)
	}
	parts = append(parts, nullableJoin(extracted), posting, strconv.Itoa(experienceMonths(profile, today)/12))
	return factsForParts(append(parts, facts...))
}

func nullableJoin(extracted *Extracted) string {
	values := []*string{extracted.Title, extracted.Company, extracted.Role, extracted.Location, extracted.Mode, extracted.Salary}
	parts := []string{}
	for _, value := range values {
		if value != nil && *value != "" {
			parts = append(parts, *value)
		}
	}
	return strings.Join(parts, " ")
}

func experienceMonths(profile *Profile, today time.Time) int {
	end := today.Year()*12 + int(today.Month()) - 1
	months := map[int]bool{}
	experience := []DateSpan{}
	for _, entry := range profile.Experience {
		if !entry.Volunteering {
			experience = append(experience, entry.DateSpan)
		}
	}
	for _, section := range profile.CustomSections {
		if section.CountsAs != "WORK_EXPERIENCE" || section.Format != "ENTRIES" {
			continue
		}
		for _, entry := range section.Items {
			experience = append(experience, entry.DateSpan)
		}
	}
	for _, entry := range experience {
		if entry.StartYear == nil {
			continue
		}
		start := int(*entry.StartYear)*12 + intMonth(entry.StartMonth, 1) - 1
		finish := start
		if entry.Current {
			finish = end
		} else if entry.EndYear != nil {
			finish = int(*entry.EndYear)*12 + intMonth(entry.EndMonth, 12) - 1
		}
		for month := start; month <= finish && month <= end; month++ {
			months[month] = true
		}
	}
	return len(months)
}

func intMonth(month *float64, fallback int) int {
	if month == nil {
		return fallback
	}
	return int(*month)
}

func sentenceStarts(text string) map[int]bool {
	starts := map[int]bool{0: true}
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	punctuation := func(r rune) bool { return r == '.' || r == '!' || r == '?' || r == ':' || r == ';' }
	inWhitespace := func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }
	for index := 0; index < len(text); {
		r, size := firstRune(text[index:])
		if !punctuation(r) && r != '\n' {
			index += size
			continue
		}
		index += size
		if len(text) > index {
			next, nextSize := firstRune(text[index:])
			if r != '\n' && (next == '"' || next == '”' || next == '’' || next == ')') {
				index += nextSize
			}
		}
		for index < len(text) {
			next, nextSize := firstRune(text[index:])
			if !inWhitespace(next) {
				break
			}
			index += nextSize
		}
		if index < len(text) && strings.ContainsRune("-*•·", rune(text[index])) {
			index++
			for index < len(text) {
				next, nextSize := firstRune(text[index:])
				if !inWhitespace(next) {
					break
				}
				index += nextSize
			}
		}
		if index < len(text) {
			starts[index] = true
		}
	}
	return starts
}

func unverifiedFacts(text string, sources factSources) []string {
	flags := []string{}
	flag := func(value string) {
		for _, existing := range flags {
			if existing == value {
				return
			}
		}
		flags = append(flags, value)
	}
	starts := sentenceStarts(text)
	for _, match := range capitalPattern.FindAllStringIndex(text, -1) {
		word := trimEnd(strings.TrimSuffix(text[match[0]:match[1]], "'s"), "-'’")
		lower := strings.ToLower(word)
		acronym := len(upperPattern.FindAllString(word, -1)) >= 2
		if starts[match[0]] && !acronym || notNames[lower] || notClaims[lower] || sources.words[lower] || strings.Contains(sources.text, lower) {
			continue
		}
		flag(word)
	}
	for _, number := range numbersIn(text) {
		if sources.numbers[number.value] {
			continue
		}
		if asciiNumberWord.MatchString(number.raw) && number.value <= 2 {
			continue
		}
		flag(number.raw)
	}
	for _, match := range credentialPattern.FindAllStringSubmatch(text, -1) {
		value := match[1]
		if len(value) >= 7 {
			value = value[:7]
		}
		if !strings.Contains(sources.text, strings.ToLower(value)) {
			flag(match[1])
		}
	}
	return flags
}

func guardUnits(units []domain.DocumentUnit, sources factSources) []domain.DocumentUnit {
	result := make([]domain.DocumentUnit, len(units))
	for index, entry := range units {
		unit := entry
		unit.Unverified = nil
		if entry.ID != "skills" && entry.ID != "languages" && entry.ID != "sign-off" {
			if facts := unverifiedFacts(entry.Text, sources); len(facts) > 0 {
				unit.Unverified = &facts
			}
		}
		result[index] = unit
	}
	return result
}
