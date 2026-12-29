// Package replay compares a table-driven crash test with onceproof.
package replay

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// A queue redelivers the same order. The stage models a saved row that
// survives a worker restart. Each HTTP call may succeed before we save it.
type order struct {
	ID    string
	stage string
}

func (o *order) deliver(ctx context.Context, client *http.Client) error {
	if o.stage == "done" {
		return nil
	}
	if o.stage != "paid" {
		o.stage = "charging"
		if err := post(ctx, client, "/charges", o.ID+":pay", o.ID); err != nil {
			return err
		}
		o.stage = "paid"
	}
	if err := post(ctx, client, "/receipts", o.ID+":email", o.ID); err != nil {
		return err
	}
	o.stage = "done"
	return nil
}

func post(ctx context.Context, client *http.Client, path, key, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://shop.test"+path, strings.NewReader(id))
	if err != nil {
		return err
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	closeErr := res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("POST %s returned %d", path, res.StatusCode)
	}
	return closeErr
}
