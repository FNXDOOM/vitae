package jobsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	freehireDefaultURL = "https://freehire.me"
	freehireVersion    = "1.0.2"
	freehireMaxBody    = 5 << 20
	freehireTimeout    = 120 * time.Second
	maxPortalRedirects = 3
)

var errPortalRedirect = errors.New("redirect outside the configured portal host")

// The supplied base is trusted operator configuration; result links are never fetched.
type FreehireClient struct {
	base   *url.URL
	client *http.Client
}

func FreehireBase(getenv func(string) string) (string, error) {
	value := freehireDefaultURL
	if getenv != nil {
		if own := strings.TrimSpace(getenv("DOSSIER_FREEHIRE_URL")); own != "" {
			value = own
		} else if testing := strings.TrimSpace(getenv("DOSSIER_JOBS_TEST_BASE_URL")); testing != "" {
			value = testing + "/freehire"
		}
	}
	parsed, err := parseFreehireBase(value)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func parseFreehireBase(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, fmt.Errorf("invalid FREEHIRE host")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && harnessHost(parsed.Hostname())) {
		return nil, fmt.Errorf("FREEHIRE must use HTTPS; only a controlled loopback/server harness may use HTTP")
	}
	return parsed, nil
}

func harnessHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback() || strings.EqualFold(host, "localhost")
}

func NewFreehire(base string) (*FreehireClient, error) {
	parsed, err := parseFreehireBase(base)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 2
	transport.TLSHandshakeTimeout = 15 * time.Second
	client := &http.Client{Transport: transport, Timeout: freehireTimeout}
	client.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		if len(previous) > maxPortalRedirects {
			return fmt.Errorf("%w: too many redirects", errPortalRedirect)
		}
		if !allowedFreehireHost(request.URL, previous[len(previous)-1].URL) {
			return fmt.Errorf("%w: outside the configured host", errPortalRedirect)
		}
		return nil
	}
	return &FreehireClient{base: parsed, client: client}, nil
}

// The controlled host can be self-hosted HTTP on loopback or the bundled
// public HTTPS service. DNS-target redirects to private hosts never occur.
func allowedFreehireHost(next, previous *url.URL) bool {
	return next.User == nil && strings.EqualFold(next.Host, previous.Host) && (next.Scheme == "https" || previous.Scheme == "http" && next.Scheme == "http" && harnessHost(next.Hostname()))
}

func (c *FreehireClient) Portal() string { return Freehire }
func (c *FreehireClient) Search(ctx context.Context, query Query) (Page, error) {
	return c.SearchPage(ctx, query, 0)
}

// The adapter owns the cursor format. Never use a provider-supplied URL.
func FreehireOffset(cursor string) (int, bool) {
	offset, err := strconv.Atoi(strings.TrimPrefix(cursor, "offset:"))
	return offset, err == nil && offset >= FirstPageLimit && offset <= 10000-FirstPageLimit &&
		offset%FirstPageLimit == 0 && cursor == "offset:"+strconv.Itoa(offset)
}

func (c *FreehireClient) SearchPage(ctx context.Context, query Query, offset int) (Page, error) {
	if offset < 0 || offset > 10000-FirstPageLimit || offset%FirstPageLimit != 0 {
		return Page{}, &ProviderError{Problem: "changed", Message: "Invalid search page."}
	}
	if err := ctx.Err(); err != nil {
		return Page{}, &ProviderError{Problem: "unavailable", Message: "The portal request was interrupted."}
	}
	endpoint := *c.base
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/api/v1/agent/jobs/search"
	params := endpoint.Query()
	if query.Place != "" {
		params.Set("q", query.Keywords+" in "+query.Place)
	} else {
		params.Set("q", query.Keywords)
	}
	params.Set("description_format", "text")
	params.Set("limit", strconv.Itoa(FirstPageLimit))
	params.Set("offset", strconv.Itoa(offset))
	params.Set("countries", strings.ToUpper(query.Country))
	if query.RemoteOnly {
		params.Set("work_mode", "remote")
	}
	if days := query.PostedDays(); days > 0 {
		params.Set("posted_within_days", strconv.Itoa(days))
	}
	endpoint.RawQuery = params.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Page{}, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return Page{}, portalHTTPError(err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return Page{}, &ProviderError{Problem: "changed", Message: "The portal refused the request."}
	}
	if response.StatusCode == http.StatusTooManyRequests {
		return Page{}, &ProviderError{Problem: "quota", Message: "The portal is out of searches. Try again later."}
	}
	if response.StatusCode >= 500 {
		return Page{}, &ProviderError{Problem: "unavailable", Message: "The portal couldn't be reached. Try again."}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Page{}, &ProviderError{Problem: "changed", Message: "The portal's answer changed. Review its configuration."}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, freehireMaxBody+1))
	if err != nil {
		return Page{}, &ProviderError{Problem: "changed", Message: "The portal's answer could not be read."}
	}
	if len(body) > freehireMaxBody {
		return Page{}, &ProviderError{Problem: "changed", Message: "The portal's answer was too large."}
	}
	page, err := decodeFreehirePage(body, offset)
	if err != nil {
		return Page{}, &ProviderError{Problem: "changed", Message: "The portal's answer changed unexpectedly."}
	}
	return page, nil
}
func portalHTTPError(err error) error {
	if errors.Is(err, errPortalRedirect) {
		return &ProviderError{Problem: "changed", Message: "The portal redirected to an unapproved address."}
	}
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		return &ProviderError{Problem: "unavailable", Message: "The portal couldn't be reached. Try again."}
	}
	return &ProviderError{Problem: "unavailable", Message: "The portal couldn't be reached. Try again."}
}

func decodeFreehire(raw []byte) (Page, error) {
	return decodeFreehirePage(raw, 0)
}

func decodeFreehirePage(raw []byte, offset int) (Page, error) {
	var top struct {
		Data []json.RawMessage `json:"data"`
		Meta struct {
			Total  any `json:"total"`
			Offset any `json:"offset"`
		} `json:"meta"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&top); err != nil {
		return Page{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Page{}, fmt.Errorf("trailing JSON")
	}
	if top.Data == nil || len(top.Data) > FirstPageLimit {
		return Page{}, fmt.Errorf("invalid posting page size")
	}
	if top.Meta.Offset != nil {
		if actual, ok := freehireNumber(top.Meta.Offset); !ok || actual != float64(offset) {
			return Page{}, fmt.Errorf("unexpected posting offset")
		}
	}
	seen := map[string]bool{}
	page := Page{Postings: []FoundPosting{}}
	for _, item := range top.Data {
		posting, err := freehirePosting(item)
		if err != nil {
			return Page{}, err
		}
		if posting.ExternalID != "" && !seen[posting.ExternalID] {
			seen[posting.ExternalID] = true
			page.Postings = append(page.Postings, posting)
		}
	}
	nextOffset := offset + FirstPageLimit
	total, known := freehireNumber(top.Meta.Total)
	if nextOffset+FirstPageLimit <= 10000 && (known && total > float64(nextOffset) || !known && len(top.Data) == FirstPageLimit) {
		next := "offset:" + strconv.Itoa(nextOffset)
		page.Next = &next
	}
	return page, nil
}

func freehireNumber(value any) (float64, bool) {
	switch n := value.(type) {
	case json.Number:
		number, err := n.Float64()
		return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}
func literalText(value any, max int) string {
	text, ok := value.(string)
	if !ok {
		return ""
	}
	return truncateUTF16(strings.TrimSpace(text), max)
}
func freehirePosting(raw json.RawMessage) (FoundPosting, error) {
	var fields map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&fields); err != nil {
		return FoundPosting{}, err
	}
	posting := FoundPosting{Source: Freehire, ExternalID: literalText(fields["public_slug"], 500), Title: literalText(fields["title"], 500), Company: literalText(fields["company"], 300), Place: literalText(fields["location"], 300), Description: literalText(fields["description"], 100000), Via: literalText(fields["source"], 100)}
	if literalText(fields["work_mode"], 20) == "remote" {
		value := true
		posting.Remote = &value
	} else if literalText(fields["work_mode"], 20) == "onsite" {
		value := false
		posting.Remote = &value
	}
	posting.Complete = posting.Description != ""
	if address := literalText(fields["url"], 2000); SafeLink(address) != "" {
		posting.URL = SafeLink(address)
	} else {
		posting.URL = SafeLink(literalText(fields["apply_url"], 2000))
	}
	if address := literalText(fields["posted_at"], 80); address != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, address); err == nil {
			parsed = parsed.UTC().Truncate(time.Millisecond)
			posting.PostedAt = &parsed
		}
	}
	enrichment, ok := fields["enrichment"].(map[string]any)
	if ok {
		min, minOK := freehireNumber(enrichment["salary_min"])
		max, maxOK := freehireNumber(enrichment["salary_max"])
		if !minOK {
			min = 0
		}
		if !maxOK {
			max = 0
		}
		if min > 0 || max > 0 {
			currency := literalText(enrichment["salary_currency"], 10)
			period := strings.ToLower(literalText(enrichment["salary_period"], 40))
			periodPhrase := map[string]string{"year": "a year", "month": "a month", "day": "a day", "hour": "an hour"}[period]
			posting.Salary = truncateUTF16(strings.Trim(strings.Join([]string{currency, localizedAmountRange(min, max), periodPhrase}, " "), " "), 200)
			posting.Pay = makePay(min, max, currency, period)
		}
	}
	return posting, nil
}
func localizedAmountRange(min, max float64) string {
	if min > 0 && max > 0 && min != max {
		return groupNumber(int64(math.Round(min))) + "–" + groupNumber(int64(math.Round(max)))
	}
	if min > 0 {
		return groupNumber(int64(math.Round(min)))
	}
	if max > 0 {
		return groupNumber(int64(math.Round(max)))
	}
	return ""
}
func groupNumber(value int64) string {
	text := strconv.FormatInt(value, 10)
	for index := len(text) - 3; index > 0; index -= 3 {
		text = text[:index] + "," + text[index:]
	}
	return text
}

var periodMultipliers = map[string]int64{"year": 1, "month": 12, "week": 52, "day": 260, "hour": 2080}

func makePay(min, max float64, currency, period string) *Pay {
	multiplier, ok := periodMultipliers[period]
	if !ok {
		return nil
	}
	if (min > 0 && min*float64(multiplier) > 2000000000) || (max > 0 && max*float64(multiplier) > 2000000000) {
		return nil
	}
	one, two := int64(0), int64(0)
	if min > 0 {
		one = int64(math.Round(min * float64(multiplier)))
	}
	if max > 0 {
		two = int64(math.Round(max * float64(multiplier)))
	}
	if one == 0 && two == 0 || one > 2000000000 || two > 2000000000 {
		return nil
	}
	result := Pay{Currency: currencyOf(currency), Period: period}
	if one > 0 {
		value := int(one)
		result.Min = &value
	}
	if two > 0 {
		value := int(two)
		result.Max = &value
	}
	return &result
}
func currencyOf(value string) string {
	value = strings.TrimSpace(value)
	if len(value) == 3 && strings.IndexFunc(value, func(r rune) bool { return r < 'A' || r > 'Z' && r < 'a' || r > 'z' }) < 0 {
		return strings.ToUpper(value)
	}
	switch strings.ToLower(value) {
	case "€", "eur", "euro", "euros":
		return "EUR"
	case "£", "gbp":
		return "GBP"
	case "$", "usd":
		return "USD"
	}
	return ""
}
