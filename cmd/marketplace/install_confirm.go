// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

const (
	installationConfirmPath = "/confirm"
	installationCancelPath  = "/cancel"
)

// errPreviewDecisionUnavailable means stdin did not supply a confirmation answer.
var errPreviewDecisionUnavailable = errors.New("preview confirmation is unavailable without interactive input")

type installationDecisionResponse struct {
	InstallationID string `json:"installationId"`
	Status         string `json:"status"`
	PackageID      string `json:"packageId"`
	Version        string `json:"version"`
}

type installationNotAwaitingDecisionError struct {
	err error
}

func (e *installationNotAwaitingDecisionError) Error() string {
	return e.err.Error()
}

// resolvePreviewReady prints preview findings and confirms or cancels a paused installation.
func resolvePreviewReady(
	ctx context.Context,
	c client.Client,
	status installationStatus,
	in io.Reader,
	out io.Writer,
) error {
	report, reportErr := retrieveInstallationReport(ctx, c, status, true)
	if report != nil {
		_, _ = fmt.Fprintln(out, formatInstallationDetail(*report))
	} else if reportErr != nil && !errors.Is(reportErr, errInstallationDetailUnavailable) {
		return reportErr
	}

	if previewDetailHasErrors(report, status) {
		if reportErr != nil && errors.Is(reportErr, errInstallationDetailUnavailable) {
			reportErr = nil
		}
		return formatInstallFailureWithDetail(status, report, reportErr)
	}

	confirmed, err := readPreviewConfirmation(in, out, previewDetailHasWarnings(report, status))
	if err != nil {
		if errors.Is(err, errPreviewDecisionUnavailable) {
			return fmt.Errorf(
				"installation %s is waiting at %s. Re-run this command from an interactive terminal to confirm or cancel. %s",
				safeErrorText(status.InstallationID),
				statusPreviewReady,
				previewReadyGuidance(status.InstallationID, previewReadyDetailStateForReport(report, reportErr, true)),
			)
		}
		return err
	}

	awaitingDecision, err := installationAwaitingDecision(ctx, c, status.InstallationID, out)
	if err != nil || !awaitingDecision {
		return err
	}

	path := installationConfirmPath
	op := opInstallConfirm
	action := "confirm the install"
	if !confirmed {
		path = installationCancelPath
		op = opInstallCancel
		action = "cancel the install"
	}
	_, err = postInstallationDecision(ctx, c, status.InstallationID, path, op, action)
	var conflict *installationNotAwaitingDecisionError
	if errors.As(err, &conflict) {
		awaitingDecision, statusErr := installationAwaitingDecision(ctx, c, status.InstallationID, out)
		if statusErr != nil {
			return statusErr
		}
		if !awaitingDecision {
			return nil
		}
	}
	return err
}

// installationAwaitingDecision refreshes the installation before or after a decision request.
func installationAwaitingDecision(ctx context.Context, c client.Client, installationID string, out io.Writer) (bool, error) {
	status, code, err := getInstallation(ctx, c, installationID, inspectStatusCommand(installationID))
	if err != nil {
		return false, err
	}
	if code == http.StatusNotFound {
		return false, installationNotFoundError(installationID)
	}
	status, err = normalizeInstallationStatus(status, installationID)
	if err != nil {
		return false, err
	}
	if status.Status == statusPreviewReady {
		return true, nil
	}
	_, _ = fmt.Fprintf(
		out,
		"Installation is no longer waiting for confirmation (status: %s). Another session may have handled it.\n",
		safeErrorText(status.Status),
	)
	return false, nil
}

// previewReadyDetailStateForReport maps a preview fetch result to timeout/status guidance.
func previewReadyDetailStateForReport(report *installationDetailResponse, reportErr error, includeDetail bool) previewReadyDetailState {
	if report != nil {
		return detailPrinted
	}
	if !includeDetail {
		return detailNotRequested
	}
	if errors.Is(reportErr, errInstallationDetailUnavailable) {
		return detailRequestedUnavailable
	}
	if reportErr != nil {
		return detailRequestFailed
	}
	return detailNotRequested
}

// readPreviewConfirmation asks whether the paused preview should proceed.
func readPreviewConfirmation(in io.Reader, out io.Writer, hasWarnings bool) (bool, error) {
	prompt := "Preview is ready. Proceed with installation? [y/N]: "
	if hasWarnings {
		prompt = "Preview reported warnings. Continue installation? [y/N]: "
	}
	return readLineConfirmation(in, out, prompt)
}

// readLineConfirmation reads y or n. Empty input declines. EOF with no answer is errPreviewDecisionUnavailable.
func readLineConfirmation(in io.Reader, out io.Writer, prompt string) (bool, error) {
	if in == nil {
		in = strings.NewReader("")
	}
	reader := bufio.NewReader(in)
	for {
		_, _ = fmt.Fprint(out, prompt)
		line, err := reader.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if answer == "" && err != nil {
			return false, errPreviewDecisionUnavailable
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		switch answer {
		case "y", "yes":
			return true, nil
		case "n", "no", "":
			return false, nil
		}
		_, _ = fmt.Fprintln(out, "Enter y or n.")
	}
}

// postInstallationDecision sends confirm or cancel for a PREVIEW_READY installation.
func postInstallationDecision(
	ctx context.Context,
	c client.Client,
	installationID, path, op, action string,
) (installationDecisionResponse, error) {
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	endpoint := installationsEndpoint + "/" + url.PathEscape(installationID) + path
	retryCommand := inspectStatusCommand(installationID)
	resp, err := c.Post(ctx, endpoint, "application/json", strings.NewReader(""), headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return installationDecisionResponse{}, unreachableErrorf(action, retryCommand, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, op, action, retryCommand)
	if err != nil {
		return installationDecisionResponse{}, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		apiErr := installDecisionAPIErrorf(resp, body, op, installationID)
		if installDecisionCode(resp.StatusCode, body) == errInstallNotAwaitingDecision {
			return installationDecisionResponse{}, &installationNotAwaitingDecisionError{err: apiErr}
		}
		return installationDecisionResponse{}, apiErr
	}

	var out installationDecisionResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return installationDecisionResponse{}, fmt.Errorf("parsing install %s response: %w", action, err)
	}
	return out, nil
}

// installDecisionAPIErrorf formats a failed confirm or cancel response.
func installDecisionAPIErrorf(resp *http.Response, body []byte, op, installationID string) error {
	return formatAPIError(op, resp, body, func(statusCode int, message, detailCode string) string {
		return installDecisionHint(statusCode, message, detailCode, op, installationID)
	})
}

// installDecisionHint returns the next step after a failed confirm or cancel.
func installDecisionHint(statusCode int, message, detailCode, op, installationID string) string {
	if statusCode == http.StatusConflict &&
		(detailCode == errInstallNotAwaitingDecision || strings.Contains(message, errInstallNotAwaitingDecision)) {
		return "The installation is no longer waiting for confirmation. Run " +
			inspectStatusCommand(installationID) + " to check its status."
	}
	if statusCode == http.StatusServiceUnavailable &&
		(detailCode == errWorkflowDecisionFailed || strings.Contains(message, errWorkflowDecisionFailed)) {
		statusCommand := inspectStatusCommand(installationID)
		retryCommand := cmdInstall
		if op == opUninstallConfirm || op == opUninstallCancel {
			retryCommand = cmdUninstall
		}
		return "The decision was not delivered (" + errWorkflowDecisionFailed + "), so the preview pause was not cancelled. " +
			"Run " + statusCommand + " to check the current status. Then run " + retryCommand +
			" again to confirm or cancel. Retrying the same decision is safe."
	}
	return statusHint(op, statusCode)
}

// installDecisionCode returns a decision conflict code from the API error body.
func installDecisionCode(statusCode int, body []byte) string {
	if statusCode != http.StatusConflict {
		return ""
	}
	message, detailCode, _ := parseAPIError(body)
	if strings.TrimSpace(detailCode) == errInstallNotAwaitingDecision ||
		strings.Contains(message, errInstallNotAwaitingDecision) {
		return errInstallNotAwaitingDecision
	}
	return ""
}

// previewDetailHasErrors reports blocking preview findings on a paused installation.
func previewDetailHasErrors(report *installationDetailResponse, status installationStatus) bool {
	return hasFindingSeverity(report, status, "ERROR")
}

// previewDetailHasWarnings reports non-fatal preview findings that still need a continue decision.
func previewDetailHasWarnings(report *installationDetailResponse, status installationStatus) bool {
	return hasFindingSeverity(report, status, "WARNING", "WARN")
}

func hasFindingSeverity(report *installationDetailResponse, status installationStatus, severities ...string) bool {
	wanted := make(map[string]struct{}, len(severities))
	for _, severity := range severities {
		wanted[strings.ToUpper(severity)] = struct{}{}
	}
	if report != nil {
		for _, finding := range report.Findings {
			if _, ok := wanted[strings.ToUpper(strings.TrimSpace(finding.Severity))]; ok {
				return true
			}
		}
		if report.Preview != nil {
			for _, module := range report.Preview.Modules {
				for _, finding := range module.Findings {
					if _, ok := wanted[strings.ToUpper(strings.TrimSpace(finding.Severity))]; ok {
						return true
					}
				}
			}
		}
	}
	for _, finding := range status.Findings {
		if _, ok := wanted[strings.ToUpper(strings.TrimSpace(finding.Severity))]; ok {
			return true
		}
	}
	return false
}
