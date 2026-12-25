package onceproof

import (
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/httpclienttest"
)

// repeat is work that happened more often after a crash than normally.
type repeat struct {
	effect    string
	want, got int
}

// compare returns the work that crashed did more often than normal, in the
// order of its names.
func compare(normal, crashed map[string]int) []repeat {
	normal, crashed = joinChangedURLs(normal, crashed), joinChangedURLs(crashed, normal)

	var repeats []repeat
	for _, effect := range slices.Sorted(maps.Keys(crashed)) {
		if want, got := normal[effect], crashed[effect]; got > want {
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
