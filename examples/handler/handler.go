// Package handler charges a customer when a message says that an order was
// placed. It uses plain Go, without Laravel.
package handler

import (
	"context"
	"net/http"
	"strings"
)

// Message is what the queue delivers. Its ID stays the same when the queue
// delivers it again.
type Message struct {
	ID    string
	Order string
}

// Charge takes the payment for an order. The message's ID is the idempotency
// key, so a second delivery doesn't charge again. Without that header, the
// test fails.
func Charge(ctx context.Context, client *http.Client, message Message) error {
	body := strings.NewReader(`{"order": "` + message.Order + `"}`)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.pay.test/v1/charges", body)
	if err != nil {
		return err
	}
	request.Header.Set("Idempotency-Key", message.ID)
	response, err := client.Do(request)
	if err != nil {
		return err
	}

	return response.Body.Close()
}
