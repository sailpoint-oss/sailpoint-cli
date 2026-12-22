// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveUninstallPackageIDFromMetadata(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, metadataJsonName), []byte(`{"packageId":"pkg-from-metadata"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveUninstallPackageID(dir, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "pkg-from-metadata" {
		t.Fatalf("package id = %q", got)
	}
}

func TestResolveUninstallPackageIDRequiresFlagOutsideAPackage(t *testing.T) {
	_, err := resolveUninstallPackageID(t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), "--"+flagPackageID) {
		t.Fatalf("error = %v", err)
	}
}

func TestUninstallPostsTheCurrentCompleteInstall(t *testing.T) {
	routes := newUninstallRoutes()
	routes.list = installList("inst-old", "FAILED", "inst-1", statusComplete)
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("n\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(routes.postURLs[0], "/inst-1/uninstall") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
	if strings.Contains(out.String(), "tenant-secret") || strings.Contains(out.String(), "job-secret") {
		t.Fatalf("bookkeeping leaked into stdout: %s", out.String())
	}
	if routes.lastHeaders["X-SailPoint-Experimental"] != "true" {
		t.Fatalf("headers = %v", routes.lastHeaders)
	}
}

func TestUninstallStopsWhenTheCurrentInstallIsUninstalled(t *testing.T) {
	routes := newUninstallRoutes()
	routes.list = installList("inst-new", statusUninstalled, "inst-old", statusComplete)
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("error = %v", err)
	}
	if len(routes.postURLs) != 0 {
		t.Fatalf("posted %v", routes.postURLs)
	}
}

func TestUninstallPreviewPrintsActionsAndNotTheLedger(t *testing.T) {
	routes := newUninstallRoutes()
	var out bytes.Buffer
	_ = runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("n\n"), &out, time.Minute, false, noInstallWait)
	text := out.String()
	if !strings.Contains(text, "Uninstall started: inst-1 (package pkg-1, version 1.0.0, status PREVIEWING)") {
		t.Fatalf("stdout = %s", text)
	}
	if !strings.Contains(text, "    WOULD_DELETE WORKFLOW (name=Leaver)") {
		t.Fatalf("stdout = %s", text)
	}
	if !strings.Contains(text, "    NOT_PREVIEWED UI_PLUGIN (name=Joiner)") {
		t.Fatalf("stdout = %s", text)
	}
	start := strings.Split(text, "Status: PREVIEW_READY")[0]
	if strings.Contains(start, "WOULD_DELETE") {
		t.Fatalf("ledger printed an action: %s", text)
	}
}

func TestUninstallDeclineCancels(t *testing.T) {
	routes := newUninstallRoutes()
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Uninstall cancelled. Package pkg-1 is still installed.") {
		t.Fatalf("stdout = %s", out.String())
	}
	if !strings.HasSuffix(routes.postURLs[len(routes.postURLs)-1], "/cancel") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallEOFDoesNotConfirmOrCancel(t *testing.T) {
	routes := newUninstallRoutes()
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if !errors.Is(err, errPreviewDecisionUnavailable) || !strings.Contains(err.Error(), "inst-1") {
		t.Fatalf("error = %v", err)
	}
	for _, path := range routes.postURLs {
		if strings.HasSuffix(path, "/confirm") || strings.HasSuffix(path, "/cancel") {
			t.Fatalf("posted a decision: %v", routes.postURLs)
		}
	}
}

func TestUninstallAutoConfirmReadsThePreview(t *testing.T) {
	routes := newUninstallRoutes()
	routes.endedCode = ""
	routes.finishRemoved = true
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), &out, time.Minute, true, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "    WOULD_DELETE WORKFLOW (name=Leaver)") {
		t.Fatalf("preview missing: %s", out.String())
	}
	previewAt := strings.Index(out.String(), "WOULD_DELETE")
	if !strings.Contains(strings.Join(routes.postURLs, "\n"), "/confirm") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
	if routes.previewReads == 0 || previewAt < 0 {
		t.Fatalf("preview reads = %d stdout = %s", routes.previewReads, out.String())
	}
}

func TestUninstallExpiredPreviewDoesNotConfirm(t *testing.T) {
	routes := newUninstallRoutes()
	routes.previewCode = http.StatusGone
	routes.preview = atlasCode(errUninstallReportExpired, "track-preview")
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), errUninstallReportExpired) || !strings.Contains(err.Error(), "Tracking ID: track-preview") || !strings.Contains(err.Error(), "inst-1") {
		t.Fatalf("error = %v", err)
	}
	for _, path := range routes.postURLs {
		if strings.HasSuffix(path, "/confirm") || strings.HasSuffix(path, "/cancel") {
			t.Fatalf("posted a decision: %v", routes.postURLs)
		}
	}
}

func TestUninstallKeepsPollingThroughRemoving(t *testing.T) {
	routes := newUninstallRoutes()
	routes.finishRemoved = true
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !routes.resultAfterRemoving {
		t.Fatalf("result report was read before REMOVING: %v", routes.getURLs)
	}
	if !strings.Contains(out.String(), "Status: REMOVING") {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestUninstallSuccessPrintsTheResultReport(t *testing.T) {
	routes := newUninstallRoutes()
	routes.finishRemoved = true
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	assertReadUninstallResult(t, routes.getURLs)
	text := out.String()
	for _, want := range []string{
		"Uninstalled package pkg-1 (version 1.0.0, installation inst-1, status REMOVED)",
		"Removed at 2026-11-19T18:00:00Z",
		"    REMOVED WORKFLOW (name=Leaver)",
		"LICENSE_MISSING",
	} {
		if want == "LICENSE_MISSING" {
			if strings.Contains(text, want) {
				t.Fatalf("install error code printed: %s", text)
			}
			continue
		}
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
}

func TestUninstallSuccessWithExpiredResultReportExitsZero(t *testing.T) {
	routes := newUninstallRoutes()
	routes.finishRemoved = true
	routes.resultCode = http.StatusGone
	routes.result = atlasCode(errUninstallReportExpired, "track-result")
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	assertReadUninstallResult(t, routes.getURLs)
	text := out.String()
	if !strings.Contains(text, "Uninstalled package pkg-1") || !strings.Contains(text, errUninstallReportExpired) || !strings.Contains(text, "Tracking ID: track-result") {
		t.Fatalf("stdout = %s", text)
	}
}

func TestUninstallSuccessWithUnavailableResultReportExitsZero(t *testing.T) {
	routes := newUninstallRoutes()
	routes.finishRemoved = true
	routes.resultCode = http.StatusServiceUnavailable
	routes.result = atlasText("UNINSTALL_REPORT_UNAVAILABLE", "track-result")
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	assertReadUninstallResult(t, routes.getURLs)
	text := out.String()
	if !strings.Contains(text, "Uninstalled package pkg-1") || !strings.Contains(text, "UNINSTALL_REPORT_UNAVAILABLE") || !strings.Contains(text, "Tracking ID: track-result") {
		t.Fatalf("stdout = %s", text)
	}
}

func TestUninstallIncompletePrintsUnknown(t *testing.T) {
	routes := newUninstallRoutes()
	routes.endedCode = errUninstallIncomplete
	routes.result = `{"installationId":"inst-1","status":"COMPLETE","uninstallStatus":"ENDED","uninstallErrorCode":"UNINSTALL_INCOMPLETE","packageId":"pkg-1","version":"1.0.0","objects":[{"objectType":"WORKFLOW","objectId":"wf-kept","objectName":"Joiner","outcome":"UNKNOWN","detail":"not reported"},{"objectType":"WORKFLOW","objectId":"wf-gone","objectName":"Leaver","outcome":"REMOVED"}]}`
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err == nil {
		t.Fatal("expected an error")
	}
	assertReadUninstallResult(t, routes.getURLs)
	text := out.String()
	if !strings.Contains(text, "    UNKNOWN WORKFLOW (name=Joiner)") || !strings.Contains(text, "      not reported") {
		t.Fatalf("stdout = %s", text)
	}
	if strings.Contains(text, "REMOVED WORKFLOW (name=Joiner)") {
		t.Fatalf("unknown printed as removed: %s", text)
	}
	if !strings.Contains(text, "The package is still installed. Run uninstall again to remove what is left.") {
		t.Fatalf("stdout = %s", text)
	}
}

func TestUninstallIncompleteExpiredReportIsNotEveryObjectRemoved(t *testing.T) {
	routes := newUninstallRoutes()
	routes.endedCode = errUninstallIncomplete
	routes.resultCode = http.StatusGone
	routes.result = atlasCode(errUninstallReportExpired, "track-missing")
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err == nil {
		t.Fatal("expected an error")
	}
	assertReadUninstallResult(t, routes.getURLs)
	text := out.String()
	for _, want := range []string{"Status: ENDED", "Uninstall ended: UNINSTALL_INCOMPLETE", errUninstallReportExpired} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if strings.Contains(text, "every object was removed") {
		t.Fatalf("stdout = %s", text)
	}
}

func TestUninstallPartlyRemoved(t *testing.T) {
	routes := newUninstallRoutes()
	routes.endedCode = "UNINSTALL_DELETE_UNAVAILABLE"
	routes.partlyRemoved = true
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(out.String(), "An earlier attempt may already have removed objects.") {
		t.Fatalf("error = %v stdout = %s", err, out.String())
	}
}

func TestUninstallEndedCodesLeaveThePackageInstalled(t *testing.T) {
	codes := []string{
		"UNINSTALL_PREVIEW_REJECTED",
		"UNINSTALL_PREVIEW_FAILED",
		"UNINSTALL_PREVIEW_DELETED",
		"UNINSTALL_CONFIRMATION_TIMED_OUT",
		"UNINSTALL_START_FAILED",
		"UNINSTALL_DELETE_UNAVAILABLE",
		"UNINSTALL_DELETE_WINDOW_ELAPSED",
		"UNINSTALL_PREVIEW_STALE",
		"UNINSTALL_DELETE_REJECTED",
	}
	for _, code := range codes {
		t.Run(code, func(t *testing.T) {
			routes := newUninstallRoutes()
			routes.endedCode = code
			routes.polls = []string{
				pollBody(uninstallStatusPreview, statusComplete, ""),
				pollBody(uninstallStatusReady, statusComplete, ""),
				pollBody(uninstallStatusReady, statusComplete, ""),
				pollBody(uninstallStatusEnded, statusComplete, code),
			}
			var out bytes.Buffer
			err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("n\n"), &out, time.Minute, false, noInstallWait)
			if err == nil || !strings.Contains(out.String(), "Uninstall ended: "+code) || !strings.Contains(out.String(), "Package pkg-1 is still installed.") {
				t.Fatalf("error = %v stdout = %s", err, out.String())
			}
			for _, path := range routes.postURLs {
				if strings.HasSuffix(path, "/confirm") {
					t.Fatalf("confirmed: %v", routes.postURLs)
				}
			}
		})
	}
}

func TestUninstallSupersededRetriesACompleteInstall(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusConflict
	routes.postBody = atlasText("INSTALLATION_SUPERSEDED: currentInstallationId=inst-2", "track-super")
	routes.secondPostCode = http.StatusAccepted
	routes.installations = map[string]string{
		"inst-2": pollBodyFor("inst-2", uninstallStatusPreview, statusComplete, ""),
	}
	routes.polls = []string{pollBodyFor("inst-2", uninstallStatusEnded, statusComplete, "UNINSTALL_PREVIEW_REJECTED")}
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "UNINSTALL_PREVIEW_REJECTED") {
		t.Fatalf("error = %v", err)
	}
	if len(routes.postURLs) != 2 || !strings.Contains(routes.postURLs[1], "/inst-2/uninstall") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallSupersededUninstalledStops(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusConflict
	routes.postBody = atlasText("INSTALLATION_SUPERSEDED: currentInstallationId=inst-2", "track-super")
	routes.installations = map[string]string{
		"inst-2": pollBodyFor("inst-2", "", statusUninstalled, ""),
	}
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "not installed") || !strings.Contains(err.Error(), "Tracking ID: track-super") {
		t.Fatalf("error = %v", err)
	}
	if len(routes.postURLs) != 1 {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallInProgressStops(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusConflict
	routes.postBody = atlasText("INSTALL_IN_PROGRESS: installationId=inst-9, uninstallStatus=REMOVING", "track-busy")
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "inst-9") || !strings.Contains(err.Error(), "REMOVING") || !strings.Contains(err.Error(), "Tracking ID: track-busy") {
		t.Fatalf("error = %v", err)
	}
	if len(routes.postURLs) != 1 {
		t.Fatalf("posts = %v", routes.postURLs)
	}
	for _, path := range routes.getURLs {
		if strings.Contains(path, "/inst-9") {
			t.Fatalf("polled the in-progress install: %v", routes.getURLs)
		}
	}
}

func TestUninstallInProgressOnThisInstallContinues(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusConflict
	routes.postBody = atlasText("INSTALL_IN_PROGRESS: installationId=inst-1, uninstallStatus=PREVIEWING", "track-busy")
	routes.polls = []string{
		pollBody(uninstallStatusPreview, statusComplete, ""),
		pollBody(uninstallStatusEnded, statusComplete, "UNINSTALL_PREVIEW_REJECTED"),
	}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), &out, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "UNINSTALL_PREVIEW_REJECTED") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(out.String(), "Following uninstall already in progress inst-1") || !strings.Contains(out.String(), "Tracking ID: track-busy") {
		t.Fatalf("stdout = %s", out.String())
	}
	if strings.Contains(out.String(), "Uninstall started:") {
		t.Fatalf("adopted run described as started: %s", out.String())
	}
	if len(routes.postURLs) != 1 {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallAdoptedPreviewReadyDoesNotAutoConfirm(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusConflict
	routes.postBody = atlasText("INSTALL_IN_PROGRESS: installationId=inst-1, uninstallStatus=PREVIEW_READY", "track-busy")
	routes.installations = map[string]string{
		"inst-1": pollBody(uninstallStatusReady, statusComplete, ""),
	}
	routes.polls = []string{pollBody(uninstallStatusReady, statusComplete, "")}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), &out, time.Minute, true, noInstallWait)
	if !errors.Is(err, errPreviewDecisionUnavailable) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(out.String(), "Following uninstall already in progress inst-1") || !strings.Contains(out.String(), "Tracking ID: track-busy") {
		t.Fatalf("stdout = %s", out.String())
	}
	for _, path := range routes.postURLs {
		if strings.HasSuffix(path, "/confirm") || strings.HasSuffix(path, "/cancel") {
			t.Fatalf("posted a decision: %v", routes.postURLs)
		}
	}
}

func TestUninstallUnresolvedEndedDoesNotAdopt(t *testing.T) {
	routes := newUninstallRoutes()
	routes.postCode = http.StatusServiceUnavailable
	routes.postBody = atlasText(errWorkflowStartUnresolved, "track-unknown")
	routes.polls = []string{pollBody(uninstallStatusEnded, statusComplete, "UNINSTALL_DELETE_UNAVAILABLE")}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), &out, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), errWorkflowStartUnresolved) {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(out.String(), "Uninstall ended: UNINSTALL_DELETE_UNAVAILABLE") {
		t.Fatalf("old attempt printed: %s", out.String())
	}
}

func TestUninstallConfirmAnswersOnTheCommandContext(t *testing.T) {
	routes := newUninstallRoutes()
	routes.polls = []string{pollBody(uninstallStatusReady, statusComplete, "")}
	var out bytes.Buffer
	declined, err := decideUninstallPreview(context.Background(), routes.client(), "inst-1", strings.NewReader("y\n"), &out, false)
	if err != nil || declined {
		t.Fatalf("declined=%v error=%v", declined, err)
	}
	if !strings.Contains(strings.Join(routes.postURLs, "\n"), "/confirm") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallExpiredPreviewDeclineCancels(t *testing.T) {
	routes := newUninstallRoutes()
	routes.previewCode = http.StatusGone
	routes.preview = atlasCode(errUninstallReportExpired, "track-preview")
	routes.polls = []string{
		pollBody(uninstallStatusPreview, statusComplete, ""),
		pollBody(uninstallStatusReady, statusComplete, ""),
		pollBody(uninstallStatusReady, statusComplete, ""),
		pollBody(uninstallStatusEnded, statusComplete, ""),
	}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("n\n"), &out, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), errUninstallReportExpired) || !strings.Contains(out.String(), "Tracking ID: track-preview") {
		t.Fatalf("stdout = %s", out.String())
	}
	if !strings.HasSuffix(routes.postURLs[len(routes.postURLs)-1], "/cancel") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallNotFoundRetriesUntilStatusAppears(t *testing.T) {
	routes := newUninstallRoutes()
	routes.notFoundBeforeStatus = 1
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("n\n"), io.Discard, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
}

func TestUninstallSkipsDecisionWhenPreviewIsNoLongerWaiting(t *testing.T) {
	routes := newUninstallRoutes()
	routes.polls = []string{
		pollBody(uninstallStatusPreview, statusComplete, ""),
		pollBody(uninstallStatusReady, statusComplete, ""),
		pollBody(uninstallStatusEnded, statusComplete, ""),
	}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "still installed") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(out.String(), "no longer waiting for confirmation") {
		t.Fatalf("stdout = %s", out.String())
	}
	for _, path := range routes.postURLs {
		if strings.HasSuffix(path, "/confirm") || strings.HasSuffix(path, "/cancel") {
			t.Fatalf("posted a decision: %v", routes.postURLs)
		}
	}
}

func TestUninstallAlreadyDecidedKeepsPolling(t *testing.T) {
	routes := newUninstallRoutes()
	routes.decisionCode = errInstallNotAwaitingDecision
	routes.finishRemoved = true
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), io.Discard, time.Minute, false, noInstallWait)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(routes.postURLs, "\n"), "/confirm") {
		t.Fatalf("posts = %v", routes.postURLs)
	}
}

func TestUninstallEndedWithoutDeclineIsAnError(t *testing.T) {
	routes := newUninstallRoutes()
	routes.polls = []string{
		pollBody(uninstallStatusPreview, statusComplete, ""),
		pollBody(uninstallStatusReady, statusComplete, ""),
		pollBody(uninstallStatusReady, statusComplete, ""),
		pollBody(uninstallStatusEnded, statusComplete, ""),
	}
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), &out, time.Minute, true, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "still installed") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(out.String(), "Uninstall cancelled") {
		t.Fatalf("confirmed run described as cancelled: %s", out.String())
	}
}

func TestUninstallListForbiddenNamesTenantInstallations(t *testing.T) {
	routes := newUninstallRoutes()
	routes.listCode = http.StatusForbidden
	routes.list = atlasText("forbidden", "track-list")
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader(""), io.Discard, time.Minute, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), "list installations in this tenant") || strings.Contains(err.Error(), "installation counts") {
		t.Fatalf("error = %v", err)
	}
}

func TestUninstallIncompleteUnavailableSaysStillInstalled(t *testing.T) {
	routes := newUninstallRoutes()
	routes.endedCode = errUninstallIncomplete
	routes.resultCode = http.StatusServiceUnavailable
	routes.result = atlasText("UNINSTALL_REPORT_UNAVAILABLE", "track-result")
	var out bytes.Buffer
	err := runUninstall(context.Background(), routes.client(), "pkg-1", strings.NewReader("y\n"), &out, time.Minute, false, noInstallWait)
	if err == nil {
		t.Fatal("expected an error")
	}
	assertReadUninstallResult(t, routes.getURLs)
	if !strings.Contains(out.String(), "The package is still installed. Run uninstall again to remove what is left.") {
		t.Fatalf("stdout = %s", out.String())
	}
}

func assertReadUninstallResult(t *testing.T, urls []string) {
	t.Helper()
	sawResult := false
	for _, endpoint := range urls {
		if strings.HasSuffix(endpoint, "/uninstall/live") {
			t.Fatalf("unexpected request to removed /uninstall/live endpoint: %v", urls)
		}
		if strings.HasSuffix(endpoint, "/uninstall/result") {
			sawResult = true
		}
	}
	if !sawResult {
		t.Fatalf("expected request to /uninstall/result, got: %v", urls)
	}
}

func TestUninstallTimeoutNamesStatus(t *testing.T) {
	parent := context.Background()
	pollCtx, cancel := context.WithDeadline(parent, time.Now().Add(-time.Second))
	defer cancel()
	_, _, err := pollUninstall(pollCtx, parent, newUninstallRoutes().client(), "inst-1", nil, io.Discard, defaultPollTimeout, false, noInstallWait)
	if err == nil || !strings.Contains(err.Error(), defaultPollTimeout.String()) || !strings.Contains(err.Error(), cmdUninstall) || !strings.Contains(err.Error(), "continue waiting") {
		t.Fatalf("error = %v", err)
	}
}

type uninstallRoutes struct {
	list                 string
	polls                []string
	pollBodies           []string
	preview              string
	previewCode          int
	previewReads         int
	result               string
	resultCode           int
	postCode             int
	postBody             string
	secondPostCode       int
	endedCode            string
	partlyRemoved        bool
	finishRemoved        bool
	listCode             int
	decisionCode         string
	sawRemoving          bool
	resultAfterRemoving  bool
	notFoundBeforeStatus int
	installations        map[string]string
	getURLs              []string
	postURLs             []string
	lastHeaders          map[string]string
	pollIndex            int
	posts                int
}

func newUninstallRoutes() *uninstallRoutes {
	return &uninstallRoutes{
		list:        installList("inst-1", statusComplete),
		preview:     `{"installationId":"inst-1","status":"COMPLETE","uninstallStatus":"PREVIEW_READY","packageId":"pkg-1","version":"1.0.0","objects":[{"objectType":"WORKFLOW","objectId":"wf-1","objectName":"Leaver","action":"WOULD_DELETE"},{"objectType":"UI_PLUGIN","objectId":"plugin-1","objectName":"Joiner","action":"NOT_PREVIEWED"}]}`,
		previewCode: http.StatusOK,
		result:      `{"installationId":"inst-1","status":"UNINSTALLED","uninstallStatus":"REMOVED","packageId":"pkg-1","version":"1.0.0","objects":[{"objectType":"WORKFLOW","objectId":"wf-1","objectName":"Leaver","outcome":"REMOVED"}]}`,
		resultCode:  http.StatusOK,
		postCode:    http.StatusAccepted,
		postBody:    `{"installationId":"inst-1","status":"COMPLETE","uninstallStatus":"PREVIEWING","packageId":"pkg-1","version":"1.0.0","objects":[{"objectType":"WORKFLOW","objectId":"wf-1","objectName":"Leaver"}]}`,
		endedCode:   "decline",
	}
}

func (r *uninstallRoutes) client() *fakeClient {
	return &fakeClient{getFn: r.get, postFn: r.post}
}

func (r *uninstallRoutes) get(ctx context.Context, endpoint string, headers map[string]string) (*http.Response, error) {
	r.lastHeaders = headers
	r.getURLs = append(r.getURLs, endpoint)
	switch {
	case strings.Contains(endpoint, "?"):
		code := r.listCode
		if code == 0 {
			code = http.StatusOK
		}
		return jsonResponse(code, r.list), nil
	case strings.HasSuffix(endpoint, "/uninstall/preview"):
		r.previewReads++
		return jsonResponse(r.previewCode, r.preview), nil
	case strings.HasSuffix(endpoint, "/uninstall/result"):
		r.resultAfterRemoving = r.sawRemoving
		return jsonResponse(r.resultCode, r.result), nil
	case strings.HasSuffix(endpoint, "/uninstall/live"):
		return jsonResponse(http.StatusNotFound, `{"message":"Not Found"}`), nil
	default:
		id := endpoint[strings.LastIndex(endpoint, "/")+1:]
		if body, ok := r.installations[id]; ok {
			delete(r.installations, id)
			return jsonResponse(http.StatusOK, body), nil
		}
		if r.notFoundBeforeStatus > 0 {
			r.notFoundBeforeStatus--
			return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
		}
		if r.pollIndex >= len(r.pollSequence()) {
			tBody := r.pollSequence()[len(r.pollSequence())-1]
			r.notePoll(tBody)
			return jsonResponse(http.StatusOK, tBody), nil
		}
		body := r.pollSequence()[r.pollIndex]
		r.pollIndex++
		r.notePoll(body)
		return jsonResponse(http.StatusOK, body), nil
	}
}

func (r *uninstallRoutes) post(ctx context.Context, endpoint, contentType string, body io.Reader, headers map[string]string) (*http.Response, error) {
	r.lastHeaders = headers
	r.postURLs = append(r.postURLs, endpoint)
	r.posts++
	if strings.HasSuffix(endpoint, "/confirm") || strings.HasSuffix(endpoint, "/cancel") {
		if r.decisionCode != "" {
			return jsonResponse(http.StatusConflict, atlasText(r.decisionCode, "track-decision")), nil
		}
		return jsonResponse(http.StatusAccepted, `{"installationId":"inst-1","status":"COMPLETE","packageId":"pkg-1","version":"1.0.0"}`), nil
	}
	if r.posts > 1 && r.secondPostCode != 0 {
		return jsonResponse(r.secondPostCode, `{"installationId":"inst-2","status":"COMPLETE","uninstallStatus":"PREVIEWING","packageId":"pkg-1","version":"1.0.0"}`), nil
	}
	return jsonResponse(r.postCode, r.postBody), nil
}

func (r *uninstallRoutes) pollSequence() []string {
	if r.polls != nil {
		return r.polls
	}
	ready := pollBody(uninstallStatusReady, statusComplete, "")
	if r.finishRemoved {
		return []string{
			pollBody(uninstallStatusPreview, statusComplete, ""),
			ready,
			ready,
			pollBody(uninstallStatusRemoving, statusComplete, ""),
			`{"installationId":"inst-1","packageId":"pkg-1","version":"1.0.0","status":"UNINSTALLED","uninstallStatus":"REMOVED","removedAt":"2026-11-19T18:00:00Z","errorCode":"LICENSE_MISSING","errorMessage":"install failed earlier"}`,
		}
	}
	if r.endedCode == "decline" {
		return []string{
			pollBody(uninstallStatusPreview, statusComplete, ""),
			ready,
			ready,
			pollBody(uninstallStatusEnded, statusComplete, ""),
		}
	}
	ended := pollBody(uninstallStatusEnded, statusComplete, r.endedCode)
	if r.partlyRemoved {
		ended = strings.Replace(ended, `"uninstallErrorCode":"`+r.endedCode+`"`, `"uninstallErrorCode":"`+r.endedCode+`","partlyRemoved":true`, 1)
	}
	return []string{pollBody(uninstallStatusPreview, statusComplete, ""), ready, ready, ended}
}

func installList(id, status string, more ...string) string {
	rows := []string{listRow(id, status)}
	for i := 0; i+1 < len(more); i += 2 {
		rows = append(rows, listRow(more[i], more[i+1]))
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func listRow(id, status string) string {
	return `{"installationId":"` + id + `","packageId":"pkg-1","version":"1.0.0","status":"` + status + `","created":"2026-01-01T00:00:00Z","tenantId":"tenant-secret","previewJobId":"job-secret"}`
}

func (r *uninstallRoutes) notePoll(body string) {
	r.pollBodies = append(r.pollBodies, body)
	if strings.Contains(body, `"uninstallStatus":"`+uninstallStatusRemoving+`"`) {
		r.sawRemoving = true
	}
}

func pollBody(uninstallStatus, status, code string) string {
	return pollBodyFor("inst-1", uninstallStatus, status, code)
}

func pollBodyFor(id, uninstallStatus, status, code string) string {
	body := `{"installationId":"` + id + `","packageId":"pkg-1","version":"1.0.0","status":"` + status + `","uninstallStatus":"` + uninstallStatus + `"`
	if code != "" {
		body += `,"uninstallErrorCode":"` + code + `"`
	}
	return body + "}"
}

func atlasCode(code, trackingID string) string {
	return atlasText(code+": the report is gone", trackingID)
}

func atlasText(text, trackingID string) string {
	return `{"detailCode":"Conflict","trackingId":"` + trackingID + `","messages":[{"text":"` + text + `"}]}`
}
