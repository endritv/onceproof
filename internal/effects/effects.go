// Package effects counts the work that a run did and compares it with another
// run. The onceproof modules share it.
package effects

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Repeat is work that happened more often after a crash than normally.
type Repeat struct {
	Effect    string
	Want, Got int
	hint      string
}

type Request struct {
	Method, URL string
	Header      http.Header
	Body        []byte
}

// Changes reports whether the request can change something on the server.
func (r Request) Changes() bool {
	// An empty method means GET to net/http.
	return r.Method != "" && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
}

// Direct writes to the header map can bypass Go's canonical casing.
// Multiple values make the key ambiguous.
func (r Request) key() string {
	var key string
	for name, values := range r.Header {
		if !strings.EqualFold(name, "Idempotency-Key") || len(values) == 0 {
			continue
		}
		if len(values) != 1 || key != "" {
			return ""
		}
		key = strings.Trim(values[0], " \t")
		if key == "" {
			return ""
		}
	}

	return key
}

func (r Request) Name() string {
	return r.Method + " " + address(r.URL)
}

// Advice says how to make work safe to repeat, for the effects that contain
// Mark.
type Advice struct{ Mark, Text string }

// RequestMark is in every effect that is an HTTP request.
const RequestMark = "://"

// During returns how often each effect happened during run. count returns how
// often each has happened so far.
func During(count func() (map[string]int, error), run func() error) (map[string]int, error) {
	before, err := count()
	if err != nil {
		return nil, err
	}
	if err := run(); err != nil {
		return nil, err
	}
	effects, err := count()
	if err != nil {
		return nil, err
	}
	for effect, times := range before {
		effects[effect] -= times
	}

	return effects, nil
}

// Compare returns the work that crashed did more often than normal and that
// isn't allowed, in the order of its names.
func Compare(normal, crashed map[string]int, allowed map[string]bool) []Repeat {
	normal, crashed = joinChangedURLs(normal, crashed, allowed), joinChangedURLs(crashed, normal, allowed)

	var repeats []Repeat
	for _, effect := range slices.Sorted(maps.Keys(crashed)) {
		if want, got := normal[effect], crashed[effect]; got > want && !allowed[effect] {
			repeats = append(repeats, Repeat{Effect: effect, Want: want, Got: got})
		}
	}

	return repeats
}

// A seeded slug or email can change the path between runs. Group unmatched
// requests by method, scheme and host to compare their counts.
func joinChangedURLs(counts, other map[string]int, allowed map[string]bool) map[string]int {
	joined := map[string]int{}
	for effect, count := range counts {
		// Grouping first would hide the exact name passed to Allow.
		if allowed[effect] {
			continue
		}
		if _, ok := other[effect]; !ok {
			if scheme := strings.Index(effect, RequestMark); scheme >= 0 {
				host, _, _ := strings.Cut(effect[scheme+len(RequestMark):], "/")
				effect = effect[:scheme+len(RequestMark)] + host + "/..."
			}
		}
		joined[effect] += count
	}

	return joined
}

// CountRequests counts the requests that change something, as a server that
// honours idempotency keys would act on them.
func CountRequests(sent []Request) map[string]int {
	counts, _, _ := new(RequestLog).tally(sent)
	return counts
}

// tally scopes a key to the full target and method. Keep the body of the
// first write so strict checks can compare subsequent writes byte for byte.
func (l *RequestLog) tally(sent []Request) (map[string]int, totals, error) {
	type identity struct{ method, target, key, body string }
	counts, seen := map[string]int{}, map[identity][]byte{}
	var current totals
	uses := map[string]keyUse{}
	for _, request := range sent {
		if !request.Changes() {
			continue
		}
		current.attempts++
		key := request.key()
		trusted, declared := l.policy(request.URL)
		ignored := declared && !trusted
		// Fragments never reach the server. Keep the full path and query.
		target, _, _ := strings.Cut(request.URL, "#")
		active := l.started && current.attempts > l.before.attempts
		name := request.Name()
		if active {
			use := uses[name]
			use.record(target, key, ignored)
			uses[name] = use
		}
		if ignored {
			key = ""
		}
		if key != "" || request.Method == http.MethodPut || request.Method == http.MethodDelete {
			id := identity{method: request.Method, target: target, key: key}
			if key == "" {
				// We assume identical unkeyed PUTs and DELETEs are idempotent.
				id.body = string(request.Body)
			}
			if first, ok := seen[id]; ok {
				// Count sees setup requests again on each snapshot. Only a
				// new attempt that relies on the key needs a provider decision.
				if key != "" && active && !declared {
					if err := l.assumeKey(target); err != nil {
						return nil, totals{}, err
					}
				}
				if (l.checkKeys || l.strict && active) && key != "" && !bytes.Equal(first, request.Body) {
					path, _, _ := strings.Cut(target, "?")
					return nil, totals{}, fmt.Errorf("%s %s reused an Idempotency-Key with a different request body", request.Method, address(path))
				}
				continue
			}
			seen[id] = request.Body
		}
		counts[name]++
		current.effects++
	}

	l.hints = make(map[string]string, len(uses))
	for name, use := range uses {
		l.hints[name] = use.advice()
	}
	return counts, current, nil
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

func Describe(crash string, repeats []Repeat, advice []Advice) string {
	var b strings.Builder
	fmt.Fprintf(&b, "onceproof: a crash after %s repeats work", crash)
	for _, r := range repeats {
		fmt.Fprintf(&b, "\n  %s", r)
	}
	for _, a := range advice {
		if slices.ContainsFunc(repeats, func(r Repeat) bool {
			return (r.hint == "" || r.hint == missingKey) && strings.Contains(r.Effect, a.Mark)
		}) {
			b.WriteString("\n  " + a.Text)
		}
	}

	return b.String()
}
