package replay

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"testing"
)

type fixture struct {
	row        order
	seen       map[string]bool
	effects    map[string]int
	attempts   []string
	deliveries int
}

func setup(t *testing.T) *fixture {
	f := &fixture{
		row:     order{ID: "order-27"},
		seen:    map[string]bool{},
		effects: map[string]int{},
	}
	t.Cleanup(func() {
		t.Logf("deliveries=%d attempts=%v effects=%v stage=%s", f.deliveries, f.attempts, f.effects, f.row.stage)
	})
	return f
}

// This fake commits the effect before replying. Its key scope is one endpoint
// for the entire retry window. Each unkeyed attempt commits independently.
func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil || string(body) != "order-27" || r.Host != "shop.test" || r.Method != http.MethodPost {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	path := r.URL.Path
	f.attempts = append(f.attempts, path)
	key := r.Header.Get("Idempotency-Key")
	if key == "" || !f.seen[path+"|"+key] {
		f.effects[path]++
		f.seen[path+"|"+key] = true
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fixture) worker(client *http.Client) func(context.Context) error {
	return func(ctx context.Context) error {
		f.deliveries++
		return f.row.deliver(ctx, client)
	}
}

func (f *fixture) check() error {
	want := map[string]int{"/charges": 1, "/receipts": 1}
	if !maps.Equal(f.effects, want) || f.row.stage != "done" {
		return fmt.Errorf("effects=%v stage=%s, want %v and done", f.effects, f.row.stage, want)
	}
	return nil
}
