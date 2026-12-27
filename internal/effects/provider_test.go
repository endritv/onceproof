package effects

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func keyedWrite() Request {
	return Request{
		Method: "POST",
		URL:    "https://pay.test:8443/private-path?token=private-query",
		Header: http.Header{"Idempotency-Key": {"private-key"}},
		Body:   []byte("private-body"),
	}
}

func TestProviderWarning(t *testing.T) {
	if os.Getenv("ONCEPROOF_WARN") == "1" {
		var log RequestLog
		req := keyedWrite()
		if _, err := log.Count(nil); err != nil {
			t.Fatal(err)
		}
		if _, err := log.Count([]Request{req, req}); err != nil {
			t.Fatal(err)
		}
		log.Log(t)
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.v", "-test.run=^TestProviderWarning$", "-test.gocoverdir="+os.Getenv("GOCOVERDIR"))
	cmd.Env = append(os.Environ(), "ONCEPROOF_WARN=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "assuming") || !strings.Contains(string(out), "TrustKeys") ||
		!strings.Contains(string(out), "IgnoreKeys") || strings.Contains(string(out), "private-") {
		t.Fatalf("expected a safe, actionable warning, got %v\n%s", err, out)
	}
}

func TestProviderPolicy(t *testing.T) {
	const host = "pay.test:8443"
	write := keyedWrite()
	changed := write
	changed.Body = []byte("private-change")
	put := Request{Method: http.MethodPut, URL: write.URL}
	for _, test := range []struct {
		name          string
		trust, ignore string
		sent          []Request
		want          int
		problem       string
	}{
		{"undeclared", "", "", []Request{write, write}, 0, "declare TrustKeys"},
		{"single write", "", "", []Request{write}, 1, ""},
		{"trusted", "PAY.TEST:8443", "", []Request{write, write}, 1, ""},
		{"different body", host, "", []Request{write, changed}, 0, "different request body"},
		{"ignored", "", host, []Request{write, changed}, 2, ""},
		{"another host", "other.test", "", []Request{write, write}, 0, "declare TrustKeys"},
		{"another port", "pay.test", "", []Request{write, write}, 0, "declare TrustKeys"},
		{"conflicting", host, "PAY.test:8443", nil, 0, "cannot both apply"},
		{"unkeyed put", "", "", []Request{put, put}, 1, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var log RequestLog
			log.Strict()
			if test.trust != "" {
				log.TrustKeys(test.trust)
			}
			if test.ignore != "" {
				log.IgnoreKeys(test.ignore)
			}
			var counts map[string]int
			_, err := log.Count(nil)
			if err == nil {
				counts, err = log.Count(test.sent)
			}
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) {
					t.Fatalf("got %v, want %q", err, test.problem)
				}
				if test.problem == "declare TrustKeys" && (!strings.Contains(err.Error(), host) || strings.Contains(err.Error(), "private-")) {
					t.Errorf("expected host only, got %v", err)
				}
				if strings.Contains(err.Error(), "private-key") || strings.Contains(err.Error(), "private-body") || strings.Contains(err.Error(), "private-query") {
					t.Fatalf("got %v, want %q without sensitive data", err, test.problem)
				}
				return
			}
			if err != nil || counts[test.sent[0].Name()] != test.want || log.assumed {
				t.Errorf("got counts %v, error %v, implicit assumption %t", counts, err, log.assumed)
			}
		})
	}
}

func TestSetupKeys(t *testing.T) {
	for _, strict := range []bool{false, true} {
		var log RequestLog
		if strict {
			log.Strict()
		}
		req := keyedWrite()
		sent := []Request{req, req}
		if _, err := log.Count(sent); err != nil {
			t.Fatal(err)
		}
		put := Request{Method: http.MethodPut, URL: req.URL}
		sent = append(sent, put, put)
		if _, err := log.Count(sent); err != nil || log.assumed {
			t.Fatalf("setup or an unkeyed PUT caused a warning or error: %v", err)
		}
		_, err := log.Count(append(sent, req))
		if strict && err == nil || !strict && (!log.assumed || err != nil) {
			t.Fatalf("expected a policy decision for a reused setup key, got %v, implicit %t", err, log.assumed)
		}
	}
}

func TestProviderPolicyCannotBeInferredFromRequestHeaders(t *testing.T) {
	var log RequestLog
	log.Strict()
	log.TrustKeys("pay.test")
	if _, err := log.Count(nil); err != nil {
		t.Fatal(err)
	}
	req := keyedWrite()
	req.URL = "/charge?token=private-query"
	req.Header.Set("Host", "pay.test")
	req.Header["Unused"] = nil

	_, err := log.Count([]Request{req, req})

	if err == nil || !strings.Contains(err.Error(), "cannot assume the provider honours Idempotency-Key") ||
		strings.Contains(err.Error(), "pay.test") || strings.Contains(err.Error(), "private-") {
		t.Errorf("expected an undeclared provider without leaking request details, got %v", err)
	}
}
