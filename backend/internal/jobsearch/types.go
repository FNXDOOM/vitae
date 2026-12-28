// Package jobsearch contains the reviewed portal search contract.
// It intentionally excludes imported portal configs and job-agent automation.
package jobsearch

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	Freehire       = "FREEHIRE"
	FirstPageLimit = 20
)

// Query mirrors the shared SearchQuery, including filters that FREEHIRE keeps
// in a saved request rather than forwarding to its remote endpoint.
type Query struct {
	Keywords         string `json:"keywords"`
	Place            string `json:"place"`
	Country          string `json:"country"`
	RadiusKM         *int   `json:"radiusKm"`
	RemoteOnly       bool   `json:"remoteOnly"`
	PostedWithin     string `json:"postedWithin"`
	Experience       string `json:"experience,omitempty"`
	ExperienceTo     string `json:"experienceTo,omitempty"`
	PayMin           int    `json:"payMin,omitempty"`
	PayReach         bool   `json:"payReach,omitempty"`
	PayNeedsSalary   bool   `json:"payNeedsSalary,omitempty"`
	PayNeedsCurrency bool   `json:"payNeedsCurrency,omitempty"`
}

func DefaultQuery() Query       { return Query{RadiusKM: intPointer(25), PostedWithin: "any"} }
func intPointer(value int) *int { return &value }
func utf16Length(s string) int  { return len(utf16.Encode([]rune(s))) }
func lowerCountry(s string) bool {
	return len(s) == 2 && (s[0] >= 'a' && s[0] <= 'z') && (s[1] >= 'a' && s[1] <= 'z')
}
func validLevel(s string) bool {
	switch s {
	case "", "any", "intern", "junior", "mid", "senior", "lead":
		return true
	}
	return false
}
func (q Query) Validate(first bool) (Query, error) {
	q.Keywords = strings.TrimSpace(q.Keywords)
	q.Place = strings.TrimSpace(q.Place)
	q.Country = strings.ToLower(strings.TrimSpace(q.Country))
	if utf16Length(q.Keywords) < 1 || utf16Length(q.Keywords) > 200 || utf16Length(q.Place) > 200 || !lowerCountry(q.Country) || strings.ContainsAny(q.Keywords+q.Place, "\x00\r\n") {
		return Query{}, fmt.Errorf("invalid mobile first-page query")
	}
	if !validLevel(q.Experience) || !validLevel(q.ExperienceTo) || q.PayMin < 0 || q.PayMin > 100000000 {
		return Query{}, fmt.Errorf("invalid search preferences")
	}
	if q.PostedWithin != "any" && q.PostedWithin != "day" && q.PostedWithin != "3days" && q.PostedWithin != "week" && q.PostedWithin != "month" {
		return Query{}, fmt.Errorf("invalid posting age")
	}
	if q.RadiusKM != nil {
		switch *q.RadiusKM {
		case 10, 25, 50, 100, 200:
		default:
			return Query{}, fmt.Errorf("invalid radius")
		}
	}
	return q, nil
}
func (q Query) PostedDays() int {
	switch q.PostedWithin {
	case "day":
		return 1
	case "3days":
		return 3
	case "week":
		return 7
	case "month":
		return 30
	}
	return 0
}

type Pay struct {
	Min      *int   `json:"min"`
	Max      *int   `json:"max"`
	Currency string `json:"currency"`
	Period   string `json:"period"`
}

// FoundPosting is the provider-independent result, before storage.
type FoundPosting struct {
	Source      string     `json:"source"`
	ExternalID  string     `json:"externalId"`
	Title       string     `json:"title"`
	Company     string     `json:"company"`
	Place       string     `json:"place"`
	Remote      *bool      `json:"remote"`
	Salary      string     `json:"salary"`
	Pay         *Pay       `json:"pay,omitempty"`
	PostedAt    *time.Time `json:"postedAt"`
	URL         string     `json:"url"`
	Via         string     `json:"via"`
	Description string     `json:"description"`
	Complete    bool       `json:"complete"`
}

type Page struct {
	Postings          []FoundPosting
	Next              *string
	RemovedByEmployer int
}

type PortalState struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"`
	Found     int     `json:"found"`
	Next      *string `json:"next"`
	Message   *string `json:"message"`
	Problem   string  `json:"problem,omitempty"`
	Employers int     `json:"employers,omitempty"`
}

// ProviderError carries only a category and public message, never request
// query parameters, portal credentials or the server's response body.
type ProviderError struct {
	Problem string
	Message string
}

func (e *ProviderError) Error() string { return e.Message }

type Plan struct {
	Query   Query
	Portals []PortalState
}

type SearchResult struct {
	Status   string `json:"status"`
	Found    int    `json:"found"`
	More     bool   `json:"more,omitempty"`
	Replayed bool   `json:"-"`
}

type Command struct {
	TokenID            string
	ProfileID          string
	RequestKey         string
	PreviousRequestKey string
	Query              *Query
}

type PageResult struct {
	Postings []FoundPosting
	Status   PortalState
	Found    int
}
