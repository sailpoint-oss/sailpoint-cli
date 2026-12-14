// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

func promptAndSaveInstallationAnswers(
	ctx context.Context,
	c client.Client,
	installationID string,
	reader *bufio.Reader,
	out io.Writer,
	response installationQuestionsResponse,
) error {
	questions := questionsToPrompt(response.Questions)
	if len(questions) == 0 {
		if response.Remaining > 0 {
			return fmt.Errorf("required installation answers are still missing. %s",
				awaitingAnswersGuidance(installationID, &response.Remaining))
		}
		return nil
	}

	writeQuestionSessionHelp(out, installationID, response)
	versions := questionVersions(questions)
	saved := make(map[string]bool, len(questions))
	for _, question := range questions {
		saved[question.ID] = question.Answered
	}
	var blockedSecrets []string
	blockedSecretIDs := make(map[string]bool)
	remaining := response.Remaining

	for i := 0; i < len(questions); {
		if err := ctx.Err(); err != nil {
			return err
		}
		question := questions[i]
		writeQuestionHeading(out, question, i+1, len(questions))

		if question.Secret {
			if question.Answered {
				_, _ = fmt.Fprintln(out, "A saved secret answer exists. This CLI cannot replace it yet.")
			} else {
				_, _ = fmt.Fprintln(out, "This question is secret. The installer does not accept a pasted value yet.")
			}
			if question.Required && !question.Answered && !blockedSecretIDs[question.ID] {
				blockedSecrets = append(blockedSecrets, questionLabel(question))
				blockedSecretIDs[question.ID] = true
			}
			nav, err := readSecretNavigation(reader, out)
			if err != nil {
				return err
			}
			if nav == questionNavBack {
				i = previousQuestionIndex(i, out)
				continue
			}
			i++
			continue
		}

		if question.Answered {
			keep, nav, err := readYesNoOrBack(reader, out, "Use the saved answer? [Y/n]: ", true)
			if err != nil {
				return err
			}
			if nav == questionNavBack {
				i = previousQuestionIndex(i, out)
				continue
			}
			if keep {
				i++
				continue
			}
			questions[i].Answered = false
		}

		if saved[question.ID] {
			_, _ = fmt.Fprintf(out, "A saved answer exists. Type %s to keep it.\n", questionCmdNext)
		}
		answer, nav, err := readInstallationAnswer(reader, out, question)
		if err != nil {
			return err
		}
		switch nav {
		case questionNavBack:
			i = previousQuestionIndex(i, out)
			continue
		case questionNavNext:
			if saved[question.ID] {
				i++
				continue
			}
			_, _ = fmt.Fprintln(out, "This question does not have a saved answer.")
			continue
		case questionNavSkip:
			if saved[question.ID] {
				_, _ = fmt.Fprintf(out, "%s cannot remove a saved answer. Type %s to keep it, or enter a replacement.\n",
					questionCmdSkip, questionCmdNext)
				continue
			}
			if question.Required {
				_, _ = fmt.Fprintln(out, "This question is required.")
				continue
			}
			i++
			continue
		}

		answer.Version = versions[question.ID]
		result, nav, err := saveOneInstallationAnswer(ctx, c, installationID, answer, reader, out)
		if err != nil {
			return err
		}
		applyQuestionVersions(versions, result.Questions)
		remaining = result.Remaining
		if nav == questionNavBack {
			saved[question.ID] = answeredQuestion(result.Questions, question.ID)
			i = previousQuestionIndex(i, out)
			continue
		}
		saved[question.ID] = true
		if result.Remaining == 0 {
			_, _ = fmt.Fprintln(out, "Saved. All required answers have been submitted.")
			return nil
		}
		if len(result.Questions) == 0 {
			return fmt.Errorf("save installation answer response omitted the current questions")
		}
		_, _ = fmt.Fprintf(out, "Saved. Remaining required answers: %d.\n", result.Remaining)
		i++
	}

	if len(blockedSecrets) > 0 {
		return fmt.Errorf("secret questions cannot be answered from this CLI yet: %s. %s",
			strings.Join(blockedSecrets, ", "), awaitingAnswersGuidance(installationID, &remaining))
	}
	if remaining > 0 {
		return fmt.Errorf("required installation answers are still missing. %s",
			awaitingAnswersGuidance(installationID, &remaining))
	}
	return nil
}

// questionsToPrompt puts optional and answered questions before unanswered required questions.
// Saving the final required answer can move the installation past AWAITING_ANSWERS, so optional
// questions and replacements for saved answers must be offered before that write.
func questionsToPrompt(questions []installationQuestion) []installationQuestion {
	out := make([]installationQuestion, 0, len(questions))
	var blocking []installationQuestion
	for _, question := range questions {
		if question.Required && !question.Answered {
			blocking = append(blocking, question)
			continue
		}
		out = append(out, question)
	}
	return append(out, blocking...)
}

func questionVersions(questions []installationQuestion) map[string]int {
	versions := make(map[string]int, len(questions))
	for _, question := range questions {
		versions[question.ID] = question.Version
	}
	return versions
}

func applyQuestionVersions(versions map[string]int, questions []installationQuestion) {
	for _, question := range questions {
		versions[question.ID] = question.Version
	}
}

func answeredQuestion(questions []installationQuestion, questionID string) bool {
	for _, question := range questions {
		if question.ID == questionID {
			return question.Answered
		}
	}
	return false
}

func previousQuestionIndex(index int, out io.Writer) int {
	if index == 0 {
		_, _ = fmt.Fprintln(out, "This is the first question.")
		return 0
	}
	return index - 1
}

func writeQuestionSessionHelp(out io.Writer, installationID string, response installationQuestionsResponse) {
	_, _ = fmt.Fprintf(out, "Answer the questions for this installation. Type %s to change the previous answer.\n", questionCmdBack)
	_, _ = fmt.Fprintf(out, "After going back, type %s to keep the saved answer and move forward.\n", questionCmdNext)
	_, _ = fmt.Fprintf(out, "Type %s to leave an optional question unanswered. Each answer is saved as you go, so you can run %s after an interrupt.\n",
		questionCmdSkip, answersCommand(installationID))
	if strings.TrimSpace(response.AnswerDeadline) != "" {
		_, _ = fmt.Fprintf(out, "Answer by %s.\n", safeErrorText(response.AnswerDeadline))
	}
	_, _ = fmt.Fprintln(out)
}

func writeQuestionHeading(out io.Writer, question installationQuestion, number, total int) {
	kind := "optional"
	if question.Required {
		kind = "required"
	}
	_, _ = fmt.Fprintf(out, "Question %d of %d (%s)\n", number, total, kind)
	for _, target := range question.AppliesTo {
		name := strings.TrimSpace(target.Name)
		objectType := strings.TrimSpace(target.Type)
		switch {
		case objectType != "" && name != "":
			_, _ = fmt.Fprintf(out, "Applies to %s %s\n", safeErrorText(objectType), safeErrorText(name))
		case name != "":
			_, _ = fmt.Fprintln(out, safeErrorText(name))
		}
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, safeErrorText(question.Label))
	if strings.TrimSpace(question.HelpText) != "" {
		_, _ = fmt.Fprintln(out, safeErrorText(question.HelpText))
	}
	_, _ = fmt.Fprintln(out)
}

func questionLabel(question installationQuestion) string {
	if strings.TrimSpace(question.Label) != "" {
		return strings.TrimSpace(question.Label)
	}
	return question.ID
}

type questionNav int

const (
	questionNavAnswer questionNav = iota
	questionNavBack
	questionNavNext
	questionNavSkip
)

func readInstallationAnswer(
	reader *bufio.Reader,
	out io.Writer,
	question installationQuestion,
) (installationAnswer, questionNav, error) {
	inputType := strings.ToUpper(strings.TrimSpace(question.InputType))
	value := any("")
	if isPickerInputType(inputType) {
		promptName := strings.ToLower(strings.ReplaceAll(inputType, "_", " "))
		id, nav, err := readAnswerLine(reader, out, promptName+" id\n> ", question.Required)
		if err != nil || nav != questionNavAnswer {
			return installationAnswer{}, nav, err
		}
		name, nav, err := readAnswerLine(reader, out, promptName+" name\n> ", true)
		if err != nil || nav != questionNavAnswer {
			return installationAnswer{}, nav, err
		}
		value = map[string]string{"type": inputType, "id": id, "name": name}
	} else {
		plain, nav, err := readAnswerLine(reader, out, "Value\n> ", question.Required)
		if err != nil || nav != questionNavAnswer {
			return installationAnswer{}, nav, err
		}
		value = plain
	}
	return installationAnswer{
		ID:        question.ID,
		Version:   question.Version,
		InputType: question.InputType,
		ValueKind: "LITERAL",
		Value:     value,
	}, questionNavAnswer, nil
}

func isPickerInputType(inputType string) bool {
	switch inputType {
	case "IDENTITY", "SOURCE", "IDENTITY_PROFILE", "GOVERNANCE_GROUP", "RULE", "CONNECTOR_RULE", "SPS_PARAMETER":
		return true
	default:
		return false
	}
}

func readSecretNavigation(reader *bufio.Reader, out io.Writer) (questionNav, error) {
	for {
		_, _ = fmt.Fprintf(out, "Type %s to change the previous answer, or %s to continue.\n> ", questionCmdBack, questionCmdNext)
		line, err := reader.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case questionCmdBack:
			return questionNavBack, nil
		case questionCmdNext:
			return questionNavNext, nil
		}
		if err != nil {
			return questionNavAnswer, errAnswerInputUnavailable
		}
		_, _ = fmt.Fprintf(out, "Enter %s or %s.\n", questionCmdBack, questionCmdNext)
	}
}

func readAnswerLine(reader *bufio.Reader, out io.Writer, prompt string, required bool) (string, questionNav, error) {
	for {
		_, _ = fmt.Fprint(out, prompt)
		line, err := reader.ReadString('\n')
		value := strings.TrimSpace(line)
		switch strings.ToLower(value) {
		case questionCmdBack:
			return "", questionNavBack, nil
		case questionCmdNext:
			return "", questionNavNext, nil
		case questionCmdSkip:
			return "", questionNavSkip, nil
		}
		if value != "" {
			return value, questionNavAnswer, nil
		}
		if err != nil {
			return "", questionNavAnswer, errAnswerInputUnavailable
		}
		if !required {
			return "", questionNavSkip, nil
		}
		_, _ = fmt.Fprintf(out, "A value is required. Type %s to change the previous answer.\n", questionCmdBack)
	}
}

func readYesNoOrBack(reader *bufio.Reader, out io.Writer, prompt string, defaultYes bool) (bool, questionNav, error) {
	for {
		_, _ = fmt.Fprint(out, prompt)
		line, err := reader.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if answer == questionCmdBack {
			return false, questionNavBack, nil
		}
		if answer == "" && err != nil {
			return false, questionNavAnswer, errAnswerInputUnavailable
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return false, questionNavAnswer, err
		}
		switch answer {
		case "":
			return defaultYes, questionNavAnswer, nil
		case "y", "yes", questionCmdNext:
			return true, questionNavAnswer, nil
		case "n", "no":
			return false, questionNavAnswer, nil
		default:
			_, _ = fmt.Fprintf(out, "Enter y, n, %s, or %s.\n", questionCmdBack, questionCmdNext)
		}
	}
}

func saveOneInstallationAnswer(
	ctx context.Context,
	c client.Client,
	installationID string,
	answer installationAnswer,
	reader *bufio.Reader,
	out io.Writer,
) (installationQuestionsResponse, questionNav, error) {
	result, err := putInstallationAnswers(ctx, c, installationID, installationAnswersRequest{Answers: []installationAnswer{answer}})
	var conflict *installationAnswerConflictError
	if !errors.As(err, &conflict) {
		return result, questionNavAnswer, err
	}
	if len(conflict.questions) == 0 {
		return installationQuestionsResponse{}, questionNavAnswer, conflict
	}
	replacement, keep, nav, resolveErr := resolveOneAnswerConflict(answer, conflict.questions, reader, out)
	if resolveErr != nil {
		return installationQuestionsResponse{}, questionNavAnswer, resolveErr
	}
	if nav == questionNavBack {
		return installationQuestionsResponse{Remaining: conflict.remaining, Questions: conflict.questions}, questionNavBack, nil
	}
	if keep {
		return installationQuestionsResponse{Remaining: conflict.remaining, Questions: conflict.questions}, questionNavAnswer, nil
	}
	result, err = putInstallationAnswers(ctx, c, installationID, installationAnswersRequest{Answers: []installationAnswer{replacement}})
	return result, questionNavAnswer, err
}

func resolveOneAnswerConflict(
	submitted installationAnswer,
	questions []installationQuestion,
	reader *bufio.Reader,
	out io.Writer,
) (installationAnswer, bool, questionNav, error) {
	byID := make(map[string]installationQuestion, len(questions))
	for _, question := range questions {
		byID[question.ID] = question
	}
	question, ok := byID[submitted.ID]
	if !ok {
		return installationAnswer{}, false, questionNavAnswer,
			fmt.Errorf("answer conflict response omitted question %s", submitted.ID)
	}
	_, _ = fmt.Fprintf(out, "The saved answer for %s changed. The installer does not return saved values.\n",
		safeErrorText(questionLabel(question)))
	keep, nav, err := readYesNoOrBack(reader, out, "Keep the saved answer? [Y/n]: ", true)
	if err != nil {
		return installationAnswer{}, false, questionNavAnswer,
			fmt.Errorf("answer conflict requires interactive input. No answer was overwritten: %w", err)
	}
	if nav == questionNavBack {
		return installationAnswer{}, true, questionNavBack, nil
	}
	if keep {
		return installationAnswer{}, true, questionNavAnswer, nil
	}
	submitted.Version = question.Version
	return submitted, false, questionNavAnswer, nil
}
