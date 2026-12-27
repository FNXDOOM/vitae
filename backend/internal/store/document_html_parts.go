package store

import (
	_ "embed"
	"fmt"
	"html/template"
	"regexp"
	"strings"
)

//go:embed document_print.css
var standalonePrintCSS string

func printEscape(text string) string { return template.HTMLEscapeString(text) }

func printClass(names ...string) string {
	var classes []string
	for _, name := range names {
		if name != "" {
			classes = append(classes, name)
		}
	}
	return strings.Join(classes, " ")
}

func printCitationHTML(text string) string {
	var out strings.Builder
	for _, span := range printCitationSpans(documentTrim(text)) {
		content := printEscape(span.text)
		if span.italic {
			content = "<em>" + content + "</em>"
		}
		if span.bold {
			content = "<strong>" + content + "</strong>"
		}
		out.WriteString(content)
	}
	return out.String()
}

func printContactHTML(item printContact) string {
	text := item.text
	direction := ` dir="ltr"`
	if rightToLeftPrint(text) {
		direction = ""
	}
	body := "<bdi" + direction + ">" + printEscape(text) + "</bdi>"
	if item.href != "" {
		return `<a href="` + printEscape(item.href) + `" target="_blank" rel="noreferrer" class="contactLink">` + body + `</a>`
	}
	return body
}

func printDocumentLink(link, href string) string {
	body := link
	direction := ` dir="ltr"`
	if rightToLeftPrint(body) {
		direction = ""
	}
	text := "<bdi" + direction + ">" + printEscape(body) + "</bdi>"
	className := "link"
	if href != "" {
		return `<a href="` + printEscape(href) + `" target="_blank" rel="noreferrer" class="` + className + `">` + text + `</a>`
	}
	return `<span class="` + className + `">` + text + `</span>`
}

func printUnit(id, className string, content func(*strings.Builder)) string {
	var out strings.Builder
	out.WriteString(`<div`)
	if className != "" {
		fmt.Fprintf(&out, ` class="%s"`, className)
	}
	fmt.Fprintf(&out, ` data-unit="%s">`, printEscape(id))
	content(&out)
	out.WriteString(`</div>`)
	return out.String()
}

func printSection(title string, content func(*strings.Builder)) string {
	var out strings.Builder
	out.WriteString(`<section class="section"><h2 class="sectionTitle">` + printEscape(title) + `</h2>`)
	content(&out)
	out.WriteString(`</section>`)
	return out.String()
}

func printEntryHead(title, at, dates string, atHTML bool, timeline bool) string {
	dateText := dates
	if timeline {
		parts := strings.Split(dates, " – ")
		for index := range parts {
			parts[index] = strings.ReplaceAll(parts[index], " ", " ")
		}
		dateText = strings.Join(parts, " – ")
	}
	dateSpan := ""
	if dates != "" {
		dateSpan = `<span class="dates">` + printEscape(dateText) + `</span>`
	}
	var out strings.Builder
	out.WriteString(`<div class="entryHead">`)
	if timeline {
		out.WriteString(dateSpan)
	}
	out.WriteString(`<p><span class="entryTitle">` + printEscape(title) + `</span>`)
	if at != "" {
		if title != "" {
			out.WriteString(`, `)
		}
		if atHTML {
			out.WriteString(at)
		} else {
			out.WriteString(printEscape(at))
		}
	}
	out.WriteString(`</p>`)
	if !timeline {
		out.WriteString(dateSpan)
	}
	out.WriteString(`</div>`)
	return out.String()
}

func printBullets(bullets []string, citations bool) string {
	if len(bullets) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(`<ul class="bullets">`)
	for _, bullet := range bullets {
		out.WriteString(`<li>`)
		if citations {
			out.WriteString(printCitationHTML(bullet))
		} else {
			out.WriteString(printEscape(bullet))
		}
		out.WriteString(`</li>`)
	}
	out.WriteString(`</ul>`)
	return out.String()
}

func printEntrySkills(skills []string, label string) string {
	if len(skills) == 0 {
		return ""
	}
	return `<p class="entrySkills"><span class="accent">` + printEscape(label+" · ") + `</span>` + printEscape(strings.Join(skills, ", ")) + `</p>`
}

func printPhoto(src, name string, theme resolvedPrintTheme, place, extraClass string) string {
	box := printPhotoBox(theme.shape, place, theme.photoLarge, theme.width)
	classes := []string{"photo"}
	switch theme.shape {
	case "CIRCLE", "DISC":
		classes = append(classes, "photoCircle")
	case "ROUNDED", "ROUNDED_PORTRAIT":
		classes = append(classes, "photoRounded")
	case "ARCH":
		classes = append(classes, "photoArch")
	}
	if theme.photoLarge {
		classes = append(classes, "photoLarge")
	}
	style := fmt.Sprintf("--photo-width:%s;--photo-height:%s", printNumber(box.width), printNumber(box.height))
	image := fmt.Sprintf(`<img src="%s" alt="%s" class="%s" style="%s">`, printEscape(src), printEscape(name), printClass(classes...), style)
	if theme.shape != "DISC" {
		if extraClass != "" {
			return strings.Replace(image, `class="`+printClass(classes...)+`"`, `class="`+printClass(append(classes, extraClass)...)+`"`, 1)
		}
		return image
	}
	return fmt.Sprintf(`<span class="%s" style="%s">%s</span>`, printClass("photoDisc", extraClass), style, image)
}

func printLanguages(content printResumeContent, theme resolvedPrintTheme) string {
	if theme.languageStyle == "WORDS" || len(content.languageLevels) == 0 {
		return `<p>` + printEscape(content.languages) + `</p>`
	}
	classes := printClass("languageLevels", map[bool]string{true: "languageTable"}[theme.languageStyle == "TABLE"])
	var out strings.Builder
	fmt.Fprintf(&out, `<ul class="%s">`, classes)
	for _, language := range content.languageLevels {
		out.WriteString(`<li class="languageRow"><span class="languageName">` + printEscape(language.name) + `</span><span class="languageLevel">` + printEscape(language.level) + `</span>`)
		if theme.languageStyle == "DOTS" {
			out.WriteString(`<span aria-hidden class="dots">`)
			for step := 1; step <= 5; step++ {
				if step <= language.share {
					out.WriteString(`<i class="dotOn"></i>`)
				} else {
					out.WriteString(`<i></i>`)
				}
			}
			out.WriteString(`</span>`)
		}
		if theme.languageStyle == "LINE" {
			fmt.Fprintf(&out, `<span aria-hidden class="levelLine" style="--share:%d"></span>`, language.share)
		}
		out.WriteString(`</li>`)
	}
	out.WriteString(`</ul>`)
	return out.String()
}

func printSkills(text string) string {
	labelPattern := regexpSkillLabel
	var out strings.Builder
	for _, line := range printLines(text) {
		label, skills := "", line
		if match := labelPattern.FindStringSubmatch(line); match != nil {
			label, skills = documentTrim(match[1]), line[len(match[0]):]
		}
		out.WriteString(`<p class="skillLine">`)
		if label != "" {
			out.WriteString(`<strong class="skillLabel">` + printEscape(label) + `: </strong>`)
		}
		out.WriteString(printEscape(skills) + `</p>`)
	}
	return out.String()
}

var regexpSkillLabel = regexp.MustCompile(`^([^:·\n]{1,60}):\s+`)
