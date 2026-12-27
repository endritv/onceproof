package onceproof

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"

	"github.com/endritv/onceproof/internal/crash"
	"github.com/endritv/onceproof/internal/effects"
)

// recorder is a transport that records requests and answers them itself.
type recorder struct {
	responses *http.ServeMux
	worker    *crash.Worker

	// mu guards the fields below, because a function can send requests at the same time.
	mu     sync.Mutex
	sent   []effects.Request
	active bool
	losses []*responseLoss
}

// RoundTrip records the request and returns its stubbed response, unless the
// worker crashes after it.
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

	sent := effects.Request{Method: request.Method, URL: request.URL.String(), Header: request.Header.Clone(), Body: body}
	r.mu.Lock()
	r.sent = append(r.sent, sent)
	r.mu.Unlock()

	// A handler expects the request as a server receives it.
	received := request.Clone(request.Context())
	if received.Method == "" {
		received.Method = http.MethodGet
	}
	received.URL.Fragment, received.URL.RawFragment = "", ""
	for name, values := range received.Header {
		for i, v := range values {
			values[i] = strings.Trim(v, " \t")
		}
		if canonical := http.CanonicalHeaderKey(name); name != canonical {
			received.Header[canonical] = append(received.Header[canonical], values...)
			delete(received.Header, name)
		}
	}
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
	if sent.Changes() {
		if response.StatusCode >= 200 && response.StatusCode < 300 && r.lose(sent.Method, sent.URL) {
			_ = response.Body.Close()
			return nil, context.DeadlineExceeded
		}
		r.worker.Responded(sent.Name())
	}

	return response, nil
}

// all returns the requests so far.
func (r *recorder) all() []effects.Request {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.sent)
}
