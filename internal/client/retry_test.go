// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestRetryingHTTPClientRetriesServiceUnavailableThenSucceeds covers a 503 that recovers on
// the next attempt, which is the usual transient marketplace API failure.
func TestRetryingHTTPClientRetriesServiceUnavailableThenSucceeds(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after retry, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
}

// TestRetryingHTTPClientDoesNotRetryClientErrors covers 4xx, which is the caller's mistake
// and will not change if we send the same request again.
func TestRetryingHTTPClientDoesNotRetryClientErrors(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected a single attempt, got %d", got)
	}
}

// TestRetryingHTTPClientDoesNotRetryNotImplemented covers 501, which is a 5xx that will not
// start working on a later attempt.
func TestRetryingHTTPClientDoesNotRetryNotImplemented(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusNotImplemented)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected a single attempt, got %d", got)
	}
}

// TestRetryingHTTPClientReturnsLastRetryableStatus covers exhausting retries and handing the
// last 500 back to the caller so it can still print the API error.
func TestRetryingHTTPClientReturnsLastRetryableStatus(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != int32(defaultMaxRetries+1) {
		t.Fatalf("expected %d attempts, got %d", defaultMaxRetries+1, got)
	}
}

// TestRetryingHTTPClientReplaysPostBody covers a JSON POST that got 502, which is retried
// because the request likely never reached the handler.
func TestRetryingHTTPClientReplaysPostBody(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Post(srv.URL, "application/json", bytes.NewReader([]byte(`{"id":"pkg-1"}`)))
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after retry, got %d", resp.StatusCode)
	}
	if len(bodies) != 2 {
		t.Fatalf("expected 2 bodies, got %v", bodies)
	}
	for i, got := range bodies {
		if got != `{"id":"pkg-1"}` {
			t.Errorf("attempt %d body = %q, want the original JSON", i+1, got)
		}
	}
}

// TestRetryingHTTPClientDoesNotRetryPostInternalServerError covers a POST 500, which may
// mean the handler already ran, so a second send could create a duplicate.
func TestRetryingHTTPClientDoesNotRetryPostInternalServerError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Post(srv.URL, "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	defer resp.Body.Close()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected a single POST attempt, got %d", got)
	}
}

// TestRetryingHTTPClientDoesNotRetryBodyWithoutGetBody covers a PUT whose body cannot be
// reopened, which must not be sent a second time empty.
func TestRetryingHTTPClientDoesNotRetryBodyWithoutGetBody(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodPut, srv.URL, io.NopCloser(bytes.NewReader([]byte("zip"))))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.ContentLength = 3
	req.GetBody = nil

	resp, err := retryingTestClient().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected a single attempt, got %d", got)
	}
}

// TestRetryingHTTPClientDoesNotMutateCallerRequest covers Clone per attempt, so headers and
// the URL the caller passed in are unchanged after the round trip.
func TestRetryingHTTPClientDoesNotMutateCallerRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("X-Test", "keep")
	wantURL := req.URL.String()

	resp, err := retryingTestClient().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()
	if req.Header.Get("X-Test") != "keep" {
		t.Errorf("header mutated: %q", req.Header.Get("X-Test"))
	}
	if req.URL.String() != wantURL {
		t.Errorf("URL mutated: %q", req.URL.String())
	}
}

// TestRetryingHTTPClientHonorsRetryAfterCap covers a Retry-After of 30s, which must not
// trigger another attempt after 2s.
func TestRetryingHTTPClientHonorsRetryAfterCap(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected no retry when Retry-After exceeds the CLI wait, got %d attempts", got)
	}
}

// TestRetryingHTTPClientStopsWhenContextIsCanceled covers a caller that gives up before the
// first attempt, which must not hit the server.
func TestRetryingHTTPClientStopsWhenContextIsCanceled(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	_, err = retryingTestClient().Do(req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("expected no attempts after cancel, got %d", got)
	}
}

// TestRetryableStatus covers which 5xx codes are retried on GET and PUT.
func TestRetryableStatus(t *testing.T) {
	tests := map[int]bool{
		http.StatusOK:                      false,
		http.StatusBadRequest:              false,
		http.StatusInternalServerError:     true,
		http.StatusNotImplemented:          false,
		http.StatusBadGateway:              true,
		http.StatusServiceUnavailable:      true,
		http.StatusGatewayTimeout:          true,
		http.StatusHTTPVersionNotSupported: false,
	}
	for code, want := range tests {
		if got := retryableStatus(code); got != want {
			t.Errorf("retryableStatus(%d) = %v, want %v", code, got, want)
		}
	}
}

// TestRetryableRoundTripErrorDoesNotRetryCanceledContext covers a transport error that is
// the caller stopping the request, which must not be retried.
func TestRetryableRoundTripErrorDoesNotRetryCanceledContext(t *testing.T) {
	if retryableRoundTripError(context.Canceled) {
		t.Fatal("canceled context must not be retried")
	}
	if retryableRoundTripError(context.DeadlineExceeded) {
		t.Fatal("expired context must not be retried")
	}
	if !retryableRoundTripError(io.EOF) {
		t.Fatal("EOF should be retried")
	}
	if retryableRoundTripError(errors.New("x509: certificate signed by unknown authority")) {
		t.Fatal("certificate errors must not be retried")
	}
	wrapped := fmt.Errorf("read: %w", &net.OpError{Op: "read", Err: syscall.ECONNRESET})
	if !retryableRoundTripError(wrapped) {
		t.Fatal("wrapped ECONNRESET should be retried")
	}
}

// TestParseRetryAfterSecondsWithinCap covers a Retry-After of 1s, which is honored as 1s.
func TestParseRetryAfterSecondsWithinCap(t *testing.T) {
	delay, ok, exceeds := parseRetryAfter("1")
	if !ok || exceeds || delay != time.Second {
		t.Fatalf("parseRetryAfter(1) = %s ok=%v exceeds=%v, want 1s", delay, ok, exceeds)
	}
}

// TestParseRetryAfterSecondsExceedsCap covers a Retry-After of 30s, which must not be
// shortened to 2s.
func TestParseRetryAfterSecondsExceedsCap(t *testing.T) {
	_, ok, exceeds := parseRetryAfter("30")
	if !ok || !exceeds {
		t.Fatalf("parseRetryAfter(30) ok=%v exceeds=%v, want exceeds", ok, exceeds)
	}
}

// TestParseRetryAfterHTTPDateExceedsCap covers a Retry-After HTTP date far in the future.
func TestParseRetryAfterHTTPDateExceedsCap(t *testing.T) {
	when := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	_, ok, exceeds := parseRetryAfter(when)
	if !ok || !exceeds {
		t.Fatalf("parseRetryAfter(HTTP date) ok=%v exceeds=%v, want exceeds", ok, exceeds)
	}
}

// TestEqualJitterStaysInHalfToFullWindow covers equal jitter: wait is between half and all of
// the exponential window so callers spread out instead of retrying together.
func TestEqualJitterStaysInHalfToFullWindow(t *testing.T) {
	exp := 400 * time.Millisecond
	min := exp / 2
	for i := 0; i < 40; i++ {
		got := equalJitter(exp)
		if got < min || got > exp {
			t.Fatalf("equalJitter(%s) = %s, want in [%s, %s]", exp, got, min, exp)
		}
	}
}

// TestExponentialWaitGrowsThenCaps covers the exponential window before jitter, doubling from
// 200ms until the 2s cap.
func TestExponentialWaitGrowsThenCaps(t *testing.T) {
	if got := exponentialWait(0); got != 200*time.Millisecond {
		t.Fatalf("attempt 0 = %s, want 200ms", got)
	}
	if got := exponentialWait(1); got != 400*time.Millisecond {
		t.Fatalf("attempt 1 = %s, want 400ms", got)
	}
	if got := exponentialWait(10); got != defaultRetryCap {
		t.Fatalf("attempt 10 = %s, want cap %s", got, defaultRetryCap)
	}
}

// TestWaitWithContextStopsOnCancel covers Ctrl+C during backoff, which must return immediately
// instead of finishing the sleep.
func TestWaitWithContextStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitWithContext(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// TestRetryTransportRetriesGetConnectionReset covers a GET that fails with ECONNRESET, which
// is retried because GET is idempotent.
func TestRetryTransportRetriesGetConnectionReset(t *testing.T) {
	var calls int32
	tr := &retryTransport{
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := atomic.AddInt32(&calls, 1)
			if n == 1 {
				return nil, fmt.Errorf("read: %w", &net.OpError{Op: "read", Err: syscall.ECONNRESET})
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(nil)), Header: make(http.Header), Request: req}, nil
		}),
		maxRetries: defaultMaxRetries,
		wait:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	req, err := http.NewRequest(http.MethodGet, "http://example.invalid/", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	defer resp.Body.Close()
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls)
	}
}

// TestRetryTransportDoesNotRetryPostConnectionReset covers a POST that fails before a
// response, which must not be sent again.
func TestRetryTransportDoesNotRetryPostConnectionReset(t *testing.T) {
	var calls int32
	tr := &retryTransport{
		base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			atomic.AddInt32(&calls, 1)
			return nil, fmt.Errorf("write: %w", &net.OpError{Op: "write", Err: syscall.ECONNRESET})
		}),
		maxRetries: defaultMaxRetries,
		wait:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	req, err := http.NewRequest(http.MethodPost, "http://example.invalid/", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	_, err = tr.RoundTrip(req)
	if err == nil {
		t.Fatal("expected transport error")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected a single POST attempt, got %d", calls)
	}
}

func retryingTestClient() *http.Client {
	return &http.Client{Transport: &retryTransport{
		base:       http.DefaultTransport,
		maxRetries: defaultMaxRetries,
		wait: func(ctx context.Context, _ time.Duration) error {
			return ctx.Err()
		},
	}}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
