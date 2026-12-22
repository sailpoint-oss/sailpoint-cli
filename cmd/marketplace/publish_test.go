// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func seedPublishablePackage(t *testing.T, withPackageID bool) (string, Metadata) {
	t.Helper()
	dir := t.TempDir()
	meta := Metadata{
		Version:     "1.0.0",
		Description: "A demo package for push",
		Integrity:   Integrity{Algorithm: "SHA-256", Digest: placeholderDigest, SignedBy: "sp-cli/test"},
	}
	if withPackageID {
		meta.PackageID = "existing-pkg-id"
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, readmeFileName), []byte("# Demo"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, changelogFileName), []byte("# changelog"), 0o644); err != nil {
		t.Fatalf("write changelog: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName, "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, assetsDirName, "workflows", "wf.json"), []byte(`{"id":"wf1"}`), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	lockCurrentAssets(t, dir, meta)
	return dir, meta
}

func TestBuildPublishRequestRequiresPackageID(t *testing.T) {
	_, err := buildPublishRequest(Metadata{
		Description: "ready to push",
		Integrity:   Integrity{Algorithm: "SHA-256", Digest: "abcd", SignedBy: "sp-cli/test"},
	})
	if err != errMissingPackageID {
		t.Fatalf("expected errMissingPackageID, got %v", err)
	}
}

func TestBuildCreatePackageRequestOmitsArtifact(t *testing.T) {
	req, err := buildCreatePackageRequest(Metadata{
		Description: "desc",
		Visibility:  Visibility{Hidden: true},
	}, "demo")
	if err != nil {
		t.Fatalf("buildCreatePackageRequest: %v", err)
	}
	if req.Name != "demo" || req.Description != "desc" {
		t.Errorf("unexpected create request: %+v", req)
	}
	if !req.Hidden {
		t.Error("expected hidden true on create")
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal create request: %v", err)
	}
	if strings.Contains(string(body), "fileName") || strings.Contains(string(body), "integrity") {
		t.Fatalf("create request unexpectedly declares an artifact: %s", body)
	}
	assertWireHidden(t, body, true)
}

func TestBuildCreatePackageRequestRejectsEmptyName(t *testing.T) {
	_, err := buildCreatePackageRequest(Metadata{Description: "desc"}, "  ")
	if err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("expected name error, got %v", err)
	}
}

func TestBuildCreatePackageRequestRejectsEmptyDescription(t *testing.T) {
	_, err := buildCreatePackageRequest(Metadata{Description: ""}, "demo")
	if err == nil || !strings.Contains(err.Error(), "description must be set") {
		t.Fatalf("expected description error, got %v", err)
	}
}

func TestPackageCreateName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo-pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir package: %v", err)
	}
	if err := saveMetadata(dir, Metadata{Version: "1.0.0"}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if got, err := packageCreateName(dir, ""); err != nil || got != "demo-pkg" {
		t.Errorf("expected the directory name, got %q, %v", got, err)
	}
	if got, err := packageCreateName(dir, "  Renamed Listing "); err != nil || got != "Renamed Listing" {
		t.Errorf("expected the --name override, got %q, %v", got, err)
	}
}

// writeLegacyName puts a name into metadata.json the way an older CLI did.
func writeLegacyName(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, metadataJsonName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read metadata.json: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parse metadata.json: %v", err)
	}
	raw["name"] = name
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal metadata.json: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write metadata.json: %v", err)
	}
}

func TestPackageCreateNamePrefersLegacyNameOverDirectory(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)
	writeLegacyName(t, dir, "Employee Lifecycle")

	if got, err := packageCreateName(dir, ""); err != nil || got != "Employee Lifecycle" {
		t.Errorf("expected the legacy metadata name, got %q, %v", got, err)
	}
	if got, err := packageCreateName(dir, "From Flag"); err != nil || got != "From Flag" {
		t.Errorf("expected --name to win over the legacy name, got %q, %v", got, err)
	}
}

func TestRunPushCreatesListingWithLegacyName(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)
	writeLegacyName(t, dir, "Employee Lifecycle")

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"id":"pkg-new","latestVersion":"1.0.0"}`), nil
	}}
	if _, err := runPush(context.Background(), c, dir, io.Discard); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	var created publishRequest
	if err := json.Unmarshal(c.postBodies[0], &created); err != nil {
		t.Fatalf("create request body: %v", err)
	}
	if created.Name != "Employee Lifecycle" {
		t.Errorf("expected the listing to be created with the legacy name, got %q", created.Name)
	}
	if name, err := legacyMetadataName(dir); err != nil || name != "" {
		t.Errorf("expected the name to be dropped from metadata.json once the listing exists, got %q, %v", name, err)
	}
}

func TestRunPushKeepsLegacyNameWhenCreateFails(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)
	writeLegacyName(t, dir, "Employee Lifecycle")

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{"message":"conflict"}`), nil
	}}
	if _, err := runPush(context.Background(), c, dir, io.Discard); err == nil {
		t.Fatal("expected the create to fail")
	}
	if name, err := legacyMetadataName(dir); err != nil || name != "Employee Lifecycle" {
		t.Errorf("expected the legacy name to survive a failed create, got %q, %v", name, err)
	}
}

func TestBuildPublishRequestUpdate(t *testing.T) {
	req, err := buildPublishRequest(Metadata{
		PackageID:  "pkg-1",
		Integrity:  Integrity{Algorithm: "SHA-256", Digest: "abcd", SignedBy: "sp-cli/test"},
		Visibility: Visibility{Hidden: true},
	})
	if err != nil {
		t.Fatalf("buildPublishRequest: %v", err)
	}
	if req.ID != "pkg-1" {
		t.Errorf("expected id-only update, got %+v", req)
	}
	if req.Name != "" || req.Description != "" {
		t.Errorf("expected omitted name/description on update, got %+v", req)
	}
	if req.Integrity == nil || req.Integrity.Digest != "abcd" {
		t.Errorf("expected artifact declaration, got %+v", req)
	}
	if !req.Hidden {
		t.Error("expected hidden true on update")
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal update request: %v", err)
	}
	if strings.Contains(string(body), "fileName") {
		t.Errorf("update request should not declare fileName: %s", body)
	}
	assertWireHidden(t, body, true)
}

func TestPublishPackageCallsEndpoint(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{
			"id":"pkg-new",
			"name":"demo-pkg",
			"latestVersion":"1.0.0",
			"versionDetails":{"id":"ver-1","version":"1.0.0","status":"DRAFT"}
		}`), nil
	}}

	resp, err := publishPackage(context.Background(), c, publishRequest{Name: "demo-pkg", Description: "desc"})
	if err != nil {
		t.Fatalf("publishPackage: %v", err)
	}
	if !strings.HasSuffix(c.lastURL, publishEndpoint) {
		t.Errorf("expected POST path %q, got %q", publishEndpoint, c.lastURL)
	}
	if resp.ID != "pkg-new" {
		t.Errorf("expected pkg-new, got %q", resp.ID)
	}
	if c.lastHeaders["X-SailPoint-Experimental"] != "true" {
		t.Errorf("expected experimental header, got %+v", c.lastHeaders)
	}
}

func TestPublishPackageAPIError(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{"message":"conflict"}`), nil
	}}
	if _, err := publishPackage(context.Background(), c, publishRequest{Name: "x", Description: "y"}); err == nil || !strings.Contains(err.Error(), "Push failed") {
		t.Fatalf("expected push failed error, got %v", err)
	}
}

func TestRunPublishCreateUpdatesMetadata(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{
			"id":"pkg-new",
			"latestVersion":"1.0.0",
			"versionDetails":{"id":"ver-1","version":"1.0.0","status":"DRAFT"}
		}`), nil
	}}

	result, err := runPublish(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runPublish: %v", err)
	}
	if result.response.ID != "pkg-new" {
		t.Errorf("expected pkg-new, got %q", result.response.ID)
	}

	var created publishRequest
	if err := json.Unmarshal(c.postBodies[0], &created); err != nil {
		t.Fatalf("create request body: %v", err)
	}
	if created.Name != filepath.Base(dir) || created.ID != "" {
		t.Errorf("expected the listing to be created with the directory name, got %+v", created)
	}

	var sent publishRequest
	if err := json.Unmarshal(c.postBody, &sent); err != nil {
		t.Fatalf("request body: %v", err)
	}
	if sent.ID != "pkg-new" || sent.Name != "" || sent.Description != "" {
		t.Errorf("expected final artifact negotiation by package id, got %+v", sent)
	}
	if sent.Integrity == nil || sent.Integrity.Digest == "" || sent.Integrity.Digest == placeholderDigest {
		t.Errorf("request artifact mismatch: %+v", sent)
	}
	if strings.Contains(string(c.postBody), "fileName") {
		t.Errorf("push request should not declare fileName: %s", c.postBody)
	}
	assertWireHidden(t, c.postBody, true)

	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if meta.PackageID != "pkg-new" {
		t.Errorf("expected packageId pkg-new, got %q", meta.PackageID)
	}
	if !meta.Visibility.Hidden {
		t.Error("expected push to set metadata.visibility.hidden true")
	}
}

func TestRunPushUploadsWhenBackendReturnsURL(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)
	var uploaded []byte
	// TLS, because the CLI refuses to upload a package artifact over plain http.
	uploadServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		var err error
		uploaded, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upload: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer uploadServer.Close()
	useTestUploadClient(t, uploadServer)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, fmt.Sprintf(`{
			"id":"pkg-new",
			"latestVersion":"1.0.0",
			"versionDetails":{"id":"ver-1","version":"1.0.0","status":"DRAFT"},
			"uploadUrl":{"url":%q,"method":"PUT","expiresInSeconds":300}
		}`, uploadServer.URL)), nil
	}}

	var out bytes.Buffer
	result, err := runPush(context.Background(), c, dir, &out)
	if err != nil {
		t.Fatalf("runPush: %v", err)
	}
	if len(uploaded) == 0 {
		t.Fatal("expected artifact bytes to be uploaded")
	}
	built, err := os.ReadFile(result.artifactPath)
	if err != nil {
		t.Fatalf("read built artifact: %v", err)
	}
	if !bytes.Equal(uploaded, built) {
		t.Error("uploaded bytes do not match built artifact")
	}
	lock, err := manifestFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("read uploaded manifest: %v", err)
	}
	if lock.PackageID != "pkg-new" {
		t.Fatalf("uploaded manifest packageId = %q, want pkg-new", lock.PackageID)
	}
	zipMeta, err := metadataFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("read uploaded metadata: %v", err)
	}
	if !zipMeta.Visibility.Hidden {
		t.Fatal("uploaded metadata.visibility.hidden = false, want true")
	}
	assertWireHidden(t, c.postBody, true)
	if !strings.Contains(out.String(), "Uploaded artifact") {
		t.Errorf("expected upload summary, got %q", out.String())
	}
}

// TestRunPushRepackagesWhenCatalogueAssignsNewVersion is a push against a package whose
// newest version is already published, where the catalogue opens a DRAFT on the next minor. The
// uploaded archive must contain the assigned version, because publish validation compares
// metadata.json inside the zip against the version the catalogue recorded.
func TestRunPushRepackagesWhenCatalogueAssignsNewVersion(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)
	seeded, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	seeded.Version = "1.1.0"
	if err := saveMetadata(dir, seeded); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	var uploaded []byte
	uploadServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var readErr error
		uploaded, readErr = io.ReadAll(r.Body)
		if readErr != nil {
			t.Errorf("read upload: %v", readErr)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer uploadServer.Close()
	useTestUploadClient(t, uploadServer)

	var declared []publishRequest
	var c *fakeClient
	c = &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		var sent publishRequest
		if unmarshalErr := json.Unmarshal(c.postBody, &sent); unmarshalErr != nil {
			t.Errorf("decode push request: %v", unmarshalErr)
		}
		declared = append(declared, sent)
		return jsonResponse(http.StatusOK, fmt.Sprintf(`{
			"id":"existing-pkg-id",
			"latestVersion":"1.2.0",
			"versionDetails":{"id":"ver-2","version":"1.2.0","status":"DRAFT"},
			"uploadUrl":{"url":%q,"method":"PUT","expiresInSeconds":300}
		}`, uploadServer.URL)), nil
	}}

	result, err := runPush(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runPush: %v", err)
	}

	zipMeta, err := metadataFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("read uploaded metadata: %v", err)
	}
	if zipMeta.Version != "1.2.0" {
		t.Errorf("uploaded metadata.json version = %q, want 1.2.0", zipMeta.Version)
	}
	lock, err := manifestFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("read uploaded manifest: %v", err)
	}
	if lock.Version != "1.2.0" {
		t.Errorf("uploaded manifest.lock.json version = %q, want 1.2.0", lock.Version)
	}

	// The digest declared on the final push has to match the bytes that were uploaded, otherwise
	// the backend looks for the artifact under a key that was never written.
	if len(declared) != 2 {
		t.Fatalf("push declared the artifact %d times, want 2", len(declared))
	}
	final := declared[len(declared)-1]
	if final.Integrity == nil {
		t.Fatal("final push did not declare an artifact")
	}
	built, err := os.ReadFile(result.artifactPath)
	if err != nil {
		t.Fatalf("read built artifact: %v", err)
	}
	if !bytes.Equal(uploaded, built) {
		t.Error("uploaded bytes do not match the built artifact")
	}
	if declared[0].Integrity != nil && declared[0].Integrity.Digest == final.Integrity.Digest {
		t.Error("expected the repackaged archive to have a different digest than the first attempt")
	}

	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if meta.Version != "1.2.0" {
		t.Errorf("metadata.json version = %q, want 1.2.0", meta.Version)
	}
	if meta.Integrity.Digest != final.Integrity.Digest {
		t.Errorf("metadata digest = %q, want the declared digest %q", meta.Integrity.Digest, final.Integrity.Digest)
	}
}

// TestRunPushFailsWhenCatalogueKeepsMovingTheVersion fails when the catalogue assigns a different version after the archive is rebuilt.
func TestRunPushFailsWhenCatalogueKeepsMovingTheVersion(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)

	pushes := 0
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		pushes++
		return jsonResponse(http.StatusOK, fmt.Sprintf(`{
			"id":"existing-pkg-id",
			"latestVersion":"9.%d.0",
			"versionDetails":{"id":"ver-9","version":"9.%d.0","status":"DRAFT"}
		}`, pushes, pushes)), nil
	}}

	_, err := runPush(context.Background(), c, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "moved this package to version 9.2.0") {
		t.Fatalf("expected a moving version error, got %v", err)
	}
	if pushes != 2 {
		t.Errorf("push declared the artifact %d times, want 2", pushes)
	}
}

func TestRunPublishUpdateUsesPackageID(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{
			"id":"existing-pkg-id",
			"latestVersion":"1.0.0",
			"versionDetails":{"id":"ver-1","version":"1.0.0","status":"DRAFT"}
		}`), nil
	}}

	_, err := runPublish(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runPublish: %v", err)
	}

	var sent publishRequest
	if err := json.Unmarshal(c.postBody, &sent); err != nil {
		t.Fatalf("request body: %v", err)
	}
	if sent.ID != "existing-pkg-id" {
		t.Errorf("expected update by id, got %+v", sent)
	}
	assertWireHidden(t, c.postBody, true)
}

func TestRunPublishBuildsByDefault(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"id":"pkg-new","latestVersion":"1.0.0"}`), nil
	}}

	result, err := runPublish(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runPublish: %v", err)
	}
	if result.artifactPath == "" {
		t.Fatal("expected artifact path from implicit build")
	}
	if _, err := os.Stat(result.artifactPath); err != nil {
		t.Fatalf("expected built artifact: %v", err)
	}
}

func TestRunPushRejectsAssetLockMismatchBeforeCreatingPackage(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)
	extra := filepath.Join(dir, assetsDirName, "workflows", "extra.json")
	if err := os.WriteFile(extra, []byte(`{"id":"extra"}`), 0o644); err != nil {
		t.Fatalf("write extra asset: %v", err)
	}
	called := false
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, `{}`), nil
	}}

	_, err := runPush(context.Background(), c, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "was never added to manifest.lock.json") {
		t.Fatalf("expected asset lock mismatch, got %v", err)
	}
	if called {
		t.Fatal("push called the API before validating manifest.lock.json")
	}
}

func TestRunPublishRebuildsExistingArtifact(t *testing.T) {
	dir, _ := seedPublishablePackage(t, false)

	// Pre-place the expected artifact. Push must rebuild it so the digest reflects source.
	artifactPath := filepath.Join(dir, artifactFileName)
	if err := os.WriteFile(artifactPath, []byte("SENTINEL"), 0o644); err != nil {
		t.Fatalf("seed artifact: %v", err)
	}

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"id":"pkg-new","latestVersion":"1.0.0"}`), nil
	}}

	var out bytes.Buffer
	result, err := runPublish(context.Background(), c, dir, &out)
	if err != nil {
		t.Fatalf("runPublish: %v", err)
	}
	if result.artifactPath != artifactPath {
		t.Errorf("expected reuse of %q, got %q", artifactPath, result.artifactPath)
	}
	if b, _ := os.ReadFile(artifactPath); string(b) == "SENTINEL" {
		t.Error("expected existing artifact to be rebuilt")
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Errorf("expected no-upload message, got %q", out.String())
	}
}

func TestCreatePackageRequestOmitsPublisherRef(t *testing.T) {
	req, err := buildCreatePackageRequest(Metadata{Description: "A package", Visibility: Visibility{}}, "demo")
	if err != nil {
		t.Fatalf("buildCreatePackageRequest: %v", err)
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "publisherRef") {
		t.Fatalf("create body = %s", body)
	}
}

func TestPublishPackageReadsPublisherRef(t *testing.T) {
	for _, ref := range []string{
		`{"publisherType":"TENANT","id":"tenant-1","name":"Acme"}`,
		`{"type":"TENANT","id":"tenant-1","name":"Acme"}`,
	} {
		c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"id":"pkg-new","name":"demo","publisherRef":`+ref+`}`), nil
		}}
		resp, err := publishPackage(context.Background(), c, publishRequest{Name: "demo", Description: "desc"})
		if err != nil {
			t.Fatalf("publishPackage: %v", err)
		}
		if resp.ID != "pkg-new" || resp.PublisherRef == nil || resp.PublisherRef.Type != "TENANT" || resp.PublisherRef.ID != "tenant-1" {
			t.Fatalf("response = %+v ref %+v", resp, resp.PublisherRef)
		}
	}
}

func TestPublishCommandInvalidPackageDir(t *testing.T) {
	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newPushCommand())
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"push", t.TempDir()})

	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "not a valid marketplace package") {
		t.Fatalf("expected not-a-valid-package error, got %v", err)
	}
}
