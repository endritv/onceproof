package effects

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// AddCounts adds custom counts without letting them hide automatic effects.
func AddCounts(counts map[string]int, custom map[string]func() int) error {
	for name, count := range custom {
		if _, exists := counts[name]; exists {
			return fmt.Errorf("Count(%q) would hide an effect onceproof counts automatically. Choose another name for the custom count", name)
		}
		counts[name] = count()
	}

	return nil
}

// RequestLog compares the HTTP totals before and after a run. Workflows may
// take extra snapshots between steps. Only the first and last matter here.
type RequestLog struct {
	checkKeys     bool
	strict        bool
	trusted       map[string]bool
	conflict      bool
	assumed       bool
	started       bool
	before, after totals
}

type totals struct{ attempts, effects int }

// CheckKeys requires a stable payload when a write reuses a key.
func (l *RequestLog) CheckKeys() { l.checkKeys = true }

// Strict requires explicit provider policies and matching payloads on replay.
func (l *RequestLog) Strict() { l.strict = true }

// TrustKeys declares that host honours Idempotency-Key.
func (l *RequestLog) TrustKeys(host string) { l.setPolicy(host, true) }

// IgnoreKeys makes writes to host count as if they had no key.
func (l *RequestLog) IgnoreKeys(host string) { l.setPolicy(host, false) }

func (l *RequestLog) setPolicy(host string, trust bool) {
	host = strings.ToLower(host)
	if l.trusted == nil {
		l.trusted = map[string]bool{}
	}
	if previous, ok := l.trusted[host]; ok && previous != trust {
		l.conflict = true
	}
	l.trusted[host] = trust
}

// effectiveKey returns the usable key and whether the provider has an
// explicit policy. Keys on ignored hosts go through the unkeyed path.
func (l *RequestLog) effectiveKey(request Request) (key string, declared bool) {
	key = request.key()
	if key == "" || len(l.trusted) == 0 {
		return key, false
	}
	u, err := url.Parse(request.URL)
	if err != nil || u.Host == "" {
		return key, false
	}
	trust, declared := l.trusted[strings.ToLower(u.Host)]
	if declared && !trust {
		return "", true
	}

	return key, declared
}

// assumeKey handles a repeat whose provider has no declared policy.
func (l *RequestLog) assumeKey(target string) error {
	if !l.strict {
		l.assumed = true
		return nil
	}
	host := "the provider"
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		host = u.Host
	}
	return fmt.Errorf("cannot assume %s honours Idempotency-Key. Please declare TrustKeys(host) or IgnoreKeys(host) in setup", host)
}

// Count returns the effects so far and saves the totals for Log.
func (l *RequestLog) Count(sent []Request) (map[string]int, error) {
	if l.conflict {
		return nil, errors.New("TrustKeys and IgnoreKeys cannot both apply to the same host")
	}
	counts, current, err := l.tally(sent)
	if err != nil {
		return nil, err
	}
	if !l.started {
		l.started, l.before = true, current
	}
	l.after = current

	return counts, nil
}

// Log shows when onceproof counted fewer effects than requests. Never log
// the keys, request bodies or addresses here.
func (l *RequestLog) Log(t *testing.T) {
	t.Helper()
	attempts := l.after.attempts - l.before.attempts
	counted := l.after.effects - l.before.effects
	if attempts > counted {
		t.Logf("onceproof: HTTP write attempts %d, effects counted %d after deduplication", attempts, counted)
		if l.assumed {
			t.Log("onceproof: assuming the provider honours Idempotency-Key. Call TrustKeys(host) or IgnoreKeys(host) in setup.")
		}
	}
}
