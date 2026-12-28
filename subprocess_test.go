package onceproof

import (
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/probe"
)

func runProbe(t *testing.T, pattern, setting string, extra ...string) (string, error) {
	t.Helper()
	return probe.Run(t, 10*time.Second, pattern, setting, extra...)
}
