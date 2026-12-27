package onceproof

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCountRegistration(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_COUNTER"); mode != "" {
		check := Func
		switch mode {
		case "StrictFunc", "distinct":
			check = StrictFunc
		case "Concurrent":
			check = Concurrent
		case "StrictConcurrent":
			check = StrictConcurrent
		}
		check(t, func(t *testing.T, run *Run) func(context.Context) error {
			var sends atomic.Int32
			run.Count("receipt", func() int { return int(sends.Load()) })
			switch mode {
			case "distinct":
				run.Count("audit", func() int { return 0 })
			case "nil":
				run.Count("audit", nil)
			case "blank":
				run.Count(" \t", func() int { return 0 })
			default:
				// A second fake with the same label used to hide the real sends.
				run.Count("receipt", func() int { return 0 })
			}
			t.Log("setup continued")
			return func(context.Context) error {
				sends.Add(1)
				return nil
			}
		})
		return
	}

	for _, mode := range []string{"Func", "StrictFunc", "Concurrent", "StrictConcurrent", "nil", "blank"} {
		t.Run(mode, func(t *testing.T) {
			want := `Count("receipt") was registered twice`
			switch mode {
			case "nil":
				want = `Count("audit") needs a callback`
			case "blank":
				want = "Count needs a nonblank name"
			}

			out, err := runProbe(t, "^TestCountRegistration$", "ONCEPROOF_COUNTER="+mode)

			if err == nil || !strings.Contains(out, "--- FAIL: TestCountRegistration/normal_run") ||
				!strings.Contains(out, "onceproof: "+want) || strings.Contains(out, "setup continued") ||
				strings.Contains(out, "panic:") || strings.Contains(out, "SKIP") {
				t.Fatalf("want setup failure %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestDistinctCountersPreserveDuplicates(t *testing.T) {
	out, err := runProbe(t, "^TestCountRegistration$", "ONCEPROOF_COUNTER=distinct")

	if err == nil || !strings.Contains(out, "--- FAIL: TestCountRegistration/crash_after_the_function") ||
		!strings.Contains(out, "receipt   expected 1, got 2") || strings.Contains(out, "panic:") ||
		strings.Contains(out, "SKIP") {
		t.Fatalf("want the duplicated receipt on replay, got %v\n%s", err, out)
	}
}
