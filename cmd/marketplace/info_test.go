// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// TestRunPackageInfoHumanOutput verifies human readable package metadata.
func TestRunPackageInfoHumanOutput(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, "/marketplace/v1/packages/pkg-1") {
			return jsonResponse(http.StatusOK, `{
				"id":"pkg-1",
				"name":"Demo widgets",
				"description":"Sample package",
				"latestVersion":"2.0.0",
				"versionDetails":{"id":"ver-1","version":"2.0.0","status":"PUBLISHED"},
				"hidden":true
			}`), nil
		}
		t.Fatalf("unexpected GET url %q", url)
		return nil, nil
	}}

	var out bytes.Buffer
	if err := runPackageInfo(context.Background(), c, "pkg-1", "", false, false, &out); err != nil {
		t.Fatalf("runPackageInfo returned %v", err)
	}
	text := out.String()
	for _, want := range []string{"Package pkg-1", "Demo widgets", "Latest version: 2.0.0", "Version: 2.0.0 (PUBLISHED)", "Visibility: hidden"} {
		if !strings.Contains(text, want) {
			t.Errorf("expected output to contain %q, got %q", want, text)
		}
	}
}

// TestRunPackageInfoJSONWithContents verifies JSON output includes the contents inventory.
func TestRunPackageInfoJSONWithContents(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, "/marketplace/v1/packages/pkg-1") {
			return jsonResponse(http.StatusOK, `{"id":"pkg-1","name":"Demo widgets","latestVersion":"1.0.0"}`), nil
		}
		if url == "/marketplace/v1/packages/pkg-1/contents?version=1.0.0" {
			return jsonResponse(http.StatusOK, `{
				"packageId":"pkg-1",
				"version":"1.0.0",
				"contents":[{"objectType":"WORKFLOW","assetPath":"workflows/demo.json","name":"demo"}]
			}`), nil
		}
		t.Fatalf("unexpected GET url %q", url)
		return nil, nil
	}}

	var out bytes.Buffer
	if err := runPackageInfo(context.Background(), c, "pkg-1", "", true, true, &out); err != nil {
		t.Fatalf("runPackageInfo returned %v", err)
	}

	var payload packageInfoOutput
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if payload.Package.ID != "pkg-1" {
		t.Fatalf("unexpected package %+v", payload.Package)
	}
	if payload.Contents == nil || len(payload.Contents.Contents) != 1 {
		t.Fatalf("expected contents, got %+v", payload.Contents)
	}
}

// TestFetchPackageInfoUsesVersionQuery verifies an explicit version is sent as a query parameter.
func TestFetchPackageInfoUsesVersionQuery(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if url != "/marketplace/v1/packages/pkg-1?version=1.0.0" {
			t.Fatalf("unexpected GET url %q", url)
		}
		return jsonResponse(http.StatusOK, `{
			"id":"pkg-1",
			"latestVersion":"2.0.0",
			"versionDetails":{"version":"1.0.0","status":"PUBLISHED"}
		}`), nil
	}}

	pkg, err := fetchPackageInfo(context.Background(), c, "pkg-1", "1.0.0")
	if err != nil {
		t.Fatalf("fetchPackageInfo returned %v", err)
	}
	if pkg.VersionDetails == nil || pkg.VersionDetails.Version != "1.0.0" {
		t.Fatalf("unexpected package %+v", pkg)
	}
}

// TestResolvePackageIDFlagUsesMetadata verifies the local workspace packageId is used by default.
func TestResolvePackageIDFlagUsesMetadata(t *testing.T) {
	dir := t.TempDir()
	meta := Metadata{PackageID: "pkg-local", Publisher: "test", Version: "1.0.0"}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("save metadata: %v", err)
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() {
		_ = os.Chdir(orig)
	}()

	got, err := resolvePackageIDFlag("")
	if err != nil {
		t.Fatalf("resolvePackageIDFlag returned %v", err)
	}
	if got != "pkg-local" {
		t.Fatalf("expected pkg-local, got %q", got)
	}
}

// TestResolvePackageIDFlagRequiresPackageID verifies missing package ids are rejected.
func TestResolvePackageIDFlagRequiresPackageID(t *testing.T) {
	dir := t.TempDir()
	meta := Metadata{Publisher: "test", Version: "1.0.0"}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("save metadata: %v", err)
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() {
		_ = os.Chdir(orig)
	}()

	_, err = resolvePackageIDFlag("")
	if err == nil {
		t.Fatal("expected missing packageId error")
	}
	if !strings.Contains(err.Error(), metadataJsonName) {
		t.Errorf("expected metadata mention, got %v", err)
	}
}

// TestWritePackageContentsTextGroupsByObjectType verifies contents are grouped for human output.
func TestWritePackageContentsTextGroupsByObjectType(t *testing.T) {
	var out bytes.Buffer
	contents := packageContentsResponse{
		PackageID: "pkg-1",
		Version:   "1.0.0",
		Contents: []contentEntry{
			{ObjectType: "WORKFLOW", AssetPath: "workflows/a.json", Name: "a"},
			{ObjectType: "WIDGET", AssetPath: "widgets/b.json", Name: "b"},
		},
	}
	if err := writePackageContentsText(&out, contents); err != nil {
		t.Fatalf("writePackageContentsText returned %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "WIDGET (1)") || !strings.Contains(text, "WORKFLOW (1)") {
		t.Fatalf("expected grouped output, got %q", text)
	}
}

// TestInfoCommandRegistersGetAlias verifies get is an alias for info.
func TestInfoCommandRegistersGetAlias(t *testing.T) {
	cmd := newInfoCommand()
	if cmd.Name() != nameInfo {
		t.Fatalf("expected command name %q, got %q", nameInfo, cmd.Name())
	}
	found := false
	for _, alias := range cmd.Aliases {
		if alias == nameGet {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected alias %q, got %v", nameGet, cmd.Aliases)
	}
}

// TestResolvePackageIDFlagOutsidePackageDir verifies --package-id is required elsewhere.
func TestResolvePackageIDFlagOutsidePackageDir(t *testing.T) {
	dir := t.TempDir()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() {
		_ = os.Chdir(orig)
	}()

	_, err = resolvePackageIDFlag("")
	if err == nil {
		t.Fatal("expected missing --package-id error")
	}
	if !strings.Contains(err.Error(), flagPackageID) {
		t.Errorf("expected --%s in error, got %v", flagPackageID, err)
	}
}

// TestRunPackageInfoContentsUsesNamedVersion verifies contents honor an explicit version.
func TestRunPackageInfoContentsUsesNamedVersion(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		switch url {
		case "/marketplace/v1/packages/pkg-1?version=1.0.0":
			return jsonResponse(http.StatusOK, `{
				"id":"pkg-1",
				"latestVersion":"2.0.0",
				"versionDetails":{"version":"1.0.0","status":"PUBLISHED"}
			}`), nil
		case "/marketplace/v1/packages/pkg-1/contents?version=1.0.0":
			return jsonResponse(http.StatusOK, `{"packageId":"pkg-1","version":"1.0.0","contents":[]}`), nil
		default:
			t.Fatalf("unexpected GET url %q", url)
			return nil, nil
		}
	}}

	var out bytes.Buffer
	if err := runPackageInfo(context.Background(), c, "pkg-1", "1.0.0", true, false, &out); err != nil {
		t.Fatalf("runPackageInfo returned %v", err)
	}
	if !strings.Contains(out.String(), "Contents for version 1.0.0") {
		t.Fatalf("expected versioned contents header, got %q", out.String())
	}
}

func TestRunPackageInfoJSONReadsPublisherRef(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, "/marketplace/v1/packages/pkg-1") {
			return jsonResponse(http.StatusOK, `{
				"id":"pkg-1",
				"name":"Demo",
				"latestVersion":"1.0.0",
				"publisherRef":{"type":"TENANT","id":"tenant-1","name":"Acme"}
			}`), nil
		}
		t.Fatalf("unexpected GET url %q", url)
		return nil, nil
	}}
	var out bytes.Buffer
	if err := runPackageInfo(context.Background(), c, "pkg-1", "", false, true, &out); err != nil {
		t.Fatalf("runPackageInfo: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v\n%s", err, out.String())
	}
	pkg, _ := payload["package"].(map[string]any)
	if _, ok := pkg["package"]; ok {
		t.Fatal("package info stopped wrapping the record in package")
	}
	ref, _ := pkg["publisherRef"].(map[string]any)
	if ref["publisherType"] != "TENANT" || ref["id"] != "tenant-1" {
		t.Fatalf("publisherRef = %#v\n%s", ref, out.String())
	}
}
