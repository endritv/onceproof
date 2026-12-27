package effects

import (
	"errors"
	"slices"
	"testing"
)

func TestChecksReportEveryFailureInRegistrationOrder(t *testing.T) {
	var checks Checks
	var called []string
	declined := errors.New("payment declined")
	pending := errors.New("receipt pending")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"charge", declined},
		{"audit", nil},
		{"email", pending},
	} {
		checks.Add(tc.name, func() error {
			called = append(called, tc.name)
			return tc.err
		})
	}
	checks.Add("balance", nil)

	err := checks.Verify()

	want := "Check(\"charge\"): payment declined\nCheck(\"email\"): receipt pending\nCheck(\"balance\") needs a function"
	if !errors.Is(err, declined) || !errors.Is(err, pending) || err.Error() != want {
		t.Errorf("got %v, want both wrapped errors and the missing check in order", err)
	}
	if !slices.Equal(called, []string{"charge", "audit", "email"}) {
		t.Errorf("checks ran in order %q, want charge, audit, email", called)
	}
}
