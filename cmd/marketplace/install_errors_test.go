// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestFormatInstallFailure verifies status and error code specific advice.
func TestFormatInstallFailure(t *testing.T) {
	tests := []struct {
		name        string
		st          installationStatus
		wantContain []string
	}{
		{
			name: "preview failed with PREVIEW_ERRORS",
			st: installationStatus{
				Status:       statusPreviewFailed,
				ErrorCode:    errPreviewErrors,
				ErrorMessage: "installation preview reported errors",
			},
			wantContain: []string{statusPreviewFailed, errPreviewErrors},
		},
		{
			name: "preview failed with a specific code",
			st: installationStatus{
				Status:    statusPreviewFailed,
				ErrorCode: "PACKAGE_CHECK_FAILED",
			},
			wantContain: []string{statusPreviewFailed, "tenant was not changed"},
		},
		{
			name: "failed INSTALL_FAILED",
			st: installationStatus{
				Status:       statusFailed,
				ErrorCode:    errInstallFailed,
				ErrorMessage: "installation failed",
			},
			wantContain: []string{"FAILED", errInstallFailed, "installation failed"},
		},
		{
			name:        "cancelled without code",
			st:          installationStatus{Status: statusCancelled},
			wantContain: []string{"CANCELLED", "tenant"},
		},
		{
			name: "cancelled confirmation timed out",
			st: installationStatus{
				Status:       statusCancelled,
				ErrorCode:    errConfirmationTimedOut,
				ErrorMessage: "installation was not confirmed within the confirmation window",
			},
			wantContain: []string{"CANCELLED", errConfirmationTimedOut, "tenant"},
		},
		{
			name:        "discarded",
			st:          installationStatus{Status: statusDiscarded},
			wantContain: []string{"DISCARDED", "discarded"},
		},
		{
			name: "integrity mismatch",
			st: installationStatus{
				Status:       statusFailed,
				ErrorCode:    errPackageIntegrityMismatch,
				ErrorMessage: "the downloaded package digest does not match the published package integrity record",
			},
			wantContain: []string{"FAILED", errPackageIntegrityMismatch},
		},
		{
			// An operator raising a ticket needs the installation id when the response includes it.
			name: "failure prints the installation id for a ticket",
			st: installationStatus{
				InstallationID: "inst-7",
				Status:         statusFailed,
				ErrorCode:      errPackageApplyFailed,
				ErrorMessage:   "applying the package failed",
			},
			wantContain: []string{"FAILED", "inst-7"},
		},
		{
			name: "unknown code has no extra hint",
			st: installationStatus{
				Status:       statusFailed,
				ErrorCode:    "SOME_NEW_CODE",
				ErrorMessage: "something new",
			},
			wantContain: []string{"FAILED", "SOME_NEW_CODE", "something new"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := formatInstallFailure(tc.st)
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

// TestFormatInstallPollTimeoutPreviewReady verifies that confirmation advice does not report an apply timeout.
func TestFormatInstallPollTimeoutPreviewReady(t *testing.T) {
	timeout := time.Second
	err := formatInstallPollTimeout(timeout, "inst-1", statusPreviewReady, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline cause, got %v", err)
	}
	got := err.Error()
	for _, want := range []string{"inst-1", statusPreviewReady, detailStatusCommand("inst-1"), waitStatusCommand("inst-1")} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
	detailIndex := strings.Index(got, detailStatusCommand("inst-1"))
	decisionIndex := strings.Index(got, "After you confirm or cancel")
	waitIndex := strings.Index(got, waitStatusCommand("inst-1"))
	if detailIndex < 0 || decisionIndex < detailIndex || waitIndex < decisionIndex {
		t.Errorf("preview guidance commands were not in decision order in %q", got)
	}
	if strings.Contains(got, "may still be running") {
		t.Errorf("preview guidance implied tenant work continued before confirmation in %q", got)
	}
	if strings.Contains(got, "PACKAGE_APPLY_TIMED_OUT") {
		t.Errorf("CLI timeout must not use the package apply timeout code, got %q", got)
	}
	if strings.Contains(got, context.DeadlineExceeded.Error()) {
		t.Errorf("raw context error was appended to %q", got)
	}
}

// TestFormatInstallPollTimeoutOtherStatus verifies that a running installation can resume polling.
func TestFormatInstallPollTimeoutOtherStatus(t *testing.T) {
	timeout := time.Second
	err := formatInstallPollTimeout(timeout, "inst-1", "INSTALLING", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline cause, got %v", err)
	}
	got := err.Error()
	// The CLI giving up is not the install failing, so the operator gets a command that resumes polling.
	if !strings.Contains(got, waitStatusCommand("inst-1")) {
		t.Errorf("expected the status command in %q", got)
	}
	if strings.Contains(got, detailStatusCommand("inst-1")) {
		t.Errorf("a timeout outside PREVIEW_READY should not use detail advice. Message was %q", got)
	}
}

// TestInstallCreateHint verifies conflict advice for installed and active packages.
func TestInstallCreateHint(t *testing.T) {
	conflictStatus := http.StatusConflict
	force := false
	already := installCreateHint(conflictStatus, "", "PACKAGE_ALREADY_INSTALLED: pkg@1.0.0", "pkg", "1.0.0", force)
	if !strings.Contains(already, installPackageCommand("pkg", "1.0.0")+" --"+flagForce) {
		t.Errorf("expected force command with package and version in %q", already)
	}
	inProgress := installCreateHint(conflictStatus, "", "INSTALL_IN_PROGRESS: pkg (installationId=inst-9)", "pkg", "1.0.0", force)
	if !strings.Contains(inProgress, waitStatusCommand("inst-9")) {
		t.Errorf("expected exact status command in %q", inProgress)
	}
	if strings.Contains(inProgress, "--"+flagForce) {
		t.Errorf("active installation advice must not recommend force in %q", inProgress)
	}
	if hint := installCreateHint(conflictStatus, findingCodeUIPluginAliasUnmanaged, "", "pkg", "1.0.0", force); strings.Contains(hint, "--"+flagForce) {
		t.Errorf("alias conflict advice must not recommend force in %q", hint)
	}
	if hint := installCreateHint(conflictStatus, "NEW_CONFLICT", errPackageAlreadyInstalled, "pkg", "1.0.0", force); hint != "" {
		t.Errorf("unknown 409 should not use publish hint, got %q", hint)
	}
}

// TestStatusCommandsQuoteInstallationID verifies that API identifiers cannot add shell commands to advice.
func TestStatusCommandsQuoteInstallationID(t *testing.T) {
	installationID := "inst-1; touch unexpected"
	command := waitStatusCommand(installationID)
	if !strings.Contains(command, shellArgument(installationID)) {
		t.Fatalf("installation id was not quoted in %q", command)
	}
	newlineID := "inst-1\ntouch unexpected"
	quoted := waitStatusCommand(newlineID)
	if strings.Contains(quoted, "\n") || !strings.Contains(quoted, shellArgument(newlineID)) {
		t.Fatalf("control characters were left in the copied command %q", quoted)
	}
}

// TestUnavailableApplyDetailDoesNotRepeatRequest verifies missing detail advice uses status and support steps.
func TestUnavailableApplyDetailDoesNotRepeatRequest(t *testing.T) {
	status := installationStatus{InstallationID: "inst-1", Status: statusFailed, ErrorCode: errPackageApplyFailed}
	var report *installationDetailResponse

	err := formatInstallFailureWithDetail(status, report, errInstallationDetailUnavailable)
	if err == nil {
		t.Fatal("expected install error")
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Fatalf("did not expect the unavailable detail request in %q", err)
	}
	if !strings.Contains(err.Error(), inspectStatusCommand("inst-1")) {
		t.Errorf("expected status command in %q", err)
	}
}

// TestFailedDetailRequestDoesNotRepeatRequest verifies a failed fetch recommends status instead of the same detail command.
func TestFailedDetailRequestDoesNotRepeatRequest(t *testing.T) {
	status := installationStatus{InstallationID: "inst-1", Status: statusFailed, ErrorCode: errPackageApplyFailed}
	var report *installationDetailResponse
	reportErr := errors.New("detail request failed")

	err := formatInstallFailureWithDetail(status, report, reportErr)
	if strings.Contains(err.Error(), detailStatusCommand(status.InstallationID)) {
		t.Fatalf("failed detail request was recommended again in %q", err)
	}
	if !strings.Contains(err.Error(), inspectStatusCommand(status.InstallationID)) {
		t.Errorf("status command missing from %q", err)
	}
}

// TestPreviewFailureWithFailedDetailDoesNotRepeatRequest verifies preview failures also avoid the failed detail command.
func TestPreviewFailureWithFailedDetailDoesNotRepeatRequest(t *testing.T) {
	status := installationStatus{InstallationID: "inst-1", Status: statusPreviewFailed, ErrorCode: errPreviewErrors}
	var report *installationDetailResponse
	reportErr := errors.New("detail request failed")

	err := formatInstallFailureWithDetail(status, report, reportErr)
	if strings.Contains(err.Error(), detailStatusCommand(status.InstallationID)) {
		t.Fatalf("failed detail request was recommended again in %q", err)
	}
	if !strings.Contains(err.Error(), inspectStatusCommand(status.InstallationID)) {
		t.Errorf("status command missing from %q", err)
	}
}

// TestAliasConflictAdviceNamesBothWaysToResolveIt verifies that reinstall force is not suggested
// when another plugin uses the requested alias.
func TestAliasConflictAdviceNamesBothWaysToResolveIt(t *testing.T) {
	status := installationStatus{
		InstallationID: "inst-1",
		PackageID:      "pkg-1",
		Version:        "1.0.0",
		Status:         statusPreviewFailed,
		ErrorCode:      errPreviewErrors,
	}
	report := installationDetailResponse{Findings: []installationFinding{{Code: findingCodeUIPluginAliasUnmanaged}}}
	var reportErr error

	err := formatInstallFailureWithDetail(status, &report, reportErr)
	for _, want := range []string{
		installPackageCommand("pkg-1", "1.0.0"),
		installPackageCommand("pkg-1", ""),
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
	if strings.Contains(err.Error(), "--"+flagForce) {
		t.Errorf("alias conflict advice must not recommend force in %q", err)
	}
	for _, required := range []string{"existing tenant plugin", "remove or disable", "this package alias", "publish a new version"} {
		if !strings.Contains(strings.ToLower(err.Error()), required) {
			t.Errorf("alias guidance missing %q in %q", required, err)
		}
	}
}

// TestPreviewFailureAdviceNamesExactInstallCommand verifies package findings lead back to the same package and version.
func TestPreviewFailureAdviceNamesExactInstallCommand(t *testing.T) {
	status := installationStatus{
		InstallationID: "inst-1",
		PackageID:      "pkg-1",
		Version:        "1.0.0",
		Status:         statusPreviewFailed,
		ErrorCode:      errPreviewErrors,
	}
	report := installationDetailResponse{Findings: []installationFinding{{Code: "PACKAGE_CHECK_FAILED"}}}
	var reportErr error

	err := formatInstallFailureWithDetail(status, &report, reportErr)
	if !strings.Contains(err.Error(), installPackageCommand(status.PackageID, status.Version)) {
		t.Errorf("exact install command missing from %q", err)
	}
	if !strings.Contains(err.Error(), installPackageCommand(status.PackageID, "")+".") {
		t.Errorf("latest published version command missing from %q", err)
	}
	if strings.Contains(err.Error(), inspectStatusCommand(status.InstallationID)) {
		t.Errorf("completed preview failure suggested another status check in %q", err)
	}
}

// TestInstallCreateHintQuotesForceCommandArguments verifies copied advice cannot add shell commands.
func TestInstallCreateHintQuotesForceCommandArguments(t *testing.T) {
	conflictStatus := http.StatusConflict
	packageID := "pkg; touch unexpected"
	version := "1.0.0 candidate"

	force := false
	hint := installCreateHint(conflictStatus, errPackageAlreadyInstalled, "", packageID, version, force)
	for _, want := range []string{shellArgument(packageID), shellArgument(version), "--" + flagForce} {
		if !strings.Contains(hint, want) {
			t.Errorf("expected %q in %q", want, hint)
		}
	}
}

// TestInstallCreateHintDoesNotRepeatForce verifies a forced request gets a different next step.
func TestInstallCreateHintDoesNotRepeatForce(t *testing.T) {
	force := true
	hint := installCreateHint(http.StatusConflict, errPackageAlreadyInstalled, "", "pkg-1", "1.0.0", force)

	if strings.Contains(hint, "--"+flagForce) {
		t.Fatalf("forced install advice repeated the same command in %q", hint)
	}
	if hint == "" {
		t.Error("forced install conflict should include a next step")
	}
}

// TestStatusFindingsProvideFailureDetail verifies status findings print when the detail endpoint is unavailable.
func TestStatusFindingsProvideFailureDetail(t *testing.T) {
	status := installationStatus{
		InstallationID: "inst-1",
		PackageID:      "pkg-1",
		Version:        "1.0.0",
		Status:         statusPreviewFailed,
		ErrorCode:      errPreviewErrors,
		Findings: []installationFinding{{
			Module:   "ui-plugin",
			Severity: "ERROR",
			Code:     findingCodeUIPluginAliasUnmanaged,
			Message:  "alias is taken",
		}},
	}
	var report *installationDetailResponse

	err := formatInstallFailureWithDetail(status, report, errInstallationDetailUnavailable)
	for _, want := range []string{findingCodeUIPluginAliasUnmanaged, "alias is taken", installPackageCommand("pkg-1", "1.0.0")} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("unavailable detail was requested again in %q", err)
	}
}

// TestInstallAPIErrorUsesDomainDetailCode verifies conflict advice does not require a domain code in the message.
func TestInstallAPIErrorUsesDomainDetailCode(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusConflict, Status: "409 Conflict"}
	body := []byte(`{"detailCode":"PACKAGE_ALREADY_INSTALLED","message":"The request conflicts with current state."}`)
	force := false

	err := installAPIErrorf(resp, body, "pkg-1", "1.0.0", force)
	if !strings.Contains(err.Error(), "--"+flagForce) {
		t.Errorf("reinstall command missing from %q", err)
	}
}

// TestInstallAPIErrorUsesAliasDetailCode verifies alias conflicts name both supported recovery actions.
func TestInstallAPIErrorUsesAliasDetailCode(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusConflict, Status: "409 Conflict"}
	body := []byte(`{"detailCode":"UI_PLUGIN_ALIAS_UNMANAGED","message":"The request conflicts with current state."}`)
	force := false

	err := installAPIErrorf(resp, body, "pkg-1", "1.0.0", force)
	for _, command := range []string{installPackageCommand("pkg-1", "1.0.0"), installPackageCommand("pkg-1", "")} {
		if !strings.Contains(err.Error(), command) {
			t.Errorf("alias recovery command %q missing from %q", command, err)
		}
	}
	if strings.Contains(err.Error(), "--"+flagForce) {
		t.Errorf("alias conflict advice must not recommend --%s in %q", flagForce, err)
	}
}

// TestInstallAPIErrorFallsBackFromGenericDetailCode verifies current message based conflict responses remain supported.
func TestInstallAPIErrorFallsBackFromGenericDetailCode(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusConflict, Status: "409 Conflict"}
	body := []byte(`{"detailCode":"409","message":"INSTALL_IN_PROGRESS installationId=inst-9"}`)
	force := false

	err := installAPIErrorf(resp, body, "pkg-1", "1.0.0", force)
	if !strings.Contains(err.Error(), waitStatusCommand("inst-9")) {
		t.Errorf("resume command missing from %q", err)
	}
}

// TestActiveInstallationFromConflictReadsGatewayEnvelopes verifies attaching survives every detail code spelling.
func TestActiveInstallationFromConflictReadsGatewayEnvelopes(t *testing.T) {
	const text = "INSTALL_IN_PROGRESS: another installation of this package is already in progress: pkg-1 " +
		"(installationId=inst-9, version=1.1.0, status=PREVIEW_READY)"
	cases := []struct {
		name string
		body string
	}{
		{"no detail code", `{"messages":["` + text + `"]}`},
		{"http status detail code", `{"detailCode":"409","message":"` + text + `"}`},
		{"status text detail code", `{"detailCode":"409 Conflict","message":"` + text + `"}`},
		{"dotted detail code", `{"detailCode":"409.1 Conflict","messages":[{"text":"` + text + `"}]}`},
		{"domain detail code", `{"detailCode":"INSTALL_IN_PROGRESS","message":"` + text + `"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := activeInstallationFromConflict(http.StatusConflict, []byte(tc.body), "pkg-1")
			if !ok {
				t.Fatalf("expected to attach to the active installation for %s", tc.body)
			}
			if !got.Attached || got.InstallationID != "inst-9" || got.Version != "1.1.0" || got.Status != statusPreviewReady {
				t.Fatalf("unexpected active installation %+v", got)
			}
		})
	}
}

// TestActiveInstallationFromConflictIgnoresOtherConflicts leaves unrelated 409s as errors.
func TestActiveInstallationFromConflictIgnoresOtherConflicts(t *testing.T) {
	cases := map[string]string{
		"different conflict": `{"detailCode":"409","message":"PACKAGE_ALREADY_INSTALLED: pkg-1@1.0.0"}`,
		"no installation id": `{"message":"INSTALL_IN_PROGRESS: another installation is already in progress"}`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := activeInstallationFromConflict(http.StatusConflict, []byte(body), "pkg-1"); ok {
				t.Fatalf("did not expect to attach for %s", body)
			}
		})
	}
}

// formatInstallFailure converts an unsuccessful installation status into a CLI error for focused tests.
func formatInstallFailure(st installationStatus) error {
	var report *installationDetailResponse
	var reportErr error
	return formatInstallFailureWithDetail(st, report, reportErr)
}
