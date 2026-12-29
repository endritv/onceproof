package effects

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"testing"
)

func TestCountRequests(t *testing.T) {
	keyed := func(key string) http.Header { return http.Header{"Idempotency-Key": {key}} }
	for _, test := range []struct {
		name string
		sent []Request
		want map[string]int
	}{
		{"the same POST twice", []Request{{Method: "POST", URL: "https://pay.test/a"}, {Method: "POST", URL: "https://pay.test/a"}}, map[string]int{"POST https://pay.test/a": 2}},
		{"one key", []Request{{Method: "POST", URL: "https://pay.test/a", Header: keyed("1")}, {Method: "POST", URL: "https://pay.test/a", Header: keyed("1")}}, map[string]int{"POST https://pay.test/a": 1}},
		{"two keys", []Request{{Method: "POST", URL: "https://pay.test/a", Header: keyed("1")}, {Method: "POST", URL: "https://pay.test/a", Header: keyed("2")}}, map[string]int{"POST https://pay.test/a": 2}},
		{"one key for two addresses", []Request{{Method: "POST", URL: "https://pay.test/a", Header: keyed("1")}, {Method: "POST", URL: "https://pay.test/b", Header: keyed("1")}}, map[string]int{"POST https://pay.test/a": 1, "POST https://pay.test/b": 1}},
		{"reads", []Request{{Method: "GET", URL: "https://pay.test/a"}, {Method: "HEAD", URL: "https://pay.test/a"}, {Method: "OPTIONS", URL: "https://pay.test/a"}}, map[string]int{}},
		{"the same PUT twice", []Request{{Method: "PUT", URL: "https://pay.test/a", Body: []byte("1")}, {Method: "PUT", URL: "https://pay.test/a", Body: []byte("1")}}, map[string]int{"PUT https://pay.test/a": 1}},
		{"two different PUTs", []Request{{Method: "PUT", URL: "https://pay.test/a", Body: []byte("1")}, {Method: "PUT", URL: "https://pay.test/a", Body: []byte("2")}}, map[string]int{"PUT https://pay.test/a": 2}},
		{"generated IDs and queries", []Request{
			{Method: "POST", URL: "https://pay.test/users/7/pay?at=1"},
			{Method: "POST", URL: "https://pay.test/users/01890a5d-ac96-774b-bcce-b302099a8057/pay"},
			{Method: "POST", URL: "https://pay.test/users/01ARZ3NDEKTSV4RRFFQ69G5FAV/pay"},
		}, map[string]int{"POST https://pay.test/users/{id}/pay": 3}},
		{"an address that isn't a URL", []Request{{Method: "POST", URL: "http://[broken"}}, map[string]int{"POST http://[broken": 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := CountRequests(test.sent); !maps.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	for _, test := range []struct {
		name            string
		normal, crashed map[string]int
		allowed         map[string]bool
		want            []Repeat
	}{
		{"nothing repeated", map[string]int{"text": 1}, map[string]int{"text": 1}, nil, nil},
		{"less after a crash", map[string]int{"text": 2}, map[string]int{"text": 1}, nil, nil},
		{"in the order of their names", map[string]int{"a": 1}, map[string]int{"c": 1, "a": 2, "b": 1}, nil, []Repeat{{Effect: "a", Want: 1, Got: 2}, {Effect: "b", Want: 0, Got: 1}, {Effect: "c", Want: 0, Got: 1}}},
		{"allowed", map[string]int{"a": 1, "b": 1}, map[string]int{"a": 2, "b": 2}, map[string]bool{"a": true}, []Repeat{{Effect: "b", Want: 1, Got: 2}}},
		{"allowed only on retry", nil, map[string]int{"POST https://hooks.test/retried": 1}, map[string]bool{"POST https://hooks.test/retried": true}, nil},
		{"another path on the same host", nil, map[string]int{"POST https://hooks.test/retried": 1, "POST https://hooks.test/charge": 1}, map[string]bool{"POST https://hooks.test/retried": true}, []Repeat{{Effect: "POST https://hooks.test/...", Want: 0, Got: 1}}},
		{"a grouped address is allowed", map[string]int{"POST https://blog.test/red": 1}, map[string]int{"POST https://blog.test/blue": 2}, map[string]bool{"POST https://blog.test/...": true}, nil},
		{"an address that changes", map[string]int{"POST https://blog.test/red": 1}, map[string]int{"POST https://blog.test/blue": 1}, nil, nil},
		{"an address that changes and repeats", map[string]int{"POST https://blog.test/red": 1}, map[string]int{"POST https://blog.test/blue": 2}, nil, []Repeat{{Effect: "POST https://blog.test/...", Want: 1, Got: 2}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Compare(test.normal, test.crashed, test.allowed); !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestDuring(t *testing.T) {
	texts := 3
	count := func() (map[string]int, error) { return map[string]int{"text": texts}, nil }
	got, err := During(count, func() error { texts++; return nil })
	if err != nil || got["text"] != 1 {
		t.Errorf("got %v and the error %v, want 1 text", got, err)
	}

	broken := errors.New("broken")
	if _, err := During(count, func() error { return broken }); !errors.Is(err, broken) {
		t.Errorf("got the error %v from run", err)
	}
	calls := 0
	for _, failAt := range []int{1, 2} {
		calls = 0
		_, err := During(func() (map[string]int, error) {
			if calls++; calls == failAt {
				return nil, broken
			}
			return map[string]int{}, nil
		}, func() error { return nil })
		if !errors.Is(err, broken) {
			t.Errorf("got the error %v from count %d", err, failAt)
		}
	}
}

func TestDescribe(t *testing.T) {
	advice := []Advice{{RequestMark, "Request: send a key."}, {"email ", "Email: set its ID."}}
	for _, test := range []struct {
		name    string
		repeats []Repeat
		want    string
	}{
		{"one advice for two requests", []Repeat{{Effect: "POST https://pay.test/a", Want: 1, Got: 2}, {Effect: "POST https://pay.test/b", Want: 0, Got: 1}}, "onceproof: a crash after paying repeats work\n  POST https://pay.test/a   expected 1, got 2\n  POST https://pay.test/b   expected 0, got 1\n  Request: send a key."},
		{"no advice for a custom count", []Repeat{{Effect: "text message", Want: 1, Got: 2}}, "onceproof: a crash after paying repeats work\n  text message   expected 1, got 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Describe("paying", test.repeats, advice); got != test.want {
				t.Errorf("got\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}
