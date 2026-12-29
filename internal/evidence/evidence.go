// Package evidence keeps retry metadata separate from Go's test verdict.
package evidence

import (
	"os"
	"strconv"
	"testing"
)

// Keep runtime strings such as URLs and callback errors out of attributes.
type phase string
type issue string

func Phase(t *testing.T, value phase) {
	emit(t, "phase", string(value))
}

func Issue(t *testing.T, value issue) {
	emit(t, "issue", string(value))
}

func Replays(t *testing.T, count int) {
	emit(t, "replays", strconv.Itoa(count))
}

func emit(t *testing.T, key, value string) {
	if os.Getenv("ONCEPROOF_EVENTS") == "v1" {
		t.Attr("onceproof.v1."+key, value)
	}
}
