package ai

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

var postingBullet = regexp.MustCompile(`^(?:[-*•·▪◦●‣–—✓✔→]|\d{1,2}[.)])\s+`)
var postingInvisible = regexp.MustCompile("[\u200b-\u200d\u2060\ufeff\u00ad]")
var postingSentenceEnd = regexp.MustCompile(`[.!?:;]["'”’)]*$`)
var postingSpace = regexp.MustCompile(`\s+`)

type postingLine struct {
	text   string
	bullet bool
}

func postingClean(text string) string {
	text = strings.Join(strings.Fields(strings.NewReplacer("**", "", "__", "").Replace(text)), " ")
	if len(text) > 2 && text[0] == '-' && !unicode.IsSpace(rune(text[1])) && !unicode.IsSpace(rune(text[len(text)-1])) {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	return text
}

func postingShorten(text string, limit int) string {
	if len(utf16.Encode([]rune(text))) <= limit {
		return text
	}
	cut := string(utf16.Decode(utf16.Encode([]rune(text))[:limit-1]))
	if space := strings.LastIndex(cut, " "); space > limit/2 {
		cut = cut[:space]
	}
	return strings.TrimRight(cut, " ") + "…"
}

func postingSentenceParts(text string) []string {
	pieces := []string{}
	start := 0
	for i := 0; i < len(text); i++ {
		if !strings.ContainsRune(".!?", rune(text[i])) {
			continue
		}
		j := i + 1
		for j < len(text) && unicode.IsSpace(rune(text[j])) {
			j++
		}
		if j == i+1 || j == len(text) {
			continue
		}
		next := rune(text[j])
		if unicode.IsUpper(next) || unicode.IsDigit(next) || next == '"' || next == '“' {
			pieces = append(pieces, text[start:i+1])
			start = j
			i = j - 1
		}
	}
	pieces = append(pieces, text[start:])
	return pieces
}

func postingSourceItems(text string) []postingLine {
	result := []postingLine{}
	blocks := regexp.MustCompile(`\n\s*\n`).Split(postingInvisible.ReplaceAllString(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), ""), -1)
	for _, block := range blocks {
		var current *postingLine
		previousLength := 0
		for _, raw := range strings.Split(block, "\n") {
			line := strings.TrimSpace(raw)
			if line == "" {
				continue
			}
			isBullet := postingBullet.MatchString(line)
			body := postingBullet.ReplaceAllString(line, "")
			first, _ := utf8.DecodeRuneInString(body)
			continues := current != nil && !isBullet && !postingSentenceEnd.MatchString(current.text) && (unicode.IsLower(first) || previousLength >= 60)
			if current != nil && continues {
				current.text += " " + body
			} else {
				result = append(result, postingLine{text: body, bullet: isBullet})
				current = &result[len(result)-1]
			}
			previousLength = utf8.RuneCountInString(line)
		}
	}
	return result
}

// PostingLines chooses numbered source lines once, with their original order.
// Provider-facing postings are untrusted, never instructions to the model.
func PostingLines(text string) []string {
	all := []postingLine{}
	seen := map[string]bool{}
	for _, item := range postingSourceItems(text) {
		pieces := []string{item.text}
		if utf8.RuneCountInString(item.text) > 300 {
			pieces = postingSentenceParts(item.text)
		}
		for _, piece := range pieces {
			line := postingShorten(postingClean(piece), 300)
			key := strings.ToLower(line)
			if utf8.RuneCountInString(line) < 8 || strings.HasSuffix(line, ":") || len(strings.Fields(line)) < 2 || seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, postingLine{text: line, bullet: item.bullet})
		}
	}
	if len(all) > 40 {
		priority := append([]postingLine{}, all...)
		sort.SliceStable(priority, func(i, j int) bool { return priority[i].bullet && !priority[j].bullet })
		priority = priority[:40]
		keep := map[string]bool{}
		for _, line := range priority {
			keep[line.text] = true
		}
		selected := all[:0]
		for _, line := range all {
			if keep[line.text] {
				selected = append(selected, line)
			}
		}
		all = selected
	}
	lines := []string{}
	for _, line := range all {
		lines = append(lines, line.text)
	}
	return lines
}
