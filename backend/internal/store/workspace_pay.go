package store

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Keep the original salary even when its period, units or range cannot
// be interpreted. Mirror the annualization rules in src/lib/pay.ts.
type postingPay struct {
	low, high        *int
	period, currency string
}

var payPeriods = []struct {
	name    string
	factor  float64
	pattern *regexp.Regexp
}{
	{"year", 1, regexp.MustCompile(`\b(year|yearly|annual|annually|annum|yr|jahr|jährlich|jaar|año)\b|\bp\.\s?a\.|\bpar an\b|per-year|/\s?y(ea)?r?\b`)},
	{"month", 12, regexp.MustCompile(`\b(month|monthly|monat|monatlich|maand|mois|mes)\b|per-month|/\s?mo(nth)?\b`)},
	{"week", 52, regexp.MustCompile(`\b(week|weekly|wk|woche|wöchentlich)\b|per-week|/\s?w(ee)?k\b`)},
	{"day", 260, regexp.MustCompile(`\b(day|daily|tag|täglich|dag|jour)\b|per-day|/\s?day\b`)},
	{"hour", 2080, regexp.MustCompile(`\b(hour|hourly|hr|stunde|stündlich|uur|heure)\b|per-hour|/\s?h(ou)?r?\b`)},
}
var currencyTokens = regexp.MustCompile(`€|£|₹|zł|kč|\b(ca|c|au|a|nz|s|us)\$|\$|\b(eur(os?)?|gbp|chf|sfr|cad|aud|nzd|sgd|pln|sek|nok|dkk|czk|inr|jpy|aed|usd)\b`)
var aliases = map[string]string{"€": "EUR", "euro": "EUR", "euros": "EUR", "£": "GBP", "sfr": "CHF", "ca$": "CAD", "c$": "CAD", "au$": "AUD", "a$": "AUD", "nz$": "NZD", "s$": "SGD", "zł": "PLN", "kč": "CZK", "₹": "INR", "us$": "USD", "$": "USD"}
var salaryAmounts = regexp.MustCompile(`\d{1,3}(?:[.,\s']\d{3})+(?:[.,]\d{2})?|\d+(?:[.,]\d{1,2})?\s?k\b|\d+(?:[.,]\d{1,2})?`)
var groupedAmount = regexp.MustCompile(`^\d{1,3}([.,]\d{3})+([.,]\d{2})?$`)
var salaryCeiling = regexp.MustCompile(`\b(up to|bis zu|tot)\b`)
var salaryFloor = regexp.MustCompile(`\b(from|ab|starting at|at least|vanaf)\b`)

func parsePostingPay(salary string) postingPay {
	var pay postingPay
	text := strings.ToLower(salary)
	if strings.Contains(text, "%") {
		return pay
	}
	var factor float64
	for _, period := range payPeriods {
		if period.pattern.MatchString(text) {
			if factor != 0 {
				return postingPay{}
			}
			factor = period.factor
			pay.period = period.name
		}
	}
	if factor == 0 {
		return postingPay{}
	}
	tokens := salaryAmounts.FindAllString(text, 3)
	if len(tokens) == 0 || len(tokens) > 2 {
		return postingPay{}
	}
	amounts := []float64{}
	for _, token := range tokens {
		digits := strings.NewReplacer("'", "", " ", "", "k", "").Replace(token)
		if groupedAmount.MatchString(digits) {
			if strings.LastIndexAny(digits, ",.") == len(digits)-3 {
				digits = digits[:len(digits)-3]
			}
			digits = strings.NewReplacer(".", "", ",", "").Replace(digits)
		}
		value, err := strconv.ParseFloat(strings.ReplaceAll(digits, ",", "."), 64)
		if err != nil || value <= 0 {
			return postingPay{}
		}
		if strings.HasSuffix(token, "k") {
			value *= 1000
		}
		amounts = append(amounts, value)
	}
	a, b := amounts[0], amounts[len(amounts)-1]
	if len(amounts) == 2 && a < 1000 && a*1000 <= b && strings.HasSuffix(tokens[1], "k") {
		a *= 1000
	}
	if a > b {
		a, b = b, a
	}
	if b > 5*a || math.Round(b*factor) > 2000000000 {
		return postingPay{}
	}
	low, high := int(math.Round(a*factor)), int(math.Round(b*factor))
	pay.low, pay.high = &low, &high
	if len(amounts) == 1 {
		if salaryCeiling.MatchString(text) {
			pay.low = nil
		} else if salaryFloor.MatchString(text) {
			pay.high = nil
		}
	}
	currencies := map[string]bool{}
	for _, symbol := range currencyTokens.FindAllString(text, -1) {
		code := aliases[symbol]
		if code == "" {
			code = strings.ToUpper(symbol)
		}
		currencies[code] = true
	}
	if !strings.Contains(text, "usd") && !strings.Contains(text, "us$") && (currencies["CAD"] || currencies["AUD"] || currencies["NZD"] || currencies["SGD"]) {
		delete(currencies, "USD")
	}
	if len(currencies) == 1 {
		for code := range currencies {
			pay.currency = code
		}
	}
	return pay
}
