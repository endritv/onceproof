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
	log.Count(sent)
	sent = append(sent, Request{Method: "GET"}, write)
	log.Count(sent) // A workflow step finished.
	log.Count(append(sent, write))
	if log.before != (totals{2, 1}) || log.after != (totals{4, 2}) {
		t.Fatalf("unexpected totals before and after the run: %+v", log)
	}
}
