package replay

import (
	"context"
	"testing"

	"github.com/endritv/onceproof"
)

func TestOnceproof(t *testing.T) {
	onceproof.StrictFunc(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
		f := setup(t)
		run.Responses.Handle("/", f)
		run.TrustKeys("shop.test")
		run.Check("order", f.check)
		return f.worker(run.Client)
	})
}
