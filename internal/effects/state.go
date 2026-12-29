package effects

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/endritv/onceproof/internal/evidence"
)

// Snapshots reads only explicitly selected state. Values can contain private
// customer data. Reports must identify a check solely by its name.
type Snapshots struct {
	readers map[string]func() (string, error)
	err     error
}

func (s *Snapshots) Add(name string, read func() (string, error)) {
	if s.readers == nil {
		s.readers = make(map[string]func() (string, error))
	}
	switch {
	case name == "" || read == nil:
		s.err = fmt.Errorf("a snapshot needs a name and a reader")
	case s.readers[name] != nil:
		s.err = fmt.Errorf("Snapshot(%q) was registered twice", name)
	default:
		s.readers[name] = read
	}
}

// Read captures values before the subtest's database transaction closes.
func (s *Snapshots) Read() (map[string]string, error) {
	if s.err != nil || len(s.readers) == 0 {
		return nil, s.err
	}
	state := make(map[string]string, len(s.readers))
	for _, name := range slices.Sorted(maps.Keys(s.readers)) {
		value, err := s.readers[name]()
		if err != nil {
			return nil, fmt.Errorf("reading Snapshot(%q): %w", name, err)
		}
		state[name] = value
	}
	return state, nil
}

// CheckState compares final state even if the number of effects didn't change.
func CheckState(t *testing.T, normal, replay map[string]string) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(normal)) {
		if got, ok := replay[name]; !ok {
			t.Errorf("onceproof: Snapshot(%q) missing from replay setup", name)
		} else if got != normal[name] {
			evidence.Issue(t, "state_drift")
			t.Errorf("onceproof: Snapshot(%q) differs from the normal run", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(replay)) {
		if _, ok := normal[name]; !ok {
			t.Errorf("onceproof: Snapshot(%q) missing from normal setup", name)
		}
	}
}

// CheckMissing compares positive work by its normalized name. Allow permits
// repetitions only. A disappearing operation still matters even if it may repeat.
func CheckMissing(t *testing.T, normal, replay map[string]int) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(normal)) {
		if want, got := normal[name], replay[name]; want > 0 && got < want {
			evidence.Issue(t, "missing_effect")
			t.Errorf("onceproof: missing work\n  %s   expected %d, got %d", name, want, got)
		}
	}
}
