package onceproof

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"

	"github.com/endritv/onceproof/internal/effects"
)

// recorder is a transport that records requests and answers them itself.
type recorder struct {
	responses *http.ServeMux

	// mu guards sent, because a function can send requests at the same time.
	mu   sync.Mutex
	sent []effects.Request
}

// RoundTrip records the request and returns its stubbed response.
func (r *recorder) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		defer func() { _ = request.Body.Close() }()
		var err error
		if body, err = io.ReadAll(request.Body); err != nil {
			return nil, err
		}
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.sent = append(r.sent, effects.Request{Method: request.Method, URL: request.URL.String(), Header: request.Header.Clone(), Body: body})
	r.mu.Unlock()

	// A handler expects the request as a server receives it.
	received := request.Clone(request.Context())
	received.Body = io.NopCloser(bytes.NewReader(body))
	received.RequestURI = request.URL.RequestURI()
	if received.Host == "" {
		received.Host = request.URL.Host
	}
	answer := httptest.NewRecorder()
	if _, pattern := r.responses.Handler(received); pattern != "" {
		r.responses.ServeHTTP(answer, received)
	}
	response := answer.Result()
	response.Request = request

	return response, nil
}

// all returns the requests so far.
func (r *recorder) all() []effects.Request {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.sent)
}
