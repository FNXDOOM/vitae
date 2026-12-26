package store

import "testing"

func TestWorkspacePay(t *testing.T) {
	for _, tc := range []struct {
		text, period, code string
		low, high          int
	}{
		{"EUR 60,000–75,000 a year", "year", "EUR", 60000, 75000},
		{"$45/hr", "hour", "USD", 93600, 93600},
		{"from 1.500,00 € monthly", "month", "EUR", 18000, 0},
		{"up to CA$80k per annum", "year", "CAD", 0, 80000},
		{"£40–60k per year", "year", "GBP", 40000, 60000},
		{"40–60k a year plus 10% bonus", "", "", 0, 0},
		{"$50 an hour, about $100k a year", "", "", 0, 0},
		{"unlisted", "", "", 0, 0},
	} {
		pay := parsePostingPay(tc.text)
		matches := func(n *int, v int) bool { return n == nil && v == 0 || n != nil && *n == v }
		if pay.period != tc.period || pay.currency != tc.code || !matches(pay.low, tc.low) || !matches(pay.high, tc.high) {
			t.Errorf("salary %q produced unexpected bounds or currency: %+v", tc.text, pay)
		}
	}
}
