package onceproof_test

import "testing"

// Examples can print the result of a handler but only a test gets a *testing.T
// to run onceproof's baseline and replays.
func TestExamples(t *testing.T) {
	t.Run("Func", checkCharge)
	t.Run("Concurrent", checkReceipt)
}
