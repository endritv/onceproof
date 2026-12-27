// Package crash simulates a worker that dies right after a response. The
// onceproof modules share it.
package crash

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
)

// Err is what a simulated crash panics with, and what a dead worker's writes
// fail with. A panic makes database transactions roll back, as they do when a
// worker really dies. [runtime.Goexit] leaves them open.
var Err = errors.New("onceproof: simulated crash")

// Turns gives each response of a normal run its turn to be crashed after, one
// in each later run. It goes by request and not by position, because requests
// sent at the same time finish in any order.
type Turns struct {
	strict bool
	normal map[string]int
	taken  map[string]bool
}

// Worker does the work of one run and can crash once.
type Worker struct {
	// recoverer starts the name of the functions that recover a crash.
	recoverer string

	// mu guards the fields below, because a worker can do several things at
	// the same time.
	mu      sync.Mutex
	turns   *Turns
	working bool
	seen    map[string]int
	state   State
}

// State is what happened to a worker.
type State struct {
	// Crashed is set once the worker crashed, and Dead until it's replaced.
	Crashed, Dead bool
	// After is the request whose response the worker crashed after.
	After string
	// Missed is the request whose response it should have crashed after, but
	// couldn't, because nothing would have recovered the panic.
	Missed string
}

// NewWorker returns a worker for code that is called by a function whose full
// name starts with recoverer, which recovers panics.
func NewWorker(recoverer string) *Worker {
	return &Worker{recoverer: recoverer, seen: map[string]int{}}
}

// Start makes the worker follow responses from now on. It crashes after the
// next one in turns, or never if turns is nil.
func (w *Worker) Start(turns *Turns) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.working, w.turns = true, turns
}

// Turns returns a turn for each response that the worker got.
func (w *Worker) Turns() *Turns {
	w.mu.Lock()
	defer w.mu.Unlock()

	return &Turns{normal: w.seen, taken: map[string]bool{}}
}

// Len returns the number of responses to crash after.
func (t *Turns) Len() int {
	total := 0
	for _, count := range t.normal {
		total += count
	}

	return total
}

// Responded tells the worker about the response to a request that changes
// something, such as "POST https://pay.test/charges". It panics if the worker
// crashes here.
func (w *Worker) Responded(request string) {
	if w.crashesAfter(request, CalledBy(w.recoverer)) {
		panic(Err)
	}
}

func (w *Worker) crashesAfter(request string, recovers bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.working {
		return false
	}
	// An additional write in a replay can't take a baseline response's turn.
	if w.turns != nil && w.turns.strict && w.seen[request] >= w.turns.normal[request] {
		return false
	}
	if w.turns != nil && w.turns.normal[request] == 0 {
		// Its address holds seeded data, which differs in every run.
		request = strings.Join(append(strings.SplitN(request, "/", 4)[:3], "..."), "/")
	}
	w.seen[request]++
	turn := fmt.Sprintf("%s %d", request, w.seen[request])
	if w.turns == nil || w.state.Crashed || w.state.Missed != "" || w.turns.taken[turn] {
		return false
	}
	w.turns.taken[turn] = true
	if !recovers {
		w.state.Missed = request
		return false
	}
	w.state = State{Crashed: true, Dead: true, After: request}

	return true
}

// CalledBy reports whether a function whose full name starts with name is
// running on this goroutine.
func CalledBy(name string) bool {
	pcs := make([]uintptr, 64)
	for skip := 2; ; skip += len(pcs) {
		n := runtime.Callers(skip, pcs)
		if n == 0 {
			return false
		}
		frames := runtime.CallersFrames(pcs[:n])
		for more := true; more; {
			var frame runtime.Frame
			frame, more = frames.Next()
			if strings.HasPrefix(frame.Function, name) {
				return true
			}
		}
	}
}

// Kill makes the worker crash where it is.
func (w *Worker) Kill() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.Crashed, w.state.Dead = true, true
}

// Replace puts a new worker in the place of a dead one.
func (w *Worker) Replace() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.Dead = false
}

// State returns what happened to the worker so far.
func (w *Worker) State() State {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.state
}

// Recovered explains why a run can't be judged when the code under test
// recovered the crash.
func (s State) Recovered() error {
	return fmt.Errorf("the code under test recovered from the simulated crash after the response to %s and kept working, which it couldn't after a real one", s.After)
}
