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
	"strings"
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

// TestRetryingHTTPClientHonorsRetryAfterCap covers a Retry-After of 60s, longer than the CLI
// waits, which returns the response instead of waiting or retrying early.
func TestRetryingHTTPClientHonorsRetryAfterCap(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "60")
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

// TestParseRetryAfterSecondsExceedsCap covers a Retry-After of 60s, which must not be
// shortened to the 30s the CLI waits at most.
func TestParseRetryAfterSecondsExceedsCap(t *testing.T) {
	_, ok, exceeds := parseRetryAfter("60")
	if !ok || !exceeds {
		t.Fatalf("parseRetryAfter(60) ok=%v exceeds=%v, want exceeds", ok, exceeds)
	}
}

// TestParseRetryAfterSecondsUpToMaxIsHonored covers a Retry-After of 30s, which the CLI waits
// for instead of failing at once.
func TestParseRetryAfterSecondsUpToMaxIsHonored(t *testing.T) {
	delay, ok, exceeds := parseRetryAfter("30")
	if !ok || exceeds || delay != 30*time.Second {
		t.Fatalf("parseRetryAfter(30) = %s ok=%v exceeds=%v, want 30s within the cap", delay, ok, exceeds)
	}
}

// TestParseRetryAfterHTTPDateExceedsCap covers a Retry-After HTTP date far in the future.
func TestParseRetryAfterHTTPDateExceedsCap(t *testing.T) {
	when := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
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

// TestShouldRetryStatusByMethod covers which statuses each method retries. POST and PATCH skip
// 500 and 504 because the handler may already have done the write; 429 is retried for every
// method because the server did not do the request.
func TestShouldRetryStatusByMethod(t *testing.T) {
	tests := []struct {
		method string
		status int
		want   bool
	}{
		{http.MethodGet, http.StatusInternalServerError, true},
		{http.MethodGet, http.StatusBadGateway, true},
		{http.MethodGet, http.StatusServiceUnavailable, true},
		{http.MethodGet, http.StatusGatewayTimeout, true},
		{http.MethodGet, http.StatusTooManyRequests, true},
		{http.MethodGet, http.StatusNotImplemented, false},
		{http.MethodGet, http.StatusConflict, false},
		{http.MethodDelete, http.StatusGatewayTimeout, true},
		{http.MethodPost, http.StatusInternalServerError, false},
		{http.MethodPost, http.StatusBadGateway, true},
		{http.MethodPost, http.StatusServiceUnavailable, true},
		{http.MethodPost, http.StatusGatewayTimeout, false},
		{http.MethodPost, http.StatusTooManyRequests, true},
		{http.MethodPatch, http.StatusGatewayTimeout, false},
		{http.MethodPatch, http.StatusTooManyRequests, true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s %d", tt.method, tt.status), func(t *testing.T) {
			req, err := http.NewRequest(tt.method, "https://example.invalid/x", bytes.NewReader([]byte(`{}`)))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			got := shouldRetry(req, &http.Response{StatusCode: tt.status}, nil, 0, defaultMaxRetries)
			if got != tt.want {
				t.Errorf("shouldRetry(%s, %d) = %v, want %v", tt.method, tt.status, got, tt.want)
			}
		})
	}
}

// TestRetryingHTTPClientPostGatewayTimeoutIsSentOnce covers a POST that gets a 504: the gateway
// stopped waiting, the backend may still create the object, so a second send would duplicate it.
func TestRetryingHTTPClientPostGatewayTimeoutIsSentOnce(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	t.Cleanup(srv.Close)

	resp, err := retryingTestClient().Post(srv.URL, "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("expected the 504 to be returned, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected a single POST attempt, got %d", got)
	}
}

// TestRetryingHTTPClientWaitsForTooManyRequests covers ISC rate limiting: two 429s with
// Retry-After: 3, then success. The client waits 3s each time, reports each wait, and the POST
// body is sent again intact.
func TestRetryingHTTPClientWaitsForTooManyRequests(t *testing.T) {
	var calls int32
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if atomic.AddInt32(&calls, 1) <= 2 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)

	var waits []time.Duration
	var notices []string
	c := &http.Client{Transport: &retryTransport{
		base:       http.DefaultTransport,
		maxRetries: defaultMaxRetries,
		wait: func(ctx context.Context, d time.Duration) error {
			waits = append(waits, d)
			return ctx.Err()
		},
		notify: func(req *http.Request, status int, d time.Duration) {
			notices = append(notices, fmt.Sprintf("%s %s %d %s", req.Method, req.URL.Path, status, d))
		},
	}}

	resp, err := c.Post(srv.URL+"/aliases", "application/json", bytes.NewReader([]byte(`{"n":1}`)))
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 after the rate limit cleared, got %d", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected 3 attempts, got %d", got)
	}
	for i, b := range bodies {
		if b != `{"n":1}` {
			t.Errorf("attempt %d body = %q, want the original body", i+1, b)
		}
	}
	wantWaits := []time.Duration{3 * time.Second, 3 * time.Second}
	if fmt.Sprint(waits) != fmt.Sprint(wantWaits) {
		t.Errorf("waits = %v, want %v", waits, wantWaits)
	}
	wantNotices := []string{"POST /aliases 429 3s", "POST /aliases 429 3s"}
	if fmt.Sprint(notices) != fmt.Sprint(wantNotices) {
		t.Errorf("notices = %q, want %q", notices, wantNotices)
	}
}

// TestRetryingHTTPClientDoesNotReportShortWaits covers backoff under 2s, which is not worth a
// line on the terminal.
func TestRetryingHTTPClientDoesNotReportShortWaits(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	notified := false
	c := &http.Client{Transport: &retryTransport{
		base:       http.DefaultTransport,
		maxRetries: defaultMaxRetries,
		wait:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		notify:     func(*http.Request, int, time.Duration) { notified = true },
	}}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	if notified {
		t.Error("a 1s wait must not be reported")
	}
}

// TestRetryingHTTPClientResponseHeaderTimeout covers a server that accepts the connection and
// never answers. The request fails with a *ResponseTimeoutError after the header timeout, is
// sent only once, and the message says how to wait longer.
func TestRetryingHTTPClientResponseHeaderTimeout(t *testing.T) {
	tests := []struct {
		method       string
		wantMayApply bool
	}{
		{http.MethodGet, false},
		{http.MethodPost, true},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			var calls int32
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&calls, 1)
				<-release
			}))
			t.Cleanup(srv.Close)
			t.Cleanup(func() { close(release) })

			const timeout = 50 * time.Millisecond
			c := &http.Client{Transport: &retryTransport{
				base:            transportWithResponseTimeout(timeout),
				maxRetries:      defaultMaxRetries,
				wait:            func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
				responseTimeout: timeout,
			}}
			req, err := http.NewRequest(tt.method, srv.URL, bytes.NewReader([]byte(`{}`)))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			_, err = c.Do(req)

			var timeoutErr *ResponseTimeoutError
			if !errors.As(err, &timeoutErr) {
				t.Fatalf("expected *ResponseTimeoutError, got %T: %v", err, err)
			}
			if got := atomic.LoadInt32(&calls); got != 1 {
				t.Fatalf("expected a single attempt after a header timeout, got %d", got)
			}
			msg := err.Error()
			if !strings.Contains(msg, "within 50ms") || !strings.Contains(msg, ResponseTimeoutEnvVar) {
				t.Errorf("message %q should give the wait and name %s", msg, ResponseTimeoutEnvVar)
			}
			if got := strings.Contains(msg, "may still complete"); got != tt.wantMayApply {
				t.Errorf("message %q: mentions the request may still complete = %v, want %v", msg, got, tt.wantMayApply)
			}
		})
	}
}

// TestResponseTimeout covers SAIL_HTTP_TIMEOUT: a duration, a number of seconds, or the 120s
// default when it is unset or not usable.
func TestResponseTimeout(t *testing.T) {
	tests := []struct {
		value string
		want  time.Duration
	}{
		{"", defaultResponseTimeout},
		{"5m", 5 * time.Minute},
		{" 90s ", 90 * time.Second},
		{"300", 300 * time.Second},
		{"0", defaultResponseTimeout},
		{"-5s", defaultResponseTimeout},
		{"soon", defaultResponseTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := responseTimeout(tt.value); got != tt.want {
				t.Errorf("responseTimeout(%q) = %s, want %s", tt.value, got, tt.want)
			}
		})
	}
}

// TestRetryingHTTPClientSetsResponseHeaderTimeout covers the client the commands use, which must
// wait longer than the installer's 90s export window and must not change http.DefaultTransport.
func TestRetryingHTTPClientSetsResponseHeaderTimeout(t *testing.T) {
	t.Setenv(ResponseTimeoutEnvVar, "")
	rt, ok := RetryingHTTPClient().Transport.(*retryTransport)
	if !ok {
		t.Fatalf("transport is %T, want *retryTransport", RetryingHTTPClient().Transport)
	}
	base, ok := rt.base.(*http.Transport)
	if !ok {
		t.Fatalf("base transport is %T, want *http.Transport", rt.base)
	}
	if base.ResponseHeaderTimeout != defaultResponseTimeout || defaultResponseTimeout <= 90*time.Second {
		t.Errorf("ResponseHeaderTimeout = %s, want %s and above the installer's 90s export window", base.ResponseHeaderTimeout, defaultResponseTimeout)
	}
	if http.DefaultTransport.(*http.Transport).ResponseHeaderTimeout != 0 {
		t.Error("http.DefaultTransport must not be modified")
	}
}
