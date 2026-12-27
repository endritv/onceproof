package onceproof

import (
	"context"
	"errors"
)

type rendezvousKey struct{}

type participant struct {
	send     chan<- struct{}
	receive  <-chan struct{}
	done     chan struct{}
	peerDone <-chan struct{}
}

func newPair() [2]participant {
	// One unbuffered handoff per meeting. Each participant uses just one
	// direction, so two calls by the same worker cannot release each other.
	meeting := make(chan struct{})
	first, second := make(chan struct{}), make(chan struct{})
	return [2]participant{
		{send: meeting, done: first, peerDone: second},
		{receive: meeting, done: second, peerDone: first},
	}
}

// Rendezvous waits until both deliveries in [Concurrent] reach this point.
// Pass the handler's context. In a single delivery it returns nil immediately.
//
// For example, wait just after both workers have read an order's paid flag
// and before either worker changes it. Do not hold a lock the other worker
// needs. Calls pair in order. Return the error if the context is canceled or
// the other handler finishes before reaching the same call.
func Rendezvous(ctx context.Context) error {
	p, ok := ctx.Value(rendezvousKey{}).(participant)
	if !ok {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.send <- struct{}{}:
	case <-p.receive:
	case <-p.peerDone:
		return errors.New("Rendezvous: the other delivery finished before reaching this point")
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}
