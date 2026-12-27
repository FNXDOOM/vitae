package store

import (
	"fmt"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/printfont"
)

// PrintHTML returns the complete offline document used by the standalone PDF
// worker. It contains no scripts, remote assets or original React runtime.
func (doc *DocumentRenderContext) PrintHTML() ([]byte, error) {
	return doc.printHTMLFit(0)
}

// PrintBaseHTML applies the bounded base-resume fit settings only to this
// render. A caller requesting one-page output chooses the first successful
// fit level using its returned PDF's page count.
func (doc *DocumentRenderContext) PrintBaseHTML(fit int) ([]byte, error) {
	if fit < 0 || fit > 4 {
		return nil, ErrValidation
	}
	if doc.Letter != nil {
		return nil, ErrValidation
	}
	doc.prepareBaseResume()
	return doc.printHTMLFit(fit)
}

func (doc *DocumentRenderContext) printHTMLFit(fit int) ([]byte, error) {
	doc.arrange()
	fontCSS, err := printfont.CSS()
	if err != nil {
		return nil, err
	}
	var article string
	if doc.Letter != nil {
		article = doc.printLetterHTML()
	} else {
		article = doc.printResumeHTML(fit)
	}
	html := `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none';img-src data:;font-src data:;style-src 'unsafe-inline';script-src 'none';connect-src 'none';base-uri 'none';form-action 'none'"><style>` +
		`*{box-sizing:border-box;margin:0;padding:0}` + fontCSS + standalonePrintCSS + doc.Layout.printCSSFit(fit) + `</style></head><body>` + article + `</body></html>`
	return []byte(html), nil
}

func (doc *DocumentRenderContext) printResumeHTML(fit int) string {
	layout := doc.Layout.Theme.Layout
	if doc.FollowThemeLayout == nil || !*doc.FollowThemeLayout {
		if layout == "SPLIT" || layout == "SPLIT_END" || layout == "COLUMNS" {
			layout = "SINGLE"
		}
	}
	theme := resolvePrintTheme(doc.Layout.Theme, layout, fit)
	content := newPrintResumeContent(doc)
	lang, direction := printDocumentLanguage(doc.Language, printLanguageSample(doc, content))
	word := ""
	if theme.word != "" || doc.Layout.Theme.VerticalWord {
		if direction == "ltr" && lang != "zh-Hans" && lang != "ja" && lang != "ko" {
			word = theme.word
			if word == "" {
				word = labelsForPrintLanguage(doc.Language).titles["resume"]
			}
		}
	}
	if !doc.Layout.Theme.VerticalWord {
		word = ""
	}
	beside := content.photo != nil && (theme.position == "HEADER_START" || theme.position == "HEADER_END")
	nameSize := 0.0
	if theme.largeName {
		width := 640 - theme.paddingStart - theme.density.paddingX
		if beside {
			width -= printPhotoBox(theme.shape, "header", theme.photoLarge, theme.width).width + 20
		}
		nameSize = largePrintName(content.name, width, theme.uppercaseName)
	}
	classes := printClass(theme.classes(), map[bool]string{true: "quoteMark"}[theme.quoteMark], map[bool]string{true: "scriptHeadline"}[theme.scriptHeadline && content.headline != ""])
	var out strings.Builder
	fmt.Fprintf(&out, `<article aria-label="Resume"`)
	if lang != "" {
		fmt.Fprintf(&out, ` lang="%s"`, printEscape(lang))
	}
	fmt.Fprintf(&out, ` dir="%s" class="%s" style="%s">`, direction, classes, theme.variables(doc.Layout.Paper, nameSize))
	if theme.bleed {
		out.WriteString(`<div aria-hidden class="sheetLayer"></div>`)
	}
	title := func() string {
		var text strings.Builder
		nameClasses := printClass("name", map[bool]string{true: "nameLarge"}[theme.largeName], map[bool]string{true: "nameCaps"}[theme.largeName && theme.uppercaseName])
		if theme.largeName && len(strings.Fields(content.name)) <= 3 {
			nameClasses = printClass(nameClasses, "nameStacked")
		}
		fmt.Fprintf(&text, `<h1 class="%s">%s</h1>`, nameClasses, printEscape(content.name))
		if content.headline != "" {
			fmt.Fprintf(&text, `<p class="headline">%s</p>`, printEscape(content.headline))
		}
		if !theme.split && len(content.contacts) > 0 {
			text.WriteString(printContactLine(content.contacts))
		}
		return text.String()
	}
	headerClass := printClass("header", map[bool]string{true: "headerWithPhoto"}[beside])
	fmt.Fprintf(&out, `<header class="%s">`, headerClass)
	if theme.position == "ABOVE_NAME" && content.photo != nil {
		out.WriteString(printPhoto(*content.photo, content.name, theme, "header", "photoAbove"))
	}
	if theme.position == "HEADER_START" && content.photo != nil {
		out.WriteString(printPhoto(*content.photo, content.name, theme, "header", ""))
	}
	if beside {
		out.WriteString(`<div class="headerText">` + title() + `</div>`)
	} else {
		out.WriteString(title())
	}
	if theme.position == "HEADER_END" && content.photo != nil {
		out.WriteString(printPhoto(*content.photo, content.name, theme, "header", ""))
	}
	out.WriteString(`</header>`)
	out.WriteString(`<div class="columns">`)
	for index, column := range content.columns {
		sidebarColumn := theme.split && (theme.layout == "SPLIT_END" && index == 1 || theme.layout != "SPLIT_END" && index == 0)
		var body strings.Builder
		if sidebarColumn {
			if theme.position == "SIDEBAR" && content.photo != nil {
				body.WriteString(printPhoto(*content.photo, content.name, theme, "sidebar", ""))
			}
			if len(content.contacts) > 0 {
				body.WriteString(printSection(labelsForPrintLanguage(doc.Language).titles["contact"], func(out *strings.Builder) {
					out.WriteString(`<ul class="contactList">`)
					for _, contact := range content.contacts {
						out.WriteString(`<li>` + printContactHTML(contact) + `</li>`)
					}
					out.WriteString(`</ul>`)
				}))
			}
		}
		for _, section := range column {
			body.WriteString(doc.printResumeSection(section, theme, &content))
		}
		panel := sidebarColumn && body.Len() > 0 && (theme.tintedSidebar || theme.darkSidebar)
		fmt.Fprintf(&out, `<div class="%s">%s</div>`, printClass("column", map[bool]string{true: "sidebarPanel"}[panel]), body.String())
	}
	out.WriteString(`</div>`)
	if theme.glow || word != "" {
		out.WriteString(`<div aria-hidden class="firstSheet">`)
		if theme.glow {
			out.WriteString(`<div class="glow"></div>`)
		}
		if word != "" {
			out.WriteString(`<p class="verticalWord">` + printEscape(word) + `</p>`)
		}
		out.WriteString(`</div>`)
	}
	out.WriteString(`</article>`)
	return out.String()
}

func printContactLine(items []printContact) string {
	var out strings.Builder
	out.WriteString(`<p class="contactLine">`)
	for index, item := range items {
		if index > 0 {
			out.WriteString("  ·  ")
		}
		out.WriteString(printContactHTML(item))
	}
	out.WriteString(`</p>`)
	return out.String()
}

func (doc *DocumentRenderContext) printResumeSection(section ResumeSection, theme resolvedPrintTheme, content *printResumeContent) string {
	labels := labelsForPrintLanguage(doc.Language)
	title := section.TitleOverride
	if title == "" && strings.HasPrefix(section.Key, "custom:") {
		for _, custom := range doc.Profile.CustomSections {
			if custom.ID == strings.TrimPrefix(section.Key, "custom:") {
				title = documentTrim(custom.Title)
				break
			}
		}
	}
	if title == "" {
		title = labels.titles[section.Key]
	}
	return printSection(title, func(out *strings.Builder) {
		switch section.Key {
		case "summary":
			out.WriteString(printUnit("summary", "", func(out *strings.Builder) {
				out.WriteString(`<p class="summary">` + printEscape(content.summary) + `</p>`)
			}))
		case "skills":
			out.WriteString(printUnit("skills", "", func(out *strings.Builder) { out.WriteString(printSkills(content.skills)) }))
		case "languages":
			out.WriteString(printUnit("languages", "", func(out *strings.Builder) { out.WriteString(printLanguages(*content, theme)) }))
		case "experience", "volunteering":
			for _, entry := range section.Entries {
				role, ok := doc.experienceByID(entry.ID)
				if !ok {
					continue
				}
				out.WriteString(printUnit("experience:"+entry.ID, "entry", func(out *strings.Builder) {
					out.WriteString(printEntryHead(documentTrim(role.Role), documentTrim(role.Company), formatPrintDateRange(role.snapshotDateSpan, labels), false, theme.timeline))
					if descriptor := documentTrim(role.Descriptor); descriptor != "" {
						out.WriteString(`<p class="descriptor">` + printEscape(descriptor) + `</p>`)
					}
					out.WriteString(printBullets(printLines(doc.tailoredText("experience:"+entry.ID, role.Bullets)), true))
					out.WriteString(printEntrySkills(entry.Skills, labels.titles["skills"]))
				}))
			}
		case "projects":
			for _, entry := range section.Entries {
				project, ok := doc.projectByID(entry.ID)
				if !ok {
					continue
				}
				link := printDisplayLink(project.Link)
				at := ""
				if link != "" {
					at = printDocumentLink(link, printWebHref(project.Link))
				}
				out.WriteString(printUnit("project:"+entry.ID, "entry", func(out *strings.Builder) {
					out.WriteString(printEntryHead(documentTrim(project.Name), at, formatPrintDateRange(project.snapshotDateSpan, labels), true, theme.timeline))
					out.WriteString(printBullets(printLines(doc.tailoredText("project:"+entry.ID, project.Bullets)), true))
					out.WriteString(printEntrySkills(entry.Skills, labels.titles["skills"]))
				}))
			}
		case "education":
			for _, entry := range section.Entries {
				education, ok := doc.educationByID(entry.ID)
				if !ok {
					continue
				}
				out.WriteString(printUnit("education:"+entry.ID, "entry", func(out *strings.Builder) {
					out.WriteString(printEntryHead(documentTrim(education.Degree), documentTrim(education.School), formatPrintDateRange(education.snapshotDateSpan, labels), false, theme.timeline))
					if notes := documentTrim(doc.tailoredText("education:"+entry.ID, education.Notes)); notes != "" {
						out.WriteString(`<p class="muted">` + printEscape(notes) + `</p>`)
					}
				}))
			}
		case "certifications":
			for _, entry := range section.Entries {
				certification, ok := doc.certificationByID(entry.ID)
				if !ok {
					continue
				}
				name := documentTrim(doc.tailoredText("certification:"+entry.ID, certification.Name))
				var details []string
				if certification.ExpiryYear != nil {
					details = append(details, labels.validUntil(formatPrintMonthYear(certification.ExpiryYear, certification.ExpiryMonth, labels)))
				}
				if credential := documentTrim(certification.CredentialID); credential != "" {
					details = append(details, labels.credential+" "+credential)
				}
				link := printDisplayLink(certification.Link)
				out.WriteString(printUnit("certification:"+entry.ID, "entry", func(out *strings.Builder) {
					out.WriteString(printEntryHead(name, documentTrim(certification.Issuer), formatPrintMonthYear(certification.Year, certification.Month, labels), false, theme.timeline))
					if len(details) > 0 || link != "" {
						out.WriteString(`<p class="muted">`)
						for index, text := range details {
							if index > 0 {
								out.WriteString(" · ")
							}
							out.WriteString(printEscape(text))
						}
						if link != "" {
							if len(details) > 0 {
								out.WriteString(" · ")
							}
							out.WriteString(printDocumentLink(link, printWebHref(certification.Link)))
						}
						out.WriteString(`</p>`)
					}
				}))
			}
		case "publications":
			for _, entry := range section.Entries {
				publication, ok := doc.publicationByID(entry.ID)
				if !ok {
					continue
				}
				link := printDisplayLink(printPublicationLink(publication.Link))
				out.WriteString(printUnit("publication:"+entry.ID, "publication", func(out *strings.Builder) {
					out.WriteString(`<p>` + printCitationHTML(doc.tailoredText("publication:"+entry.ID, publication.Citation)))
					if link != "" {
						out.WriteString(" " + printDocumentLink(link, printWebHref(printPublicationLink(publication.Link))))
					}
					out.WriteString(`</p>`)
				}))
			}
		case "references":
			out.WriteString(`<div class="references">`)
			for _, entry := range section.Entries {
				for _, reference := range doc.Profile.References {
					if reference.ID != entry.ID {
						continue
					}
					out.WriteString(`<div><p class="entryTitle">` + printEscape(documentTrim(reference.Name)) + `</p>`)
					if role := joinPrintNonEmpty([]string{reference.Relation, reference.Company}, ", "); role != "" {
						out.WriteString(`<p class="muted">` + printEscape(role) + `</p>`)
					}
					if contact := joinPrintNonEmpty([]string{reference.Email, reference.Phone}, " · "); contact != "" {
						out.WriteString(`<p>` + printEscape(contact) + `</p>`)
					}
					out.WriteString(`</div>`)
				}
			}
			out.WriteString(`</div>`)
		default:
			sectionID := strings.TrimPrefix(section.Key, "custom:")
			for _, custom := range doc.Profile.CustomSections {
				if custom.ID != sectionID {
					continue
				}
				if custom.Format == "INLINE" {
					var titles []string
					for _, entry := range section.Entries {
						text, _ := doc.unit("custom-inline:" + sectionID)
						lines := printLines(text)
						if index := sectionEntryIndex(entry.ID); index >= 0 && index < len(lines) {
							titles = append(titles, lines[index])
						}
					}
					out.WriteString(printUnit("custom-inline:"+sectionID, "", func(out *strings.Builder) {
						out.WriteString(`<p>` + printEscape(strings.Join(titles, " · ")) + `</p>`)
					}))
					continue
				}
				for _, entry := range section.Entries {
					_, item, ok := doc.customByID(sectionID, entry.ID)
					if !ok {
						continue
					}
					link := printDisplayLink(item.Link)
					if custom.Format == "LINES" {
						text := documentTrim(doc.tailoredText("custom-line:"+entry.ID, item.Title))
						out.WriteString(printUnit("custom-line:"+entry.ID, "publication", func(out *strings.Builder) {
							out.WriteString(`<p>` + printCitationHTML(text))
							if link != "" {
								out.WriteString(" " + printDocumentLink(link, printWebHref(item.Link)))
							}
							out.WriteString(`</p>`)
						}))
						continue
					}
					out.WriteString(printUnit("custom-entry:"+entry.ID, "entry", func(out *strings.Builder) {
						out.WriteString(printEntryHead(documentTrim(item.Title), documentTrim(item.Subtitle), formatPrintDateRange(item.snapshotDateSpan, labels), false, theme.timeline))
						out.WriteString(printBullets(printLines(doc.tailoredText("custom-entry:"+entry.ID, item.Details)), false))
						if link != "" {
							out.WriteString(`<p class="muted">` + printDocumentLink(link, printWebHref(item.Link)) + `</p>`)
						}
					}))
				}
			}
		}
	})
}

func sectionEntryIndex(id string) int {
	var index int
	if _, err := fmt.Sscanf(id, "%d", &index); err != nil {
		return -1
	}
	return index
}
