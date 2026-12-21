// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/log"
)

const (
	// defaultMaxRetries is how many times a failed attempt is tried again, so a request is sent up to defaultMaxRetries+1 times.
	defaultMaxRetries = 3
	defaultRetryWait  = 200 * time.Millisecond
	defaultRetryCap   = 2 * time.Second
	// maxRetryAfter is the longest Retry-After the client waits for. A longer one is returned to
	// the caller instead, because the command would look hung.
	maxRetryAfter = 30 * time.Second
	// retryNoticeAfter is the shortest wait that is reported, so a pause is not mistaken for a hang.
	retryNoticeAfter = 2 * time.Second
	// defaultResponseTimeout is how long the client waits for response headers. It must stay above
	// the 90s that the marketplace installer lets POST /export block while its workflow runs.
	defaultResponseTimeout = 120 * time.Second
)

// ResponseTimeoutEnvVar overrides defaultResponseTimeout. It takes a Go duration such as 5m, or
// a number of seconds.
const ResponseTimeoutEnvVar = "SAIL_HTTP_TIMEOUT"

// RetryingHTTPClient returns an HTTP client that retries GET, HEAD, PUT, DELETE, and OPTIONS on
// 500, 502, 503, and 504, plus connection failures. POST and PATCH retry only on 502 and 503,
// because after a 504 the server may still finish the write. Every method retries 429, and only
// when the body can be sent again. 501 is never retried. Waits use exponential backoff with equal
// jitter so concurrent publishers do not retry in lockstep, or the server's Retry-After up to
// 30s. A response whose headers do not arrive within ResponseTimeoutEnvVar (120s by default)
// fails with a *ResponseTimeoutError and is not retried.
func RetryingHTTPClient() *http.Client {
	timeout := responseTimeout(os.Getenv(ResponseTimeoutEnvVar))
	return &http.Client{Transport: &retryTransport{
		base:            transportWithResponseTimeout(timeout),
		maxRetries:      defaultMaxRetries,
		wait:            waitWithContext,
		notify:          logRetryWait,
		responseTimeout: timeout,
	}}
}

// NewRetryTransport wraps base and retries RoundTrip when the status or error is retryable.
// A nil base uses http.DefaultTransport.
func NewRetryTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &retryTransport{base: base, maxRetries: defaultMaxRetries, wait: waitWithContext, notify: logRetryWait}
}

type retryTransport struct {
	base       http.RoundTripper
	maxRetries int
	wait       func(context.Context, time.Duration) error
	// notify reports a wait of retryNoticeAfter or longer. Nil reports nothing.
	notify func(req *http.Request, status int, delay time.Duration)
	// responseTimeout is the base transport's header timeout, used only in the error message.
	responseTimeout time.Duration
}

// ResponseTimeoutError reports a request whose response headers did not arrive in time. The
// request may still complete on the server, so it is never retried.
type ResponseTimeoutError struct {
	Method string
	// Wait is how long the client waited. Zero when it is unknown.
	Wait time.Duration
	Err  error
}

func (e *ResponseTimeoutError) Error() string {
	msg := "SailPoint did not respond within " + e.WaitText()
	if e.MayHaveApplied() {
		msg += ". The request may still complete, so check the result before you send it again"
	}
	return msg + fmt.Sprintf(". Set %s to wait longer, for example %s=5m", ResponseTimeoutEnvVar, ResponseTimeoutEnvVar)
}

func (e *ResponseTimeoutError) Unwrap() error { return e.Err }

// MayHaveApplied reports whether the server may still do the request: true for POST and PATCH.
func (e *ResponseTimeoutError) MayHaveApplied() bool { return !idempotentMethod(e.Method) }

// WaitText is the wait for a message, or "the response timeout" when it is unknown.
func (e *ResponseTimeoutError) WaitText() string {
	if e.Wait > 0 {
		return e.Wait.String()
	}
	return "the response timeout"
}

// Timeout reports true, so callers that check net.Error-style timeouts still see one.
func (e *ResponseTimeoutError) Timeout() bool { return true }

// responseTimeout parses ResponseTimeoutEnvVar. An empty, invalid or non-positive value uses
// defaultResponseTimeout, and an invalid one is reported.
func responseTimeout(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultResponseTimeout
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		seconds, convErr := strconv.Atoi(value)
		if convErr != nil {
			d = 0
		} else {
			d = time.Duration(seconds) * time.Second
		}
	}
	if d <= 0 {
		log.Warn("Ignoring invalid "+ResponseTimeoutEnvVar+"; use a duration such as 5m", "value", value, "using", defaultResponseTimeout)
		return defaultResponseTimeout
	}
	return d
}

// transportWithResponseTimeout clones http.DefaultTransport, which sets no header timeout, and
// sets one.
func transportWithResponseTimeout(timeout time.Duration) http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t := base.Clone()
	t.ResponseHeaderTimeout = timeout
	return t
}

// isResponseHeaderTimeout reports the error net/http returns when ResponseHeaderTimeout expires.
// net/http does not export it, so its text is matched.
func isResponseHeaderTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() && strings.Contains(err.Error(), "timeout awaiting response headers")
}

// logRetryWait tells the user why the command is pausing.
func logRetryWait(req *http.Request, status int, delay time.Duration) {
	log.Info("Waiting before retrying", "request", req.Method+" "+req.URL.Path, "status", status, "wait", delay.Round(time.Second))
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
			if isResponseHeaderTimeout(err) {
				return nil, &ResponseTimeoutError{Method: req.Method, Wait: t.responseTimeout, Err: err}
			}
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
		if delay >= retryNoticeAfter && t.notify != nil {
			t.notify(req, resp.StatusCode, delay)
		}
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
	// 429 means the server did not do the request, so a retry is safe for every method.
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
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
// request never reached the handler, so a second send is unlikely to create a duplicate. 504 is
// left out: the gateway stopped waiting, but the handler may still finish the write.
func retryableUnavailable(code int) bool {
	switch code {
	case http.StatusBadGateway, http.StatusServiceUnavailable:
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
	if d > maxRetryAfter {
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
