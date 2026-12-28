// Package outbox tests a relay that can stop after a broker accepts an event.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/endritv/onceproof"
)

type event struct {
	id   string
	sent bool
}

func (e *event) relay(ctx context.Context, publish func(context.Context, string) error) error {
	if e.sent {
		return nil
	}
	if err := publish(ctx, e.id); err != nil {
		return err
	}
	e.sent = true
	return nil
}

var errLostAck = errors.New("publish acknowledgement lost")

type broker struct {
	deduplicate  bool
	loseFirstAck bool
	accepted     func()
	attempts     int
	committed    []string
}

func newBroker() *broker {
	return &broker{deduplicate: os.Getenv("ONCEPROOF_OUTBOX_UNSAFE") != "1"}
}

func (b *broker) publish(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.attempts++
	if !b.deduplicate || !slices.Contains(b.committed, id) {
		b.committed = append(b.committed, id)
	}
	// Acceptance survives a crash even if the relay never sees the reply.
	if b.accepted != nil {
		b.accepted()
	}
	if b.loseFirstAck && b.attempts == 1 {
		return errLostAck
	}
	return nil
}

func check(row event, b *broker) error {
	if !row.sent || !slices.Equal(b.committed, []string{"evt-42"}) {
		return fmt.Errorf("sent=%v attempts=%d committed=%v, want [evt-42] once", row.sent, b.attempts, b.committed)
	}
	return nil
}

func TestLostAck(t *testing.T) {
	row := event{id: "evt-42"}
	b := newBroker()
	b.loseFirstAck = true

	err := row.relay(t.Context(), b.publish)
	if !errors.Is(err, errLostAck) || row.sent || !slices.Equal(b.committed, []string{"evt-42"}) {
		t.Fatalf("expected acceptance without acknowledgement, got err=%v sent=%v committed=%v", err, row.sent, b.committed)
	}
	if err := row.relay(t.Context(), b.publish); err != nil {
		t.Fatal(err)
	}

	if b.attempts != 2 {
		t.Fatalf("got %d publish attempts, want two", b.attempts)
	}
	if err := check(row, b); err != nil {
		t.Error(err)
	}
}

func TestAutomatic(t *testing.T) {
	testRelay(t, false, []int{1, 1})
}

func TestBoundary(t *testing.T) {
	testRelay(t, true, []int{1, 1, 2})
}

func testRelay(t *testing.T, withBoundary bool, wantAttempts []int) {
	t.Helper()
	var attempts []int

	onceproof.StrictFunc(t, func(t *testing.T, run *onceproof.Run) func(context.Context) error {
		row := event{id: "evt-42"}
		b := newBroker()
		t.Cleanup(func() { attempts = append(attempts, b.attempts) })
		if withBoundary {
			b.accepted = run.Boundary("published")
		}
		run.Count("broker events", func() int { return len(b.committed) })
		run.Check("one event", func() error { return check(row, b) })
		return func(ctx context.Context) error { return row.relay(ctx, b.publish) }
	})

	if !slices.Equal(attempts, wantAttempts) {
		t.Errorf("publish attempts per run = %v, want %v", attempts, wantAttempts)
	}
}
