// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestInteractiveAnswerConflictKeepsCurrentAnswer(t *testing.T) {
	gets, puts := 0, 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			gets++
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[{
				"id":"q1","label":"URL","inputType":"STRING","required":true,"answered":false,"reused":false,"version":0
			}]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			return jsonResponse(http.StatusConflict, `{
				"errorCode":"ANSWERS_NOT_ACCEPTABLE",
				"errorMessage":"a submitted answer version is stale. Resubmit against the versions below",
				"status":"AWAITING_ANSWERS",
				"remaining":0,
				"questions":[{"id":"q1","label":"URL","inputType":"STRING","required":true,"secret":false,"answered":true,"reused":false,"version":1}]
			}`), nil
		},
	}
	var out bytes.Buffer
	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("my-answer\n\n"), &out, "", false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if puts != 1 {
		t.Fatalf("PUT calls = %d, want 1", puts)
	}
	if gets != 1 {
		t.Fatalf("GET calls = %d, want 1 because the 409 includes questions", gets)
	}
	if !strings.Contains(out.String(), "The saved answer for URL changed") {
		t.Fatalf("output = %q", out.String())
	}
	if strings.Contains(out.String(), "other-session") {
		t.Fatalf("409 must not print answer values: %q", out.String())
	}
}

func TestInteractiveAnswerConflictReplacesWithCurrentVersion(t *testing.T) {
	gets, puts := 0, 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			gets++
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[{
				"id":"q1","label":"URL","inputType":"STRING","required":true,"answered":false,"reused":false,"version":0
			}]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			if puts == 1 {
				return jsonResponse(http.StatusConflict, `{
					"errorCode":"ANSWERS_NOT_ACCEPTABLE",
					"errorMessage":"stale version",
					"status":"AWAITING_ANSWERS",
					"remaining":1,
					"questions":[{"id":"q1","label":"URL","inputType":"STRING","required":true,"secret":false,"answered":true,"reused":false,"version":7}]
				}`), nil
			}
			return jsonResponse(http.StatusOK, `{"remaining":0}`), nil
		},
	}
	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("my-answer\nn\n"), &bytes.Buffer{}, "", false,
	)
	if err != nil {
		t.Fatal(err)
	}
	var request installationAnswersRequest
	if err := json.Unmarshal(client.putBody, &request); err != nil {
		t.Fatal(err)
	}
	if gets != 1 || puts != 2 || len(request.Answers) != 1 || request.Answers[0].Version != 7 {
		t.Fatalf("GET calls=%d PUT calls=%d request=%#v", gets, puts, request)
	}
}

func TestInteractiveAnswerConflictBackRetainsCurrentVersion(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[{
				"id":"q1","label":"URL","inputType":"STRING","required":true,"answered":false,"version":0
			}]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			if puts == 1 {
				return jsonResponse(http.StatusConflict, `{
					"errorCode":"ANSWERS_NOT_ACCEPTABLE",
					"errorMessage":"stale version",
					"status":"AWAITING_ANSWERS",
					"remaining":1,
					"questions":[{"id":"q1","label":"URL","inputType":"STRING","required":true,"answered":true,"version":7}]
				}`), nil
			}
			return jsonResponse(http.StatusOK, `{"remaining":0}`), nil
		},
	}

	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("stale-answer\n:back\nreplacement\n"), &bytes.Buffer{}, "", false,
	)
	if err != nil {
		t.Fatal(err)
	}
	request := decodeAnswers(t, client.putBody)
	if puts != 2 || request.Answers[0].Version != 7 {
		t.Fatalf("PUT calls=%d request=%#v", puts, request)
	}
}

func TestAnswerConflictDoesNotPrintQuestionValue(t *testing.T) {
	var out bytes.Buffer
	_, keep, _, err := resolveOneAnswerConflict(
		installationAnswer{ID: "secret", Version: 1, InputType: "STRING", ValueKind: "LITERAL", Value: "replacement"},
		[]installationQuestion{{
			ID: "secret", Label: "API secret", InputType: "STRING", Required: true, Secret: true, Version: 2,
		}},
		bufio.NewReader(strings.NewReader("\n")),
		&out,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !keep {
		t.Fatal("empty yes/no should keep the saved answer")
	}
	if strings.Contains(out.String(), "Current answer") {
		t.Fatalf("output implies the answer value was returned: %q", out.String())
	}
}

func TestExpiredAnswerWindowReturnsClearError(t *testing.T) {
	client := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusGone, `{"detailCode":"AWAITING_ANSWERS_EXPIRED","message":"answer window expired"}`), nil
	}}
	_, err := getInstallationQuestions(t.Context(), client, "inst-1")
	var expired *installationAnswersExpiredError
	if !errors.As(err, &expired) || !strings.Contains(err.Error(), "installation was cancelled") {
		t.Fatalf("error = %v", err)
	}
}
