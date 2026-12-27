package onceproof

import (
	"errors"
	"strings"
)

// LoseResponse makes Client return a timeout for the first successful write
// matching method and target after setup. Call it in setup, for example:
//
//	run.LoseResponse("POST", "https://pay.test/charges")
//
// The target is the exact URL including any query, without its fragment.
// The fake handler runs and the request counts. For a 2xx response the
// caller gets an error matching context.DeadlineExceeded instead of the
// reply, without cancelling its context. No crash is scheduled for that
// reply. The test fails if the timeout never fires.
//
// This also happens on the normal run. Use [Run.Check] on the fake provider's
// ledger to catch a duplicate caused by an inline retry even in that run.
func (r *Run) LoseResponse(method, target string) {
	target, _, _ = strings.Cut(target, "#")
	loss := &responseLoss{method: method, target: target}
	rec := r.requests
	rec.mu.Lock()
	rec.losses = append(rec.losses, loss)
	rec.mu.Unlock()

	r.Check("LoseResponse", func() error {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if !loss.used {
			return errors.New("no matching write returned a 2xx response")
		}
		return nil
	})
}

type responseLoss struct {
	method, target string
	used           bool
}

func (r *recorder) lose(method, target string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active {
		return false
	}

	target, _, _ = strings.Cut(target, "#")
	for _, loss := range r.losses {
		if !loss.used && loss.method == method && loss.target == target {
			loss.used = true
			return true
		}
	}

	return false
}
