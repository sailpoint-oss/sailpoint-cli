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
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

func seedSubmittablePackage(t *testing.T, packageID string) (dir, digest string) {
	t.Helper()
	dir = initializedPackage(t)

	// Write a stand-in built artifact and record its hash so the integrity guard passes.
	artifactPath := filepath.Join(dir, artifactFileName)
	if err := os.WriteFile(artifactPath, []byte("demo-pkg zip bytes"), 0o644); err != nil {
		t.Fatalf("seed artifact: %v", err)
	}
	d, err := sha256File(artifactPath)
	if err != nil {
		t.Fatalf("hash artifact: %v", err)
	}
	digest = d

	meta := Metadata{
		Version:     "1.0.0",
		Description: "A demo package",
		PackageID:   packageID,
		Integrity: Integrity{
			Algorithm: "SHA-256",
			Digest:    digest,
			SignedBy:  "sp-cli/1.0.0",
		},
		Visibility: Visibility{Hidden: true},
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	return dir, digest
}

// startUploadServer stands in for S3; the returned func reports the bytes and method it received.
func startUploadServer(t *testing.T) (*httptest.Server, func() ([]byte, string)) {
	t.Helper()
	var (
		mu     sync.Mutex
		body   []byte
		method string
	)
	// TLS, because the CLI refuses to upload a package artifact over plain http.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body, method = b, r.Method
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	useTestUploadClient(t, srv)
	return srv, func() ([]byte, string) {
		mu.Lock()
		defer mu.Unlock()
		return body, method
	}
}

func TestRunSubmitCallsEndpoint(t *testing.T) {
	dir, digest := seedSubmittablePackage(t, "pkg-123")
	srv, received := startUploadServer(t)

	respBody := fmt.Sprintf(`{
		"id":"pkg-123",
		"name":"demo-pkg",
		"latestVersion":"1.0.0",
		"versionDetails":{
			"id":"ver-1",
			"packageId":"pkg-123",
			"version":"1.0.0",
			"status":"UPLOADING",
			"integrityDigest":"sha256:%s",
			"artifactS3Key":"marketplace/acme/pkg-123/1.0.0/demo-pkg.zip"
		},
		"uploadUrl":{"url":%q,"method":"PUT","expiresInSeconds":300}
	}`, digest, srv.URL)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, respBody), nil
	}}

	resp, err := runSubmit(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runSubmit: %v", err)
	}
	if want := "/marketplace/v1/packages/pkg-123/submit"; !strings.HasSuffix(c.lastURL, want) {
		t.Errorf("expected POST path %q, got %q", want, c.lastURL)
	}
	if c.lastHeaders["X-SailPoint-Experimental"] != "true" {
		t.Errorf("expected experimental header, got %+v", c.lastHeaders)
	}
	if resp.ID != "pkg-123" || resp.version() != "1.0.0" || resp.status() != "UPLOADING" {
		t.Errorf("unexpected response: id=%q version=%q status=%q", resp.ID, resp.version(), resp.status())
	}

	var body submitRequest
	if err := json.Unmarshal(c.postBody, &body); err != nil {
		t.Fatalf("unmarshal submit body: %v (raw: %s)", err, c.postBody)
	}
	if strings.Contains(string(c.postBody), "fileName") {
		t.Errorf("submit request should not declare fileName: %s", c.postBody)
	}
	if body.Integrity.Algorithm != "SHA-256" || body.Integrity.Digest != digest || body.Integrity.SignedBy != "sp-cli/1.0.0" {
		t.Errorf("unexpected integrity block: %+v", body.Integrity)
	}
	if !body.Hidden {
		t.Error("expected hidden true on submit")
	}
	assertWireHidden(t, c.postBody, true)

	// The artifact bytes must have been PUT to the presigned URL.
	gotBytes, gotMethod := received()
	wantBytes, _ := os.ReadFile(filepath.Join(dir, artifactFileName))
	if gotMethod != http.MethodPut {
		t.Errorf("expected PUT to upload URL, got %s", gotMethod)
	}
	if !bytes.Equal(gotBytes, wantBytes) {
		t.Errorf("uploaded bytes do not match artifact: got %q want %q", gotBytes, wantBytes)
	}
}

func TestRunPublishReviewRequestsPublicVisibility(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)
	var upsertBody, submitBody []byte
	var c *fakeClient
	c = &fakeClient{postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, "/submit") {
			submitBody = append([]byte(nil), c.postBody...)
			return jsonResponse(http.StatusOK, `{
				"id":"existing-pkg-id",
				"latestVersion":"1.0.0",
				"versionDetails":{"version":"1.0.0","status":"UPLOADING"}
			}`), nil
		}
		upsertBody = append([]byte(nil), c.postBody...)
		return jsonResponse(http.StatusOK, `{
			"id":"existing-pkg-id",
			"latestVersion":"1.0.0",
			"versionDetails":{"version":"1.0.0","status":"DRAFT"}
		}`), nil
	}}

	_, err := runPublishReview(context.Background(), c, dir, false, io.Discard)
	if err != nil {
		t.Fatalf("runPublishReview: %v", err)
	}

	assertWireHidden(t, upsertBody, false)
	assertWireHidden(t, submitBody, false)
	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("load metadata: %v", err)
	}
	if meta.Visibility.Hidden {
		t.Fatal("expected metadata.visibility.hidden false after publish --public")
	}
}

func TestRunPublishReviewKeepsPackageHidden(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)
	var upsertBody, submitBody []byte
	var c *fakeClient
	c = &fakeClient{postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, "/submit") {
			submitBody = append([]byte(nil), c.postBody...)
			return jsonResponse(http.StatusOK, `{
				"id":"existing-pkg-id",
				"latestVersion":"1.0.0",
				"versionDetails":{"version":"1.0.0","status":"UPLOADING"}
			}`), nil
		}
		upsertBody = append([]byte(nil), c.postBody...)
		return jsonResponse(http.StatusOK, `{
			"id":"existing-pkg-id",
			"latestVersion":"1.0.0",
			"versionDetails":{"version":"1.0.0","status":"DRAFT"}
		}`), nil
	}}

	_, err := runPublishReview(context.Background(), c, dir, true, io.Discard)
	if err != nil {
		t.Fatalf("runPublishReview: %v", err)
	}

	assertWireHidden(t, upsertBody, true)
	assertWireHidden(t, submitBody, true)
	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("load metadata: %v", err)
	}
	if !meta.Visibility.Hidden {
		t.Fatal("expected metadata.visibility.hidden true after publish without --public")
	}
}

func TestRunSubmitUploadURLAsString(t *testing.T) {
	dir, _ := seedSubmittablePackage(t, "pkg-123")
	srv, received := startUploadServer(t)

	respBody := fmt.Sprintf(`{
		"id":"pkg-123",
		"latestVersion":"1.0.0",
		"versionDetails":{"version":"1.0.0","status":"UPLOADING","artifactS3Key":"marketplace/x/pkg-123/1.0.0/demo-pkg.zip"},
		"uploadUrl":%q
	}`, srv.URL)

	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, respBody), nil
	}}

	resp, err := runSubmit(context.Background(), c, dir, io.Discard)
	if err != nil {
		t.Fatalf("runSubmit: %v", err)
	}
	if resp.UploadURL == nil || resp.UploadURL.URL != srv.URL {
		t.Fatalf("expected uploadURL parsed from string, got %+v", resp.UploadURL)
	}

	if _, gotMethod := received(); gotMethod != http.MethodPut {
		t.Errorf("expected PUT to upload URL, got %s", gotMethod)
	}
}

func TestRunSubmitRequiresBuiltArtifact(t *testing.T) {
	dir, _ := seedSubmittablePackage(t, "pkg-123")
	// Reset the digest to the init-time placeholder to simulate an unbuilt package.
	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	meta.Integrity.Digest = placeholderDigest
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	called := false
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, `{}`), nil
	}}

	_, err = runSubmit(context.Background(), c, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "integrity digest is not set") {
		t.Fatalf("expected missing digest error, got %v", err)
	}
	if called {
		t.Error("expected no API call when digest is not set")
	}
}

func TestRunSubmitRejectsDigestMismatch(t *testing.T) {
	dir, _ := seedSubmittablePackage(t, "pkg-123")
	artifactPath := filepath.Join(dir, artifactFileName)
	if err := os.WriteFile(artifactPath, []byte("tampered zip bytes"), 0o644); err != nil {
		t.Fatalf("overwrite artifact: %v", err)
	}

	called := false
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, `{}`), nil
	}}

	_, err := runSubmit(context.Background(), c, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("expected digest mismatch error, got %v", err)
	}
	if called {
		t.Error("expected no API call when artifact digest mismatches metadata")
	}
}

func TestRunSubmitRequiresPackageID(t *testing.T) {
	dir, _ := seedSubmittablePackage(t, "")

	called := false
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		called = true
		return jsonResponse(http.StatusOK, `{}`), nil
	}}

	_, err := runSubmit(context.Background(), c, dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no packageId") {
		t.Fatalf("expected missing packageId error, got %v", err)
	}
	if called {
		t.Error("expected no API call when packageId is missing")
	}
}

func TestRunSubmitRequiresInitializedPackage(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{}`), nil
	}}
	_, err := runSubmit(context.Background(), c, t.TempDir(), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not a valid marketplace package") {
		t.Fatalf("expected not-a-valid-package error, got %v", err)
	}
}

func TestSubmitPackageAPIError(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{"trackingId":"trk-9","messages":["no DRAFT to submit"]}`), nil
	}}

	req := submitRequest{Integrity: Integrity{Algorithm: "SHA-256", Digest: "abc123", SignedBy: "sp-cli/1.0.0"}}
	_, err := submitPackage(context.Background(), c, "pkg-123", req)
	if err == nil || !strings.Contains(err.Error(), "Publish failed") {
		t.Fatalf("expected submit failed error, got %v", err)
	}
	if !strings.Contains(err.Error(), "no DRAFT to submit") || !strings.Contains(err.Error(), "trk-9") {
		t.Errorf("expected message and tracking ID surfaced, got %v", err)
	}
}

func TestPublishCommandWarnsOnPublic(t *testing.T) {
	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newPublishCommand())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"publish", "--public", t.TempDir()})

	_ = root.Execute()
	if !strings.Contains(out.String(), "Warning: public functionality still under active development and won't work as intended") {
		t.Fatalf("expected public-in-progress warning, got %q", out.String())
	}
}

func TestSubmitCommandInvalidPackageDir(t *testing.T) {
	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newSubmitCommand())
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"submit", t.TempDir()})

	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "not a valid marketplace package") {
		t.Fatalf("expected not-a-valid-package error, got %v", err)
	}
}
