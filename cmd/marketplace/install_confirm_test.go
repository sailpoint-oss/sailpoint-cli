// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const previewWarningBody = `{
	"installationId":"inst-1",
	"status":"PREVIEW_READY",
	"packageId":"pkg-1",
	"version":"1.0.0",
	"preview":{"modules":[{"module":"domain-objects","findings":[
		{"code":"MISSING_SOURCE","severity":"WARNING","message":"Transform source does not exist","target":{"kind":"TYPE","ref":"TRANSFORM"}}
	],"objects":[]}]}
}`

const previewCleanBody = `{
	"installationId":"inst-1",
	"status":"PREVIEW_READY",
	"packageId":"pkg-1",
	"version":"1.0.0",
	"preview":{"modules":[{"module":"domain-objects","findings":[],"objects":[
		{"type":"TRANSFORM","action":"CREATE","target":{"kind":"ASSET","ref":"assets/transforms/title"}}
	]}]}
}`

const previewErrorBody = `{
	"installationId":"inst-1",
	"status":"PREVIEW_READY",
	"packageId":"pkg-1",
	"version":"1.0.0",
	"preview":{"modules":[{"module":"domain-objects","findings":[
		{"code":"INVALID","severity":"ERROR","message":"Package cannot be installed","target":{"kind":"TYPE","ref":"TRANSFORM"}}
	],"objects":[]}]}
}`

// TestStartInstallationOmitsAutoConfirmByDefault verifies default install does not send autoConfirm.
func TestStartInstallationOmitsAutoConfirmByDefault(t *testing.T) {
	c := &fakeClient{postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
		if strings.Contains(url, "autoConfirm=true") {
			t.Fatalf("did not expect autoConfirm=true in %q", url)
		}
		return jsonResponse(http.StatusAccepted, `{"installationId":"inst-pause","status":"PENDING"}`), nil
	}}
	got, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", false, false)
	if err != nil {
		t.Fatalf("startInstallation returned %v", err)
	}
	if got.InstallationID != "inst-pause" {
		t.Fatalf("unexpected response %+v", got)
	}
}

// TestStartInstallationSendsAutoConfirmWhenRequested verifies --auto-confirm is opt-in.
func TestStartInstallationSendsAutoConfirmWhenRequested(t *testing.T) {
	c := &fakeClient{postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
		if !strings.Contains(url, "autoConfirm=true") {
			t.Fatalf("expected autoConfirm=true in %q", url)
		}
		return jsonResponse(http.StatusAccepted, `{"installationId":"inst-yes","status":"PENDING"}`), nil
	}}
	got, err := startInstallation(context.Background(), c, "pkg-1", "1.0.0", false, true)
	if err != nil {
		t.Fatalf("startInstallation returned %v", err)
	}
	if got.InstallationID != "inst-yes" {
		t.Fatalf("unexpected response %+v", got)
	}
}

// TestRunInstallDefaultPromptsOnCleanPreview shows the install summary even with no warnings.
func TestRunInstallDefaultPromptsOnCleanPreview(t *testing.T) {
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("did not expect autoConfirm=true in %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewCleanBody), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
		},
	}

	var out strings.Builder
	_, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader(""), &out, false)
	if err == nil || !strings.Contains(err.Error(), statusPreviewReady) {
		t.Fatalf("expected interactive PREVIEW_READY failure, got %v", err)
	}
	if !strings.Contains(out.String(), "CREATE") || !strings.Contains(out.String(), "assets/transforms/title") {
		t.Errorf("clean preview summary missing from %q", out.String())
	}
	if !strings.Contains(out.String(), "Proceed with installation?") {
		t.Errorf("clean preview prompt missing from %q", out.String())
	}
}

// TestRunInstallAttachesToPreviewReadyConflict confirms a paused installation instead of creating another one.
func TestRunInstallAttachesToPreviewReadyConflict(t *testing.T) {
	statusPolls := 0
	confirms := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationConfirmPath) {
				confirms++
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-active","status":"INSTALLING"}`), nil
			}
			return jsonResponse(http.StatusConflict, `{
				"messages":["INSTALL_IN_PROGRESS: pkg-1 (installationId=inst-active, version=1.0.0, status=PREVIEW_READY)"]
			}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, `{
					"installationId":"inst-active",
					"status":"PREVIEW_READY",
					"packageId":"pkg-1",
					"version":"1.0.0",
					"preview":{"modules":[]}
				}`), nil
			}
			statusPolls++
			if confirms == 0 {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-active","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-active","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader("y\n"), &out, false)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.InstallationID != "inst-active" || got.Status != statusComplete || confirms != 1 {
		t.Fatalf("result=%+v confirms=%d, want attached COMPLETE with one confirm", got, confirms)
	}
	if !strings.Contains(out.String(), "Following active installation inst-active") {
		t.Errorf("active installation message missing from %q", out.String())
	}
}

// TestRunInstallSkipsStaleConfirmation follows an installation handled by another session.
func TestRunInstallSkipsStaleConfirmation(t *testing.T) {
	statusReads := 0
	confirms := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationConfirmPath) {
				confirms++
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewCleanBody), nil
			}
			statusReads++
			status := statusPreviewReady
			if statusReads > 1 {
				status = statusComplete
			}
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"status":"`+status+`"
			}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstallWithInput(
		context.Background(),
		c,
		"pkg-1",
		"1.0.0",
		strings.NewReader("y\n"),
		&out,
		false,
	)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.Status != statusComplete || confirms != 0 {
		t.Fatalf("status=%s confirms=%d, want COMPLETE without confirm", got.Status, confirms)
	}
	if !strings.Contains(out.String(), "Installation is no longer waiting for confirmation (status: COMPLETE).") {
		t.Errorf("stale confirmation message missing from %q", out.String())
	}
}

// TestRunInstallRecoversWhenConfirmationRaces follows a decision made after the status recheck.
func TestRunInstallRecoversWhenConfirmationRaces(t *testing.T) {
	statusReads := 0
	confirms := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if !strings.HasSuffix(url, installationConfirmPath) {
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING"}`), nil
			}
			confirms++
			return jsonResponse(http.StatusConflict, `{
				"detailCode":"INSTALL_NOT_AWAITING_CONFIRMATION",
				"messages":["INSTALL_NOT_AWAITING_CONFIRMATION: the installation is not waiting for a confirmation decision"]
			}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewCleanBody), nil
			}
			statusReads++
			status := statusPreviewReady
			if statusReads > 2 {
				status = statusComplete
			}
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"status":"`+status+`"
			}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstallWithInput(
		context.Background(),
		c,
		"pkg-1",
		"1.0.0",
		strings.NewReader("y\n"),
		&out,
		false,
	)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.Status != statusComplete || confirms != 1 {
		t.Fatalf("status=%s confirms=%d, want COMPLETE after one raced confirm", got.Status, confirms)
	}
	if !strings.Contains(out.String(), "Installation is no longer waiting for confirmation (status: COMPLETE).") {
		t.Errorf("raced confirmation message missing from %q", out.String())
	}
}

// TestRunInstallDifferentVersionCanCancelPreviewReadyConflict lets an upgrade discard the blocking preview.
func TestRunInstallDifferentVersionCanCancelPreviewReadyConflict(t *testing.T) {
	cancels := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationCancelPath) {
				cancels++
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-old","status":"CANCELLED"}`), nil
			}
			return jsonResponse(http.StatusConflict, `{
				"messages":["INSTALL_IN_PROGRESS: pkg-1 (installationId=inst-old, version=1.0.0, status=PREVIEW_READY)"]
			}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, `{
					"installationId":"inst-old",
					"status":"PREVIEW_READY",
					"packageId":"pkg-1",
					"version":"1.0.0",
					"preview":{"modules":[]}
				}`), nil
			}
			if cancels > 0 {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-old","packageId":"pkg-1","version":"1.0.0","status":"CANCELLED"}`), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-old","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
		},
	}

	var out strings.Builder
	_, err := runInstallWithInput(context.Background(), c, "pkg-1", "2.0.0", strings.NewReader("n\n"), &out, false)
	if err == nil || !strings.Contains(err.Error(), statusCancelled) {
		t.Fatalf("expected cancelled active installation, got %v", err)
	}
	if cancels != 1 {
		t.Fatalf("cancels = %d, want 1", cancels)
	}
	for _, want := range []string{"Requested version 2.0.0", "active version 1.0.0", "Cancel the active installation"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q: %q", want, out.String())
		}
	}
}

// TestRunInstallConfirmsPreviewWarnings resumes polling after the user continues.
func TestRunInstallConfirmsPreviewWarnings(t *testing.T) {
	statusPolls := 0
	confirms := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationConfirmPath) {
				confirms++
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"INSTALLING","packageId":"pkg-1","version":"1.0.0"}`), nil
			}
			if strings.HasSuffix(url, installationCancelPath) {
				t.Fatalf("did not expect cancel, got %q", url)
			}
			if strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("default install must not auto-confirm, got %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewWarningBody), nil
			}
			statusPolls++
			if confirms == 0 {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader("y\n"), &out, false)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.Status != statusComplete || confirms != 1 {
		t.Fatalf("status=%s confirms=%d, want COMPLETE with one confirm", got.Status, confirms)
	}
	if !strings.Contains(out.String(), "Transform source does not exist") {
		t.Errorf("warning finding missing from %q", out.String())
	}
	if !strings.Contains(out.String(), "Continue installation?") {
		t.Errorf("continue prompt missing from %q", out.String())
	}
}

// TestRunInstallCancelsPreviewWarnings stops the paused install when the user declines.
func TestRunInstallCancelsPreviewWarnings(t *testing.T) {
	cancels := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationCancelPath) {
				cancels++
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"CANCELLED","packageId":"pkg-1","version":"1.0.0"}`), nil
			}
			if strings.HasSuffix(url, installationConfirmPath) {
				t.Fatalf("did not expect confirm, got %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewWarningBody), nil
			}
			if cancels > 0 {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"CANCELLED"}`), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
		},
	}

	_, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader("n\n"), io.Discard, false)
	if err == nil || !strings.Contains(err.Error(), statusCancelled) {
		t.Fatalf("expected cancelled install, got %v", err)
	}
	if cancels != 1 {
		t.Fatalf("cancels = %d, want 1", cancels)
	}
}

// TestPollInstallationPreviewErrorsDoNotConfirm treats blocking findings as a failed preview.
func TestPollInstallationPreviewErrorsDoNotConfirm(t *testing.T) {
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			t.Fatalf("did not expect POST during preview errors, got %q", url)
			return nil, nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewErrorBody), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
		},
	}

	_, err := pollInstallation(context.Background(), c, "inst-1", strings.NewReader("y\n"), io.Discard, defaultPollInterval, defaultPollTimeout, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "Package cannot be installed") {
		t.Fatalf("expected preview error findings, got %v", err)
	}
}

// TestRunInstallAutoConfirmSkipsCleanPreviewPause keeps unattended installs on the autoConfirm path.
func TestRunInstallAutoConfirmSkipsCleanPreviewPause(t *testing.T) {
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if !strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("expected autoConfirm=true in %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				t.Fatalf("clean auto-confirm install must not request preview, got %q", url)
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
		},
	}

	got, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader(""), io.Discard, true)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.Status != statusComplete {
		t.Fatalf("status = %s, want COMPLETE", got.Status)
	}
}

// TestRunInstallPromptsOnPreviewReadyWarnings keeps --auto-confirm from skipping a warnings pause.
// The installer parks warnings-only previews at PREVIEW_READY, so the CLI still asks to continue.
func TestRunInstallPromptsOnPreviewReadyWarnings(t *testing.T) {
	confirms := 0
	c := &fakeClient{
		postFn: func(_ context.Context, url, _ string, _ io.Reader, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationConfirmPath) {
				confirms++
				return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"INSTALLING","packageId":"pkg-1","version":"1.0.0"}`), nil
			}
			if !strings.Contains(url, "autoConfirm=true") {
				t.Fatalf("expected autoConfirm=true in %q", url)
			}
			return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"PENDING","packageId":"pkg-1","version":"1.0.0"}`), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if strings.HasSuffix(url, installationDetailPath) {
				return jsonResponse(http.StatusOK, previewWarningBody), nil
			}
			if confirms > 0 {
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"COMPLETE"}`), nil
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
		},
	}

	var out strings.Builder
	got, err := runInstallWithInput(context.Background(), c, "pkg-1", "1.0.0", strings.NewReader("y\n"), &out, true)
	if err != nil {
		t.Fatalf("runInstallWithInput returned %v", err)
	}
	if got.Status != statusComplete || confirms != 1 {
		t.Fatalf("status=%s confirms=%d, want COMPLETE with one confirm", got.Status, confirms)
	}
	if !strings.Contains(out.String(), "Continue installation?") {
		t.Errorf("warning prompt missing from %q", out.String())
	}
}

// TestReadPreviewConfirmationAcceptsYes is the interactive continue answer.
func TestReadPreviewConfirmationAcceptsYes(t *testing.T) {
	var out strings.Builder
	got, err := readPreviewConfirmation(strings.NewReader("YES\n"), &out, true)
	if err != nil || !got {
		t.Fatalf("got %v %v, want confirmed", got, err)
	}
}

// TestReadPreviewConfirmationAcceptsNo cancels only on an explicit decline.
func TestReadPreviewConfirmationAcceptsNo(t *testing.T) {
	got, err := readPreviewConfirmation(strings.NewReader("No\n"), io.Discard, false)
	if err != nil || got {
		t.Fatalf("got %v %v, want declined", got, err)
	}
}

// TestReadPreviewConfirmationEmptyEnterDeclines follows the [y/N] default.
func TestReadPreviewConfirmationEmptyEnterDeclines(t *testing.T) {
	got, err := readPreviewConfirmation(strings.NewReader("\n"), io.Discard, false)
	if err != nil || got {
		t.Fatalf("got %v %v, want declined", got, err)
	}
}

// TestReadPreviewConfirmationRepromptsOnUnknownInput does not cancel on a typo.
func TestReadPreviewConfirmationRepromptsOnUnknownInput(t *testing.T) {
	var out strings.Builder
	got, err := readPreviewConfirmation(strings.NewReader("u\nY\n"), &out, false)
	if err != nil || !got {
		t.Fatalf("got %v %v, want confirmed after retry", got, err)
	}
	if !strings.Contains(out.String(), "Enter y or n.") {
		t.Errorf("retry hint missing from %q", out.String())
	}
}

// TestReadPreviewConfirmationEmptyStdinIsUnavailable avoids hanging without a TTY.
func TestReadPreviewConfirmationEmptyStdinIsUnavailable(t *testing.T) {
	_, err := readPreviewConfirmation(strings.NewReader(""), io.Discard, false)
	if err != errPreviewDecisionUnavailable {
		t.Fatalf("got %v, want %v", err, errPreviewDecisionUnavailable)
	}
}

// TestPostInstallationDecisionWorkflowDecisionFailed tells the operator the pause was not cancelled.
func TestPostInstallationDecisionWorkflowDecisionFailed(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusServiceUnavailable, `{
			"detailCode":"WORKFLOW_DECISION_FAILED",
			"messages":["WORKFLOW_DECISION_FAILED: the decision could not be delivered to the install workflow. Read the installation before retrying."]
		}`), nil
	}}

	_, err := postInstallationDecision(context.Background(), c, "inst-1", installationConfirmPath, opInstallConfirm, "confirm the install")
	if err == nil {
		t.Fatal("expected confirm failure")
	}
	got := err.Error()
	for _, want := range []string{
		errWorkflowDecisionFailed,
		"preview pause was not cancelled",
		inspectStatusCommand("inst-1"),
		cmdInstall,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "SailPoint is still unavailable") {
		t.Errorf("used generic 503 advice in %q", got)
	}
}

// TestInstallDecisionHintIgnoresUnrelatedUnavailable keeps generic 503 advice for other confirm failures.
func TestInstallDecisionHintIgnoresUnrelatedUnavailable(t *testing.T) {
	got := installDecisionHint(http.StatusServiceUnavailable, "temporarily unavailable", "503", opInstallConfirm, "inst-1")
	if !strings.Contains(got, "SailPoint is still unavailable") {
		t.Fatalf("expected generic 503 advice, got %q", got)
	}
	if strings.Contains(got, errWorkflowDecisionFailed) {
		t.Fatalf("unrelated 503 used decision-failed advice in %q", got)
	}
}
