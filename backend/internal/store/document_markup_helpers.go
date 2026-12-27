package store

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type printContact struct {
	text, href, address string
}

var printEmail = regexp.MustCompile(`^[^\s@<>()]+@[^\s@<>()]+\.[^\s@<>()]+$`)
var printWebAddress = regexp.MustCompile(`(?i)^(?:https?://)?(?:[\p{L}\p{N}-]+\.)+\p{L}{2,}(?:[/?#]\S*)?$`)

func printWebHref(link string) string {
	value := documentTrim(link)
	if value == "" {
		return ""
	}
	if !regexp.MustCompile(`(?i)^[a-z][a-z\d+.-]*:`).MatchString(value) {
		value = "https://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String()
}

func printContactHref(text string) string {
	value := documentTrim(text)
	if printEmail.MatchString(value) {
		return "mailto:" + value
	}
	if printWebAddress.MatchString(value) {
		return printWebHref(value)
	}
	return ""
}

func printDisplayLink(link string) string {
	value := documentTrim(link)
	lower := strings.ToLower(value)
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(lower, prefix) {
			value = value[len(prefix):]
			break
		}
	}
	if len(value) >= 4 && strings.EqualFold(value[:4], "www.") {
		value = value[4:]
	}
	return strings.TrimSuffix(value, "/")
}

func printPublicationLink(link string) string {
	value := documentTrim(link)
	re := regexp.MustCompile(`(?i)^(?:doi:\s*)?(10\.\d{4,9}/\S+)$`)
	if match := re.FindStringSubmatch(value); match != nil {
		return "https://doi.org/" + match[1]
	}
	return value
}

func printLines(text string) []string {
	var result []string
	for _, line := range strings.Split(text, "\n") {
		if line = documentTrim(line); line != "" {
			result = append(result, line)
		}
	}
	return result
}

type printCitationSpan struct {
	text         string
	bold, italic bool
}

type printCitationToken struct {
	text              string
	count, left       int
	canOpen, canClose bool
	opens, closes     []string
}

func printPunctuation(r rune) bool {
	return unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r)
}
func printOpening(r rune) bool {
	return unicode.IsSpace(r) || unicode.In(r, unicode.Ps, unicode.Pi) || strings.ContainsRune("\"'/", r)
}

func printCitationSpans(source string) []printCitationSpan {
	runes := []rune(source)
	var tokens []printCitationToken
	addText := func(text string) {
		if len(tokens) > 0 && tokens[len(tokens)-1].count == 0 && !tokens[len(tokens)-1].canOpen && !tokens[len(tokens)-1].canClose && tokens[len(tokens)-1].text != "" {
			tokens[len(tokens)-1].text += text
		} else {
			tokens = append(tokens, printCitationToken{text: text})
		}
	}
	for index := 0; index < len(runes); {
		if runes[index] == '\\' && index+1 < len(runes) && runes[index+1] == '*' {
			addText("*")
			index += 2
			continue
		}
		if runes[index] != '*' {
			addText(string(runes[index]))
			index++
			continue
		}
		end := index
		for end < len(runes) && runes[end] == '*' {
			end++
		}
		token := printCitationToken{count: end - index}
		if index == 0 || printOpening(runes[index-1]) {
			token.canOpen = end < len(runes) && !unicode.IsSpace(runes[end])
		}
		if index > 0 && !unicode.IsSpace(runes[index-1]) && (end == len(runes) || printPunctuation(runes[end])) {
			token.canClose = true
		}
		tokens = append(tokens, token)
		index = end
	}
	widths := map[string]int{"bold": 2, "italic": 1}
	open := map[string]int{}
	for index := range tokens {
		token := &tokens[index]
		if token.text != "" {
			continue
		}
		count := token.count
		if token.canClose {
			for _, mark := range []string{"bold", "italic"} {
				_, found := open[mark]
				if found && count >= widths[mark] {
					token.closes = append(token.closes, mark)
					count -= widths[mark]
					delete(open, mark)
				}
			}
		}
		if token.canOpen {
			for _, mark := range []string{"bold", "italic"} {
				if _, found := open[mark]; !found && count >= widths[mark] {
					token.opens = append(token.opens, mark)
					open[mark] = index
					count -= widths[mark]
				}
			}
		}
		token.left = count
	}
	for mark, opener := range open {
		filtered := tokens[opener].opens[:0]
		for _, opened := range tokens[opener].opens {
			if opened != mark {
				filtered = append(filtered, opened)
			} else {
				tokens[opener].left += widths[mark]
			}
		}
		tokens[opener].opens = filtered
	}
	var spans []printCitationSpan
	style := map[string]bool{}
	add := func(text string) {
		if text == "" {
			return
		}
		if len(spans) > 0 && spans[len(spans)-1].bold == style["bold"] && spans[len(spans)-1].italic == style["italic"] {
			spans[len(spans)-1].text += text
		} else {
			spans = append(spans, printCitationSpan{text: text, bold: style["bold"], italic: style["italic"]})
		}
	}
	for _, token := range tokens {
		if token.text != "" {
			add(token.text)
			continue
		}
		for _, mark := range token.closes {
			style[mark] = false
		}
		add(strings.Repeat("*", token.left))
		for _, mark := range token.opens {
			style[mark] = true
		}
	}
	return spans
}

func keepPrintBold(text, profileText string) string {
	if strings.Contains(text, "**") {
		return text
	}
	seen, phrases := map[string]bool{}, []string{}
	for _, span := range printCitationSpans(profileText) {
		phrase := documentTrim(span.text)
		if span.bold && phrase != "" && !strings.Contains(phrase, "\n") && !seen[phrase] {
			seen[phrase] = true
			phrases = append(phrases, phrase)
		}
	}
	sort.SliceStable(phrases, func(i, j int) bool { return len(phrases[i]) > len(phrases[j]) })
	for _, phrase := range phrases {
		var out strings.Builder
		for {
			index := strings.Index(text, phrase)
			if index < 0 {
				out.WriteString(text)
				break
			}
			beforeOK := index == 0
			if !beforeOK {
				before, _ := lastPrintRune(text[:index])
				beforeOK = !unicode.IsLetter(before) && !unicode.IsNumber(before) && before != '*'
			}
			end := index + len(phrase)
			afterOK := end == len(text)
			if !afterOK {
				after, _ := firstPrintRune(text[end:])
				afterOK = !unicode.IsLetter(after) && !unicode.IsNumber(after) && after != '*'
			}
			if beforeOK && afterOK {
				out.WriteString(text[:index])
				out.WriteString("**")
				out.WriteString(phrase)
				out.WriteString("**")
				text = text[end:]
			} else {
				cut := index + len(phrase)
				out.WriteString(text[:cut])
				text = text[cut:]
			}
		}
		text = out.String()
	}
	return text
}

func lastPrintRune(text string) (rune, bool) {
	var last rune
	for _, r := range text {
		last = r
	}
	return last, text != ""
}
func firstPrintRune(text string) (rune, bool) {
	for _, r := range text {
		return r, true
	}
	return 0, false
}
