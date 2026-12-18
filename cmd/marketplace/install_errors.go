// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Installation statuses returned by the installation status response.
const (
	statusComplete        = "COMPLETE"
	statusFailed          = "FAILED"
	statusPreviewFailed   = "PREVIEW_FAILED"
	statusCancelled       = "CANCELLED"
	statusDiscarded       = "DISCARDED"
	statusPreviewReady    = "PREVIEW_READY"
	statusAwaitingAnswers = "AWAITING_ANSWERS"
)

// Installation error codes select stable advice for unsuccessful installs.
const (
	errInstallFailed              = "INSTALL_FAILED"
	errPreviewErrors              = "PREVIEW_ERRORS"
	errConfirmationTimedOut       = "CONFIRMATION_TIMED_OUT"
	errPackageIntegrityMismatch   = "PACKAGE_INTEGRITY_MISMATCH"
	errPackageStructureInvalid    = "PACKAGE_STRUCTURE_INVALID"
	errPackageApplyTimedOut       = "PACKAGE_APPLY_TIMED_OUT"
	errPackageApplyFailed         = "PACKAGE_APPLY_FAILED"
	errPackageObjectApplyFailed   = "PACKAGE_OBJECT_APPLY_FAILED"
	errPlatformIncompatible       = "PLATFORM_INCOMPATIBLE"
	errRegionMismatch             = "REGION_MISMATCH"
	errLicenseMissing             = "LICENSE_MISSING"
	errPartialInstall             = "PARTIAL_INSTALL"
	errUnsupportedObjectType      = "UNSUPPORTED_OBJECT_TYPE"
	errPackageAlreadyInstalled    = "PACKAGE_ALREADY_INSTALLED"
	errInstallInProgress          = "INSTALL_IN_PROGRESS"
	errWorkflowDecisionFailed     = "WORKFLOW_DECISION_FAILED"
	errInstallNotAwaitingDecision = "INSTALL_NOT_AWAITING_CONFIRMATION"
	errAwaitingAnswersExpired     = "AWAITING_ANSWERS_EXPIRED"
	errAnswersNotAcceptable       = "ANSWERS_NOT_ACCEPTABLE"
)

// Installation finding codes select recovery advice for specific validation failures.
const findingCodeUIPluginAliasUnmanaged = "UI_PLUGIN_ALIAS_UNMANAGED"

// isUnsuccessfulInstallStatus reports whether an installation stopped without completing.
func isUnsuccessfulInstallStatus(status string) bool {
	switch status {
	case statusFailed, statusPreviewFailed, statusCancelled, statusDiscarded:
		return true
	default:
		return false
	}
}

// formatInstallFailureWithDetail includes installation detail or reports an unexpected retrieval error.
func formatInstallFailureWithDetail(st installationStatus, report *installationDetailResponse, reportErr error) error {
	detailUnavailable := errors.Is(reportErr, errInstallationDetailUnavailable)
	if detailUnavailable {
		reportErr = nil
	}
	detailRequestFailed := reportErr != nil
	detailContextEnded := errors.Is(reportErr, context.Canceled) || errors.Is(reportErr, context.DeadlineExceeded)
	msg := fmt.Sprintf("Install ended with status %s", safeErrorText(st.Status))
	if packageID := safeErrorText(st.PackageID); packageID != "" {
		msg += fmt.Sprintf(" for package %s", packageID)
		if version := safeErrorText(st.Version); version != "" {
			msg += " version " + version
		}
	}
	code := safeErrorText(st.ErrorCode)
	message := safeErrorText(st.ErrorMessage)
	switch {
	case code != "" && message != "":
		msg = fmt.Sprintf("%s. %s. %s", msg, code, message)
	case code != "":
		msg = fmt.Sprintf("%s. %s", msg, code)
	case message != "":
		msg = fmt.Sprintf("%s. %s", msg, message)
	}
	if hint := installFailureHint(st.Status, code); hint != "" {
		msg += "\n" + hint
	}
	findingsReport := report
	if findingsReport == nil {
		findingsReport = installationDetailWithStatusFindings(st, nil)
	}
	if findingsReport != nil {
		msg += "\n" + formatInstallationDetail(*findingsReport)
	} else if reportErr != nil {
		msg += "\nInstallation detail could not be retrieved."
	}
	if id := safeErrorText(st.InstallationID); id != "" {
		msg += "\nInstallation ID: " + id + trackingIDHint
		switch {
		case st.Status == statusPreviewFailed:
			if nextStep := previewFailedNextStep(st, findingsReport, detailUnavailable || detailRequestFailed); nextStep != "" {
				msg += "\n" + nextStep
			}
		case report == nil && shouldSuggestApplyFailureDetail(code) && !detailUnavailable && !detailRequestFailed:
			msg += "\nRun " + detailStatusCommand(id) + " to inspect installation detail."
		case report == nil && shouldSuggestApplyFailureDetail(code):
			msg += "\nRun " + inspectStatusCommand(id) + " to check the current status. Contact SailPoint support with the installation ID if more detail is needed."
		case st.Status == statusCancelled || st.Status == statusDiscarded:
			if strings.TrimSpace(st.PackageID) != "" {
				msg += "\nTo start again, run " + installPackageCommand(st.PackageID, st.Version) + "."
			}
		}
	}
	if reportErr != nil {
		if detailContextEnded {
			return fmt.Errorf("%s", msg)
		}
		return fmt.Errorf("%s\n%w", msg, reportErr)
	}
	return fmt.Errorf("%s", msg)
}

// installationDetailWithStatusFindings returns a copy that includes findings from both status and detail.
func installationDetailWithStatusFindings(st installationStatus, report *installationDetailResponse) *installationDetailResponse {
	if report != nil {
		copied := *report
		copied.Findings = make([]installationFinding, 0, len(report.Findings)+len(st.Findings))
		seen := make(map[installationFinding]struct{}, len(report.Findings)+len(st.Findings))
		for _, finding := range append(append([]installationFinding(nil), report.Findings...), st.Findings...) {
			if installationPreviewContainsFinding(report.Preview, finding) {
				continue
			}
			if _, exists := seen[finding]; exists {
				continue
			}
			copied.Findings = append(copied.Findings, finding)
			seen[finding] = struct{}{}
		}
		return &copied
	}
	if len(st.Findings) == 0 {
		return nil
	}
	return &installationDetailResponse{
		InstallationID: st.InstallationID,
		Status:         st.Status,
		PackageID:      st.PackageID,
		Version:        st.Version,
		Findings:       uniqueInstallationFindings(st.Findings),
	}
}

// uniqueInstallationFindings returns the first copy of each finding without changing the input.
func uniqueInstallationFindings(findings []installationFinding) []installationFinding {
	unique := make([]installationFinding, 0, len(findings))
	seen := make(map[installationFinding]struct{}, len(findings))
	for _, finding := range findings {
		if _, exists := seen[finding]; exists {
			continue
		}
		unique = append(unique, finding)
		seen[finding] = struct{}{}
	}
	return unique
}

// installationPreviewContainsFinding reports whether a top level finding repeats a module finding.
func installationPreviewContainsFinding(preview *installationPreviewDetail, finding installationFinding) bool {
	if preview == nil {
		return false
	}
	for _, module := range preview.Modules {
		if strings.TrimSpace(finding.Module) != "" && strings.TrimSpace(module.Module) != "" &&
			!strings.EqualFold(strings.TrimSpace(finding.Module), strings.TrimSpace(module.Module)) {
			continue
		}
		for _, moduleFinding := range module.Findings {
			if strings.TrimSpace(finding.Code) == strings.TrimSpace(moduleFinding.Code) &&
				strings.TrimSpace(finding.Message) == strings.TrimSpace(moduleFinding.Message) {
				return true
			}
		}
	}
	return false
}

// hasInstallationFinding reports whether installation detail includes the requested code.
func hasInstallationFinding(report *installationDetailResponse, code string) bool {
	if report == nil {
		return false
	}
	for _, finding := range report.Findings {
		if finding.Code == code {
			return true
		}
	}
	if report.Preview != nil {
		for _, module := range report.Preview.Modules {
			for _, finding := range module.Findings {
				if finding.Code == code {
					return true
				}
			}
		}
	}
	return false
}

// shouldSuggestApplyFailureDetail identifies apply failures where detail can locate an object.
func shouldSuggestApplyFailureDetail(code string) bool {
	switch code {
	case errPackageApplyFailed, errPackageObjectApplyFailed, errPartialInstall:
		return true
	default:
		return false
	}
}

// previewFailedNextStep gives a useful recovery action based on the findings that were returned.
func previewFailedNextStep(st installationStatus, report *installationDetailResponse, detailUnavailable bool) string {
	if !hasAnyInstallationFinding(report) {
		if detailUnavailable || report != nil {
			return "Run " + inspectStatusCommand(st.InstallationID) +
				" to check the saved status. Contact SailPoint support with the installation ID if findings remain unavailable."
		}
		return "Run " + detailStatusCommand(st.InstallationID) +
			" to retrieve installation findings. Contact SailPoint support with the installation ID if none are returned."
	}
	if strings.TrimSpace(st.PackageID) == "" {
		return ""
	}
	if hasInstallationFinding(report, findingCodeUIPluginAliasUnmanaged) {
		retryCommand := installPackageCommand(st.PackageID, st.Version)
		newVersionCommand := installPackageCommand(st.PackageID, "")
		return "Remove or disable the existing tenant plugin that uses this package alias, then run " + retryCommand + ". " +
			"Or change this package alias, publish a new version, then run " + newVersionCommand + "."
	}
	retryCommand := installPackageCommand(st.PackageID, st.Version)
	newVersionCommand := installPackageCommand(st.PackageID, "")
	return "Fix the listed findings. If the published contents did not change, run " + retryCommand +
		". If the contents changed, publish a new version, then run " + newVersionCommand + "."
}

// hasAnyInstallationFinding reports whether detail includes package or preview findings.
func hasAnyInstallationFinding(report *installationDetailResponse) bool {
	if report == nil {
		return false
	}
	if len(report.Findings) > 0 {
		return true
	}
	if report.Preview == nil {
		return false
	}
	for _, module := range report.Preview.Modules {
		if len(module.Findings) > 0 || len(module.Objects) > 0 {
			return true
		}
	}
	return false
}

// installPackageCommand returns an install command for a known package and optional version.
func installPackageCommand(packageID, version string) string {
	command := cmdInstall + " --" + flagPackageID + " " + shellArgument(packageID)
	if strings.TrimSpace(version) != "" {
		command += " --" + flagVersion + " " + shellArgument(version)
	}
	return command
}

// installFailureHint returns status and error code specific advice.
func installFailureHint(status, code string) string {
	switch status {
	case statusPreviewFailed:
		return "Installation checks found problems. The tenant was not changed."
	case statusCancelled:
		if code == errAwaitingAnswersExpired {
			return "The 24-hour answer window expired and the installation was cancelled. Start a new installation."
		}
		if code == errConfirmationTimedOut {
			return "The confirmation window elapsed with no decision. The tenant was not changed."
		}
		return "The install was cancelled. The tenant was not changed."
	case statusDiscarded:
		return "The installation was discarded."
	}
	return installErrorCodeHint(code)
}

// installErrorCodeHint explains known installation error codes.
func installErrorCodeHint(code string) string {
	switch code {
	case errInstallFailed:
		return "The installation failed without a more specific reason."
	case errPackageIntegrityMismatch:
		return "The downloaded package does not match the version SailPoint published."
	case errPackageStructureInvalid:
		return "The package archive is missing required structure or assets."
	case errPackageApplyTimedOut:
		return "Applying the package to the tenant timed out. Partial updates may exist in the tenant."
	case errPackageApplyFailed, errPackageObjectApplyFailed:
		return "Applying the package to the tenant failed. The tenant may already have been partially updated."
	case errPlatformIncompatible, errRegionMismatch, errLicenseMissing:
		return "This package is not compatible with the current tenant."
	case errPartialInstall:
		return "The install did not finish. The tenant may already have been partially updated."
	case errUnsupportedObjectType:
		return "The package contains an object type this tenant cannot install."
	default:
		return ""
	}
}

// formatInstallPollTimeout explains that the CLI stopped waiting while the installation may continue.
func formatInstallPollTimeout(timeout time.Duration, installationID, lastStatus string, answersSubmitted bool) error {
	safeInstallationID := safeErrorText(installationID)
	safeLastStatus := safeErrorText(lastStatus)
	if answersSubmitted && lastStatus == statusAwaitingAnswers {
		message := fmt.Sprintf("CLI wait timed out after %s for installation %s. %s",
			timeout, safeInstallationID, submittedAnswersWaitGuidance(installationID))
		return contextMessageError(message, context.DeadlineExceeded)
	}
	if lastStatus == statusPreviewReady {
		message := fmt.Sprintf("CLI wait timed out after %s for installation %s with status %s. %s",
			timeout, safeInstallationID, safeLastStatus, previewReadyGuidance(installationID, detailNotRequested))
		return contextMessageError(message, context.DeadlineExceeded)
	}
	if lastStatus == statusAwaitingAnswers {
		message := fmt.Sprintf("CLI wait timed out after %s for installation %s with status %s. %s",
			timeout, safeInstallationID, safeLastStatus, awaitingAnswersGuidance(installationID, nil))
		return contextMessageError(message, context.DeadlineExceeded)
	}
	message := fmt.Sprintf("CLI wait timed out after %s for installation %s (last status %q). "+
		"The install may still be running in the tenant. Run %s to continue waiting.",
		timeout, safeInstallationID, safeLastStatus, waitStatusCommand(installationID))
	return contextMessageError(message, context.DeadlineExceeded)
}

// formatInstallPollInterrupted explains that cancellation stopped only the local wait.
func formatInstallPollInterrupted(installationID, lastStatus string, answersSubmitted bool, cause error) error {
	safeInstallationID := safeErrorText(installationID)
	safeLastStatus := safeErrorText(lastStatus)
	reason := "was interrupted"
	if errors.Is(cause, context.DeadlineExceeded) {
		reason = "reached its deadline"
	}
	if lastStatus == statusPreviewReady {
		message := fmt.Sprintf("CLI wait %s for installation %s with status %s. %s",
			reason, safeInstallationID, safeLastStatus, previewReadyGuidance(installationID, detailNotRequested))
		return contextMessageError(message, cause)
	}
	if answersSubmitted && lastStatus == statusAwaitingAnswers {
		message := fmt.Sprintf("CLI wait %s for installation %s. %s",
			reason, safeInstallationID, submittedAnswersWaitGuidance(installationID))
		return contextMessageError(message, cause)
	}
	if lastStatus == statusAwaitingAnswers {
		message := fmt.Sprintf("CLI wait %s for installation %s with status %s. %s",
			reason, safeInstallationID, safeLastStatus, awaitingAnswersGuidance(installationID, nil))
		return contextMessageError(message, cause)
	}
	message := fmt.Sprintf(
		"CLI wait %s for installation %s (last status %q). The install may still be running in the tenant. Run %s to continue waiting.",
		reason,
		safeInstallationID,
		safeLastStatus,
		waitStatusCommand(installationID),
	)
	return contextMessageError(message, cause)
}

// formatInstallPollContextEnd distinguishes the configured wait timeout from process cancellation.
func formatInstallPollContextEnd(parentCtx, pollCtx context.Context, timeout time.Duration, installationID, lastStatus string, answersSubmitted bool, cause error) error {
	if errors.Is(pollCtx.Err(), context.DeadlineExceeded) && parentCtx.Err() == nil {
		return formatInstallPollTimeout(timeout, installationID, lastStatus, answersSubmitted)
	}
	if pollCtx.Err() != nil {
		cause = pollCtx.Err()
	} else if parentCtx.Err() != nil {
		cause = parentCtx.Err()
	}
	return formatInstallPollInterrupted(installationID, lastStatus, answersSubmitted, cause)
}

// previewReadyDetailState records whether installation detail was requested and printed.
type previewReadyDetailState int

const (
	// detailNotRequested means the user has not asked the CLI for installation detail.
	detailNotRequested previewReadyDetailState = iota
	// detailPrinted means the requested installation detail was printed.
	detailPrinted
	// detailRequestedUnavailable means detail was requested but SailPoint returned none.
	detailRequestedUnavailable
	// detailRequestFailed means detail was requested but could not be retrieved.
	detailRequestFailed
)

// previewReadyGuidance tells the user how to inspect and decide a paused installation.
func previewReadyGuidance(installationID string, detailState previewReadyDetailState) string {
	decision := "After you confirm or cancel this installation, run " + waitStatusCommand(installationID) + " to continue waiting."
	switch detailState {
	case detailPrinted:
		return "The tenant was not changed. " + decision
	case detailRequestedUnavailable:
		return "The tenant was not changed. Installation detail is unavailable. " + decision
	case detailRequestFailed:
		return "The tenant was not changed. " + decision
	default:
		return "The tenant was not changed. Run " + detailStatusCommand(installationID) +
			" to inspect installation findings. " + decision
	}
}

// installationNotFoundError tells the user which id and environment settings to check.
func installationNotFoundError(installationID string) error {
	return fmt.Errorf("installation %s was not found in the current tenant. Check the id and the environment set with '%s'", safeErrorText(installationID), cmdEnv)
}

// detailStatusCommand returns the command that includes detail for an installation.
func detailStatusCommand(installationID string) string {
	return inspectStatusCommand(installationID) + " --" + flagPreview
}

// waitStatusCommand returns the command that continues waiting for an installation.
func waitStatusCommand(installationID string) string {
	return inspectStatusCommand(installationID) + " --" + flagWait
}

func answersCommand(installationID string) string {
	return cmdAnswers + " --" + flagInstallationID + " " + shellArgument(installationID)
}

// inspectStatusCommand returns the command that reads one installation status.
func inspectStatusCommand(installationID string) string {
	return cmdStatus + " --" + flagInstallationID + " " + shellArgument(installationID)
}

// installAPIErrorf formats a failure from the create installation request.
func installAPIErrorf(resp *http.Response, body []byte, packageID, version string, force bool) error {
	return formatAPIError(opInstall, resp, body, func(statusCode int, message, detailCode string) string {
		return installCreateHint(statusCode, detailCode, message, packageID, version, force)
	})
}

// activeInstallationFromConflict returns the existing installation named by an INSTALL_IN_PROGRESS response.
//
// The decision is made from the message rather than installConflictCode, because attaching only needs
// the conflict to name an installation this command can poll. Deployments wrap the same conflict in
// different envelopes, and a detailCode the CLI does not recognize must not turn a followable
// installation back into a dead end.
func activeInstallationFromConflict(statusCode int, body []byte, packageID string) (installCreateResponse, bool) {
	if statusCode != http.StatusConflict {
		return installCreateResponse{}, false
	}
	message, detailCode, _ := parseAPIError(body)
	if strings.TrimSpace(detailCode) != errInstallInProgress && !strings.Contains(message, errInstallInProgress) {
		return installCreateResponse{}, false
	}
	installationID := installationFieldFromMessage(message, "installationId")
	if installationID == "" {
		return installCreateResponse{}, false
	}
	return installCreateResponse{
		InstallationID: installationID,
		PackageID:      packageID,
		Version:        installationFieldFromMessage(message, "version"),
		Status:         installationFieldFromMessage(message, "status"),
		Attached:       true,
	}, true
}

// installCreateHint returns advice for create installation conflicts.
func installCreateHint(statusCode int, detailCode, message, packageID, version string, force bool) string {
	if statusCode == http.StatusConflict {
		code := installConflictCode(detailCode, message)
		switch code {
		case errPackageAlreadyInstalled:
			hint := "This package version is already installed for the tenant."
			if force {
				return hint + " SailPoint did not start another installation. Check the package in Identity Security Cloud before retrying."
			}
			if strings.TrimSpace(packageID) != "" && strings.TrimSpace(version) != "" {
				hint += " To reinstall the unchanged published version, run " + installPackageCommand(packageID, version) + " --" + flagForce + "."
			}
			return hint
		case errInstallInProgress:
			if installationID := installationIDFromMessage(message); installationID != "" {
				return "Another installation of this package is already in progress. Run " + waitStatusCommand(installationID) + "."
			}
			return "Another installation of this package is already in progress. Copy its installation id from the message above and run " +
				cmdStatus + " --" + flagInstallationID + " <installation-id> --" + flagWait + "."
		case findingCodeUIPluginAliasUnmanaged:
			retryCommand := installPackageCommand(packageID, version)
			newVersionCommand := installPackageCommand(packageID, "")
			return "This package alias is already used by a tenant plugin that this package did not install. Remove or disable that plugin, then run " +
				retryCommand + ". Or change this package alias, publish a new version, then run " + newVersionCommand + "."
		}
		return ""
	}
	return statusHint(opInstall, statusCode)
}

// installConflictCode selects a recognized domain code from structured detail or compatible older response text.
func installConflictCode(detailCode, message string) string {
	detailCode = strings.TrimSpace(detailCode)
	switch detailCode {
	case errPackageAlreadyInstalled, errInstallInProgress, findingCodeUIPluginAliasUnmanaged:
		return detailCode
	}
	// Current responses may put the domain code in the message while detailCode carries only the HTTP
	// status, spelled "409", "409 Conflict", or "409.1 Conflict" depending on the gateway.
	if detailCode != "" && !isConflictStatusDetailCode(detailCode) {
		return ""
	}
	for _, code := range []string{errPackageAlreadyInstalled, errInstallInProgress, findingCodeUIPluginAliasUnmanaged} {
		if strings.Contains(message, code) {
			return code
		}
	}
	return ""
}

// isConflictStatusDetailCode reports whether detailCode restates the HTTP status instead of naming a domain code.
func isConflictStatusDetailCode(detailCode string) bool {
	prefix := fmt.Sprint(http.StatusConflict)
	if !strings.HasPrefix(detailCode, prefix) {
		return false
	}
	rest := strings.TrimPrefix(detailCode, prefix)
	return rest == "" || rest[0] == '.' || rest[0] == ' '
}

// installationIDFromMessage reads the installation id from an in progress conflict message.
func installationIDFromMessage(message string) string {
	return installationFieldFromMessage(message, "installationId")
}

// installationFieldFromMessage reads a parenthesized field from an in-progress conflict message.
func installationFieldFromMessage(message, field string) string {
	marker := field + "="
	start := strings.Index(message, marker)
	if start < 0 {
		return ""
	}
	value := message[start+len(marker):]
	if end := strings.IndexAny(value, ",) \t\r\n"); end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}
