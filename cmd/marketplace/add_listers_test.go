// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// collect runs a lister and joins its pages.
func collect(l objectLister, c *fakeClient) ([]listedObject, bool, error) {
	var all []listedObject
	truncated, err := l(context.Background(), c, func(page []listedObject) { all = append(all, page...) })
	return all, truncated, err
}

func TestEveryObjectTypeHasALister(t *testing.T) {
	for _, ot := range objectTypes {
		if listerByAPIType[ot.APIType] == nil {
			t.Errorf("object type %s has no lister in listerByAPIType", ot.APIType)
		}
	}
}

// pagedTransforms answers /transforms/v1 with total objects split into pages.
func pagedTransforms(t *testing.T, total int, seen *[]url.Values) *fakeClient {
	return &fakeClient{getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		if u.Path != listTransformsEndpoint {
			t.Fatalf("path = %s, want %s", u.Path, listTransformsEndpoint)
		}
		q := u.Query()
		*seen = append(*seen, q)
		var offset, limit int
		_, _ = fmt.Sscan(q.Get("offset"), &offset)
		_, _ = fmt.Sscan(q.Get("limit"), &limit)
		var items []string
		for i := offset; i < total && i < offset+limit; i++ {
			items = append(items, fmt.Sprintf(`{"id":"t%d","name":"Transform %d","type":"lower"}`, i, i))
		}
		return jsonResponse(http.StatusOK, "["+strings.Join(items, ",")+"]"), nil
	}}
}

func TestListTenantTransformsPagesAndFiltersBuiltIns(t *testing.T) {
	var seen []url.Values
	c := pagedTransforms(t, listPageSize+3, &seen)

	objects, truncated, err := collect(listTenantTransforms, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if truncated {
		t.Fatal("truncated = true, want false")
	}
	if len(objects) != listPageSize+3 {
		t.Fatalf("got %d objects, want %d", len(objects), listPageSize+3)
	}
	if len(seen) != 2 {
		t.Fatalf("got %d requests, want 2", len(seen))
	}

	var pages []int
	if _, err := listTenantTransforms(context.Background(), pagedTransforms(t, listPageSize+3, &seen), func(page []listedObject) {
		pages = append(pages, len(page))
	}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(pages) != 2 || pages[0] != listPageSize || pages[1] != 3 {
		t.Fatalf("pages = %v, want [%d 3]: each page must be emitted as it arrives", pages, listPageSize)
	}
	for _, q := range seen {
		if q.Get("filters") != "internal eq false" {
			t.Fatalf("filters = %q, want internal eq false", q.Get("filters"))
		}
	}
	if objects[0].Description != "lower" {
		t.Fatalf("description = %q, want the transform type", objects[0].Description)
	}
}

func TestListTenantTransformsStopsAtCap(t *testing.T) {
	var seen []url.Values
	c := pagedTransforms(t, maxListedObjectsPerType+500, &seen)

	objects, truncated, err := collect(listTenantTransforms, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !truncated || len(objects) != maxListedObjectsPerType {
		t.Fatalf("got %d objects, truncated=%v; want %d, true", len(objects), truncated, maxListedObjectsPerType)
	}
}

func TestListTenantFormsUnwrapsResults(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
		if !strings.HasPrefix(rawURL, listFormsEndpoint+"?") {
			t.Fatalf("url = %s", rawURL)
		}
		return jsonResponse(http.StatusOK, `{"count":2,"results":[{"id":"f1","name":"Form One"},{"id":"f2","name":"Form Two","description":"d"}]}`), nil
	}}
	objects, _, err := collect(listTenantForms, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(objects) != 2 || objects[1].ID != "f2" || objects[1].Description != "d" {
		t.Fatalf("objects = %+v", objects)
	}
}

func TestListTenantWorkflowsSingleCall(t *testing.T) {
	calls := 0
	c := &fakeClient{getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
		calls++
		if rawURL != listWorkflowsEndpoint {
			t.Fatalf("url = %s, want %s", rawURL, listWorkflowsEndpoint)
		}
		return jsonResponse(http.StatusOK, `[{"id":"w1","name":"Joiner"},{"name":"no id is skipped"}]`), nil
	}}
	objects, _, err := collect(listTenantWorkflows, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if calls != 1 || len(objects) != 1 || objects[0].Name != "Joiner" {
		t.Fatalf("calls=%d objects=%+v", calls, objects)
	}
}

func TestListTenantUIPluginsUsesInstanceID(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, _ string, headers map[string]string) (*http.Response, error) {
		if headers["X-SailPoint-Experimental"] != "true" {
			t.Fatal("missing experimental header")
		}
		return jsonResponse(http.StatusOK, `[{"pluginInstanceId":"p1","alias":"demo","name":{"en":"Demo Plugin"}},{"pluginInstanceId":"p2","alias":"bare"}]`), nil
	}}
	objects, _, err := collect(listTenantUIPlugins, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	want := []listedObject{
		{ID: "p1", Name: "Demo Plugin", Description: "demo"},
		{ID: "p2", Name: "bare", Description: "bare"},
	}
	if len(objects) != len(want) || objects[0] != want[0] || objects[1] != want[1] {
		t.Fatalf("objects = %+v, want %+v", objects, want)
	}
}

func TestListTenantWidgetsFollowsCursor(t *testing.T) {
	cursor := base64.StdEncoding.EncodeToString([]byte(`{"scope":"tenant","name":"b"}`))
	var queries []url.Values
	c := &fakeClient{getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
		u, _ := url.Parse(rawURL)
		if u.Path != listWidgetsEndpoint {
			t.Fatalf("path = %s", u.Path)
		}
		queries = append(queries, u.Query())
		if u.Query().Get("offset") == "" {
			return jsonResponse(http.StatusOK, `{"offset":"`+cursor+`","widgets":[{"widgetSpec":{"widgetUniqueName":"acme.a","title":"Widget A"}}]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"widgets":[{"widgetSpec":{"widgetUniqueName":"acme.b"}}]}`), nil
	}}
	objects, _, err := collect(listTenantWidgets, c)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(queries) != 2 || queries[0].Get("scope") != "tenant" || queries[1].Get("offset") != cursor {
		t.Fatalf("queries = %v", queries)
	}
	if len(objects) != 2 || objects[0].ID != "acme.a" || objects[0].Name != "Widget A" || objects[1].Name != "acme.b" {
		t.Fatalf("objects = %+v", objects)
	}
}

func TestListTenantWidgetsStopsOnRepeatedCursor(t *testing.T) {
	calls := 0
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusOK, `{"offset":"same","widgets":[{"widgetSpec":{"widgetUniqueName":"x"}}]}`), nil
	}}
	if _, _, err := collect(listTenantWidgets, c); err != nil {
		t.Fatalf("list: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestListerReportsHTTPError(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusForbidden, `{"detailCode":"403 Forbidden"}`), nil
	}}
	_, _, err := collect(listTenantForms, c)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("err = %v, want HTTP 403", err)
	}
}
