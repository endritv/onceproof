package onceproof

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// An invalidation key is scoped to the region in the query. Allow uses the
// shorter report name, so it cannot distinguish the two regions.
func TestAllowedInvalidation(t *testing.T) {
	const effect = "POST https://cache.test/sites/{id}/purge"
	if mode := os.Getenv("ONCEPROOF_INVALIDATION"); mode != "" {
		retryRegion := "east"
		if mode == "stable" {
			retryRegion = "west"
		}
		var replayedRegion string
		StrictFunc(t, func(_ *testing.T, run *Run) func(context.Context) error {
			run.TrustKeys("cache.test")
			if mode == "allowed" || mode == "checked" {
				run.Allow(effect)
			}
			var regions []string
			run.Responses.HandleFunc("POST cache.test/sites/42/purge", func(_ http.ResponseWriter, req *http.Request) {
				regions = append(regions, req.URL.Query().Get("region"))
			})
			run.Check("purge ledger", func() error {
				if len(regions) == 0 || regions[0] != "west" {
					return errors.New("missing initial purge")
				}
				if len(regions) == 2 {
					replayedRegion = regions[1]
				}
				return nil
			})
			if mode == "checked" {
				// Checks sharing a label must both run.
				run.Check("purge ledger", func() error {
					if slices.Contains(regions, "east") {
						return errors.New("retry purged another region")
					}
					return nil
				})
			}

			region, confirmed := "west", false
			return func(ctx context.Context) error {
				if confirmed {
					return nil
				}
				target := "https://cache.test/sites/42/purge?region=" + region
				region = retryRegion
				_, err := post(ctx, run.Client, target, "deployment-1")
				confirmed = err == nil
				return err
			}
		})
		if replayedRegion != retryRegion {
			t.Errorf("fake received replay in %q, want %q", replayedRegion, retryRegion)
		}
		return
	}

	for _, tc := range []struct {
		mode, failure string
	}{
		{"stable", ""},
		{"changed", effect + "   expected 1, got 2"},
		{"allowed", ""},
		{"checked", `Check("purge ledger"): retry purged another region`},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			out, err := runProbe(t, "^TestAllowedInvalidation$", "ONCEPROOF_INVALIDATION="+tc.mode)

			const replay = "TestAllowedInvalidation/crash_after_response_1"
			if !strings.Contains(out, "--- PASS: TestAllowedInvalidation/normal_run (") ||
				!strings.Contains(out, "--- PASS: TestAllowedInvalidation/crash_after_the_function (") ||
				strings.Contains(out, "fake received replay") || strings.Contains(out, "--- SKIP:") {
				t.Fatalf("unexpected replay coverage\n%s", out)
			}
			if tc.failure == "" {
				if err != nil || !strings.Contains(out, "--- PASS: "+replay) {
					t.Fatalf("expected a successful replay, got %v\n%s", err, out)
				}
			} else if err == nil || strings.Count(out, "--- FAIL:") != 2 ||
				!strings.Contains(out, "--- FAIL: "+replay+" (") || !strings.Contains(out, tc.failure) {
				t.Fatalf("expected %q only after the response, got %v\n%s", tc.failure, err, out)
			}
		})
	}
}
