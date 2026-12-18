// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestInstallStopsAtAwaitingAnswersWithoutCancelling(t *testing.T) {
	remaining := 2
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"status":"AWAITING_ANSWERS",
				"remaining":2
			}`), nil
		},
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			t.Fatal("answer pause must not cancel the installation")
			return nil, nil
		},
	}

	var out bytes.Buffer
	status, err := pollInstallationForTest(
		t.Context(),
		client,
		"inst-1",
		&out,
		time.Millisecond,
		time.Second,
		installPollOptions{handleAnswersPause: true, unattended: true},
	)

	if err == nil {
		t.Fatal("expected an actionable nonzero result")
	}
	if status.Remaining == nil || *status.Remaining != remaining {
		t.Fatalf("remaining = %v, want %d", status.Remaining, remaining)
	}
	for _, want := range []string{
		"inst-1",
		"Remaining required answers: 2",
		"sail marketplace answers --installation-id inst-1",
		"sail marketplace status --installation-id inst-1 --wait",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestStatusWaitPollsThroughAwaitingAnswers(t *testing.T) {
	calls := 0
	client := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		calls++
		status := statusAwaitingAnswers
		if calls > 1 {
			status = statusPreviewReady
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"`+status+`"}`), nil
	}}

	status, err := pollInstallationForTest(
		t.Context(),
		client,
		"inst-1",
		&bytes.Buffer{},
		time.Millisecond,
		time.Second,
		installPollOptions{stopAtPreviewReady: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != statusPreviewReady {
		t.Fatalf("status = %s, want %s", status.Status, statusPreviewReady)
	}
	if calls != 2 {
		t.Fatalf("GET calls = %d, want 2", calls)
	}
}

func TestAwaitingAnswersTimeoutAndInterruptNameResumeCommands(t *testing.T) {
	for _, err := range []error{
		formatInstallPollTimeout(time.Minute, "inst-1", statusAwaitingAnswers, false),
		formatInstallPollInterrupted("inst-1", statusAwaitingAnswers, false, context.Canceled),
	} {
		for _, want := range []string{
			"sail marketplace answers --installation-id inst-1",
			"sail marketplace status --installation-id inst-1 --wait",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not contain %q", err, want)
			}
		}
	}
	if !errors.Is(formatInstallPollTimeout(time.Minute, "inst-1", statusAwaitingAnswers, false), context.DeadlineExceeded) {
		t.Fatal("timeout must retain context deadline identity")
	}
}

func TestSubmittedAnswersTimeoutSaysTheyRemainSaved(t *testing.T) {
	err := formatInstallPollTimeout(time.Minute, "inst-1", statusAwaitingAnswers, true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline cause, got %v", err)
	}
	got := err.Error()
	for _, want := range []string{
		"All required answers were submitted",
		"answers remain saved",
		waitStatusCommand("inst-1"),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("error %q does not contain %q", got, want)
		}
	}
	if strings.Contains(got, "Continue answers:") {
		t.Errorf("submitted answers should not ask the user to answer again: %q", got)
	}
}

func TestAnswerResumeWaitPrintsThenRepeats(t *testing.T) {
	var wait answerResumeWait
	var out bytes.Buffer
	start := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)

	wait.note(&out, true, start, answerResumeHeartbeatDefault)
	wait.note(&out, true, start.Add(10*time.Second), answerResumeHeartbeatDefault)
	wait.note(&out, true, start.Add(30*time.Second), answerResumeHeartbeatDefault)
	if !strings.Contains(out.String(), "Waiting for the installation to continue.") {
		t.Fatalf("missing first wait line: %q", out.String())
	}
	if !strings.Contains(out.String(), "30s elapsed") {
		t.Fatalf("missing heartbeat: %q", out.String())
	}
	if strings.Count(out.String(), "Still waiting") != 1 {
		t.Fatalf("heartbeat printed too often: %q", out.String())
	}

	wait.note(&out, false, start.Add(time.Minute), answerResumeHeartbeatDefault)
	before := out.Len()
	wait.note(&out, true, start.Add(time.Minute), answerResumeHeartbeatDefault)
	if !strings.Contains(out.String()[before:], "Waiting for the installation to continue.") {
		t.Fatalf("status change did not restart the wait message: %q", out.String()[before:])
	}
}

func TestPollPrintsWaitWhileAnswersStaySubmitted(t *testing.T) {
	previous := answerResumeHeartbeat
	answerResumeHeartbeat = 0
	t.Cleanup(func() { answerResumeHeartbeat = previous })

	statusCalls := 0
	client := &fakeClient{
		getFn: func(_ context.Context, rawURL string, _ map[string]string) (*http.Response, error) {
			if strings.Contains(rawURL, "/questions") {
				return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":0,"questions":[]}`), nil
			}
			statusCalls++
			status := statusAwaitingAnswers
			if statusCalls >= 4 {
				status = statusComplete
			}
			return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"`+status+`"}`), nil
		},
	}

	var out bytes.Buffer
	status, err := pollInstallationForTest(
		t.Context(), client, "inst-1", &out, time.Millisecond, time.Minute,
		installPollOptions{handleAnswersPause: true},
	)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != statusComplete {
		t.Fatalf("status = %s", status.Status)
	}
	if !strings.Contains(out.String(), "Waiting for the installation to continue.") {
		t.Fatalf("missing wait line: %q", out.String())
	}
	if !strings.Contains(out.String(), "Still waiting for the installer to continue") {
		t.Fatalf("missing heartbeat: %q", out.String())
	}
}
