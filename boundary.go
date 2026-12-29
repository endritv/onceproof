package onceproof

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/endritv/onceproof/internal/crash"
)

const functionWork = "the function"

// Keep each occurrence a single, unambiguous Go subtest component.
var boundaryName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

type boundaries struct {
	retry  bool
	target string
	hits   map[string]int
	order  []string
}

// Boundary registers a crash point during [Func] or [StrictFunc] setup.
// Give the returned hook to a fake or wrapper. Call it inline on the handler
// goroutine after the operation commits and before returning success:
//
//	accepted := run.Boundary("published")
//
// Each call in the normal delivery gets a separate replay, in observed order.
// Reuse the same hook for repeated operations. The hook does nothing on retry.
// Use unique names starting with an ASCII letter or digit and containing only
// letters, digits, underscores or hyphens. An unused hook fails the baseline.
//
// A boundary does not count effects. Use [Run.Count], [Run.Check] or
// [Run.Snapshot] to observe the result independently. [StrictFunc] rejects
// a boundary with no recorded effects or state assertions in the run.
//
// Register on the setup goroutine and create a fresh hook for each run.
// Never retain a hook beyond that run. Using a nil or zero Run, or calling
// a hook after its parent test ends, panics because no live test can fail.
func (r *Run) Boundary(name string) func() {
	if !r.boundaryActive(name) {
		return func() {}
	}
	r.t.Helper()
	b := &r.boundaries
	if !crash.CalledBy("github.com/endritv/onceproof.prepareMode") {
		r.t.Error("onceproof: register Boundary in setup on the setup goroutine")
		return func() {}
	}
	if !boundaryName.MatchString(name) {
		r.t.Fatalf("onceproof: invalid Boundary name %q, use %s", name, boundaryName)
	}
	if b.hits == nil {
		b.hits = make(map[string]int)
	}
	if _, exists := b.hits[name]; exists {
		r.t.Fatalf("onceproof: Boundary(%q) was registered twice", name)
	}
	b.hits[name] = 0

	return func() {
		if !r.boundaryActive(name) {
			return
		}
		// Both attempts run inside deliver. Only the first can catch a crash.
		if !crash.CalledBy("github.com/endritv/onceproof.(*Run).deliver") {
			r.t.Errorf("onceproof: Boundary(%q) must run on the handler goroutine", name)
			return
		}
		if b.retry || r.worker.State().Crashed {
			return
		}
		b.hits[name]++
		label := fmt.Sprintf("boundary %s %d", name, b.hits[name])
		b.order = append(b.order, label)
		if label == b.target {
			r.worker.Kill()
			panic(crash.Err)
		}
	}
}

// A later run has the same stack frames. Check fixture lifetime before
// touching a retained hook's counters or reporting to a completed subtest.
func (r *Run) boundaryActive(name string) bool {
	if r == nil || r.t == nil {
		panic("onceproof: Boundary requires the Run supplied to setup")
	}
	if r.t.Context().Err() == nil {
		return true
	}
	message := fmt.Sprintf("onceproof: Boundary(%q) used after its run ended", name)
	if r.parent.Context().Err() != nil {
		panic(message)
	}
	r.parent.Error(message)
	return false
}

func (r *Run) observesOutcome(did map[string]int, state map[string]string) bool {
	if len(r.counts) > 0 || len(r.checks) > 0 || len(state) > 0 {
		return true
	}
	// A request that only seeded the fixture has a zero net count.
	for _, count := range did {
		if count > 0 {
			return true
		}
	}
	return false
}

func (b *boundaries) verify(at crash.Point, baseline boundaries, strict bool) error {
	if b.hits == nil && baseline.hits == nil {
		return nil
	}
	names := slices.Sorted(maps.Keys(b.hits))
	if at == (crash.Point{}) {
		for _, name := range names {
			if b.hits[name] == 0 {
				return fmt.Errorf("Boundary(%q) was never reached in the normal run", name)
			}
		}
	} else if strict {
		want := slices.Sorted(maps.Keys(baseline.hits))
		if !slices.Equal(names, want) {
			return fmt.Errorf("boundary registrations changed: got %v, normal run %v", names, want)
		}
		// A crash can truncate a delivery, but it must follow the same path
		// up to that point. A completed first delivery must match in full.
		n, normal := len(b.order), baseline.order
		if n > len(normal) || !slices.Equal(b.order, normal[:n]) || (at.After == functionWork && n != len(normal)) {
			return fmt.Errorf("boundary sequence changed: got %v, normal run %v", b.order, normal)
		}
	}
	return nil
}
