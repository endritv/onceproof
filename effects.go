package onceproof

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
)

// repeat is work that happened more often after a crash than normally.
type repeat struct {
	effect    string
	want, got int
}

// The effects that aren't requests start with one of these.
const (
	emailPrefix = "email "
	rowPrefix   = "row in "
)

// effectsOf returns how often each effect happened during run. What setup did
// before it doesn't count.
func (a *App) effectsOf(run func() error) (map[string]int, error) {
	before, err := a.effects()
	if err != nil {
		return nil, err
	}
	if err := run(); err != nil {
		return nil, err
	}
	effects, err := a.effects()
	if err != nil {
		return nil, err
	}
	for effect, count := range before {
		effects[effect] -= count
	}

	return effects, nil
}

// effects returns how often each effect has happened so far.
func (a *App) effects() (map[string]int, error) {
	effects := countRequests(a.HTTP.Sent())
	a.countEmails(effects)
	if err := a.countRows(effects); err != nil {
		return nil, err
	}
	for name, count := range a.counts {
		effects[name] = count()
	}

	return effects, nil
}

// countEmails adds the sent and queued emails to effects. Emails with one ID
// count once, because a provider that honours the ID delivers only the first.
func (a *App) countEmails(effects map[string]int) {
	emails := a.Mail.Emails()
	for _, queued := range a.Mail.QueuedEmails() {
		emails = append(emails, queued.Email)
	}
	seen := map[string]bool{}
	for _, email := range emails {
		if email.ID != "" && seen[email.ID] {
			continue
		}
		seen[email.ID] = true
		effects[emailPrefix+email.MailableName]++
	}
}

// countRows adds the rows of every table in the default database to effects.
// Tables with one name in several PostgreSQL schemas count together.
func (a *App) countRows(effects map[string]int) error {
	ctx := a.Context()
	if !hasDatabase(ctx) {
		return nil
	}
	tables, err := db.From(ctx).Schema().Tables(ctx)
	if err != nil {
		return fmt.Errorf("listing the tables: %w", err)
	}
	for _, table := range tables {
		rows, err := db.Table(table.Schema + "." + table.Name).Count(ctx)
		if err != nil {
			return fmt.Errorf("counting the rows of %s: %w", table.Name, err)
		}
		effects[rowPrefix+table.Name] += rows
	}

	return nil
}

// compare returns the work that crashed did more often than normal and that
// isn't allowed, in the order of its names.
func compare(normal, crashed map[string]int, allowed map[string]bool) []repeat {
	normal, crashed = joinChangedURLs(normal, crashed), joinChangedURLs(crashed, normal)

	var repeats []repeat
	for _, effect := range slices.Sorted(maps.Keys(crashed)) {
		if want, got := normal[effect], crashed[effect]; got > want && !allowed[effect] {
			repeats = append(repeats, repeat{effect, want, got})
		}
	}

	return repeats
}

// joinChangedURLs returns counts with the requests that other lacks counted
// together for each host. Seeded data differs between runs, so an address with
// a seeded slug or email is a new one in every run.
func joinChangedURLs(counts, other map[string]int) map[string]int {
	joined := map[string]int{}
	for effect, count := range counts {
		if _, ok := other[effect]; !ok {
			if scheme := strings.Index(effect, "://"); scheme >= 0 {
				host, _, _ := strings.Cut(effect[scheme+3:], "/")
				effect = effect[:scheme+3] + host + "/..."
			}
		}
		joined[effect] += count
	}

	return joined
}

// countRequests counts the requests that change something, as a server that
// honours idempotency keys would act on them.
func countRequests(sent []*httpclienttest.Request) map[string]int {
	counts, seen := map[string]int{}, map[string]bool{}
	for _, request := range sent {
		identity := ""
		switch request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			continue
		case http.MethodPut, http.MethodDelete:
			// Sending the same one again changes nothing.
			identity = request.URL + "\n" + string(request.Body)
		}
		if key := request.Header.Get("Idempotency-Key"); key != "" {
			identity = request.URL + "\n" + key
		}
		if identity != "" {
			identity = request.Method + " " + identity
			if seen[identity] {
				continue
			}
			seen[identity] = true
		}
		counts[request.Method+" "+address(request.URL)]++
	}

	return counts
}

// generatedID matches a path segment that is a number, a UUID or a ULID.
var generatedID = regexp.MustCompile(`^([0-9]+|[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|[0-7][0-9A-HJKMNP-TV-Z]{25})$`)

// address returns rawURL without its query, and with {id} in place of
// generated IDs, which differ between runs.
func address(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	segments := strings.Split(u.EscapedPath(), "/")
	for i, segment := range segments {
		if generatedID.MatchString(segment) {
			segments[i] = "{id}"
		}
	}

	return u.Scheme + "://" + u.Host + strings.Join(segments, "/")
}
