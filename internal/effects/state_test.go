package effects

import (
	"errors"
	"strings"
	"testing"
)

func TestSnapshotReader(t *testing.T) {
	read := func() (string, error) { return "paid", nil }
	for _, tc := range []struct {
		name     string
		register func(*Snapshots)
		problem  string
	}{
		{"complete", func(s *Snapshots) { s.Add("status", read) }, ""},
		{"duplicate", func(s *Snapshots) { s.Add("status", read); s.Add("status", read) }, "registered twice"},
		{"nil", func(s *Snapshots) { s.Add("status", nil) }, "needs a name and a reader"},
		{"error", func(s *Snapshots) {
			s.Add("status", func() (string, error) { return "", errors.New("database offline") })
		}, "database offline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Snapshots
			tc.register(&s)
			got, err := s.Read()
			if tc.problem == "" {
				if err != nil || got["status"] != "paid" {
					t.Fatalf("got %v, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("got %v, want %q", err, tc.problem)
			}
		})
	}
}
