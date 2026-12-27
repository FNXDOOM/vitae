package store

// ICU locale data generated from the supported Gregorian date patterns.
// Rendering uses these static values and makes no internationalization runtime calls.
type printLocaleMonths struct {
	short, long, yearMonth, fullLong []string
	yearOnly                         string
}

var printMonthData = map[string]printLocaleMonths{
	"en-US": {
		short:     []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		long:      []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		yearMonth: []string{"Jan 2026", "Feb 2026", "Mar 2026", "Apr 2026", "May 2026", "Jun 2026", "Jul 2026", "Aug 2026", "Sep 2026", "Oct 2026", "Nov 2026", "Dec 2026"},
		fullLong:  []string{"January 27, 2026", "February 27, 2026", "March 27, 2026", "April 27, 2026", "May 27, 2026", "June 27, 2026", "July 27, 2026", "August 27, 2026", "September 27, 2026", "October 27, 2026", "November 27, 2026", "December 27, 2026"},
		yearOnly:  "2026",
	},
	"nl": {
		short:     []string{"jan", "feb", "mrt", "apr", "mei", "jun", "jul", "aug", "sep", "okt", "nov", "dec"},
		long:      []string{"januari", "februari", "maart", "april", "mei", "juni", "juli", "augustus", "september", "oktober", "november", "december"},
		yearMonth: []string{"jan 2026", "feb 2026", "mrt 2026", "apr 2026", "mei 2026", "jun 2026", "jul 2026", "aug 2026", "sep 2026", "okt 2026", "nov 2026", "dec 2026"},
		fullLong:  []string{"27 januari 2026", "27 februari 2026", "27 maart 2026", "27 april 2026", "27 mei 2026", "27 juni 2026", "27 juli 2026", "27 augustus 2026", "27 september 2026", "27 oktober 2026", "27 november 2026", "27 december 2026"},
		yearOnly:  "2026",
	},
	"de": {
		short:     []string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"},
		long:      []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
		yearMonth: []string{"Jan. 2026", "Feb. 2026", "März 2026", "Apr. 2026", "Mai 2026", "Juni 2026", "Juli 2026", "Aug. 2026", "Sept. 2026", "Okt. 2026", "Nov. 2026", "Dez. 2026"},
		fullLong:  []string{"27. Januar 2026", "27. Februar 2026", "27. März 2026", "27. April 2026", "27. Mai 2026", "27. Juni 2026", "27. Juli 2026", "27. August 2026", "27. September 2026", "27. Oktober 2026", "27. November 2026", "27. Dezember 2026"},
		yearOnly:  "2026",
	},
	"fr": {
		short:     []string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
		long:      []string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
		yearMonth: []string{"janv. 2026", "févr. 2026", "mars 2026", "avr. 2026", "mai 2026", "juin 2026", "juil. 2026", "août 2026", "sept. 2026", "oct. 2026", "nov. 2026", "déc. 2026"},
		fullLong:  []string{"27 janvier 2026", "27 février 2026", "27 mars 2026", "27 avril 2026", "27 mai 2026", "27 juin 2026", "27 juillet 2026", "27 août 2026", "27 septembre 2026", "27 octobre 2026", "27 novembre 2026", "27 décembre 2026"},
		yearOnly:  "2026",
	},
	"es": {
		short:     []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sept", "oct", "nov", "dic"},
		long:      []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
		yearMonth: []string{"ene 2026", "feb 2026", "mar 2026", "abr 2026", "may 2026", "jun 2026", "jul 2026", "ago 2026", "sept 2026", "oct 2026", "nov 2026", "dic 2026"},
		fullLong:  []string{"27 de enero de 2026", "27 de febrero de 2026", "27 de marzo de 2026", "27 de abril de 2026", "27 de mayo de 2026", "27 de junio de 2026", "27 de julio de 2026", "27 de agosto de 2026", "27 de septiembre de 2026", "27 de octubre de 2026", "27 de noviembre de 2026", "27 de diciembre de 2026"},
		yearOnly:  "2026",
	},
	"it": {
		short:     []string{"gen", "feb", "mar", "apr", "mag", "giu", "lug", "ago", "set", "ott", "nov", "dic"},
		long:      []string{"gennaio", "febbraio", "marzo", "aprile", "maggio", "giugno", "luglio", "agosto", "settembre", "ottobre", "novembre", "dicembre"},
		yearMonth: []string{"gen 2026", "feb 2026", "mar 2026", "apr 2026", "mag 2026", "giu 2026", "lug 2026", "ago 2026", "set 2026", "ott 2026", "nov 2026", "dic 2026"},
		fullLong:  []string{"27 gennaio 2026", "27 febbraio 2026", "27 marzo 2026", "27 aprile 2026", "27 maggio 2026", "27 giugno 2026", "27 luglio 2026", "27 agosto 2026", "27 settembre 2026", "27 ottobre 2026", "27 novembre 2026", "27 dicembre 2026"},
		yearOnly:  "2026",
	},
	"pt": {
		short:     []string{"jan.", "fev.", "mar.", "abr.", "mai.", "jun.", "jul.", "ago.", "set.", "out.", "nov.", "dez."},
		long:      []string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"},
		yearMonth: []string{"jan. de 2026", "fev. de 2026", "mar. de 2026", "abr. de 2026", "mai. de 2026", "jun. de 2026", "jul. de 2026", "ago. de 2026", "set. de 2026", "out. de 2026", "nov. de 2026", "dez. de 2026"},
		fullLong:  []string{"27 de janeiro de 2026", "27 de fevereiro de 2026", "27 de março de 2026", "27 de abril de 2026", "27 de maio de 2026", "27 de junho de 2026", "27 de julho de 2026", "27 de agosto de 2026", "27 de setembro de 2026", "27 de outubro de 2026", "27 de novembro de 2026", "27 de dezembro de 2026"},
		yearOnly:  "2026",
	},
	"pl": {
		short:     []string{"sty", "lut", "mar", "kwi", "maj", "cze", "lip", "sie", "wrz", "paź", "lis", "gru"},
		long:      []string{"styczeń", "luty", "marzec", "kwiecień", "maj", "czerwiec", "lipiec", "sierpień", "wrzesień", "październik", "listopad", "grudzień"},
		yearMonth: []string{"sty 2026", "lut 2026", "mar 2026", "kwi 2026", "maj 2026", "cze 2026", "lip 2026", "sie 2026", "wrz 2026", "paź 2026", "lis 2026", "gru 2026"},
		fullLong:  []string{"27 stycznia 2026", "27 lutego 2026", "27 marca 2026", "27 kwietnia 2026", "27 maja 2026", "27 czerwca 2026", "27 lipca 2026", "27 sierpnia 2026", "27 września 2026", "27 października 2026", "27 listopada 2026", "27 grudnia 2026"},
		yearOnly:  "2026",
	},
	"sv": {
		short:     []string{"jan.", "feb.", "mars", "apr.", "maj", "juni", "juli", "aug.", "sep.", "okt.", "nov.", "dec."},
		long:      []string{"januari", "februari", "mars", "april", "maj", "juni", "juli", "augusti", "september", "oktober", "november", "december"},
		yearMonth: []string{"jan. 2026", "feb. 2026", "mars 2026", "apr. 2026", "maj 2026", "juni 2026", "juli 2026", "aug. 2026", "sep. 2026", "okt. 2026", "nov. 2026", "dec. 2026"},
		fullLong:  []string{"27 januari 2026", "27 februari 2026", "27 mars 2026", "27 april 2026", "27 maj 2026", "27 juni 2026", "27 juli 2026", "27 augusti 2026", "27 september 2026", "27 oktober 2026", "27 november 2026", "27 december 2026"},
		yearOnly:  "2026",
	},
	"da": {
		short:     []string{"jan.", "feb.", "mar.", "apr.", "maj", "jun.", "jul.", "aug.", "sep.", "okt.", "nov.", "dec."},
		long:      []string{"januar", "februar", "marts", "april", "maj", "juni", "juli", "august", "september", "oktober", "november", "december"},
		yearMonth: []string{"jan. 2026", "feb. 2026", "mar. 2026", "apr. 2026", "maj 2026", "jun. 2026", "jul. 2026", "aug. 2026", "sep. 2026", "okt. 2026", "nov. 2026", "dec. 2026"},
		fullLong:  []string{"27. januar 2026", "27. februar 2026", "27. marts 2026", "27. april 2026", "27. maj 2026", "27. juni 2026", "27. juli 2026", "27. august 2026", "27. september 2026", "27. oktober 2026", "27. november 2026", "27. december 2026"},
		yearOnly:  "2026",
	},
	"no": {
		short:     []string{"jan", "feb", "mar", "apr", "mai", "jun", "jul", "aug", "sep", "okt", "nov", "des"},
		long:      []string{"januar", "februar", "mars", "april", "mai", "juni", "juli", "august", "september", "oktober", "november", "desember"},
		yearMonth: []string{"jan. 2026", "feb. 2026", "mars 2026", "apr. 2026", "mai 2026", "juni 2026", "juli 2026", "aug. 2026", "sep. 2026", "okt. 2026", "nov. 2026", "des. 2026"},
		fullLong:  []string{"27. januar 2026", "27. februar 2026", "27. mars 2026", "27. april 2026", "27. mai 2026", "27. juni 2026", "27. juli 2026", "27. august 2026", "27. september 2026", "27. oktober 2026", "27. november 2026", "27. desember 2026"},
		yearOnly:  "2026",
	},
	"fi": {
		short:     []string{"tammi", "helmi", "maalis", "huhti", "touko", "kesä", "heinä", "elo", "syys", "loka", "marras", "joulu"},
		long:      []string{"tammikuu", "helmikuu", "maaliskuu", "huhtikuu", "toukokuu", "kesäkuu", "heinäkuu", "elokuu", "syyskuu", "lokakuu", "marraskuu", "joulukuu"},
		yearMonth: []string{"tammi 2026", "helmi 2026", "maalis 2026", "huhti 2026", "touko 2026", "kesä 2026", "heinä 2026", "elo 2026", "syys 2026", "loka 2026", "marras 2026", "joulu 2026"},
		fullLong:  []string{"27. tammikuuta 2026", "27. helmikuuta 2026", "27. maaliskuuta 2026", "27. huhtikuuta 2026", "27. toukokuuta 2026", "27. kesäkuuta 2026", "27. heinäkuuta 2026", "27. elokuuta 2026", "27. syyskuuta 2026", "27. lokakuuta 2026", "27. marraskuuta 2026", "27. joulukuuta 2026"},
		yearOnly:  "2026",
	},
	"cs": {
		short:     []string{"led", "úno", "bře", "dub", "kvě", "čvn", "čvc", "srp", "zář", "říj", "lis", "pro"},
		long:      []string{"leden", "únor", "březen", "duben", "květen", "červen", "červenec", "srpen", "září", "říjen", "listopad", "prosinec"},
		yearMonth: []string{"leden 2026", "únor 2026", "březen 2026", "duben 2026", "květen 2026", "červen 2026", "červenec 2026", "srpen 2026", "září 2026", "říjen 2026", "listopad 2026", "prosinec 2026"},
		fullLong:  []string{"27. ledna 2026", "27. února 2026", "27. března 2026", "27. dubna 2026", "27. května 2026", "27. června 2026", "27. července 2026", "27. srpna 2026", "27. září 2026", "27. října 2026", "27. listopadu 2026", "27. prosince 2026"},
		yearOnly:  "2026",
	},
	"el": {
		short:     []string{"Ιαν", "Φεβ", "Μαρ", "Απρ", "Μαΐ", "Ιουν", "Ιουλ", "Αυγ", "Σεπ", "Οκτ", "Νοε", "Δεκ"},
		long:      []string{"Ιανουαρίου", "Φεβρουαρίου", "Μαρτίου", "Απριλίου", "Μαΐου", "Ιουνίου", "Ιουλίου", "Αυγούστου", "Σεπτεμβρίου", "Οκτωβρίου", "Νοεμβρίου", "Δεκεμβρίου"},
		yearMonth: []string{"Ιαν 2026", "Φεβ 2026", "Μαρ 2026", "Απρ 2026", "Μαΐ 2026", "Ιουν 2026", "Ιουλ 2026", "Αυγ 2026", "Σεπ 2026", "Οκτ 2026", "Νοε 2026", "Δεκ 2026"},
		fullLong:  []string{"27 Ιανουαρίου 2026", "27 Φεβρουαρίου 2026", "27 Μαρτίου 2026", "27 Απριλίου 2026", "27 Μαΐου 2026", "27 Ιουνίου 2026", "27 Ιουλίου 2026", "27 Αυγούστου 2026", "27 Σεπτεμβρίου 2026", "27 Οκτωβρίου 2026", "27 Νοεμβρίου 2026", "27 Δεκεμβρίου 2026"},
		yearOnly:  "2026",
	},
	"tr": {
		short:     []string{"Oca", "Şub", "Mar", "Nis", "May", "Haz", "Tem", "Ağu", "Eyl", "Eki", "Kas", "Ara"},
		long:      []string{"Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran", "Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık"},
		yearMonth: []string{"Oca 2026", "Şub 2026", "Mar 2026", "Nis 2026", "May 2026", "Haz 2026", "Tem 2026", "Ağu 2026", "Eyl 2026", "Eki 2026", "Kas 2026", "Ara 2026"},
		fullLong:  []string{"27 Ocak 2026", "27 Şubat 2026", "27 Mart 2026", "27 Nisan 2026", "27 Mayıs 2026", "27 Haziran 2026", "27 Temmuz 2026", "27 Ağustos 2026", "27 Eylül 2026", "27 Ekim 2026", "27 Kasım 2026", "27 Aralık 2026"},
		yearOnly:  "2026",
	},
	"ar": {
		short:     []string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"},
		long:      []string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"},
		yearMonth: []string{"يناير 2026", "فبراير 2026", "مارس 2026", "أبريل 2026", "مايو 2026", "يونيو 2026", "يوليو 2026", "أغسطس 2026", "سبتمبر 2026", "أكتوبر 2026", "نوفمبر 2026", "ديسمبر 2026"},
		fullLong:  []string{"27 يناير 2026", "27 فبراير 2026", "27 مارس 2026", "27 أبريل 2026", "27 مايو 2026", "27 يونيو 2026", "27 يوليو 2026", "27 أغسطس 2026", "27 سبتمبر 2026", "27 أكتوبر 2026", "27 نوفمبر 2026", "27 ديسمبر 2026"},
		yearOnly:  "2026",
	},
	"fa": {
		short:     []string{"ژانویه", "فوریه", "مارس", "آوریل", "مه", "ژوئن", "ژوئیه", "اوت", "سپتامبر", "اکتبر", "نوامبر", "دسامبر"},
		long:      []string{"ژانویه", "فوریه", "مارس", "آوریل", "مه", "ژوئن", "ژوئیه", "اوت", "سپتامبر", "اکتبر", "نوامبر", "دسامبر"},
		yearMonth: []string{"ژانویه ۲۰۲۶", "فوریه ۲۰۲۶", "مارس ۲۰۲۶", "آوریل ۲۰۲۶", "مه ۲۰۲۶", "ژوئن ۲۰۲۶", "ژوئیه ۲۰۲۶", "اوت ۲۰۲۶", "سپتامبر ۲۰۲۶", "اکتبر ۲۰۲۶", "نوامبر ۲۰۲۶", "دسامبر ۲۰۲۶"},
		fullLong:  []string{"۲۷ ژانویهٔ ۲۰۲۶", "۲۷ فوریهٔ ۲۰۲۶", "۲۷ مارس ۲۰۲۶", "۲۷ آوریل ۲۰۲۶", "۲۷ مهٔ ۲۰۲۶", "۲۷ ژوئن ۲۰۲۶", "۲۷ ژوئیهٔ ۲۰۲۶", "۲۷ اوت ۲۰۲۶", "۲۷ سپتامبر ۲۰۲۶", "۲۷ اکتبر ۲۰۲۶", "۲۷ نوامبر ۲۰۲۶", "۲۷ دسامبر ۲۰۲۶"},
		yearOnly:  "۲۰۲۶",
	},
	"hi": {
		short:     []string{"जन॰", "फ़र॰", "मार्च", "अप्रैल", "मई", "जून", "जुल॰", "अग॰", "सित॰", "अक्टू॰", "नव॰", "दिस॰"},
		long:      []string{"जनवरी", "फ़रवरी", "मार्च", "अप्रैल", "मई", "जून", "जुलाई", "अगस्त", "सितंबर", "अक्टूबर", "नवंबर", "दिसंबर"},
		yearMonth: []string{"जन॰ 2026", "फ़र॰ 2026", "मार्च 2026", "अप्रैल 2026", "मई 2026", "जून 2026", "जुल॰ 2026", "अग॰ 2026", "सित॰ 2026", "अक्टू॰ 2026", "नव॰ 2026", "दिस॰ 2026"},
		fullLong:  []string{"27 जनवरी 2026", "27 फ़रवरी 2026", "27 मार्च 2026", "27 अप्रैल 2026", "27 मई 2026", "27 जून 2026", "27 जुलाई 2026", "27 अगस्त 2026", "27 सितंबर 2026", "27 अक्टूबर 2026", "27 नवंबर 2026", "27 दिसंबर 2026"},
		yearOnly:  "2026",
	},
	"zh-Hans": {
		short:     []string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		long:      []string{"一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"},
		yearMonth: []string{"2026年1月", "2026年2月", "2026年3月", "2026年4月", "2026年5月", "2026年6月", "2026年7月", "2026年8月", "2026年9月", "2026年10月", "2026年11月", "2026年12月"},
		fullLong:  []string{"2026年1月27日", "2026年2月27日", "2026年3月27日", "2026年4月27日", "2026年5月27日", "2026年6月27日", "2026年7月27日", "2026年8月27日", "2026年9月27日", "2026年10月27日", "2026年11月27日", "2026年12月27日"},
		yearOnly:  "2026年",
	},
	"ja": {
		short:     []string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		long:      []string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		yearMonth: []string{"2026年1月", "2026年2月", "2026年3月", "2026年4月", "2026年5月", "2026年6月", "2026年7月", "2026年8月", "2026年9月", "2026年10月", "2026年11月", "2026年12月"},
		fullLong:  []string{"2026年1月27日", "2026年2月27日", "2026年3月27日", "2026年4月27日", "2026年5月27日", "2026年6月27日", "2026年7月27日", "2026年8月27日", "2026年9月27日", "2026年10月27日", "2026年11月27日", "2026年12月27日"},
		yearOnly:  "2026年",
	},
	"ko": {
		short:     []string{"1월", "2월", "3월", "4월", "5월", "6월", "7월", "8월", "9월", "10월", "11월", "12월"},
		long:      []string{"1월", "2월", "3월", "4월", "5월", "6월", "7월", "8월", "9월", "10월", "11월", "12월"},
		yearMonth: []string{"2026년 1월", "2026년 2월", "2026년 3월", "2026년 4월", "2026년 5월", "2026년 6월", "2026년 7월", "2026년 8월", "2026년 9월", "2026년 10월", "2026년 11월", "2026년 12월"},
		fullLong:  []string{"2026년 1월 27일", "2026년 2월 27일", "2026년 3월 27일", "2026년 4월 27일", "2026년 5월 27일", "2026년 6월 27일", "2026년 7월 27일", "2026년 8월 27일", "2026년 9월 27일", "2026년 10월 27일", "2026년 11월 27일", "2026년 12월 27일"},
		yearOnly:  "2026년",
	},
}
