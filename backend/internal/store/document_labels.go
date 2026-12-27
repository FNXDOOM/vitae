package store

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

type printLabels struct {
	locale      string
	titles      map[string]string
	present     string
	credential  string
	validPrefix string
	validSuffix string
	agePrefix   string
	ageSuffix   string
	levels      map[string]string
	hiringTeam  string
	greet       func(string) string
}

func printWords(locale, profile, experience, volunteering, projects, publications, education, certifications, skills, languages, contact, references, resume, present, credential, validPrefix, validSuffix, agePrefix, ageSuffix, hiringTeam string, levels [7]string, greet func(string) string) printLabels {
	keys := []string{"summary", "experience", "volunteering", "projects", "publications", "education", "certifications", "skills", "languages", "contact", "references", "resume"}
	values := []string{profile, experience, volunteering, projects, publications, education, certifications, skills, languages, contact, references, resume}
	titles := make(map[string]string, len(keys))
	for index := range keys {
		titles[keys[index]] = values[index]
	}
	return printLabels{locale: locale, titles: titles, present: present, credential: credential, validPrefix: validPrefix, validSuffix: validSuffix,
		agePrefix: agePrefix, ageSuffix: ageSuffix, hiringTeam: hiringTeam, greet: greet,
		levels: map[string]string{"NATIVE": levels[0], "C2": levels[1], "C1": levels[2], "B2": levels[3], "B1": levels[4], "A2": levels[5], "A1": levels[6]}}
}

func constantGreeting(text string) func(string) string { return func(string) string { return text } }
func companyGreeting(prefix, suffix string) func(string) string {
	return func(company string) string {
		if company != "" {
			return prefix + company + suffix
		}
		return prefix + "hiring team" + suffix
	}
}

var englishLabels = printWords("en-US", "Profile", "Experience", "Volunteering", "Projects", "Publications", "Education", "Certifications", "Skills", "Languages", "Contact", "References", "Resume", "Present", "Credential ID", "Valid until ", "", "Age ", "", "Hiring team",
	[7]string{"Native", "Fluent (C2)", "Advanced (C1)", "Upper intermediate (B2)", "Intermediate (B1)", "Elementary (A2)", "Beginner (A1)"},
	func(company string) string {
		if company != "" {
			return "Dear " + company + " team,"
		}
		return "Dear hiring team,"
	})

var printLabelsByTag = map[string]printLabels{
	"en": englishLabels,
	"nl": printWords("nl", "Profiel", "Werkervaring", "Vrijwilligerswerk", "Projecten", "Publicaties", "Opleiding", "Certificeringen", "Vaardigheden", "Talen", "Contact", "Referenties", "Curriculum vitae", "Heden", "Certificaat-ID", "Geldig tot ", "", "", " jaar", "Recruitmentteam", [7]string{"Moedertaal", "Vloeiend (C2)", "Zeer goed (C1)", "Goed (B2)", "Redelijk (B1)", "Basis (A2)", "Beginner (A1)"}, func(company string) string {
		if company != "" {
			return "Beste team van " + company + ","
		}
		return "Geachte heer, mevrouw,"
	}),
	"de": printWords("de", "Profil", "Berufserfahrung", "Ehrenamtliches Engagement", "Projekte", "Publikationen", "Ausbildung", "Zertifizierungen", "Kenntnisse", "Sprachen", "Kontakt", "Referenzen", "Lebenslauf", "Heute", "Zertifikats-ID", "Gültig bis ", "", "", " Jahre", "Personalabteilung", [7]string{"Muttersprache", "Fließend (C2)", "Fortgeschritten (C1)", "Gute Kenntnisse (B2)", "Mittelstufe (B1)", "Grundkenntnisse (A2)", "Anfänger (A1)"}, constantGreeting("Sehr geehrte Damen und Herren,")),
	"fr": printWords("fr", "Profil", "Expérience professionnelle", "Bénévolat", "Projets", "Publications", "Formation", "Certifications", "Compétences", "Langues", "Contact", "Références", "Curriculum vitæ", "Aujourd’hui", "ID de certification", "Valable jusqu’en ", "", "", " ans", "Service recrutement", [7]string{"Langue maternelle", "Courant (C2)", "Avancé (C1)", "Intermédiaire supérieur (B2)", "Intermédiaire (B1)", "Élémentaire (A2)", "Débutant (A1)"}, constantGreeting("Madame, Monsieur,")),
	"es": printWords("es", "Perfil", "Experiencia profesional", "Voluntariado", "Proyectos", "Publicaciones", "Educación", "Certificaciones", "Habilidades", "Idiomas", "Contacto", "Referencias", "Currículum", "Actualidad", "ID de credencial", "Válida hasta ", "", "", " años", "Equipo de selección", [7]string{"Nativo", "Fluido (C2)", "Avanzado (C1)", "Intermedio alto (B2)", "Intermedio (B1)", "Básico (A2)", "Principiante (A1)"}, func(company string) string {
		if company != "" {
			return "Estimado equipo de " + company + ":"
		}
		return "Estimado equipo de selección:"
	}),
	"it": printWords("it", "Profilo", "Esperienza professionale", "Volontariato", "Progetti", "Pubblicazioni", "Formazione", "Certificazioni", "Competenze", "Lingue", "Contatti", "Riferimenti", "Curriculum vitae", "Oggi", "ID credenziale", "Valida fino a ", "", "", " anni", "Ufficio selezione", [7]string{"Madrelingua", "Fluente (C2)", "Avanzato (C1)", "Intermedio superiore (B2)", "Intermedio (B1)", "Elementare (A2)", "Principiante (A1)"}, func(company string) string {
		if company != "" {
			return "Gentile team di " + company + ","
		}
		return "Gentili responsabili della selezione,"
	}),
	"pt": printWords("pt", "Perfil", "Experiência profissional", "Voluntariado", "Projetos", "Publicações", "Educação", "Certificações", "Habilidades", "Idiomas", "Contato", "Referências", "Currículo", "Atual", "ID da credencial", "Válida até ", "", "", " anos", "Equipe de recrutamento", [7]string{"Nativo", "Fluente (C2)", "Avançado (C1)", "Intermediário superior (B2)", "Intermediário (B1)", "Básico (A2)", "Iniciante (A1)"}, func(company string) string {
		if company != "" {
			return "Prezada equipe de " + company + ","
		}
		return "Prezada equipe de recrutamento,"
	}),
	"pl": printWords("pl", "Profil", "Doświadczenie zawodowe", "Wolontariat", "Projekty", "Publikacje", "Wykształcenie", "Certyfikaty", "Umiejętności", "Języki", "Kontakt", "Referencje", "Życiorys", "Obecnie", "Identyfikator certyfikatu", "Ważny do ", "", "Wiek: ", "", "Dział rekrutacji", [7]string{"Język ojczysty", "Biegły (C2)", "Zaawansowany (C1)", "Wyższy średnio zaawansowany (B2)", "Średnio zaawansowany (B1)", "Podstawowy (A2)", "Początkujący (A1)"}, constantGreeting("Szanowni Państwo,")),
	"sv": printWords("sv", "Profil", "Arbetslivserfarenhet", "Ideellt arbete", "Projekt", "Publikationer", "Utbildning", "Certifieringar", "Kompetenser", "Språk", "Kontakt", "Referenser", "CV", "Nu", "Certifikat-ID", "Giltig till ", "", "", " år", "Rekryteringsteamet", [7]string{"Modersmål", "Flytande (C2)", "Avancerad (C1)", "Övre medelnivå (B2)", "Medelnivå (B1)", "Grundläggande (A2)", "Nybörjare (A1)"}, constantGreeting("Hej,")),
	"da": printWords("da", "Profil", "Erhvervserfaring", "Frivilligt arbejde", "Projekter", "Publikationer", "Uddannelse", "Certificeringer", "Kompetencer", "Sprog", "Kontakt", "Referencer", "CV", "Nu", "Certifikat-ID", "Gyldig til ", "", "", " år", "Rekrutteringsteamet", [7]string{"Modersmål", "Flydende (C2)", "Avanceret (C1)", "Øvre mellemniveau (B2)", "Mellemniveau (B1)", "Grundlæggende (A2)", "Begynder (A1)"}, constantGreeting("Kære rekrutteringsansvarlige,")),
	"no": printWords("no", "Profil", "Arbeidserfaring", "Frivillig innsats", "Prosjekter", "Publikasjoner", "Utdanning", "Sertifiseringer", "Kompetanse", "Språk", "Kontakt", "Referanser", "CV", "Nå", "Sertifikat-ID", "Gyldig til ", "", "", " år", "Rekrutteringsteamet", [7]string{"Morsmål", "Flytende (C2)", "Avansert (C1)", "Øvre middels (B2)", "Middels (B1)", "Grunnleggende (A2)", "Nybegynner (A1)"}, constantGreeting("Hei,")),
	"fi": printWords("fi", "Profiili", "Työkokemus", "Vapaaehtoistyö", "Projektit", "Julkaisut", "Koulutus", "Sertifikaatit", "Osaaminen", "Kielitaito", "Yhteystiedot", "Suosittelijat", "Ansioluettelo", "Nyt", "Sertifikaatin tunnus", "Voimassa ", " asti", "", " vuotta", "Rekrytointitiimi", [7]string{"Äidinkieli", "Sujuva (C2)", "Edistynyt (C1)", "Hyvä (B2)", "Keskitaso (B1)", "Perustaso (A2)", "Alkeet (A1)"}, constantGreeting("Hyvä vastaanottaja,")),
	"cs": printWords("cs", "Profil", "Pracovní zkušenosti", "Dobrovolnictví", "Projekty", "Publikace", "Vzdělání", "Certifikace", "Dovednosti", "Jazyky", "Kontakt", "Reference", "Životopis", "Dosud", "ID certifikátu", "Platný do ", "", "Věk: ", "", "Personální oddělení", [7]string{"Mateřský jazyk", "Plynulá znalost (C2)", "Pokročilý (C1)", "Středně pokročilý (B2)", "Mírně pokročilý (B1)", "Základní (A2)", "Začátečník (A1)"}, constantGreeting("Vážená paní, vážený pane,")),
	"el": printWords("el", "Προφίλ", "Επαγγελματική εμπειρία", "Εθελοντισμός", "Έργα", "Δημοσιεύσεις", "Εκπαίδευση", "Πιστοποιήσεις", "Δεξιότητες", "Γλώσσες", "Επικοινωνία", "Συστάσεις", "Βιογραφικό", "Σήμερα", "Αριθμός πιστοποίησης", "Ισχύει έως ", "", "", " ετών", "Τμήμα προσλήψεων", [7]string{"Μητρική γλώσσα", "Άπταιστα (C2)", "Προχωρημένο (C1)", "Ανώτερο μέσο (B2)", "Μέσο (B1)", "Βασικό (A2)", "Αρχάριο (A1)"}, constantGreeting("Αξιότιμες κυρίες και κύριοι,")),
	"tr": printWords("tr", "Profil", "İş deneyimi", "Gönüllü çalışmalar", "Projeler", "Yayınlar", "Eğitim", "Sertifikalar", "Yetkinlikler", "Diller", "İletişim", "Referanslar", "Özgeçmiş", "Günümüz", "Sertifika numarası", "", " tarihine kadar geçerli", "", " yaşında", "İnsan Kaynakları", [7]string{"Anadil", "Akıcı (C2)", "İleri (C1)", "Orta üstü (B2)", "Orta (B1)", "Temel (A2)", "Başlangıç (A1)"}, constantGreeting("Sayın Yetkili,")),
	"ar": printWords("ar", "نبذة شخصية", "الخبرة المهنية", "العمل التطوعي", "المشاريع", "المنشورات", "التعليم", "الشهادات", "المهارات", "اللغات", "التواصل", "المراجع", "السيرة الذاتية", "حتى الآن", "رقم الشهادة", "صالحة حتى ", "", "العمر: ", "", "فريق التوظيف", [7]string{"اللغة الأم", "طلاقة (C2)", "متقدم (C1)", "فوق المتوسط (B2)", "متوسط (B1)", "أساسي (A2)", "مبتدئ (A1)"}, constantGreeting("السادة المحترمون،")),
	"fa": printWords("fa", "درباره من", "سوابق کاری", "فعالیت‌های داوطلبانه", "پروژه‌ها", "انتشارات", "تحصیلات", "گواهینامه‌ها", "مهارت‌ها", "زبان‌ها", "اطلاعات تماس", "معرف‌ها", "رزومه", "تاکنون", "شناسه گواهینامه", "معتبر تا ", "", "", " سال", "واحد منابع انسانی", [7]string{"زبان مادری", "مسلط (C2)", "پیشرفته (C1)", "بالاتر از متوسط (B2)", "متوسط (B1)", "مقدماتی (A2)", "مبتدی (A1)"}, constantGreeting("با سلام و احترام،")),
	"hi": printWords("hi", "प्रोफ़ाइल", "कार्य अनुभव", "स्वयंसेवा", "परियोजनाएँ", "प्रकाशन", "शिक्षा", "प्रमाणपत्र", "कौशल", "भाषाएँ", "संपर्क", "संदर्भ", "रेज़्यूमे", "वर्तमान", "प्रमाणपत्र आईडी", "", " तक मान्य", "आयु ", " वर्ष", "भर्ती टीम", [7]string{"मातृभाषा", "धाराप्रवाह (C2)", "उन्नत (C1)", "उच्च-मध्यम (B2)", "मध्यम (B1)", "प्रारंभिक (A2)", "शुरुआती (A1)"}, constantGreeting("आदरणीय महोदय/महोदया,")),
	"zh-Hans": printWords("zh-Hans", "个人简介", "工作经历", "志愿服务", "项目经历", "发表论文", "教育背景", "证书", "技能", "语言能力", "联系方式", "推荐人", "简历", "至今", "证书编号", "有效期至", "", "", "岁", "招聘团队", [7]string{"母语", "流利（C2）", "高级（C1）", "中高级（B2）", "中级（B1）", "初级（A2）", "入门（A1）"}, func(company string) string {
		if company != "" {
			return "尊敬的" + company + "招聘团队："
		}
		return "尊敬的招聘负责人："
	}),
	"ja": printWords("ja", "プロフィール", "職歴", "ボランティア活動", "プロジェクト", "論文・著作", "学歴", "資格・認定", "スキル", "語学", "連絡先", "推薦者", "履歴書", "現在", "認定番号", "", "まで有効", "", "歳", "人事部", [7]string{"ネイティブ", "流暢（C2）", "上級（C1）", "中上級（B2）", "中級（B1）", "初級（A2）", "入門（A1）"}, constantGreeting("採用ご担当者様")),
	"ko": printWords("ko", "프로필", "경력", "봉사 활동", "프로젝트", "논문 및 저서", "학력", "자격증", "기술", "언어", "연락처", "추천인", "이력서", "현재", "자격증 번호", "", "까지 유효", "", "세", "채용 담당자", [7]string{"원어민", "유창함 (C2)", "고급 (C1)", "중상급 (B2)", "중급 (B1)", "초급 (A2)", "입문 (A1)"}, func(company string) string {
		if company != "" {
			return company + " 채용 담당자님께"
		}
		return "채용 담당자님께"
	}),
}

var printLanguageNames = map[string]string{
	"english": "en", "dutch": "nl", "german": "de", "french": "fr", "spanish": "es", "italian": "it", "portuguese": "pt", "polish": "pl",
	"swedish": "sv", "danish": "da", "norwegian": "no", "finnish": "fi", "czech": "cs", "greek": "el", "turkish": "tr", "arabic": "ar",
	"persian": "fa", "hindi": "hi", "chinese (simplified)": "zh-Hans", "japanese": "ja", "korean": "ko", "farsi": "fa", "hebrew": "he",
	"urdu": "ur", "pashto": "ps", "dari": "prs", "kurdish (sorani)": "ckb", "sindhi": "sd", "uyghur": "ug", "yiddish": "yi", "dhivehi": "dv",
}

func knownPrintLanguage(name string) (string, bool) {
	tag, found := printLanguageNames[strings.ToLower(documentTrim(name))]
	return tag, found
}

func labelsForPrintLanguage(name string) printLabels {
	if tag, found := knownPrintLanguage(name); found {
		if labels, exists := printLabelsByTag[tag]; exists && tag != "en" {
			return labels
		}
	}
	return englishLabels
}

func rightToLeftPrint(text string) bool {
	for _, r := range text {
		if r >= 0x0590 && r <= 0x08ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfeff {
			return true
		}
	}
	return false
}

func printDocumentLanguage(name, sample string) (string, string) {
	if tag, found := knownPrintLanguage(name); found {
		switch tag {
		case "ar", "fa", "he", "ur", "ps", "prs", "ckb", "sd", "ug", "yi", "dv":
			return tag, "rtl"
		default:
			return tag, "ltr"
		}
	}
	count, rtl, han, kana, hangul, devanagari, greek := 0, 0, 0, 0, 0, 0, 0
	for _, r := range sample {
		if r >= 0x0590 && r <= 0x08ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfeff {
			if unicode.IsLetter(r) {
				rtl++
			}
		}
		if unicode.IsLetter(r) {
			count++
		}
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Devanagari, r):
			devanagari++
		case unicode.Is(unicode.Greek, r):
			greek++
		}
	}
	direction := "ltr"
	if rtl > count-rtl {
		direction = "rtl"
	}
	tag := ""
	if hangul > 0 && hangul+han > count/2 {
		tag = "ko"
	} else if kana > 0 && kana+han > count/2 {
		tag = "ja"
	} else if han > count/2 {
		tag = "zh-Hans"
	} else if devanagari > count/2 {
		tag = "hi"
	} else if greek > count/2 {
		tag = "el"
	}
	return tag, direction
}

func localizedPrintDigits(number int, locale string) string {
	ascii := strconv.Itoa(number)
	zero := '0'
	switch strings.Split(locale, "-")[0] {
	case "fa":
		zero = '۰'
	}
	if zero == '0' {
		return ascii
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return zero + r - '0'
		}
		return r
	}, ascii)
}

func formatPrintMonthYear(year *float64, month *float64, labels printLabels) string {
	if year == nil {
		return ""
	}
	y, m := int(*year), 0
	if month != nil {
		m = int(*month)
	}
	data := printMonthData[labels.locale]
	if data.yearMonth == nil {
		data = printMonthData["en-US"]
	}
	result := data.yearOnly
	if month != nil {
		if m < 1 || m > 12 {
			m = 1
		}
		result = data.yearMonth[m-1]
	}
	return strings.Replace(result, localizedPrintDigits(2026, labels.locale), localizedPrintDigits(y, labels.locale), 1)
}

func formatPrintDateRange(span snapshotDateSpan, labels printLabels) string {
	start := formatPrintMonthYear(span.StartYear, span.StartMonth, labels)
	end := formatPrintMonthYear(span.EndYear, span.EndMonth, labels)
	if span.Current {
		end = labels.present
	}
	if start == "" {
		return end
	}
	if end == "" {
		return start
	}
	return start + " – " + end
}

func (labels printLabels) validUntil(date string) string {
	return labels.validPrefix + date + labels.validSuffix
}
func (labels printLabels) age(years int) string {
	return labels.agePrefix + localizedPrintDigits(years, labels.locale) + labels.ageSuffix
}
func (labels printLabels) languages(languages []snapshotLanguage) string {
	items := make([]string, 0, len(languages))
	for _, language := range languages {
		items = append(items, language.Name+": "+labels.levels[language.Level])
	}
	return strings.Join(items, " · ")
}

func formatPrintLetterDate(day string, format string, labels printLabels) string {
	year, month, date := 0, 0, 0
	if _, err := fmt.Sscanf(day, "%04d-%02d-%02d", &year, &month, &date); err != nil || month < 1 || month > 12 {
		return day
	}
	if format == "NUMERIC" {
		return fmt.Sprintf("%02d-%02d-%04d", date, month, year)
	}
	if labels.locale == "en-US" {
		data := printMonthData["en-US"]
		if format == "MONTH_DAY_YEAR" {
			return fmt.Sprintf("%s %d, %d", data.long[month-1], date, year)
		}
		return fmt.Sprintf("%d %s %d", date, data.long[month-1], year)
	}
	data := printMonthData[labels.locale]
	if len(data.fullLong) == 0 {
		data = printMonthData["en-US"]
	}
	result := strings.Replace(data.fullLong[month-1], localizedPrintDigits(27, labels.locale), localizedPrintDigits(date, labels.locale), 1)
	return strings.Replace(result, localizedPrintDigits(2026, labels.locale), localizedPrintDigits(year, labels.locale), 1)
}
