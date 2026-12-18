// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestResolveAwaitingAnswersGetsPromptsAndPutsMIOContract(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
			if endpoint != installationsEndpoint+"/inst-1"+installationQuestionsPath {
				t.Fatalf("GET endpoint = %s", endpoint)
			}
			return jsonResponse(http.StatusOK, `{
				"status":"AWAITING_ANSWERS",
				"remaining":2,
				"questions":[
					{"id":"sailpoint.WORKFLOW.owner","appliesTo":[{"type":"WORKFLOW","name":"MultiHttp"}],
					 "label":"Workflow owner","helpText":"Choose the destination owner.","inputType":"IDENTITY","required":true,"version":0},
					{"id":"workflow.multihttp.list-url","appliesTo":[{"type":"WORKFLOW","name":"MultiHttp"}],
					 "label":"Connector rules list URL","inputType":"STRING","required":true,"version":3}
				]
			}`), nil
		},
		putFn: func(_ context.Context, endpoint, contentType string, _ io.Reader, headers map[string]string) (*http.Response, error) {
			if endpoint != installationsEndpoint+"/inst-1"+installationAnswersPath {
				t.Fatalf("PUT endpoint = %s", endpoint)
			}
			if contentType != "application/json" || headers["X-SailPoint-Experimental"] != "true" {
				t.Fatalf("unexpected PUT metadata: %s %#v", contentType, headers)
			}
			puts++
			remaining := 1
			if puts > 1 {
				remaining = 0
			}
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":`+strconv.Itoa(remaining)+`,
				"questions":[
					{"id":"sailpoint.WORKFLOW.owner","label":"Workflow owner","inputType":"IDENTITY","required":true,"answered":true,"version":1},
					{"id":"workflow.multihttp.list-url","label":"Connector rules list URL","inputType":"STRING","required":true,"answered":`+
				strconv.FormatBool(remaining == 0)+`,"version":`+strconv.Itoa(4-remaining)+`}
				]}`), nil
		},
	}
	in := strings.NewReader("destination-owner-id\nDestination Owner\nhttps://tenant.api.cloud.sailpoint.com/beta/connector-rules\n")
	var out bytes.Buffer

	err := resolveAwaitingAnswers(t.Context(), client, installationStatus{InstallationID: "inst-1"}, in, &out, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(client.putBodies) != 2 {
		t.Fatalf("PUT calls = %d, want 2 so an interrupt keeps the first answer", len(client.putBodies))
	}
	fields := jsonRawMap(t, client.putBodies[0])
	if _, exists := fields["objectKey"]; exists {
		t.Fatal("PUT must not contain legacy objectKey")
	}
	var ownerValue map[string]string
	if err := json.Unmarshal(fields["value"], &ownerValue); err != nil {
		t.Fatal(err)
	}
	if ownerValue["id"] != "destination-owner-id" || ownerValue["name"] != "Destination Owner" || ownerValue["type"] != "IDENTITY" {
		t.Fatalf("owner value = %#v", ownerValue)
	}
	if !strings.Contains(out.String(), "MultiHttp") || !strings.Contains(out.String(), "Workflow owner") {
		t.Fatalf("prompt output = %q", out.String())
	}
	if !strings.Contains(out.String(), "Type :back to change the previous answer") {
		t.Fatalf("missing back guidance: %q", out.String())
	}
}

func TestQuestionsToPromptOffersSavedBeforeUnansweredRequired(t *testing.T) {
	got := questionsToPrompt([]installationQuestion{
		{ID: "required", Required: true},
		{ID: "optional"},
		{ID: "reused", Required: true, Answered: true, Reused: true},
		{ID: "answered", Required: true, Answered: true},
	})
	if len(got) != 4 || got[0].ID != "optional" || got[1].ID != "reused" || got[2].ID != "answered" || got[3].ID != "required" {
		t.Fatalf("questions = %#v", got)
	}
}

func TestReadAnswerLineDoesNotReservePlainWords(t *testing.T) {
	value, nav, err := readAnswerLine(bufio.NewReader(strings.NewReader("back\n")), &bytes.Buffer{}, "Value\n> ", true)

	if err != nil {
		t.Fatal(err)
	}
	if value != "back" || nav != questionNavAnswer {
		t.Fatalf("value = %q, navigation = %v", value, nav)
	}
}

func TestReadYesNoGuidesBackCommand(t *testing.T) {
	var out bytes.Buffer
	_, nav, err := readYesNoOrBack(bufio.NewReader(strings.NewReader("back\n:back\n")), &out, "Keep? ", true)

	if err != nil {
		t.Fatal(err)
	}
	if nav != questionNavBack || !strings.Contains(out.String(), "Enter y, n, :back, or :next.") {
		t.Fatalf("navigation=%v output=%q", nav, out.String())
	}
}

func TestReadYesNoAcceptsNextAsKeep(t *testing.T) {
	keep, nav, err := readYesNoOrBack(bufio.NewReader(strings.NewReader(":next\n")), &bytes.Buffer{}, "Keep? ", true)

	if err != nil {
		t.Fatal(err)
	}
	if !keep || nav != questionNavAnswer {
		t.Fatalf("keep=%t navigation=%v", keep, nav)
	}
}

func TestReadOptionalPickerEmptySkips(t *testing.T) {
	_, nav, err := readInstallationAnswer(
		bufio.NewReader(strings.NewReader("\n")),
		&bytes.Buffer{},
		installationQuestion{ID: "owner", InputType: "IDENTITY"},
	)

	if err != nil {
		t.Fatal(err)
	}
	if nav != questionNavSkip {
		t.Fatalf("navigation = %v, want skip", nav)
	}
}

// TestResolveAwaitingAnswersMakesNoRequestWhenAnswersAreComplete is what a rerun does after an
// earlier run answered the last question. The installer reads the stored answers by itself, so
// this command has no request left to make.
func TestResolveAwaitingAnswersMakesNoRequestWhenAnswersAreComplete(t *testing.T) {
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":0,
				"questions":[{"id":"q1","label":"Host","inputType":"STRING","required":true,"answered":true,"version":1}]}`), nil
		},
	}

	err := resolveAwaitingAnswers(t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader(""), &bytes.Buffer{}, "", false)

	if err != nil {
		t.Fatal(err)
	}
	if len(client.putBodies) != 0 {
		t.Fatalf("PUT calls = %d, want none", len(client.putBodies))
	}
}

// TestResolveAwaitingAnswersPromptsOnlyForRemainingQuestions checks a rerun that resumes part way.
// The question answered earlier is left as it is, and the one PUT submits the question that was
// still open.
func TestResolveAwaitingAnswersPromptsOnlyForRemainingQuestions(t *testing.T) {
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,
				"questions":[
					{"id":"saved","label":"Host","inputType":"STRING","required":true,"answered":true,"version":1},
					{"id":"open","label":"Path","inputType":"STRING","required":true,"answered":false,"version":0}
				]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"PREVIEWING","remaining":0,"questions":[]}`), nil
		},
	}

	// The first line keeps the answer the earlier run stored, the second answers the open one
	var out bytes.Buffer
	err := resolveAwaitingAnswers(t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("\n/v1\n"), &out, "", false)

	if err != nil {
		t.Fatal(err)
	}
	if len(client.putBodies) != 1 {
		t.Fatalf("PUT calls = %d, want one", len(client.putBodies))
	}
	answer := decodeAnswers(t, client.putBodies[0])
	if len(answer.Answers) != 1 || answer.Answers[0].ID != "open" {
		t.Fatalf("answer request = %#v", answer)
	}
	if !strings.Contains(out.String(), "All required answers have been submitted.") {
		t.Fatalf("last answer was saved without telling the user: %q", out.String())
	}
}

func TestResolveAwaitingAnswersDoesNotSubmitSecretLiteral(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,
				"questions":[{"id":"secret","label":"API secret","inputType":"STRING","required":true,"secret":true,"version":0}]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			t.Fatal("secret questions must not be submitted as LITERAL")
			return nil, nil
		},
	}
	var out bytes.Buffer
	err := resolveAwaitingAnswers(t.Context(), client, installationStatus{InstallationID: "inst-1"}, strings.NewReader(":next\n"), &out, "", false)
	if err == nil || !strings.Contains(err.Error(), "secret questions cannot be answered") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(out.String(), "do-not-print-me") || puts != 0 {
		t.Fatalf("secret leaked or submitted: out=%q puts=%d", out.String(), puts)
	}
}

func TestPromptBackRevisitsPreviousQuestion(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{
				"status":"AWAITING_ANSWERS","remaining":2,
				"questions":[
					{"id":"q1","label":"Host","inputType":"STRING","required":true,"version":0},
					{"id":"q2","label":"Path","inputType":"STRING","required":true,"version":0}
				]
			}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			remaining := 1
			if puts > 2 {
				remaining = 0
			}
			q1Version := puts
			return jsonResponse(http.StatusOK, `{"remaining":`+strconv.Itoa(remaining)+`,
				"questions":[
					{"id":"q1","label":"Host","inputType":"STRING","required":true,"answered":true,"version":`+strconv.Itoa(q1Version)+`},
					{"id":"q2","label":"Path","inputType":"STRING","required":true,"answered":`+
				strconv.FormatBool(remaining == 0)+`,"version":`+strconv.Itoa(3-remaining)+`}
				]}`), nil
		},
	}
	in := strings.NewReader("first-host\n:back\nrevised-host\n/path\n")
	if err := resolveAwaitingAnswers(t.Context(), client, installationStatus{InstallationID: "inst-1"}, in, &bytes.Buffer{}, "", false); err != nil {
		t.Fatal(err)
	}
	if len(client.putBodies) != 3 {
		t.Fatalf("PUT calls = %d, want 3", len(client.putBodies))
	}
	first := decodeAnswers(t, client.putBodies[0])
	revised := decodeAnswers(t, client.putBodies[1])
	if first.Answers[0].Value != "first-host" || revised.Answers[0].Value != "revised-host" {
		t.Fatalf("answers %#v then %#v", first.Answers[0].Value, revised.Answers[0].Value)
	}
}

func TestPromptNextKeepsSavedAnswerAfterGoingBack(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":2,"questions":[
				{"id":"q1","label":"Host","inputType":"STRING","required":true,"version":0},
				{"id":"q2","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			if puts == 1 {
				return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[
					{"id":"q1","label":"Host","inputType":"STRING","required":true,"answered":true,"version":1},
					{"id":"q2","label":"Path","inputType":"STRING","required":true,"version":0}
				]}`), nil
			}
			return jsonResponse(http.StatusOK, `{"status":"PREVIEWING","remaining":0,"questions":[]}`), nil
		},
	}
	var out bytes.Buffer

	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("saved-host\n:back\n:next\n/path\n"), &out, "", false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if puts != 2 {
		t.Fatalf("PUT calls = %d, want 2 because :next keeps the first answer", puts)
	}
	answer := decodeAnswers(t, client.putBodies[1])
	if len(answer.Answers) != 1 || answer.Answers[0].ID != "q2" {
		t.Fatalf("second answer = %#v, want q2 because :next keeps q1", answer.Answers)
	}
	if !strings.Contains(out.String(), "A saved answer exists. Type :next to keep it.") {
		t.Fatalf("missing next guidance: %q", out.String())
	}
}

func TestPromptSkipDoesNotRemoveSavedAnswer(t *testing.T) {
	puts := 0
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[
				{"id":"optional","label":"Host","inputType":"STRING","answered":true,"version":1},
				{"id":"required","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			puts++
			return jsonResponse(http.StatusOK, `{"status":"PREVIEWING","remaining":0,"questions":[]}`), nil
		},
	}
	var out bytes.Buffer

	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("n\n:skip\n:next\n/path\n"), &out, "", false,
	)
	if err != nil {
		t.Fatal(err)
	}
	if puts != 1 {
		t.Fatalf("PUT calls = %d, want the required answer only", puts)
	}
	answer := decodeAnswers(t, client.putBodies[0])
	if len(answer.Answers) != 1 || answer.Answers[0].ID != "required" {
		t.Fatalf("request = %#v", answer.Answers)
	}
	if !strings.Contains(out.String(), ":skip cannot remove a saved answer") {
		t.Fatalf("missing saved answer guidance: %q", out.String())
	}
}

func TestPromptBackCrossesSecretQuestion(t *testing.T) {
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":3,"questions":[
				{"id":"host","label":"Host","inputType":"STRING","required":true,"version":0},
				{"id":"secret","label":"Secret","inputType":"STRING","required":true,"secret":true,"version":0},
				{"id":"path","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":2,"questions":[
				{"id":"host","label":"Host","inputType":"STRING","required":true,"answered":true,"version":1},
				{"id":"secret","label":"Secret","inputType":"STRING","required":true,"secret":true,"version":0},
				{"id":"path","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
	}

	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("host\n:next\n:back\n:back\nrevised-host\n"), &bytes.Buffer{}, "", false,
	)
	if err == nil || !strings.Contains(err.Error(), "Saved answers are kept") {
		t.Fatalf("error = %v", err)
	}
	if len(client.putBodies) != 2 {
		t.Fatalf("PUT calls = %d, want original and revised host", len(client.putBodies))
	}
	revised := decodeAnswers(t, client.putBodies[1])
	if len(revised.Answers) != 1 || revised.Answers[0].ID != "host" || revised.Answers[0].Value != "revised-host" {
		t.Fatalf("revised answer = %#v", revised.Answers)
	}
}

func TestInterruptedAnswersKeepGuidance(t *testing.T) {
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,
				"questions":[{"id":"q1","label":"Host","inputType":"STRING","required":true,"version":0}]}`), nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := resolveAwaitingAnswers(ctx, client, installationStatus{InstallationID: "inst-1"}, strings.NewReader("unused\n"), &bytes.Buffer{}, "", false)
	if err == nil || !strings.Contains(err.Error(), answersCommand("inst-1")) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "Saved answers are kept") {
		t.Fatalf("error = %v", err)
	}
}

func TestInterruptedAnswersDoNotReportStaleRemainingCount(t *testing.T) {
	client := &fakeClient{
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":2,"questions":[
				{"id":"q1","label":"Host","inputType":"STRING","required":true,"version":0},
				{"id":"q2","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
		putFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"status":"AWAITING_ANSWERS","remaining":1,"questions":[
				{"id":"q1","label":"Host","inputType":"STRING","required":true,"answered":true,"version":1},
				{"id":"q2","label":"Path","inputType":"STRING","required":true,"version":0}
			]}`), nil
		},
	}

	err := resolveAwaitingAnswers(
		t.Context(), client, installationStatus{InstallationID: "inst-1"},
		strings.NewReader("saved-host\n"), &bytes.Buffer{}, "", false,
	)
	if err == nil || !strings.Contains(err.Error(), "Saved answers are kept") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "Remaining required answers: 2") {
		t.Fatalf("error reports the count from before the saved answer: %v", err)
	}
}

func TestInstallationQuestionTargetReadsObjectTypeOrType(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "objectType", body: `{"questions":[{"id":"q","appliesTo":[{"objectType":"WORKFLOW","name":"MultiHttp"}],"label":"Owner","inputType":"STRING"}]}`},
		{name: "type", body: `{"questions":[{"id":"q","appliesTo":[{"type":"WORKFLOW","name":"MultiHttp"}],"label":"Owner","inputType":"STRING"}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var response installationQuestionsResponse
			if err := json.Unmarshal([]byte(test.body), &response); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			target := response.Questions[0].AppliesTo[0]
			if target.Type != "WORKFLOW" || target.Name != "MultiHttp" {
				t.Fatalf("target = %+v", target)
			}
		})
	}
}

func jsonRawMap(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var wrapped struct {
		Answers []map[string]json.RawMessage `json:"answers"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		t.Fatal(err)
	}
	if len(wrapped.Answers) == 0 {
		t.Fatal("no answers")
	}
	return wrapped.Answers[0]
}

func decodeAnswers(t *testing.T, body []byte) installationAnswersRequest {
	t.Helper()
	var request installationAnswersRequest
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal(err)
	}
	return request
}
