// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"
)

const (
	// defaultMaxRetries is how many times a failed attempt is tried again, so a request is sent up to defaultMaxRetries+1 times.
	defaultMaxRetries = 3
	defaultRetryWait  = 200 * time.Millisecond
	defaultRetryCap   = 2 * time.Second
)

// RetryingHTTPClient returns an HTTP client that retries GET, HEAD, PUT, DELETE, and OPTIONS on
// 500, 502, 503, and 504, plus timeouts and dropped connections. POST and PATCH retry only on
// 502, 503, and 504, and only when the body can be sent again. 501 is never retried. Waits use
// exponential backoff with equal jitter so concurrent publishers do not retry in lockstep.
func RetryingHTTPClient() *http.Client {
	return &http.Client{Transport: NewRetryTransport(http.DefaultTransport)}
}

// NewRetryTransport wraps base and retries RoundTrip when the status or error is retryable.
// A nil base uses http.DefaultTransport.
func NewRetryTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &retryTransport{base: base, maxRetries: defaultMaxRetries, wait: waitWithContext}
}

type retryTransport struct {
	base       http.RoundTripper
	maxRetries int
	wait       func(context.Context, time.Duration) error
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	maxRetries := t.maxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	wait := t.wait
	if wait == nil {
		wait = waitWithContext
	}

	for attempt := 0; ; attempt++ {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		attemptReq, err := prepareAttempt(req, attempt)
		if err != nil {
			return nil, err
		}

		resp, err := t.base.RoundTrip(attemptReq)
		if err != nil {
			if !shouldRetry(req, nil, err, attempt, maxRetries) {
				return nil, err
			}
			if waitErr := wait(req.Context(), equalJitter(exponentialWait(attempt))); waitErr != nil {
				return nil, waitErr
			}
			continue
		}

		if !shouldRetry(req, resp, nil, attempt, maxRetries) {
			return resp, nil
		}
		delay, ok, exceedsCap := parseRetryAfter(resp.Header.Get("Retry-After"))
		if exceedsCap {
			return resp, nil
		}
		if !ok {
			delay = equalJitter(exponentialWait(attempt))
		}
		drainAndClose(resp.Body)
		if waitErr := wait(req.Context(), delay); waitErr != nil {
			return nil, waitErr
		}
	}
}

func prepareAttempt(req *http.Request, attempt int) (*http.Request, error) {
	attemptReq := req.Clone(req.Context())
	if attempt == 0 {
		attemptReq.Body = req.Body
		return attemptReq, nil
	}
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		attemptReq.Body = body
		return attemptReq, nil
	}
	if req.Body == nil || req.ContentLength == 0 {
		attemptReq.Body = nil
		return attemptReq, nil
	}
	return nil, errors.New("cannot replay request body")
}

func shouldRetry(req *http.Request, resp *http.Response, err error, attempt, maxRetries int) bool {
	if attempt >= maxRetries || !canReplayBody(req) {
		return false
	}
	if err != nil {
		return idempotentMethod(req.Method) && retryableRoundTripError(err)
	}
	if resp == nil {
		return false
	}
	if idempotentMethod(req.Method) {
		return retryableStatus(resp.StatusCode)
	}
	return retryableUnavailable(resp.StatusCode)
}

func idempotentMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	default:
		return false
	}
}

// retryableStatus reports 5xx codes that are safe to retry on idempotent methods. 501 is omitted
// because the method or target will not start working on a later attempt.
func retryableStatus(code int) bool {
	switch code {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// retryableUnavailable is the POST and PATCH policy: retry only statuses that usually mean the
// request never reached the handler, so a second send is unlikely to create a duplicate.
func retryableUnavailable(code int) bool {
	switch code {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func retryableRoundTripError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	return retryablePipe(err)
}

func canReplayBody(req *http.Request) bool {
	if req.Body == nil || req.GetBody != nil {
		return true
	}
	return req.ContentLength == 0
}

func waitWithContext(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func exponentialWait(attempt int) time.Duration {
	wait := defaultRetryWait << attempt
	if wait > defaultRetryCap || wait <= 0 {
		return defaultRetryCap
	}
	return wait
}

func parseRetryAfter(retryAfter string) (delay time.Duration, ok bool, exceedsCap bool) {
	if retryAfter == "" {
		return 0, false, false
	}
	var d time.Duration
	if seconds, err := strconv.Atoi(retryAfter); err == nil {
		d = time.Duration(seconds) * time.Second
	} else if when, err := http.ParseTime(retryAfter); err == nil {
		d = time.Until(when)
	} else {
		return 0, false, false
	}
	if d <= 0 {
		return 0, false, false
	}
	if d > defaultRetryCap {
		return d, true, true
	}
	return d, true, false
}

func equalJitter(exp time.Duration) time.Duration {
	if exp <= 1 {
		return exp
	}
	half := exp / 2
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 8<<10))
	_ = body.Close()
}
