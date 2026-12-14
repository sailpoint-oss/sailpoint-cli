// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package client

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const fakeAccessToken = "eyJhbGciOiJSUzI1NiJ9.notarealtoken.signature"

// TestDebugRequestHidesTheAccessToken covers the request side of --debug. The bearer token used
// to be printed in full, which put it in terminal history, CI logs, and any pasted output.
func TestDebugRequestHidesTheAccessToken(t *testing.T) {
	// given
	out := captureDebugOutput(t)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://tenant.api.identitynow.com/beta/packages", strings.NewReader(`{"name":"demo"}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+fakeAccessToken)
	req.Header.Set("Content-Type", "application/json")

	// when
	debugRequest(true, req)

	// then
	printed := out.String()
	if strings.Contains(printed, fakeAccessToken) {
		t.Errorf("debug output contains the access token: %s", printed)
	}
	if !strings.Contains(printed, redactedValue) {
		t.Errorf("expected the Authorization header to be replaced, got: %s", printed)
	}
	// The request line is what makes the output worth printing, so it has to stay.
	if !strings.Contains(printed, "POST") || !strings.Contains(printed, "/beta/packages") {
		t.Errorf("expected the method and path, got: %s", printed)
	}

	// The header on the original request must still be usable after printing.
	if got := req.Header.Get("Authorization"); got != "Bearer "+fakeAccessToken {
		t.Errorf("printing changed the outgoing request header: %q", got)
	}
}

// TestDebugResponseHidesTheUploadURL covers the response side of --debug. A publish response
// body carries a signed upload URL, so bodies stay out of the output.
func TestDebugResponseHidesTheUploadURL(t *testing.T) {
	// given
	out := captureDebugOutput(t)
	body := `{"uploadUrl":{"url":"https://bucket.s3.amazonaws.com/pkg.zip?X-Amz-Signature=SECRETVALUE"}}`
	resp := &http.Response{
		Status:     "200 OK",
		StatusCode: http.StatusOK,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{"Content-Type": []string{"application/json"}, "Set-Cookie": []string{"session=abc123"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	// when
	debugResponse(true, resp)

	// then
	printed := out.String()
	for _, unwanted := range []string{"SECRETVALUE", "X-Amz-Signature", "session=abc123"} {
		if strings.Contains(printed, unwanted) {
			t.Errorf("debug output contains %q: %s", unwanted, printed)
		}
	}
	if !strings.Contains(printed, "200 OK") {
		t.Errorf("expected the status line, got: %s", printed)
	}

	// The caller still needs to read the body after debug printing.
	remaining, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(remaining) != body {
		t.Errorf("debug printing consumed the response body, got %q", remaining)
	}
}

// TestDebugPrintsNothingWhenDebugIsOff covers the default, where no request detail is printed.
func TestDebugPrintsNothingWhenDebugIsOff(t *testing.T) {
	out := captureDebugOutput(t)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://tenant.api.identitynow.com/v3/sources", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+fakeAccessToken)

	debugRequest(false, req)
	debugResponse(false, &http.Response{Status: "200 OK", StatusCode: http.StatusOK})

	if out.Len() != 0 {
		t.Errorf("expected no output with debug off, got: %s", out.String())
	}
}

// TestDebugRequestLeavesTheBodySendable covers a POST printed with --debug. Printing must not
// read the body, or the package metadata would never reach the service for debug users.
func TestDebugRequestLeavesTheBodySendable(t *testing.T) {
	// given
	captureDebugOutput(t)
	payload := `{"name":"demo-pkg","version":"1.0.0"}`
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://tenant.api.identitynow.com/beta/packages", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+fakeAccessToken)

	// when
	debugRequest(true, req)

	// then
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read body after printing: %v", err)
	}
	if string(sent) != payload {
		t.Errorf("printing changed the request body, got %q want %q", sent, payload)
	}
}

func captureDebugOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	original := debugOut
	debugOut = &buf
	t.Cleanup(func() { debugOut = original })
	return &buf
}
