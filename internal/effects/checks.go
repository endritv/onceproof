package effects

import (
	"errors"
	"fmt"
)

// Checks holds application assertions in registration order.
type Checks []func() error

// Add registers a named assertion for the end of a run.
func (checks *Checks) Add(name string, check func() error) {
	*checks = append(*checks, func() error {
		if check == nil {
			return fmt.Errorf("Check(%q) needs a function", name)
		}
		if err := check(); err != nil {
			return fmt.Errorf("Check(%q): %w", name, err)
		}
		return nil
	})
}

// Verify reports all failed assertions.
func (checks Checks) Verify() error {
	var failures []error
	for _, check := range checks {
		if err := check(); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}
