// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

const (
	installationQuestionsPath = "/questions"
	installationAnswersPath   = "/answers"
	questionCmdBack           = ":back"
	questionCmdNext           = ":next"
	questionCmdSkip           = ":skip"
)

var errAnswerInputUnavailable = errors.New("installation answers require interactive input")

type installationQuestionTarget struct {
	Type string `json:"objectType"`
	Name string `json:"name"`
}

// UnmarshalJSON reads objectType and falls back to type. A non-blank objectType wins.
// The target name stays on name.
func (t *installationQuestionTarget) UnmarshalJSON(data []byte) error {
	var wire struct {
		ObjectType string `json:"objectType"`
		Type       string `json:"type"`
		Name       string `json:"name"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	t.Type = firstNonEmpty(wire.ObjectType, wire.Type)
	t.Name = wire.Name
	return nil
}

type installationQuestion struct {
	ID        string                       `json:"id"`
	AppliesTo []installationQuestionTarget `json:"appliesTo,omitempty"`
	Label     string                       `json:"label"`
	HelpText  string                       `json:"helpText,omitempty"`
	InputType string                       `json:"inputType"`
	Required  bool                         `json:"required"`
	Secret    bool                         `json:"secret"`
	Answered  bool                         `json:"answered"`
	Reused    bool                         `json:"reused"`
	Version   int                          `json:"version"`
}

type installationQuestionsResponse struct {
	Status         string                 `json:"status"`
	Remaining      int                    `json:"remaining"`
	AnswerDeadline string                 `json:"answerDeadline,omitempty"`
	Questions      []installationQuestion `json:"questions"`
}

type installationAnswer struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	InputType string `json:"inputType"`
	ValueKind string `json:"valueKind"`
	Value     any    `json:"value"`
}

type installationAnswersRequest struct {
	Answers []installationAnswer `json:"answers"`
}

type installationAnswerConflictError struct {
	err       error
	questions []installationQuestion
	remaining int
}

func (e *installationAnswerConflictError) Error() string {
	return e.err.Error()
}

type installationAnswersExpiredError struct {
	err error
}

func (e *installationAnswersExpiredError) Error() string {
	return e.err.Error()
}

func resolveAwaitingAnswers(
	ctx context.Context,
	c client.Client,
	status installationStatus,
	in io.Reader,
	out io.Writer,
	answersFile string,
	unattended bool,
) error {
	if strings.TrimSpace(answersFile) != "" {
		result, err := putInstallationAnswersFile(ctx, c, status.InstallationID, answersFile)
		if err != nil {
			return err
		}
		if result.Remaining == 0 {
			return nil
		}
		if unattended {
			remaining := result.Remaining
			return fmt.Errorf("the answers file did not satisfy all required questions. %s",
				awaitingAnswersGuidance(status.InstallationID, &remaining))
		}
	}
	response, err := getInstallationQuestions(ctx, c, status.InstallationID)
	if err != nil {
		return err
	}
	if response.Remaining == 0 {
		// A previous run answered the last question. The installer picks the stored answers up
		// on its own, so this command has no more to send
		return nil
	}

	if in == nil {
		in = strings.NewReader("")
	}
	reader := bufio.NewReader(in)
	if err := promptAndSaveInstallationAnswers(ctx, c, status.InstallationID, reader, out, response); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, errAnswerInputUnavailable) {
			return fmt.Errorf("installation answers were interrupted. Saved answers are kept. %s",
				awaitingAnswersGuidance(status.InstallationID, nil))
		}
		return err
	}
	return nil
}

func getInstallationQuestions(ctx context.Context, c client.Client, installationID string) (installationQuestionsResponse, error) {
	headers := marketplaceInstallationHeaders()
	endpoint := installationsEndpoint + "/" + url.PathEscape(installationID) + installationQuestionsPath
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		return installationQuestionsResponse{}, unreachableErrorf("get installation questions", answersCommand(installationID), err)
	}
	defer resp.Body.Close()
	body, err := readMarketplaceResponse(ctx, resp.Body, opInstallQuestions, "get installation questions", answersCommand(installationID))
	if err != nil {
		return installationQuestionsResponse{}, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return installationQuestionsResponse{}, installationAnswersAPIError(resp, body, installationID)
	}
	var result installationQuestionsResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return installationQuestionsResponse{}, fmt.Errorf("parsing installation questions response: %w", err)
	}
	return result, nil
}

func putInstallationAnswers(
	ctx context.Context,
	c client.Client,
	installationID string,
	request installationAnswersRequest,
) (installationQuestionsResponse, error) {
	data, err := json.Marshal(request)
	if err != nil {
		return installationQuestionsResponse{}, fmt.Errorf("encoding installation answers: %w", err)
	}
	return putInstallationAnswersJSON(ctx, c, installationID, data)
}

func putInstallationAnswersFile(
	ctx context.Context,
	c client.Client,
	installationID, filename string,
) (installationQuestionsResponse, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return installationQuestionsResponse{}, fmt.Errorf("reading installation answers file %s: %w", filename, err)
	}
	if !json.Valid(data) {
		return installationQuestionsResponse{}, fmt.Errorf("installation answers file %s is not valid JSON", filename)
	}
	return putInstallationAnswersJSON(ctx, c, installationID, data)
}

func putInstallationAnswersJSON(
	ctx context.Context,
	c client.Client,
	installationID string,
	data []byte,
) (installationQuestionsResponse, error) {
	headers := marketplaceInstallationHeaders()
	endpoint := installationsEndpoint + "/" + url.PathEscape(installationID) + installationAnswersPath
	resp, err := c.Put(ctx, endpoint, "application/json", bytes.NewReader(data), headers)
	if err != nil {
		return installationQuestionsResponse{}, unreachableErrorf("save installation answers", answersCommand(installationID), err)
	}
	defer resp.Body.Close()
	body, err := readMarketplaceResponse(ctx, resp.Body, opInstallAnswers, "save installation answers", answersCommand(installationID))
	if err != nil {
		return installationQuestionsResponse{}, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return installationQuestionsResponse{}, installationAnswersAPIError(resp, body, installationID)
	}
	var result installationQuestionsResponse
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &result); err != nil {
			return installationQuestionsResponse{}, fmt.Errorf("parsing installation answers response: %w", err)
		}
	}
	return result, nil
}

func marketplaceInstallationHeaders() map[string]string {
	return map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
}

func installationAnswersAPIError(resp *http.Response, body []byte, installationID string) error {
	err := formatAPIError(opInstallAnswers, resp, body, func(statusCode int, _, _ string) string {
		switch statusCode {
		case http.StatusConflict:
			return "An answer changed, or this installation is no longer accepting answers. Run " +
				answersCommand(installationID) + " to refresh it."
		case http.StatusGone:
			return "The answer window expired and the installation was cancelled. Start a new installation."
		default:
			return statusHint(opInstallAnswers, statusCode)
		}
	})
	switch resp.StatusCode {
	case http.StatusConflict:
		questions, remaining := questionsFromAnswersBody(body)
		return &installationAnswerConflictError{err: err, questions: questions, remaining: remaining}
	case http.StatusGone:
		return &installationAnswersExpiredError{err: err}
	default:
		return err
	}
}

func questionsFromAnswersBody(body []byte) ([]installationQuestion, int) {
	var payload installationQuestionsResponse
	_ = json.Unmarshal(body, &payload)
	return payload.Questions, payload.Remaining
}
