package effects

import (
	"net/http"
	"strings"
	"testing"
)

func TestKeyAdvice(t *testing.T) {
	write := func(path string, keys ...string) Request {
		return Request{Method: "POST", URL: "https://pay.test:8443/" + path, Header: http.Header{"idempotency-key": keys}, Body: []byte("private-body")}
	}
	charge := write("charge", "private-first")
	blank := write("charge", "   ")
	changed := write("charge", "private-second")
	for _, tc := range []struct {
		name    string
		ignore  bool
		sent    []Request
		want    string
		suggest bool
	}{
		{"trim and ignore fragments", true, []Request{charge, write("charge#step", " private-first\t")}, "same key was sent more than once", false},
		{"ignored and absent", true, []Request{blank, blank}, "IgnoreKeys", false},
		{"ambiguous header", false, []Request{charge, write("charge", "a", "b")}, missingKey, true},
		{"blank", false, []Request{blank, blank}, missingKey, true},
		{"new key", false, []Request{charge, changed}, "different keys", false},
		{"different queries", false, []Request{charge, write("charge?token=private-query", "private-second")}, checkTarget, false},
		{"different IDs", false, []Request{write("orders/10", "private-first"), write("orders/11", "private-second")}, checkTarget, false},
		{"trusted retry", false, []Request{charge, charge}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log RequestLog
			if tc.ignore {
				log.IgnoreKeys("PAY.TEST:8443")
			} else {
				log.TrustKeys("pay.test:8443")
			}
			setup := []Request{write("charge", "private-seed")}
			if _, err := log.Count(setup); err != nil {
				t.Fatal(err)
			}
			if _, err := log.Count(append(setup, tc.sent[0])); err != nil {
				t.Fatal(err)
			}

			counts, err := log.Count(append(setup, tc.sent...))
			if err != nil {
				t.Fatal(err)
			}
			counts[setup[0].Name()]--
			repeats := log.Repeats(map[string]int{tc.sent[0].Name(): 1}, counts, nil)

			if tc.want == "" {
				if len(repeats) != 0 {
					t.Errorf("unexpected repeat %v", repeats)
				}
				return
			}
			if len(repeats) != 1 || repeats[0].Got != 2 {
				t.Fatalf("expected two writes, got %v", repeats)
			}
			got := Describe("payment", repeats, []Advice{{RequestMark, "send a key"}})
			if !strings.Contains(got, tc.want) || strings.Contains(got, "private-") || strings.Contains(got, "send a key") != tc.suggest {
				t.Errorf("expected %q without private data, got %s", tc.want, got)
			}
		})
	}
}

func TestGroupedRequestAdvice(t *testing.T) {
	var log RequestLog
	repeats := log.Repeats(map[string]int{"POST https://pay.test/red": 1}, map[string]int{"POST https://pay.test/blue": 2}, nil)
	if len(repeats) != 1 || !strings.Contains(repeats[0].String(), checkTarget) {
		t.Fatalf("expected target advice for a grouped path, got %v", repeats)
	}
}
