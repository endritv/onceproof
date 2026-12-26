package effects

import (
	"maps"
	"net/http"
	"testing"
)

func TestRequestIdentity(t *testing.T) {
	const target = "https://pay.test/charges"
	post := func(suffix string, keys ...string) Request {
		return Request{Method: http.MethodPost, URL: target + suffix, Header: http.Header{"Idempotency-Key": keys}}
	}
	lower := Request{Method: http.MethodPost, URL: target, Header: http.Header{"idempotency-key": {"order-1"}}}
	for _, test := range []struct {
		name        string
		first, next Request
		want        int
	}{
		{"spaces and tabs only", post("", " \t "), post("", " \t "), 2},
		{"outer whitespace", post("", " order-1\t"), post("", "order-1"), 1},
		{"inner whitespace", post("", "order 1"), post("", "order1"), 2},
		{"header case", lower, post("", "order-1"), 1},
		{"ambiguous keys", post("", "a", "b"), post("", "a", "b"), 2},
		{"fragment", post("#first", "1"), post("#retry", "1"), 1},
		{"query", post("?account=1", "1"), post("?account=2", "1"), 2},
		{"escaped hash in query", post("?ref=%23x", "1"), post("?ref=%23y", "1"), 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			sent := []Request{test.first, test.next}
			want := map[string]int{"POST " + target: test.want}
			if got := CountRequests(sent); !maps.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestRequestBodyAndKeyAreDistinct(t *testing.T) {
	const target = "https://pay.test/state"
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			first := Request{Method: method, URL: target, Body: []byte("pending")}
			next := Request{Method: method, URL: target, Header: http.Header{"Idempotency-Key": {"pending"}}, Body: []byte("paid")}
			want := map[string]int{method + " " + target: 2}
			if got := CountRequests([]Request{first, next, first, next}); !maps.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
