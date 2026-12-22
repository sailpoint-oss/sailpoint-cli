// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/log"
	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// TestUploadArtifactSuccess PUTs the zip to the presigned URL.
func TestUploadArtifactSuccess(t *testing.T) {
	var method string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	if err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: srv.URL}, cmdPublish); err != nil {
		t.Fatalf("uploadArtifact: %v", err)
	}
	if method != http.MethodPut {
		t.Errorf("expected PUT, got %s", method)
	}
}

// TestUploadArtifactFailureNamesTheCommandToRerun covers a 403, which is not retried. The
// advice has to name the command the publisher ran, not the hidden submit command.
func TestUploadArtifactFailureNamesTheCommandToRerun(t *testing.T) {
	var calls int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: srv.URL}, cmdPush)
	if err == nil {
		t.Fatal("expected error on non-2xx response")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("expected a single upload attempt, got %d", got)
	}
	if !strings.Contains(err.Error(), "Run 'sail marketplace push' again to get a fresh upload URL") {
		t.Errorf("expected the push command in the advice, got %v", err)
	}
	if strings.Contains(err.Error(), nameSubmit) {
		t.Errorf("expected no mention of the hidden submit command, got %v", err)
	}
}

// TestUploadArtifactRetriesServiceUnavailable covers a transient S3 503, which must send the
// artifact again and succeed without telling the publisher to resubmit.
func TestUploadArtifactRetriesServiceUnavailable(t *testing.T) {
	var calls int32
	var sizes []int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		sizes = append(sizes, int64(len(body)))
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	if err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: srv.URL}, cmdPublish); err != nil {
		t.Fatalf("uploadArtifact: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
	for i, size := range sizes {
		if size == 0 {
			t.Errorf("attempt %d sent an empty body", i+1)
		}
	}
}

// TestUploadPackageArtifactNoURLIsNoOp covers a submit response with no upload URL, which
// means the artifact is already in the catalog and nothing is sent.
func TestUploadPackageArtifactNoURLIsNoOp(t *testing.T) {
	dir, _ := seedSubmittablePackage(t, "pkg-123")
	meta, _ := loadMetadata(dir)

	if err := uploadPackageArtifact(context.Background(), dir, meta, submitResponse{}, io.Discard, cmdPublish); err != nil {
		t.Fatalf("expected no-op when upload URL absent, got %v", err)
	}
}

// TestCheckUploadTargetRefusesUntrustworthyLocations covers the upload location the service
// chooses. Anything but an https PUT to a plain host could send the artifact, and the signature
// that comes with it, somewhere the publisher never agreed to.
func TestCheckUploadTargetRefusesUntrustworthyLocations(t *testing.T) {
	tests := []struct {
		name   string
		target *uploadURL
	}{
		{"no target", nil},
		{"empty url", &uploadURL{URL: "  "}},
		{"plain http", &uploadURL{URL: "http://127.0.0.1:2379/v2/keys/x"}},
		{"other scheme", &uploadURL{URL: "file:///etc/passwd"}},
		{"no host", &uploadURL{URL: "https:///object"}},
		{"embedded credentials", &uploadURL{URL: "https://user:pass@bucket.example.com/object"}},
		{"unexpected method", &uploadURL{URL: "https://bucket.example.com/object", Method: http.MethodDelete}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := checkUploadTarget(tc.target); err == nil {
				t.Fatal("expected the upload location to be refused")
			}
		})
	}

	// An https target with no method defaults to PUT, which is the only method the CLI sends.
	method, err := checkUploadTarget(&uploadURL{URL: "https://bucket.example.com/object"})
	if err != nil || method != http.MethodPut {
		t.Fatalf("expected a PUT default, got %q (%v)", method, err)
	}
}

// TestUploadArtifactErrorsNeverPrintTheSignedURL covers a location the CLI refuses. The URL
// carries a signature, so no error may repeat it.
func TestUploadArtifactErrorsNeverPrintTheSignedURL(t *testing.T) {
	signed := "http://bucket.example.com/object?X-Amz-Signature=SECRETVALUE"

	err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: signed}, cmdPublish)
	if err == nil {
		t.Fatal("expected plain http to be refused")
	}
	for _, unwanted := range []string{"SECRETVALUE", "X-Amz-Signature", "bucket.example.com"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("error leaks %q: %v", unwanted, err)
		}
	}
}

// TestUploadArtifactDebugNamesTheS3Attempt covers --debug. The line says the CLI is uploading
// to S3 and names the host. The signature in the query string stays out of the log.
func TestUploadArtifactDebugNamesTheS3Attempt(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	buf := captureDebugLog(t)
	signed := srv.URL + "/package.zip?X-Amz-Signature=SECRETVALUE&X-Amz-Credential=cred"
	if err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: signed}, cmdPush); err != nil {
		t.Fatalf("uploadArtifact: %v", err)
	}
	logged := buf.String()
	if !strings.Contains(logged, "trying to upload the package to S3") {
		t.Fatalf("expected the S3 upload stage, got %s", logged)
	}
	if !strings.Contains(logged, "push") {
		t.Fatalf("expected the push command in the stage, got %s", logged)
	}
	for _, unwanted := range []string{"SECRETVALUE", "X-Amz-Signature", "X-Amz-Credential"} {
		if strings.Contains(logged, unwanted) {
			t.Errorf("debug log leaks %q: %s", unwanted, logged)
		}
	}
}

// TestUploadArtifactDebugLogsTheS3Error covers a 403 whose body is S3 XML. Debug records the
// status and the S3 code, and still does not print the signed URL.
func TestUploadArtifactDebugLogsTheS3Error(t *testing.T) {
	const body = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>AccessDenied</Code><Message>Request has expired</Message></Error>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	buf := captureDebugLog(t)
	signed := srv.URL + "?X-Amz-Signature=SECRETVALUE"
	err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: signed}, cmdPush)
	if err == nil {
		t.Fatal("expected error on 403")
	}
	logged := buf.String()
	if !strings.Contains(logged, "package upload failed") || !strings.Contains(logged, "AccessDenied") {
		t.Fatalf("expected the S3 error in the debug log, got %s", logged)
	}
	if strings.Contains(logged, "SECRETVALUE") {
		t.Errorf("debug log leaks the signature: %s", logged)
	}
}

// TestUploadArtifactDebugIsSilentWithoutDebug covers the default log level. Stage lines stay off.
func TestUploadArtifactDebugIsSilentWithoutDebug(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	useTestUploadClient(t, srv)

	buf := captureDebugLogAt(t, log.InfoLevel)
	if err := uploadArtifact(context.Background(), writeTempArtifact(t), &uploadURL{URL: srv.URL}, cmdPush); err != nil {
		t.Fatalf("uploadArtifact: %v", err)
	}
	if logged := buf.String(); logged != "" {
		t.Fatalf("expected no debug output, got %s", logged)
	}
}

func captureDebugLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	return captureDebugLogAt(t, log.DebugLevel)
}

func captureDebugLogAt(t *testing.T, level log.Level) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := log.GetLevel()
	log.SetOutput(buf)
	log.SetLevel(level)
	t.Cleanup(func() {
		log.SetLevel(prev)
		log.SetOutput(os.Stderr)
	})
	return buf
}

func useTestUploadClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	original := newUploadHTTPClient
	t.Cleanup(func() { newUploadHTTPClient = original })
	newUploadHTTPClient = func() *http.Client {
		return &http.Client{Transport: client.NewRetryTransport(srv.Client().Transport)}
	}
}

func writeTempArtifact(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "artifact.zip")
	if err := os.WriteFile(path, []byte("payload"), 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	return path
}
