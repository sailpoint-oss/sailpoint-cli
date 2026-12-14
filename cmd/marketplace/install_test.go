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
	"time"
)

// TestRunInstallPollsUntilComplete verifies status polling through a completed installation.
func TestRunInstallPollsUntilComplete(t *testing.T) {
	polls := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("default install must not auto-confirm, got %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{
				"installationId":"inst-1",
				"status":"PENDING",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"pollUrl":"/marketplace/v1/installations/inst-1"
			}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if !strings.HasSuffix(url, "/marketplace/v1/installations/inst-1") {
				t.Fatalf("unexpected GET url %q", url)
			}
			polls++
			switch polls {
			case 1:
				return jsonResponse(http.StatusNotFound, `{}`), nil
			case 2:
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"VALIDATING"}`), nil
			default:
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
			}
		},
	}

	got, err := runInstall(context.Background(), c, "pkg-1", "1.0.0", io.Discard)
	if err != nil {
		t.Fatalf("runInstall returned %v", err)
	}
	if got.Status != "COMPLETE" || got.InstallationID != "inst-1" {
		t.Fatalf("unexpected result %+v", got)
	}
	if polls < 3 {
		t.Fatalf("expected at least 3 polls, got %d", polls)
	}

	var req installRequest
	if err := json.Unmarshal(c.postBody, &req); err != nil {
		t.Fatalf("post body decode returned %v", err)
	}
	if req.PackageID != "pkg-1" || req.Version != "1.0.0" {
		t.Fatalf("unexpected request %+v", req)
	}
	if c.lastHeaders["X-SailPoint-Experimental"] != "true" {
		t.Errorf("expected experimental header, got %+v", c.lastHeaders)
	}
}

// TestRunInstallReusesExistingInstallation verifies that a completed reused response skips polling.
func TestRunInstallReusesExistingInstallation(t *testing.T) {
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("default install must not auto-confirm, got %q", url)
			}
			if strings.Contains(url, "force=true") {
				t.Fatalf("did not expect force on default install, got %q", url)
			}
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-existing",
				"status":"COMPLETE",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"pollUrl":"/marketplace/v1/installations/inst-existing",
				"reused":true
			}`), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			t.Fatal("reuse must not poll")
			return nil, nil
		},
	}

	var out strings.Builder
	got, err := runInstall(context.Background(), c, "pkg-1", "1.0.0", &out)
	if err != nil {
		t.Fatalf("runInstall returned %v", err)
	}
	if got.InstallationID != "inst-existing" || got.Status != "COMPLETE" {
		t.Fatalf("unexpected result %+v", got)
	}
	if !got.Reused {
		t.Fatalf("expected reused result, got %+v", got)
	}
	if out.Len() != 0 {
		t.Fatalf("expected command output to own the success line, got %q", out.String())
	}
}

// TestWriteInstallSuccessPrintsReusedFields verifies reused install output includes the values needed to identify it.
func TestWriteInstallSuccessPrintsReusedFields(t *testing.T) {
	var out strings.Builder
	writeInstallSuccess(&out, installationStatus{
		InstallationID: "inst-existing",
		PackageID:      "pkg-1",
		Version:        "1.0.0",
		Status:         statusComplete,
		Reused:         true,
	})

	for _, value := range []string{"inst-existing", "pkg-1", "1.0.0", statusComplete, "already installed"} {
		if !strings.Contains(out.String(), value) {
			t.Errorf("reused install field %q missing from %q", value, out.String())
		}
	}
}

// TestRunInstallPollsReusedInstallationBeforeComplete verifies that only a completed reused response skips polling.
func TestRunInstallPollsReusedInstallationBeforeComplete(t *testing.T) {
	polls := 0
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"installationId":"inst-reused","status":"INSTALLING","reused":true}`), nil
		},
		getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
			polls++
			if strings.HasSuffix(endpoint, installationDetailPath) {
				t.Fatalf("completed install must not request detail without --%s", flagPreview)
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-reused","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
		},
	}
	var out strings.Builder

	result, err := runInstall(context.Background(), c, "pkg-1", "1.0.0", &out)
	if err != nil {
		t.Fatalf("runInstall returned %v", err)
	}
	if polls != 1 || result.Status != statusComplete || !result.Reused {
		t.Fatalf("unexpected reused install processing, polls=%d result=%+v", polls, result)
	}
	if !strings.Contains(out.String(), "inst-reused") {
		t.Fatalf("reused progress did not identify the existing installation %q", out.String())
	}
}

// TestStartInstallationForwardsForce verifies that force is included in the installation request.
func TestStartInstallationForwardsForce(t *testing.T) {
	c := &fakeClient{postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
		if !strings.Contains(url, "force=true") {
			t.Fatalf("expected force=true in %q", url)
		}
		return jsonResponse(http.StatusAccepted, `{"installationId":"inst-force","status":"PENDING"}`), nil
	}}
	force := true
	got, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", force, false)
	if err != nil {
		t.Fatalf("startInstallation returned %v", err)
	}
	if got.InstallationID != "inst-force" {
		t.Fatalf("unexpected response %+v", got)
	}
}

// TestRunInstallReturnsInstallationFailure verifies that an unsuccessful status returns its code.
func TestRunInstallReturnsInstallationFailure(t *testing.T) {
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-2","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-2",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"status":"FAILED",
				"errorCode":"INSTALL_FAILED",
				"errorMessage":"installation failed"
			}`), nil
		},
	}

	_, err := runInstall(context.Background(), c, "pkg-1", "1.0.0", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "FAILED") || !strings.Contains(err.Error(), "INSTALL_FAILED") {
		t.Fatalf("expected FAILED error with code, got %v", err)
	}
}

// TestStartInstallationAPIError verifies that create errors include the code and tracking ID.
func TestStartInstallationAPIError(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{"trackingId":"trk-1","messages":["PACKAGE_ALREADY_INSTALLED"]}`), nil
	}}
	force := false

	_, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", force, false)
	if err == nil {
		t.Fatalf("expected install failed error, got %v", err)
	}
	if !strings.Contains(err.Error(), "PACKAGE_ALREADY_INSTALLED") || !strings.Contains(err.Error(), "trk-1") {
		t.Errorf("expected message and tracking ID surfaced, got %v", err)
	}
	if !strings.Contains(err.Error(), "--"+flagForce) {
		t.Errorf("expected force retry flag, got %v", err)
	}
}

// TestStartInstallationForcedConflictDoesNotRepeatForce verifies conflict advice receives the original force value.
func TestStartInstallationForcedConflictDoesNotRepeatForce(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{"messages":["PACKAGE_ALREADY_INSTALLED"]}`), nil
	}}
	force := true

	_, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", force, false)
	if err == nil {
		t.Fatal("expected install conflict")
	}
	if strings.Contains(err.Error(), "--"+flagForce) {
		t.Errorf("forced install advice repeated force in %q", err)
	}
}

// TestStartInstallationInProgress attaches to the active installation identified by a conflict.
func TestStartInstallationInProgress(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusConflict, `{
			"trackingId":"trk-2",
			"messages":["INSTALL_IN_PROGRESS: pkg-1 (installationId=inst-9, version=1.0.0, status=INSTALLING)"]
		}`), nil
	}}
	force := false

	got, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", force, false)
	if err != nil {
		t.Fatalf("startInstallation returned %v", err)
	}
	if !got.Attached || got.InstallationID != "inst-9" || got.Version != "1.0.0" || got.Status != "INSTALLING" {
		t.Fatalf("unexpected active installation %+v", got)
	}
}

// TestRunInstallFollowsActiveNonPreviewInstallation waits without attempting a preview decision.
func TestRunInstallFollowsActiveNonPreviewInstallation(t *testing.T) {
	posts := 0
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			posts++
			return jsonResponse(http.StatusConflict, `{
				"messages":["INSTALL_IN_PROGRESS: pkg-1 (installationId=inst-9, version=1.0.0, status=INSTALLING)"]
			}`), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-9",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"status":"COMPLETE"
			}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstall(context.Background(), c, "pkg-1", "1.0.0", &out)
	if err != nil {
		t.Fatalf("runInstall returned %v", err)
	}
	if got.InstallationID != "inst-9" || got.Status != statusComplete || posts != 1 {
		t.Fatalf("result=%+v posts=%d, want attached COMPLETE after one create request", got, posts)
	}
	if !strings.Contains(out.String(), "Following active installation inst-9") {
		t.Errorf("active installation message missing from %q", out.String())
	}
}

// TestRunInstallResolvesLatestVersionWhenOmitted verifies the latest published version is installed by default.
func TestRunInstallResolvesLatestVersionWhenOmitted(t *testing.T) {
	c := &fakeClient{
		postFn: func(_ context.Context, _ string, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusAccepted, `{
				"installationId":"inst-3",
				"status":"PENDING",
				"packageId":"pkg-1",
				"version":"2.0.0"
			}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, "/marketplace/v1/packages/pkg-1") {
				return jsonResponse(http.StatusOK, `{"id":"pkg-1","latestVersion":"2.0.0"}`), nil
			}
			if strings.HasSuffix(url, "/marketplace/v1/installations/inst-3") {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-3","packageId":"pkg-1","version":"2.0.0","status":"COMPLETE"}`), nil
			}
			t.Fatalf("unexpected GET url %q", url)
			return nil, nil
		},
	}

	got, err := runInstall(context.Background(), c, "pkg-1", "", io.Discard)
	if err != nil {
		t.Fatalf("runInstall returned %v", err)
	}
	if got.Status != "COMPLETE" {
		t.Fatalf("unexpected result %+v", got)
	}

	var req installRequest
	if err := json.Unmarshal(c.postBody, &req); err != nil {
		t.Fatalf("post body decode returned %v", err)
	}
	if req.PackageID != "pkg-1" || req.Version != "2.0.0" {
		t.Fatalf("expected install with latest version 2.0.0, got %+v", req)
	}
}

// TestResolveInstallVersionRequiresLatestVersion covers a package with nothing published. The
// operator can act on this, so the message names the --version flag rather than a JSON field.
func TestResolveInstallVersionRequiresLatestVersion(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"id":"pkg-1","latestVersion":""}`), nil
	}}

	_, err := resolveInstallVersion(context.Background(), c, "pkg-1", "")
	if err == nil {
		t.Fatalf("expected a missing published version error, got %v", err)
	}
	if !strings.Contains(err.Error(), "--version") {
		t.Errorf("expected the message to name the --version flag, got %v", err)
	}
	if strings.Contains(err.Error(), "latestVersion") {
		t.Errorf("expected no JSON field name in the message, got %v", err)
	}
}

// TestPollInstallationUnsuccessfulStatuses verifies each stopping status returns a useful error.
func TestPollInstallationUnsuccessfulStatuses(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantContain []string
	}{
		{
			name: "preview failed",
			body: `{
				"installationId":"i","packageId":"p","version":"1","status":"PREVIEW_FAILED",
				"errorCode":"PREVIEW_ERRORS","errorMessage":"installation preview reported errors"
			}`,
			wantContain: []string{"PREVIEW_FAILED", "PREVIEW_ERRORS"},
		},
		{
			name:        "cancelled",
			body:        `{"installationId":"i","packageId":"p","version":"1","status":"CANCELLED"}`,
			wantContain: []string{"CANCELLED"},
		},
		{
			name: "confirmation timed out",
			body: `{
				"installationId":"i","packageId":"p","version":"1","status":"CANCELLED",
				"errorCode":"CONFIRMATION_TIMED_OUT","errorMessage":"installation was not confirmed within the confirmation window"
			}`,
			wantContain: []string{"CONFIRMATION_TIMED_OUT"},
		},
		{
			name:        "discarded",
			body:        `{"installationId":"i","packageId":"p","version":"1","status":"DISCARDED"}`,
			wantContain: []string{"DISCARDED"},
		},
		{
			name: "integrity mismatch",
			body: `{
				"installationId":"i","packageId":"p","version":"1","status":"FAILED",
				"errorCode":"PACKAGE_INTEGRITY_MISMATCH","errorMessage":"digest mismatch"
			}`,
			wantContain: []string{errPackageIntegrityMismatch},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
				if strings.HasSuffix(endpoint, installationDetailPath) {
					return jsonResponse(http.StatusNotFound, `{"messages":["no installation findings are available"]}`), nil
				}
				return jsonResponse(http.StatusOK, tc.body), nil
			}}
			interval := time.Millisecond
			timeout := time.Minute
			_, err := pollInstallation(context.Background(), c, "i", nil, io.Discard, interval, timeout, noInstallWait)
			if err == nil {
				t.Fatal("expected error")
			}
			got := err.Error()
			for _, want := range tc.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("expected %q in %q", want, got)
				}
			}
		})
	}
}

// TestPollInstallationNonInteractivePreviewReady asks for a decision instead of waiting through the pause.
func TestPollInstallationNonInteractivePreviewReady(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusNotFound, `{"messages":["no installation findings are available"]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-pr","packageId":"p","version":"1","status":"PREVIEW_READY"}`), nil
	}}
	timeout := time.Second
	var out strings.Builder
	_, err := pollInstallation(context.Background(), c, "inst-pr", nil, &out, defaultPollInterval, timeout, noInstallWait)
	if err == nil {
		t.Fatal("expected non-interactive preview error")
	}
	got := err.Error()
	for _, want := range []string{statusPreviewReady, "interactive", waitStatusCommand("inst-pr")} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
	if strings.Contains(err.Error(), "Identity Security Cloud") {
		t.Errorf("install poll still sent the user to Identity Security Cloud in %q", err)
	}
}

// TestPollInstallationUsesDedicatedDetailTimeout verifies detail does not reuse the polling deadline.
func TestPollInstallationUsesDedicatedDetailTimeout(t *testing.T) {
	detailStarted := false
	c := &fakeClient{getFn: func(ctx context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			detailStarted = true
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) < time.Second {
				t.Fatalf("detail request did not receive its dedicated timeout")
			}
			return nil, context.DeadlineExceeded
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"FAILED","errorCode":"INSTALL_FAILED"}`), nil
	}}

	interval := time.Millisecond
	timeout := 10 * time.Millisecond
	_, err := pollInstallation(context.Background(), c, "inst-1", nil, io.Discard, interval, timeout, noInstallWait)
	if err == nil {
		t.Fatal("expected deadline error")
	}
	if !detailStarted {
		t.Fatal("expected installation detail request")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("detail deadline replaced the known installation failure %v", err)
	}
	for _, want := range []string{statusFailed, errInstallFailed, "inst-1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("known failure field %q missing from %v", want, err)
		}
	}
}

// TestRunInstallCommandPrintsReusedSuccessAfterPolling verifies the create response still selects the reused completion message.
func TestRunInstallCommandPrintsReusedSuccessAfterPolling(t *testing.T) {
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-reused",
				"packageId":"response-package",
				"version":"2.0.0",
				"status":"INSTALLING",
				"reused":true
			}`), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"installationId":"inst-reused","status":"COMPLETE"}`), nil
		},
	}
	var out strings.Builder
	timeout := time.Second
	force := false

	err := runInstallCommand(context.Background(), c, "request-package", "1.0.0", strings.NewReader(""), &out, timeout, force, false, noInstallWait)
	if err != nil {
		t.Fatalf("runInstallCommand returned %v", err)
	}
	for _, field := range []string{"inst-reused", "response-package", "2.0.0", statusComplete} {
		if !strings.Contains(out.String(), field) {
			t.Errorf("reused completion field %q missing from %q", field, out.String())
		}
	}
	if !strings.Contains(out.String(), "already installed") {
		t.Errorf("reused active installation did not use the already installed completion message in %q", out.String())
	}
	if strings.Contains(out.String(), "Installed package") {
		t.Errorf("reused installation used the new installation completion branch in %q", out.String())
	}
}

// TestPollInstallationStopsRetryingNotFoundAfterStatus verifies a missing installation cannot be treated as create visibility delay after it was observed.
func TestPollInstallationStopsRetryingNotFoundAfterStatus(t *testing.T) {
	requests := 0
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		requests++
		if requests == 1 {
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"INSTALLING"}`), nil
		}
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	options := installPollOptions{retryNotFound: true}
	interval := time.Millisecond
	timeout := time.Second

	_, err := pollInstallationForTest(context.Background(), c, "inst-1", io.Discard, interval, timeout, options)
	if err == nil {
		t.Fatal("expected missing installation error")
	}
	if requests != 2 {
		t.Fatalf("status requests = %d, want 2", requests)
	}
}

// TestMarketplaceBodyReadCancellationUsesCLIError verifies response reads retain context causes without printing raw context text.
func TestMarketplaceBodyReadCancellationUsesCLIError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := func() *http.Response {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: readErrorCloser{}}
	}
	c := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return response(), nil
		},
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return response(), nil
		},
	}
	force := false
	tests := []struct {
		name   string
		invoke func() error
	}{
		{name: "package lookup", invoke: func() error {
			_, err := resolveInstallVersion(ctx, c, "pkg-1", "")
			return err
		}},
		{name: "create", invoke: func() error {
			_, err := startInstallation(ctx, c, "pkg-1", "1.0.0", force, false)
			return err
		}},
		{name: "status", invoke: func() error {
			_, _, err := getInstallation(ctx, c, "inst-1", inspectStatusCommand("inst-1"))
			return err
		}},
		{name: "detail", invoke: func() error {
			_, err := getInstallationDetail(ctx, c, "inst-1", detailStatusCommand("inst-1"))
			return err
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.invoke()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation cause, got %v", err)
			}
			if strings.Contains(err.Error(), context.Canceled.Error()) {
				t.Errorf("raw context text was printed in %q", err)
			}
		})
	}
}

// TestMarketplaceBodyReadContextErrorUsesCLIError verifies a context read error is remapped before the context state is visible.
func TestMarketplaceBodyReadContextErrorUsesCLIError(t *testing.T) {
	response := &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     make(http.Header),
		Body:       readErrorCloser{err: context.DeadlineExceeded},
	}
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return response, nil
	}}

	_, err := resolveInstallVersion(context.Background(), c, "pkg-1", "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline cause, got %v", err)
	}
	if strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Errorf("raw context text was printed in %q", err)
	}
}

// TestInstallTransportFailuresUseFinishedContext verifies package lookup and create remap client errors to the command context.
func TestInstallTransportFailuresUseFinishedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return nil, errors.New("different get error")
		},
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return nil, errors.New("different post error")
		},
	}
	force := false

	_, lookupErr := resolveInstallVersion(ctx, c, "pkg-1", "")
	_, createErr := startInstallation(ctx, c, "pkg-1", "1.0.0", force, false)
	for _, err := range []error{lookupErr, createErr} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected cancellation cause, got %v", err)
		}
		if strings.Contains(err.Error(), context.Canceled.Error()) {
			t.Errorf("raw context text was printed in %q", err)
		}
	}
}

// readErrorCloser returns a configured error when a response body is read.
type readErrorCloser struct {
	err error
}

// Read returns a deterministic response body error.
func (r readErrorCloser) Read([]byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	return 0, errors.New("body read failed")
}

// Close satisfies io.ReadCloser for response fixtures.
func (readErrorCloser) Close() error {
	return nil
}
