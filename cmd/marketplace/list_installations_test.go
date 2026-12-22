// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRunListInstallationsTableFollowsCursor(t *testing.T) {
	var calls []string
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, headers map[string]string) (*http.Response, error) {
			calls = append(calls, rawURL)
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if !strings.HasPrefix(parsed.Path, publishedInstallationsEndpoint) {
				t.Fatalf("path = %q, want %s", parsed.Path, publishedInstallationsEndpoint)
			}
			if got := parsed.Query().Get("count"); got != "true" {
				t.Fatalf("count = %q, want true", got)
			}
			if got := parsed.Query().Get("limit"); got != "200" {
				t.Fatalf("limit = %q, want 200", got)
			}
			if headers["X-SailPoint-Experimental"] != "true" {
				t.Fatal("experimental header was not sent")
			}
			if parsed.Query().Get("cursor") == "" {
				if parsed.Query().Get("packageId") != "" || parsed.Query().Get("status") != "" || parsed.Query().Get("groupByStatus") != "" {
					t.Fatalf("first page sent unexpected filters: %s", parsed.RawQuery)
				}
				return jsonResponse(http.StatusOK, `{
					"packages":[{
						"packageId":"pkg-A",
						"installs":[
							{"version":"1.0.0","managed":true,"count":2},
							{"version":"2.0.0","managed":false,"count":1}
						]
					}],
					"limit":200,
					"nextCursor":"cursor-2"
				}`, "2"), nil
			}
			if got := parsed.Query().Get("cursor"); got != "cursor-2" {
				t.Fatalf("cursor = %q, want cursor-2", got)
			}
			return jsonResponse(http.StatusOK, `{
				"packages":[{
					"packageId":"pkg-B",
					"installs":[{"version":"1.0.0","managed":true,"count":1}]
				}],
				"limit":200
			}`, "2"), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{}, &out)
	if err != nil {
		t.Fatalf("run list installations: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("requests = %d, want 2", len(calls))
	}
	text := out.String()
	if !strings.Contains(text, "Showing 2 of 2") {
		t.Errorf("table output missing count line:\n%s", text)
	}
	for _, want := range []string{"pkg-A", "pkg-B", "1.0.0", "2.0.0", "true", "false"} {
		if !strings.Contains(text, want) {
			t.Errorf("table does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "COMPLETE") {
		t.Errorf("table includes a status that was not requested:\n%s", text)
	}
}

func TestRunListInstallationsJSONAndFilters(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := parsed.Query().Get("packageId"); got != "pkg-A" {
				t.Fatalf("packageId = %q, want pkg-A", got)
			}
			if got := parsed.Query().Get("status"); got != "FAILED" {
				t.Fatalf("status = %q, want FAILED", got)
			}
			if got := parsed.Query().Get("groupByStatus"); got != "" {
				t.Fatalf("groupByStatus = %q, want omitted", got)
			}
			if parsed.Query().Get("cursor") != "" {
				t.Fatalf("package filter must not send a cursor: %s", parsed.RawQuery)
			}
			return jsonResponse(http.StatusOK, `{
				"packages":[{
					"packageId":"pkg-A",
					"installs":[{"version":"2.0.0","managed":true,"status":"FAILED","count":2}]
				}],
				"limit":200,
				"nextCursor":"ignored-with-package-filter"
			}`, "1"), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{
		Package: " pkg-A ",
		Status:  "failed",
		JSON:    true,
	}, &out)
	if err != nil {
		t.Fatalf("run list installations: %v", err)
	}
	if strings.Contains(out.String(), "Showing") {
		t.Fatalf("JSON stdout includes count line: %s", out.String())
	}
	var got []publishedPackageInstalls
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(got) != 1 || len(got[0].Installs) != 1 {
		t.Fatalf("got %+v, want one package with one install", got)
	}
	install := got[0].Installs[0]
	if got[0].PackageID != "pkg-A" || install.Version != "2.0.0" || !install.Managed || install.Status != "FAILED" || install.Count != 2 {
		t.Fatalf("unexpected install: %+v", got[0])
	}
	if strings.Contains(out.String(), "alias") {
		t.Fatalf("JSON still includes alias: %s", out.String())
	}
}

func TestRunListInstallationsGroupByStatusOmitsStatusFilter(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := parsed.Query().Get("groupByStatus"); got != "true" {
				t.Fatalf("groupByStatus = %q, want true", got)
			}
			if parsed.Query().Get("status") != "" {
				t.Fatalf("status = %q, want omitted so every status is counted", parsed.Query().Get("status"))
			}
			return jsonResponse(http.StatusOK, `{
				"packages":[{
					"packageId":"pkg-A",
					"installs":[
						{"version":"2.0.0","managed":true,"status":"COMPLETE","count":1},
						{"version":"2.0.0","managed":true,"status":"FAILED","count":2}
					]
				}]
			}`), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{GroupByStatus: true}, &out)
	if err != nil {
		t.Fatalf("run list installations: %v", err)
	}
	for _, want := range []string{"COMPLETE", "FAILED"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("table does not contain %q:\n%s", want, out.String())
		}
	}
}

func TestRunListInstallationsGroupByStatusKeepsStatusFilter(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := parsed.Query().Get("groupByStatus"); got != "true" {
				t.Fatalf("groupByStatus = %q, want true", got)
			}
			if got := parsed.Query().Get("status"); got != "FAILED" {
				t.Fatalf("status = %q, want FAILED", got)
			}
			return jsonResponse(http.StatusOK, `{
				"packages":[{
					"packageId":"pkg-A",
					"installs":[{"version":"2.0.0","managed":true,"status":"FAILED","count":2}]
				}]
			}`), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{
		Status:        "failed",
		GroupByStatus: true,
	}, &out)
	if err != nil {
		t.Fatalf("run list installations: %v", err)
	}
	if !strings.Contains(out.String(), "FAILED") {
		t.Errorf("table does not contain the filtered status:\n%s", out.String())
	}
}

func TestRunListInstallationsEmpty(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"packages":[],"limit":200}`), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{JSON: true}, &out)
	if err != nil {
		t.Fatalf("run list installations: %v", err)
	}
	var got []publishedPackageInstalls
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(got) != 0 {
		t.Fatalf("got %d packages, want 0", len(got))
	}
}

func TestRunListInstallationsForbidden(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusForbidden, `{"message":"missing right"}`), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{}, &out)
	if err == nil {
		t.Fatal("expected a forbidden error")
	}
	for _, want := range []string{"Listing installations failed", "Forbidden", "missing right", "packages this tenant published"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not contain %q:\n%s", want, err.Error())
		}
	}
}

func TestRunListInstallationsStopsOnRepeatedCursor(t *testing.T) {
	var calls int
	fc := &fakeClient{
		getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, `{
				"packages":[{"packageId":"pkg-A","installs":[{"version":"1.0.0","managed":true,"count":1}]}],
				"nextCursor":"again"
			}`), nil
		},
	}
	var out bytes.Buffer

	err := runListInstallations(context.Background(), fc, listInstallationsOptions{}, &out)
	if err == nil {
		t.Fatal("expected a repeated-cursor error")
	}
	if !strings.Contains(err.Error(), "repeated a results page") {
		t.Fatalf("error = %v", err)
	}
	if calls != 2 {
		t.Fatalf("requests = %d, want 2", calls)
	}
}

func TestValidateListInstallationsOptions(t *testing.T) {
	options := listInstallationsOptions{Package: " pkg-A ", Status: " complete "}
	if err := validateListInstallationsOptions(&options); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if options.Package != "pkg-A" || options.Status != "COMPLETE" {
		t.Fatalf("normalized options = %+v", options)
	}

	failed := listInstallationsOptions{Status: "failed"}
	if err := validateListInstallationsOptions(&failed); err != nil {
		t.Fatalf("lowercase failed should be accepted: %v", err)
	}
	if failed.Status != "FAILED" {
		t.Fatalf("normalized status = %q, want FAILED", failed.Status)
	}
	if err := validateListInstallationsOptions(&listInstallationsOptions{Status: "CANCELED"}); err == nil {
		t.Fatal("expected validation error for CANCELED")
	}
}
