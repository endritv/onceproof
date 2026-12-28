package laravelgo

import (
	"testing"
	"time"

	"github.com/endritv/onceproof/internal/probe"
)

func runProbe(t *testing.T, pattern, setting string) (string, error) {
	t.Helper()
	return probe.Run(t, time.Minute, pattern, setting)
}
