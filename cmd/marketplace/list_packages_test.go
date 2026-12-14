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

func TestRunListPackagesTableUsesLatestVersionDetails(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, headers map[string]string) (*http.Response, error) {
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := parsed.Query().Get("count"); got != "true" {
				t.Fatalf("count = %q, want true", got)
			}
			if got := parsed.Query().Get("visibility"); got != "" {
				t.Fatalf("visibility = %q, want omitted", got)
			}
			if headers["X-SailPoint-Experimental"] != "true" {
				t.Fatal("experimental header was not sent")
			}
			return jsonResponse(http.StatusOK, `[{
				"id":"pkg-1",
				"name":"Lifecycle",
				"description":"Onboarding flows",
				"publisher":"acme-org",
				"publisherTenant":"acme-org",
				"publisherRef":{"publisherType":"TENANT","id":"tenant-uuid-1","name":"Acme Corp"},
				"latestVersion":"1.2.0",
				"created":"2026-01-01T00:00:00Z",
				"modified":"2026-09-04T12:00:00Z",
				"versionDetails":{"version":"1.2.0","status":"PUBLISHED","hidden":false}
			}]`, "87"), nil
		},
	}
	var out bytes.Buffer

	err := runListPackages(context.Background(), fc, listPackagesOptions{
		Limit:  50,
		Offset: 0,
	}, &out)

	if err != nil {
		t.Fatalf("run list packages: %v", err)
	}
	if !strings.Contains(out.String(), "Showing 1 of 87") {
		t.Errorf("table output missing count line:\n%s", out.String())
	}
	for _, want := range []string{"pkg-1", "Lifecycle", "1.2.0", "Acme Corp", "PUBLISHED", "PUBLIC"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("table does not contain %q:\n%s", want, out.String())
		}
	}
	for _, unwanted := range []string{"Onboarding flows", "2026-09-04T12:00:00Z", "acme-org"} {
		if strings.Contains(out.String(), unwanted) {
			t.Errorf("table unexpectedly contains %q:\n%s", unwanted, out.String())
		}
	}
}

func TestRunListPackagesJSONFlattensStatusAndVisibility(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `[{
				"id":"pkg-2",
				"name":"Shared",
				"description":"A shared package",
				"publisher":"globex-org",
				"publisherTenant":"globex-org",
				"publisherRef":{"publisherType":"TENANT","id":"2c9180835d2e5168015d32f890ca1581","name":"Globex Corporation"},
				"latestVersion":"3.0.0",
				"created":"2026-01-01T00:00:00Z",
				"modified":"2026-09-01T00:00:00Z",
				"versionDetails":{"version":"3.0.0","status":"DRAFT","hidden":true}
			}]`, "12"), nil
		},
	}
	var out bytes.Buffer

	err := runListPackages(context.Background(), fc, listPackagesOptions{
		Limit:  25,
		Offset: 5,
		JSON:   true,
	}, &out)

	if err != nil {
		t.Fatalf("run list packages: %v", err)
	}
	if strings.Contains(out.String(), "Showing") {
		t.Fatalf("JSON stdout includes count line: %s", out.String())
	}
	if strings.Contains(out.String(), "versionDetails") {
		t.Fatalf("JSON still includes versionDetails: %s", out.String())
	}
	var got []packageListItem
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(got) != 1 {
		t.Fatalf("got %d packages, want 1", len(got))
	}
	pkg := got[0]
	if pkg.Status != "DRAFT" || pkg.Visibility != "PRIVATE" {
		t.Fatalf("status=%q visibility=%q, want DRAFT and PRIVATE", pkg.Status, pkg.Visibility)
	}
	if pkg.Description != "A shared package" || pkg.Created == "" || pkg.Modified == "" {
		t.Fatalf("missing description/timestamps: %+v", pkg)
	}
	wantRef := publisherRef{Type: "TENANT", ID: "2c9180835d2e5168015d32f890ca1581", Name: "Globex Corporation"}
	if pkg.PublisherRef == nil || *pkg.PublisherRef != wantRef {
		t.Fatalf("publisherRef = %+v, want %+v", pkg.PublisherRef, wantRef)
	}
}

// TestRunListPackagesJSONLeavesOutTheOrgName proves --json never writes the
// publisher's org name, even while the catalog still sends it in publisher and
// publisherTenant, and writes no publisherRef for a row that has none.
func TestRunListPackagesJSONLeavesOutTheOrgName(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `[{
				"id":"pkg-3","name":"Legacy","latestVersion":"1.0.0",
				"publisher":"acme-org","publisherTenant":"acme-org"
			}]`), nil
		},
	}
	var out bytes.Buffer

	if err := runListPackages(context.Background(), fc, listPackagesOptions{Limit: 50, JSON: true}, &out); err != nil {
		t.Fatalf("run list packages: %v", err)
	}
	for _, unwanted := range []string{"acme-org", `"publisher"`, `"publisherTenant"`, `"publisherRef"`} {
		if strings.Contains(out.String(), unwanted) {
			t.Errorf("JSON contains %s:\n%s", unwanted, out.String())
		}
	}
}

// TestRunListPackagesPublisherColumn proves the Publisher column shows the
// tenant display name from publisherRef, is blank when there is none, and never
// shows the org name the catalog still sends beside it, or the ref's id and type.
func TestRunListPackagesPublisherColumn(t *testing.T) {
	const orgNames = `"publisher":"acme-org","publisherTenant":"acme-org"`
	tests := []struct {
		name          string
		row           string
		wantPublisher string
	}{
		{
			name:          "display name from publisherRef",
			row:           orgNames + `,"publisherRef":{"publisherType":"TENANT","id":"tenant-uuid-1","name":"Acme Corp"}`,
			wantPublisher: "Acme Corp",
		},
		{
			name:          "name is trimmed",
			row:           orgNames + `,"publisherRef":{"publisherType":"TENANT","id":"tenant-uuid-1","name":" Acme Corp "}`,
			wantPublisher: "Acme Corp",
		},
		{
			name: "publisherRef without a name is blank",
			row:  orgNames + `,"publisherRef":{"publisherType":"TENANT","id":"tenant-uuid-1"}`,
		},
		{
			name: "blank name is blank",
			row:  orgNames + `,"publisherRef":{"publisherType":"TENANT","id":"tenant-uuid-1","name":"  "}`,
		},
		{
			name: "no publisherRef is blank",
			row:  orgNames,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `[{"id":"pkg-1","name":"Lifecycle","latestVersion":"1.0.0",` + tt.row + `}]`

			var items []packageListAPIItem
			if err := json.Unmarshal([]byte(body), &items); err != nil {
				t.Fatalf("decode row: %v", err)
			}
			if got := publisherDisplayName(flattenPackageList(items)[0]); got != tt.wantPublisher {
				t.Errorf("publisherDisplayName = %q, want %q", got, tt.wantPublisher)
			}

			fc := &fakeClient{
				getFn: func(_ context.Context, _ string, _ map[string]string) (*http.Response, error) {
					return jsonResponse(http.StatusOK, body), nil
				},
			}
			var out bytes.Buffer
			if err := runListPackages(context.Background(), fc, listPackagesOptions{Limit: 50}, &out); err != nil {
				t.Fatalf("run list packages: %v", err)
			}
			if tt.wantPublisher != "" && !strings.Contains(out.String(), tt.wantPublisher) {
				t.Errorf("table does not show publisher %q:\n%s", tt.wantPublisher, out.String())
			}
			for _, unwanted := range []string{"acme-org", "tenant-uuid-1", "TENANT"} {
				if strings.Contains(out.String(), unwanted) {
					t.Errorf("table shows %q:\n%s", unwanted, out.String())
				}
			}
		})
	}
}

func TestRunListPackagesSendsVisibilityQuery(t *testing.T) {
	fc := &fakeClient{
		getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
			parsed, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := parsed.Query().Get(flagVisibility); got != visibilityPublic {
				t.Fatalf("visibility = %q, want %q", got, visibilityPublic)
			}
			return jsonResponse(http.StatusOK, `[]`), nil
		},
	}
	var out bytes.Buffer
	err := runListPackages(context.Background(), fc, listPackagesOptions{
		Visibility: "public",
		Limit:      50,
	}, &out)
	if err != nil {
		t.Fatalf("run list packages: %v", err)
	}
}

func TestValidateListPackagesOptions(t *testing.T) {
	if err := validateListPackagesOptions(&listPackagesOptions{Limit: 0}); err == nil {
		t.Fatal("expected validation error for limit 0")
	}
	if err := validateListPackagesOptions(&listPackagesOptions{Limit: 50, Offset: -1}); err == nil {
		t.Fatal("expected validation error for negative offset")
	}

	options := listPackagesOptions{Limit: 251}
	if err := validateListPackagesOptions(&options); err != nil {
		t.Fatalf("limit above the cap should be trimmed, not rejected: %v", err)
	}
	if options.Limit != maxListLimit {
		t.Fatalf("limit = %d, want %d", options.Limit, maxListLimit)
	}

	if err := validateListPackagesOptions(&listPackagesOptions{Limit: 50, Visibility: "ALL"}); err == nil {
		t.Fatal("expected validation error for unknown visibility")
	}
	ok := listPackagesOptions{Limit: 50, Visibility: "public"}
	if err := validateListPackagesOptions(&ok); err != nil {
		t.Fatalf("lowercase public should be accepted: %v", err)
	}
	if ok.Visibility != visibilityPublic {
		t.Fatalf("normalized visibility = %q, want %s", ok.Visibility, visibilityPublic)
	}
	private := listPackagesOptions{Limit: 50, Visibility: "Private"}
	if err := validateListPackagesOptions(&private); err != nil {
		t.Fatalf("mixed-case private should be accepted: %v", err)
	}
	if private.Visibility != visibilityPrivate {
		t.Fatalf("normalized visibility = %q, want %s", private.Visibility, visibilityPrivate)
	}
}

func TestListCommandRequiresExplicitResource(t *testing.T) {
	cmd := newListCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute list command: %v", err)
	}
	if !strings.Contains(out.String(), nameListPackages) {
		t.Fatalf("list help does not show packages subcommand:\n%s", out.String())
	}
	if !strings.Contains(out.String(), nameListInstallations) {
		t.Fatalf("list help does not show installations subcommand:\n%s", out.String())
	}
}

func TestRunListPackagesJSONWritesPublisherType(t *testing.T) {
	tests := []struct {
		name string
		ref  string
	}{
		{name: "publisherType", ref: `{"publisherType":"TENANT","id":"tenant-1","name":"Acme"}`},
		{name: "type", ref: `{"type":"TENANT","id":"tenant-1","name":"Acme"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := `[{"id":"pkg-1","name":"Lifecycle","latestVersion":"1.0.0","publisherRef":` + test.ref + `}]`
			fc := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
				return jsonResponse(http.StatusOK, body), nil
			}}
			var out bytes.Buffer
			if err := runListPackages(context.Background(), fc, listPackagesOptions{Limit: 50, JSON: true}, &out); err != nil {
				t.Fatalf("run list packages: %v", err)
			}
			var got []map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v\n%s", err, out.String())
			}
			ref, _ := got[0]["publisherRef"].(map[string]any)
			if ref["publisherType"] != "TENANT" || ref["id"] != "tenant-1" || ref["name"] != "Acme" {
				t.Fatalf("publisherRef = %#v", ref)
			}
			if _, ok := ref["type"]; ok {
				t.Fatalf("publisherRef still has type: %#v", ref)
			}
		})
	}
}
