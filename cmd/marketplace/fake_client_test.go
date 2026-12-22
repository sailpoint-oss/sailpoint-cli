// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeClient struct {
	postFn      func(ctx context.Context, url, contentType string, body io.Reader, headers map[string]string) (*http.Response, error)
	getFn       func(ctx context.Context, url string, headers map[string]string) (*http.Response, error)
	putFn       func(ctx context.Context, url, contentType string, body io.Reader, headers map[string]string) (*http.Response, error)
	deleteFn    func(ctx context.Context, url string, params, headers map[string]string) (*http.Response, error)
	lastURL     string
	postBody    []byte
	postBodies  [][]byte
	putBody     []byte
	putBodies   [][]byte
	lastHeaders map[string]string
}

func (f *fakeClient) Post(ctx context.Context, url, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	f.lastURL = url
	f.lastHeaders = headers
	if body != nil {
		f.postBody, _ = io.ReadAll(body)
		copied := append([]byte(nil), f.postBody...)
		f.postBodies = append(f.postBodies, copied)
	}
	return f.postFn(ctx, url, contentType, body, headers)
}

func (f *fakeClient) Get(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
	f.lastURL = url
	f.lastHeaders = headers
	if f.getFn == nil {
		return nil, errors.New("not implemented")
	}
	return f.getFn(ctx, url, headers)
}

func (f *fakeClient) Delete(ctx context.Context, url string, params, headers map[string]string) (*http.Response, error) {
	f.lastURL = url
	f.lastHeaders = headers
	if f.deleteFn == nil {
		return nil, errors.New("not implemented")
	}
	return f.deleteFn(ctx, url, params, headers)
}

func (f *fakeClient) Put(ctx context.Context, url, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	f.lastURL = url
	f.lastHeaders = headers
	if body != nil {
		f.putBody, _ = io.ReadAll(body)
		f.putBodies = append(f.putBodies, append([]byte(nil), f.putBody...))
		body = strings.NewReader(string(f.putBody))
	}
	if f.putFn == nil {
		return nil, errors.New("not implemented")
	}
	return f.putFn(ctx, url, contentType, body, headers)
}

func (f *fakeClient) Patch(ctx context.Context, url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	return nil, errors.New("not implemented")
}

func jsonResponse(status int, body string, total ...string) *http.Response {
	resp := &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
	if len(total) > 0 && total[0] != "" {
		resp.Header.Set("X-Total-Count", total[0])
	}
	return resp
}

func assertWireHidden(t *testing.T, body []byte, wantHidden bool) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if vis, ok := raw["visibility"]; ok {
		t.Fatalf("request still has string visibility: %s", vis)
	}
	if meta, ok := raw["meta"]; ok {
		t.Fatalf("request still has meta: %s", meta)
	}
	var hidden bool
	if err := json.Unmarshal(raw["hidden"], &hidden); err != nil {
		t.Fatalf("decode hidden: %v (body %s)", err, body)
	}
	if hidden != wantHidden {
		t.Fatalf("hidden = %v, want %v", hidden, wantHidden)
	}
}
