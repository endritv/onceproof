package onceproof

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestBoundaryLifetime(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_BOUNDARY_LIFETIME"); mode != "" {
		var retained *Run
		var publish func()
		StrictFunc(t, func(t *testing.T, r *Run) func(context.Context) error {
			retained = r
			publish = r.Boundary("published")
			if mode == "cleanup" {
				t.Cleanup(publish)
			}
			commits := 0
			r.Count("events", func() int { return commits })
			return func(context.Context) error {
				if commits == 0 {
					commits++
					publish()
				}
				return nil
			}
		})

		switch mode {
		case "registration":
			retained.Boundary("late")
		case "after return":
			publish()
		case "reused fake":
			// A second relay has a fresh save hook but a broker left over
			// from the previous fixture. Both handlers have a deliver frame.
			StrictFunc(t, func(_ *testing.T, r *Run) func(context.Context) error {
				save := r.Boundary("saved")
				sent, commits := false, 0
				r.Count("events", func() int { return commits })
				return func(context.Context) error {
					if !sent {
						save()
						commits++
						publish()
						sent = true
					}
					return nil
				}
			})
		}
		return
	}

	for _, test := range []struct{ mode, name string }{
		{"reused fake", "published"},
		{"after return", "published"},
		{"cleanup", "published"},
		{"registration", "late"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			out, err := runProbe(t, "^TestBoundaryLifetime$", "ONCEPROOF_BOUNDARY_LIFETIME="+test.mode)

			want := `onceproof: Boundary("` + test.name + `") used after its run ended`
			if err == nil || !strings.Contains(out, want) || !strings.Contains(out, "--- FAIL: TestBoundaryLifetime (") ||
				!strings.Contains(out, "--- PASS: TestBoundaryLifetime/crash_after_boundary_published_1 (") || strings.Contains(out, "panic:") {
				t.Fatalf("want stale fixture error %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestBoundaryWithoutLiveTest(t *testing.T) {
	t.Run("expired", func(t *testing.T) {
		var expired func()
		t.Run("owner", func(t *testing.T) {
			Func(t, func(_ *testing.T, run *Run) func(context.Context) error {
				expired = run.Boundary("published")
				return func(context.Context) error {
					expired()
					return nil
				}
			})
		})
		if expired == nil {
			t.Skip("owner was filtered out")
		}

		defer func() {
			if got := recover(); got != `onceproof: Boundary("published") used after its run ended` {
				t.Errorf("expected expired fixture diagnostic, got %v", got)
			}
		}()
		expired()
	})

	for _, test := range []struct {
		name string
		run  *Run
	}{
		{"nil", nil},
		{"zero", new(Run)},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != "onceproof: Boundary requires the Run supplied to setup" {
					t.Errorf("expected invalid fixture diagnostic, got %v", got)
				}
			}()
			test.run.Boundary("published")
		})
	}
}
