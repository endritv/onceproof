package effects

import (
	"maps"
	"net/http"
	"strings"
	"testing"
)

func TestCustomNames(t *testing.T) {
	counts := map[string]int{"POST https://pay.test/charges": 2}
	if err := AddCounts(counts, map[string]func() int{"declines": func() int { return 1 }}); err != nil {
		t.Fatal(err)
	}
	err := AddCounts(counts, map[string]func() int{"POST https://pay.test/charges": func() int { return 0 }})
	if err == nil || !strings.Contains(err.Error(), "POST https://pay.test/charges") {
		t.Fatalf("missing count conflict, got %v", err)
	}
	if !maps.Equal(counts, map[string]int{"POST https://pay.test/charges": 2, "declines": 1}) {
		t.Errorf("unexpected counts: %v", counts)
	}
}

func TestRequestLogExcludesSetupAndReads(t *testing.T) {
	var log RequestLog
	write := Request{Method: "POST", URL: "https://pay.test/charges", Header: http.Header{"Idempotency-Key": {"order-1"}}}
	setup := Request{Method: "PUT", URL: "https://pay.test/accounts"}
	sent := []Request{setup, setup}
	if _, err := log.Count(sent); err != nil {
		t.Fatal(err)
	}
	// A workflow step finished.
	sent = append(sent, Request{Method: "GET"}, write)
	if _, err := log.Count(sent); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Count(append(sent, write)); err != nil {
		t.Fatal(err)
	}
	if log.before != (totals{2, 1}) || log.after != (totals{4, 2}) {
		t.Fatalf("unexpected totals before and after the run: %+v", log)
	}
}

func TestCheckKeys(t *testing.T) {
	const target = "https://pay.test/orders/10?token=hidden"
	write := Request{Method: "POST", URL: target, Header: http.Header{"Idempotency-Key": {"private-key"}}, Body: []byte("secret-one")}
	other := write
	other.Body = []byte("secret-two")
	for _, test := range []struct {
		name             string
		change           func(*Request)
		strict, conflict bool
	}{
		{"default", nil, false, false},
		{"changed body", nil, true, true},
		{"empty body", func(r *Request) { r.Body = nil }, true, true},
		{"same body", func(r *Request) { r.Body = []byte("secret-one") }, true, false},
		{"fragment", func(r *Request) { r.URL += "#retry" }, true, true},
		{"different query", func(r *Request) { r.URL += "&account=2" }, true, false},
		{"different generated ID", func(r *Request) { r.URL = "https://pay.test/orders/11?token=hidden" }, true, false},
		{"different method", func(r *Request) { r.Method = "PUT" }, true, false},
		{"different key", func(r *Request) { r.Header = http.Header{"Idempotency-Key": {"next-key"}} }, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var log RequestLog
			if test.strict {
				log.CheckKeys()
			}
			next := other
			if test.change != nil {
				test.change(&next)
			}
			_, err := log.Count([]Request{write, next})
			if test.conflict {
				const want = "POST https://pay.test/orders/{id} reused an Idempotency-Key with a different request body"
				if err == nil || err.Error() != want {
					t.Errorf("got %v, want %q", err, want)
				}
			} else if err != nil {
				t.Error(err)
			}
		})
	}
}

func TestIgnoreKeys(t *testing.T) {
	var log RequestLog
	log.CheckKeys()
	log.IgnoreKeys("PAY.test:8443")
	log.IgnoreKeys("hooks.test")
	var sent []Request
	for _, host := range []string{"pay.test:8443", "pay.test", "sub.pay.test:8443", "hooks.test"} {
		req := Request{Method: "POST", URL: "https://" + host + "/charge", Header: http.Header{"Idempotency-Key": {"key"}}}
		sent = append(sent, req, req)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		req := Request{Method: method, URL: "https://hooks.test/state", Header: http.Header{"Idempotency-Key": {"key"}}, Body: []byte("pending")}
		sent = append(sent, req, req)
		req.Body = []byte("paid")
		sent = append(sent, req)
	}
	want := map[string]int{
		"POST https://pay.test:8443/charge":     2,
		"POST https://pay.test/charge":          1,
		"POST https://sub.pay.test:8443/charge": 1,
		"POST https://hooks.test/charge":        2,
		"PUT https://hooks.test/state":          2,
		"DELETE https://hooks.test/state":       2,
	}
	if got, err := log.Count(sent); err != nil || !maps.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}
