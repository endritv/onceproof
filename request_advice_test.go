package onceproof

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRequestAdvice(t *testing.T) {
	if mode := os.Getenv("ONCEPROOF_ADVICE"); mode != "" {
		check := StrictFunc
		if mode == "pair" {
			check = StrictConcurrent
		}
		check(t, func(t *testing.T, r *Run) func(context.Context) error {
			r.IgnoreKeys("PAY.TEST:8443")
			r.TrustKeys("pay.test")
			key := "private-first"
			return func(ctx context.Context) error {
				if _, err := post(ctx, r.Client, "https://pay.test:8443/charge?token=private-query", "private-stable"); err != nil {
					return err
				}
				if mode != "mixed" {
					return nil
				}
				_, err := post(ctx, r.Client, "https://pay.test/notify", key)
				key = "private-second"
				return err
			}
		})
		return
	}
	for _, mode := range []string{"ignored", "pair", "mixed"} {
		t.Run(mode, func(t *testing.T) {
			out, err := runProbe(t, "^TestRequestAdvice$", "ONCEPROOF_ADVICE="+mode)
			if err == nil || !strings.Contains(out, "POST https://pay.test:8443/charge   expected 1, got 2\n") ||
				!strings.Contains(out, "same key was sent more than once") || !strings.Contains(out, "IgnoreKeys") ||
				strings.Contains(out, "Request: send") || strings.Contains(out, "private-") {
				t.Fatalf("want an ignored retry without exposing the key or suggesting a header, got %v\n%s", err, out)
			}
			if strings.Contains(out, "different keys") != (mode == "mixed") {
				t.Errorf("wrong diagnosis for a second host\n%s", out)
			}
		})
	}
}
