// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestInspectInstallationPrintsCurrentStatus verifies that operators can inspect a running installation without waiting.
func TestInspectInstallationPrintsCurrentStatus(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			t.Fatalf("status without --%s must not request a report, got %q", flagPreview, url)
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"INSTALLING"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := false

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("inspectInstallation returned %v", err)
	}
	for _, want := range []string{"inst-1", "pkg-1", "1.0.0", "INSTALLING", waitStatusCommand("inst-1")} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("expected %q in %q", want, out.String())
		}
	}
}

// TestInspectInstallationPrintsRequestedDetail verifies that warnings can be inspected before installation completes.
func TestInspectInstallationPrintsRequestedDetail(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"PREVIEW_READY",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"preview":{"modules":[{"module":"domain-objects","findings":[
					{"code":"DEPRECATED","severity":"WARNING","message":"Update this field","target":{"kind":"TYPE","ref":"TRANSFORM"}}
				],"objects":[]}]}
			}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"PREVIEW_READY"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("inspectInstallation returned %v", err)
	}
	for _, want := range []string{"PREVIEW_READY", "DEPRECATED", "Update this field", "TRANSFORM"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("expected %q in %q", want, out.String())
		}
	}
}

// TestInspectInstallationReturnsFailureWithDetail verifies that one command returns both the install error and detailed findings.
func TestInspectInstallationReturnsFailureWithDetail(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"PREVIEW_FAILED",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"preview":{"modules":[{"module":"domain-objects","findings":[
					{"code":"NAME_CONFLICT","severity":"ERROR","message":"Rule already exists","target":{"kind":"TYPE","ref":"RULE"}}
				],"objects":[]}]}
			}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"PREVIEW_FAILED",
			"errorCode":"PREVIEW_ERRORS",
			"errorMessage":"installation preview reported errors"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := false

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err == nil {
		t.Fatal("expected install error")
	}
	for _, want := range []string{"PREVIEW_FAILED", "PREVIEW_ERRORS", "NAME_CONFLICT", "inst-1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
}

// TestInspectInstallationExplainsNotFound verifies that installation lookup failures identify the tenant and id checks.
func TestInspectInstallationExplainsNotFound(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	includeDetail := false

	err := inspectInstallation(context.Background(), c, "missing", includeDetail, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected not found error")
	}
	for _, want := range []string{"missing", cmdEnv} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
}

// TestInspectInstallationKeepsCompleteStatusWhenDetailIsUnavailable verifies that an expired report cannot turn a successful install into a failure.
func TestInspectInstallationKeepsCompleteStatusWhenDetailIsUnavailable(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			return jsonResponse(http.StatusNotFound, `{"messages":["no installation findings are available"]}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"COMPLETE",
			"errorMessage":"see https://signed.example?token=hidden"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("expected complete installation to remain successful, got %v", err)
	}
	for _, want := range []string{"COMPLETE", "inst-1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("expected %q in %q", want, out.String())
		}
	}
	if !strings.Contains(out.String(), "unavailable") {
		t.Errorf("missing requested detail note in %q", out.String())
	}
}

// TestInspectInstallationPreviewReadyNamesDecisionCommands verifies that operators can inspect, decide, and resume a paused installation.
func TestInspectInstallationPreviewReadyNamesDecisionCommands(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"PREVIEW_READY"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := false

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("inspectInstallation returned %v", err)
	}
	if !strings.Contains(out.String(), detailStatusCommand("inst-1")) {
		t.Errorf("expected detail command in %q", out.String())
	}
	if !strings.Contains(out.String(), waitStatusCommand("inst-1")) {
		t.Errorf("expected resume command in %q", out.String())
	}
}

// TestStatusWaitFailsFastWhenInstallationIsMissing verifies that create lag retries are not used for an existing id.
func TestStatusWaitFailsFastWhenInstallationIsMissing(t *testing.T) {
	calls := 0
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	options := installPollOptions{stopAtPreviewReady: true}

	_, err := pollInstallationForTest(context.Background(), c, "missing", &bytes.Buffer{}, defaultPollInterval, defaultPollTimeout, options)
	if err == nil {
		t.Fatal("expected not found error")
	}
	if calls != 1 {
		t.Fatalf("expected one status request, got %d", calls)
	}
}

// TestStatusWaitCancellationNamesResumeCommand verifies that cancellation preserves the installation id and next command.
func TestStatusWaitCancellationNamesResumeCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	options := installPollOptions{stopAtPreviewReady: true}

	_, err := pollInstallationForTest(ctx, &fakeClient{}, "inst-1", &bytes.Buffer{}, defaultPollInterval, defaultPollTimeout, options)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation cause, got %v", err)
	}
	if strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatalf("raw context error was appended to %q", err)
	}
	for _, want := range []string{"inst-1", waitStatusCommand("inst-1")} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
}

// TestStatusWaitReturnsLastInstallationOnCancellation verifies that JSON output retains the last status fields.
func TestStatusWaitReturnsLastInstallationOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	wait := func(context.Context, time.Duration) error {
		cancel()
		return ctx.Err()
	}
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"packageId":"pkg-1","version":"1.0.0","status":"PREVIEW_READY"}`), nil
	}}
	options := installPollOptions{}
	pollCtx, pollCancel := context.WithTimeout(ctx, defaultPollTimeout)
	defer pollCancel()

	status, err := pollInstallationUntil(pollCtx, ctx, c, "inst-1", &bytes.Buffer{}, defaultPollInterval, defaultPollTimeout, options, wait)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if status.InstallationID != "inst-1" || status.PackageID != "pkg-1" || status.Status != statusPreviewReady {
		t.Fatalf("last status fields were lost %+v", status)
	}
}

// TestStatusWaitPrintsChangedProgress verifies unchanged progress is not repeated while polling.
func TestStatusWaitPrintsChangedProgress(t *testing.T) {
	requests := 0
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		requests++
		switch requests {
		case 1, 2:
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"INSTALLING",
				"progress":{"stage":"APPLYING","summary":"Updating objects","completed":2,"total":5}
			}`), nil
		case 3:
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"INSTALLING",
				"progress":{"stage":"APPLYING","summary":"Updating objects","completed":4,"total":5}
			}`), nil
		default:
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"COMPLETE",
				"progress":{"stage":"APPLYING","summary":"Updating objects","completed":4,"total":5}
			}`), nil
		}
	}}
	options := installPollOptions{stopAtPreviewReady: true}
	var out bytes.Buffer

	status, err := pollInstallationForTest(context.Background(), c, "inst-1", &out, time.Millisecond, time.Second, options)
	if err != nil {
		t.Fatalf("status wait returned %v", err)
	}
	if status.Progress == nil || status.Progress.Completed != 4 || status.Progress.Total != 5 {
		t.Fatalf("final progress was not preserved %+v", status.Progress)
	}
	if strings.Count(out.String(), "Progress ") != 2 {
		t.Errorf("changed progress was not printed once per value in %q", out.String())
	}
	for _, completed := range []string{"2 of 5 complete", "4 of 5 complete"} {
		if !strings.Contains(out.String(), completed) {
			t.Errorf("progress count %q missing from %q", completed, out.String())
		}
	}
}

// TestReadInstallationStatusRejectsDifferentID verifies that status data cannot be attributed to another installation.
func TestReadInstallationStatusRejectsDifferentID(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"installationId":"inst-2","status":"COMPLETE"}`), nil
	}}

	_, err := readInstallationStatus(context.Background(), c, "inst-1")
	if err == nil || !strings.Contains(err.Error(), "inst-2") {
		t.Fatalf("expected installation mismatch, got %v", err)
	}
}

// TestInspectInstallationJSONWritesSanitizedDetail verifies that automation receives one parseable document without opaque detail values.
func TestInspectInstallationJSONWritesSanitizedDetail(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"COMPLETE\u001b[31m",
				"packageId":"https://signed.example/package?token=hidden",
				"version":"https://signed.example/version?token=hidden",
				"created":"https://signed.example/created?token=hidden",
				"modified":"modified\u001b[2J",
				"findings":[{
					"module":"https://signed.example/module?token=hidden",
					"severity":"ERROR\u001b[31m",
					"code":"BAD\u001b[31m",
					"message":"see https://signed.example/finding?token=hidden",
					"path":"https://signed.example/path?token=hidden"
				}],
				"preview":{"modules":[{
					"module":"https://signed.example/type?token=hidden",
					"findings":[{
						"code":"WARN\u001b[31m",
						"severity":"WARNING",
						"message":"see https://signed.example/message?token=hidden",
						"target":{"kind":"TYPE","ref":"https://signed.example/type?token=hidden"}
					}],
					"objects":[{
						"type":"https://signed.example/object?token=hidden",
						"action":"CREATE",
						"target":{"kind":"OBJECT","ref":"rule-1"}
					}]
				}]}
			}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"COMPLETE"
		}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true

	err := inspectInstallationJSON(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("inspectInstallationJSON returned %v", err)
	}
	var result installationStatusOutput
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("status JSON decode returned %v\n%s", err, out.String())
	}
	if result.Installation.Status != statusComplete || result.Detail == nil {
		t.Fatalf("unexpected status output %+v", result)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
		t.Fatalf("status JSON fields decode returned %v", err)
	}
	if _, ok := fields["detail"]; !ok {
		t.Fatalf("detail field missing from %s", out.String())
	}
	if _, ok := fields["preview"]; ok {
		t.Fatalf("legacy outer preview field found in %s", out.String())
	}
	for _, omitted := range []string{"hidden", "signed.example", `\u001b`} {
		if strings.Contains(out.String(), omitted) {
			t.Errorf("unsafe value %q was written to JSON. Output was %s", omitted, out.String())
		}
	}
	if !strings.Contains(out.String(), "rule-1") {
		t.Errorf("safe object id missing from JSON. Output was %s", out.String())
	}
}

// TestInspectInstallationJSONKeepsCompleteStatusWhenDetailIsUnavailable verifies that JSON automation follows install status for its exit result.
func TestInspectInstallationJSONKeepsCompleteStatusWhenDetailIsUnavailable(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			return jsonResponse(http.StatusNotFound, `{"messages":["no installation findings are available"]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"COMPLETE"}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true

	err := inspectInstallationJSON(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("expected complete installation to remain successful, got %v", err)
	}
	var result installationStatusOutput
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("status JSON decode returned %v", err)
	}
	if result.DetailError != "" || strings.Contains(out.String(), "detailError") {
		t.Fatalf("expected no detailError for unavailable detail, got %s", out.String())
	}
}

// TestWriteInstallationStatusJSONKeepsKnownFailureOnDetailDeadline verifies detail timeout does not replace an installation failure.
func TestWriteInstallationStatusJSONKeepsKnownFailureOnDetailDeadline(t *testing.T) {
	timeout := 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := &fakeClient{getFn: func(requestCtx context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if !strings.HasSuffix(endpoint, installationDetailPath) {
			t.Fatalf("unexpected request %q", endpoint)
		}
		<-requestCtx.Done()
		return nil, requestCtx.Err()
	}}
	includeDetail := false
	var out bytes.Buffer

	err := writeInstallationStatusJSON(ctx, c, installationStatus{InstallationID: "inst-1", Status: statusFailed}, includeDetail, &out)
	if err == nil {
		t.Fatal("expected installation failure")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("detail deadline replaced the installation failure %v", err)
	}
	if !strings.Contains(err.Error(), statusFailed) || !strings.Contains(out.String(), statusFailed) {
		t.Fatalf("known failed status missing from error or JSON. Error %v, JSON %s", err, out.String())
	}
}

// TestShouldFetchInstallationDetailUsesOnePolicy verifies install and status detail requests use the same status rules.
func TestShouldFetchInstallationDetailUsesOnePolicy(t *testing.T) {
	includeDetail := false
	for _, status := range []string{statusFailed, statusPreviewFailed, statusCancelled, statusDiscarded} {
		if !shouldFetchInstallationDetail(status, includeDetail) {
			t.Errorf("expected detail for status %s", status)
		}
	}
	if shouldFetchInstallationDetail(statusComplete, includeDetail) {
		t.Errorf("did not expect detail for COMPLETE without --%s", flagPreview)
	}
	includeDetail = true
	if !shouldFetchInstallationDetail(statusComplete, includeDetail) {
		t.Errorf("expected detail for COMPLETE with --%s", flagPreview)
	}
}

// TestPreviewReadyUsesSuccessForWaitAndInspection verifies both status paths return success at the confirmation step.
func TestPreviewReadyUsesSuccessForWaitAndInspection(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","status":"PREVIEW_READY"}`), nil
	}}
	options := installPollOptions{stopAtPreviewReady: true}
	interval := time.Millisecond
	timeout := time.Second

	status, err := pollInstallationForTest(context.Background(), c, "inst-1", io.Discard, interval, timeout, options)
	if err != nil {
		t.Fatalf("wait returned an error %v", err)
	}
	includeDetail := false
	var out bytes.Buffer
	if err := renderInstallationStatus(context.Background(), c, status, includeDetail, &out); err != nil {
		t.Fatalf("inspection returned an error %v", err)
	}
	if !strings.Contains(out.String(), detailStatusCommand("inst-1")) {
		t.Errorf("detail command missing from %q", out.String())
	}
}

// TestWriteInstallationStatusJSONPreservesUnavailableDetail verifies failure advice does not request missing detail again.
func TestWriteInstallationStatusJSONPreservesUnavailableDetail(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	status := installationStatus{
		InstallationID: "inst-1",
		Status:         statusFailed,
		ErrorCode:      errPackageApplyFailed,
		Findings:       []installationFinding{{Code: "OBJECT_FAILED", Message: "object update failed"}},
	}
	var out bytes.Buffer
	includeDetail := false

	err := writeInstallationStatusJSON(context.Background(), c, status, includeDetail, &out)
	if err == nil {
		t.Fatal("expected installation failure")
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("failure requested unavailable detail again in %q", err)
	}
	if strings.Contains(out.String(), "detailError") {
		t.Errorf("unavailable detail created detailError in %q", out.String())
	}
	if !strings.Contains(err.Error(), "OBJECT_FAILED") {
		t.Errorf("status finding was not printed in %q", err)
	}
}

// TestRenderInstallationStatusPreservesUnavailableDetail verifies human failure advice does not request missing detail again.
func TestRenderInstallationStatusPreservesUnavailableDetail(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	status := installationStatus{
		InstallationID: "inst-1",
		Status:         statusFailed,
		ErrorCode:      errPackageApplyFailed,
		Findings:       []installationFinding{{Code: "OBJECT_FAILED", Message: "object update failed"}},
	}
	includeDetail := false

	err := renderInstallationStatus(context.Background(), c, status, includeDetail, io.Discard)
	if err == nil {
		t.Fatal("expected installation failure")
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("failure requested unavailable detail again in %q", err)
	}
	if !strings.Contains(err.Error(), "OBJECT_FAILED") {
		t.Errorf("status finding was not printed in %q", err)
	}
}

// TestSafeInstallationStatusSanitizesNestedFields verifies status findings and progress cannot print URLs, tokens, or controls.
func TestSafeInstallationStatusSanitizesNestedFields(t *testing.T) {
	status := installationStatus{Findings: []installationFinding{{
		Module:  "module\x1b[31m",
		Code:    "BAD\x1b[2J",
		Message: "see https://signed.example/file?token=hidden",
		Path:    "path\nnext",
	}}, Progress: &installationProgress{Stage: "stage\x1b[31m", Summary: "see https://signed.example/progress?token=hidden"}}
	original := status.Findings[0]

	safe := safeInstallationStatus(status)
	encoded, err := json.Marshal(safe)
	if err != nil {
		t.Fatalf("marshal safe status returned %v", err)
	}
	for _, omitted := range []string{"signed.example", "token=hidden", `\u001b`, `\n`} {
		if strings.Contains(string(encoded), omitted) {
			t.Errorf("unsafe finding text %q was written in %s", omitted, encoded)
		}
	}
	safe.Findings[0].Code = "CHANGED"
	if status.Findings[0] != original {
		t.Fatalf("source status finding changed from %+v to %+v", original, status.Findings[0])
	}
}

// TestInstallationStatusJSONIncludesPublicFieldsAndSanitizesValues verifies every direct encoding uses the GET status contract safely.
func TestInstallationStatusJSONIncludesPublicFieldsAndSanitizesValues(t *testing.T) {
	status := installationStatus{
		InstallationID: "inst-1",
		PackageID:      "https://signed.example/package?token=hidden",
		Version:        "1.0.0",
		Status:         statusComplete,
		Created:        "2026-08-24T10:00:00Z",
		Modified:       "2026-08-24T10:01:00Z",
		Managed:        true,
		Progress:       &installationProgress{Stage: "COMPLETE", Summary: "see https://signed.example/progress?token=hidden", Completed: 5, Total: 5},
	}

	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status returned %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("decode status fields returned %v", err)
	}
	for _, field := range []string{"created", "modified", "managed", "progress"} {
		if _, exists := fields[field]; !exists {
			t.Errorf("status field %s missing from %s", field, encoded)
		}
	}
	var decoded installationStatus
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode status returned %v", err)
	}
	if decoded.Progress == nil || decoded.Progress.Stage != "COMPLETE" || decoded.Progress.Completed != 5 || decoded.Progress.Total != 5 {
		t.Errorf("progress fields missing from decoded status %+v", decoded.Progress)
	}
	for _, omitted := range []string{"errorCode", "errorMessage", "signed.example", "token=hidden"} {
		if strings.Contains(string(encoded), omitted) {
			t.Errorf("unexpected value %q in %s", omitted, encoded)
		}
	}
}

// TestGetInstallationCancellationIncludesRetryContext verifies a single request cancellation keeps its cause and command.
func TestGetInstallationCancellationIncludesRetryContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return nil, context.Canceled
	}}

	_, _, err := getInstallation(ctx, c, "inst-1", inspectStatusCommand("inst-1"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation cause, got %v", err)
	}
	if !strings.Contains(err.Error(), inspectStatusCommand("inst-1")) {
		t.Errorf("retry command missing from %q", err)
	}
}

// TestStatusWaitJSONTimeoutSkipsDetailRequest verifies an expired wait writes only the last known status.
func TestStatusWaitJSONTimeoutSkipsDetailRequest(t *testing.T) {
	detailRequests := 0
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			detailRequests++
			return jsonResponse(http.StatusOK, `{}`), nil
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","status":"INSTALLING"}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true
	jsonOutput := true
	timeout := 20 * time.Millisecond

	err := runStatusWait(context.Background(), c, "inst-1", includeDetail, jsonOutput, timeout, &out)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected polling deadline, got %v", err)
	}
	if detailRequests != 0 {
		t.Fatalf("expected no detail requests after timeout, got %d", detailRequests)
	}
	if strings.Contains(out.String(), "detailError") {
		t.Errorf("deadline created detailError in %q", out.String())
	}
	var result installationStatusOutput
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("decode status JSON returned %v", err)
	}
	if result.Installation.Status != "INSTALLING" {
		t.Fatalf("last known status was not written %+v", result)
	}
}

// TestStatusWaitUsesDedicatedDetailContext verifies requested detail does not reuse the polling context.
func TestStatusWaitUsesDedicatedDetailContext(t *testing.T) {
	c := &fakeClient{getFn: func(ctx context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) < time.Second {
				t.Fatalf("detail request did not receive its dedicated timeout")
			}
			return jsonResponse(http.StatusInternalServerError, `{"trackingId":"detail-track","message":"detail failed"}`), nil
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"PREVIEW_READY"}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true
	jsonOutput := true
	timeout := 10 * time.Millisecond

	err := runStatusWait(context.Background(), c, "inst-1", includeDetail, jsonOutput, timeout, &out)
	if err == nil {
		t.Fatal("expected requested detail failure")
	}
	var result installationStatusOutput
	if decodeErr := json.Unmarshal(out.Bytes(), &result); decodeErr != nil {
		t.Fatalf("decode status JSON returned %v", decodeErr)
	}
	if result.Installation.Status != statusPreviewReady || result.DetailError == "" {
		t.Fatalf("status or detail error missing from %+v", result)
	}
}

// TestPreviewReadyRequestedUnavailableDoesNotRepeatDetailCommand verifies missing requested detail gives decision guidance without the same command.
func TestPreviewReadyRequestedUnavailableDoesNotRepeatDetailCommand(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(endpoint, installationDetailPath) {
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","status":"PREVIEW_READY"}`), nil
	}}
	var out bytes.Buffer
	includeDetail := true

	err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
	if err != nil {
		t.Fatalf("inspectInstallation returned %v", err)
	}
	if strings.Contains(out.String(), detailStatusCommand("inst-1")) {
		t.Fatalf("unavailable detail command was repeated in %q", out.String())
	}
	if !strings.Contains(out.String(), "inst-1") || !strings.Contains(out.String(), statusPreviewReady) {
		t.Errorf("installation identity or status missing from %q", out.String())
	}
}

// TestStatusWaitJSONFirstRequestFailuresOmitJSON verifies no document is written before a status is observed.
func TestStatusWaitJSONFirstRequestFailuresOmitJSON(t *testing.T) {
	tests := []struct {
		name  string
		getFn func(context.Context, string, map[string]string) (*http.Response, error)
	}{
		{
			name: "not found",
			getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
				return jsonResponse(http.StatusNotFound, `{}`), nil
			},
		},
		{
			name: "client error",
			getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
				return nil, errors.New("request failed")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			includeDetail := false
			jsonOutput := true
			timeout := time.Second
			err := runStatusWait(context.Background(), &fakeClient{getFn: test.getFn}, "inst-1", includeDetail, jsonOutput, timeout, &out)
			if err == nil {
				t.Fatal("expected first status request to fail")
			}
			if out.Len() != 0 {
				t.Fatalf("unexpected JSON before a status was observed %q", out.String())
			}
		})
	}
}

// TestStatusWaitJSONOmitsDocumentWhenInstallationDisappears verifies a later 404 is not treated as a wait timeout.
func TestStatusWaitJSONOmitsDocumentWhenInstallationDisappears(t *testing.T) {
	requests := 0
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		requests++
		if requests == 1 {
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"INSTALLING"}`), nil
		}
		return jsonResponse(http.StatusNotFound, `{}`), nil
	}}
	options := installPollOptions{retryNotFound: false, stopAtPreviewReady: true}
	interval := time.Millisecond
	timeout := time.Second

	_, err := pollInstallationForTest(context.Background(), c, "inst-1", io.Discard, interval, timeout, options)
	if err == nil {
		t.Fatal("expected missing installation error")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("later 404 was treated as a wait timeout, got %v", err)
	}
}

// TestInstallationDetailJSONOmitsMissingPreview verifies package findings do not add a null preview field.
func TestInstallationDetailJSONOmitsMissingPreview(t *testing.T) {
	report := installationDetailResponse{InstallationID: "inst-1", Findings: []installationFinding{{Code: "WARNING"}}}

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal detail returned %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("decode detail fields returned %v", err)
	}
	if _, ok := fields["preview"]; ok {
		t.Fatalf("missing preview was encoded in %s", encoded)
	}
	if _, ok := fields["findings"]; !ok {
		t.Fatalf("findings missing from %s", encoded)
	}
}

// TestInspectInstallationReturnsUnexpectedRequestedDetailErrors verifies human output is written before a requested detail failure returns.
func TestInspectInstallationReturnsUnexpectedRequestedDetailErrors(t *testing.T) {
	for _, statusValue := range []string{statusPreviewReady, statusComplete} {
		t.Run(statusValue, func(t *testing.T) {
			c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
				if strings.HasSuffix(endpoint, installationDetailPath) {
					return jsonResponse(http.StatusInternalServerError, `{"trackingId":"detail-track","messages":["detail failed"]}`), nil
				}
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"`+statusValue+`"}`), nil
			}}
			includeDetail := true
			var out bytes.Buffer

			err := inspectInstallation(context.Background(), c, "inst-1", includeDetail, &out)
			if err == nil {
				t.Fatal("expected requested detail failure")
			}
			for _, value := range []string{"inst-1", statusValue} {
				if !strings.Contains(out.String(), value) {
					t.Errorf("human output missing %q in %q", value, out.String())
				}
			}
			if statusValue == statusPreviewReady {
				if !strings.Contains(out.String(), waitStatusCommand("inst-1")) {
					t.Errorf("decision resume command missing from %q", out.String())
				}
				if strings.Contains(out.String(), detailStatusCommand("inst-1")) {
					t.Errorf("requested detail command was repeated in %q", out.String())
				}
				for _, action := range []string{"confirm", "cancel"} {
					if !strings.Contains(out.String(), action) {
						t.Errorf("decision action %q missing from %q", action, out.String())
					}
				}
			}
			if strings.Contains(out.String(), "unavailable") {
				t.Errorf("unexpected detail failure was reported as unavailable in %q", out.String())
			}
			if !strings.Contains(err.Error(), "detail-track") {
				t.Errorf("detail error missing tracking id in %q", err)
			}
		})
	}
}

// TestInspectInstallationJSONReturnsUnexpectedRequestedDetailErrors verifies JSON includes detailError before a requested detail failure returns.
func TestInspectInstallationJSONReturnsUnexpectedRequestedDetailErrors(t *testing.T) {
	for _, statusValue := range []string{statusPreviewReady, statusComplete} {
		t.Run(statusValue, func(t *testing.T) {
			c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
				if strings.HasSuffix(endpoint, installationDetailPath) {
					return jsonResponse(http.StatusUnauthorized, `{"trackingId":"detail-track","messages":["unauthorized"]}`), nil
				}
				return jsonResponse(http.StatusOK, `{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"`+statusValue+`"}`), nil
			}}
			includeDetail := true
			var out bytes.Buffer

			err := inspectInstallationJSON(context.Background(), c, "inst-1", includeDetail, &out)
			if err == nil {
				t.Fatal("expected requested detail failure")
			}
			var result installationStatusOutput
			if decodeErr := json.Unmarshal(out.Bytes(), &result); decodeErr != nil {
				t.Fatalf("decode status JSON returned %v", decodeErr)
			}
			if result.Installation.Status != statusValue || result.Detail != nil || result.DetailError == "" {
				t.Fatalf("unexpected JSON fields %+v", result)
			}
			if !strings.Contains(result.DetailError, "detail-track") {
				t.Errorf("detailError missing tracking id in %q", result.DetailError)
			}
		})
	}
}

// TestStatusRejectsTimeoutWithoutWait verifies timeout cannot be supplied for a single inspection.
func TestStatusRejectsTimeoutWithoutWait(t *testing.T) {
	cmd := newStatusCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--" + flagInstallationID, "inst-1", "--" + flagTimeout, "1s"})

	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--"+flagTimeout) || !strings.Contains(err.Error(), "--"+flagWait) {
		t.Fatalf("expected timeout and wait validation, got %v", err)
	}
}

// TestAutomaticDetailFailureOmitsRetryCommand verifies failed installations do not repeat an automatic detail request.
func TestAutomaticDetailFailureOmitsRetryCommand(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return nil, errors.New("network unavailable")
	}}
	status := installationStatus{InstallationID: "inst-1", Status: statusFailed}
	includeDetail := false

	_, err := retrieveInstallationReport(context.Background(), c, status, includeDetail)
	if err == nil {
		t.Fatal("expected detail request failure")
	}
	if strings.Contains(err.Error(), detailStatusCommand(status.InstallationID)) {
		t.Fatalf("automatic detail request was recommended again in %q", err)
	}
}
