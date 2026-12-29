package evidence_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/endritv/onceproof"
	"github.com/endritv/onceproof/internal/probe"
)

func TestEventOptIn(t *testing.T) {
	if os.Getenv("ONCEPROOF_EVENT_CHILD") == "1" {
		onceproof.StrictFunc(t, func(_ *testing.T, r *onceproof.Run) func(context.Context) error {
			r.IgnoreKeys("pay.test")
			accepted := r.Boundary("accepted")
			sent := false
			debits := 0
			r.Responses.HandleFunc("POST pay.test/charges", func(http.ResponseWriter, *http.Request) {
				debits++
			})
			r.Check("ledger", func() error {
				if debits != 1 {
					return fmt.Errorf("ledger has %d debits, want 1", debits)
				}
				return nil
			})
			return func(ctx context.Context) error {
				if sent {
					return nil
				}
				req, err := http.NewRequestWithContext(ctx, "POST", "https://pay.test/charges?token=private-query", strings.NewReader("private-body"))
				if err != nil {
					return err
				}
				req.Header.Set("Idempotency-Key", "private-key")
				response, err := r.Client.Do(req)
				if err != nil {
					return err
				}
				if err := response.Body.Close(); err != nil {
					return err
				}
				accepted()
				sent = true
				return nil
			}
		})
		return
	}

	for _, version := range []string{"", "v2", "v1"} {
		t.Run("version="+version, func(t *testing.T) {
			t.Setenv("ONCEPROOF_EVENTS", version)

			out, err := probe.Run(t, 10*time.Second, "^TestEventOptIn$", "ONCEPROOF_EVENT_CHILD=1")

			if err == nil || !strings.Contains(out, "--- FAIL: TestEventOptIn/crash_after_boundary_accepted_1") ||
				!strings.Contains(out, "ledger has 2 debits, want 1") || !strings.Contains(out, "expected 1, got 2") || strings.Contains(out, "private-") {
				t.Fatalf("expected duplicate payment with private data omitted, got %v\n%s", err, out)
			}
			if version != "v1" {
				if strings.Contains(out, "=== ATTR") {
					t.Errorf("unexpected event for version %q\n%s", version, out)
				}
				return
			}
			if !strings.Contains(out, "=== ATTR  TestEventOptIn onceproof.v1.replays 3") ||
				!strings.Contains(out, "=== ATTR  TestEventOptIn/crash_after_boundary_accepted_1 onceproof.v1.phase after_work") ||
				!strings.Contains(out, "=== ATTR  TestEventOptIn/crash_after_boundary_accepted_1 onceproof.v1.issue check_failed") ||
				!strings.Contains(out, "=== ATTR  TestEventOptIn/crash_after_boundary_accepted_1 onceproof.v1.issue extra_effect") {
				t.Errorf("missing replay count or boundary diagnostics\n%s", out)
			}
		})
	}
}
