package effects

import (
	"fmt"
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
	ignored       map[string]bool
	started       bool
	before, after totals
}

type totals struct{ attempts, effects int }

// CheckKeys requires a stable payload when a write reuses a key.
func (l *RequestLog) CheckKeys() { l.checkKeys = true }

// IgnoreKeys makes writes to host count as if they had no key.
func (l *RequestLog) IgnoreKeys(host string) {
	if l.ignored == nil {
		l.ignored = map[string]bool{}
	}
	l.ignored[strings.ToLower(host)] = true
}

// Count returns the effects so far and saves the totals for Log.
func (l *RequestLog) Count(sent []Request) (map[string]int, error) {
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
	}
}
