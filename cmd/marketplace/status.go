// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

// statusHelp contains the long help and examples for the status command.
//
//go:embed status.md
var statusHelp string

// installationStatusOutput is the machine readable status command response.
type installationStatusOutput struct {
	Installation installationStatus          `json:"installation"`
	Detail       *installationDetailResponse `json:"detail,omitempty"`
	DetailError  string                      `json:"detailError,omitempty"`
}

// newStatusCommand builds the command that inspects or waits for an installation.
func newStatusCommand() *cobra.Command {
	help := util.ParseHelp(statusHelp)
	var installationID string
	var wait, preview, jsonOutput bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:     nameStatus,
		Short:   "Inspect an existing marketplace installation",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			installationID = strings.TrimSpace(installationID)
			if installationID == "" {
				return fmt.Errorf("--%s is required", flagInstallationID)
			}
			if cmd.Flags().Changed(flagTimeout) && !wait {
				return fmt.Errorf("--%s requires --%s", flagTimeout, flagWait)
			}

			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)
			if wait {
				return runStatusWait(cmd.Context(), spClient, installationID, preview, jsonOutput, timeout, cmd.OutOrStdout())
			}
			return runStatusInspect(cmd.Context(), spClient, installationID, preview, jsonOutput, cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&installationID, flagInstallationID, "", "Installation id returned when the install started")
	cmd.Flags().BoolVar(&wait, flagWait, false, "Wait until the installation reaches COMPLETE, PREVIEW_READY, PREVIEW_FAILED, FAILED, CANCELLED, or DISCARDED")
	cmd.Flags().BoolVar(&preview, flagPreview, false, "Include installation findings and preview object data when available")
	cmd.Flags().BoolVar(&jsonOutput, flagJSON, false, "Write machine readable JSON without progress lines")
	cmd.Flags().DurationVar(&timeout, flagTimeout, defaultPollTimeout, "Maximum time for the local CLI to wait")
	_ = cmd.MarkFlagRequired(flagInstallationID)
	return cmd
}

// runStatusWait polls an installation and renders the last status in the selected format.
func runStatusWait(ctx context.Context, c client.Client, installationID string, includeDetail, jsonOutput bool, timeout time.Duration, out io.Writer) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	progressOut := out
	if jsonOutput {
		progressOut = io.Discard
	}
	options := installPollOptions{retryNotFound: false, stopAtPreviewReady: true}
	status, pollErr := pollInstallationUntil(waitCtx, ctx, c, installationID, progressOut, defaultPollInterval, timeout, options, waitForInstallPoll)
	if pollErr != nil {
		if jsonOutput && strings.TrimSpace(status.Status) != "" && (errors.Is(pollErr, context.Canceled) || errors.Is(pollErr, context.DeadlineExceeded)) {
			if err := writeKnownInstallationStatusJSON(status, out); err != nil {
				return err
			}
		}
		return pollErr
	}
	detailCtx, detailCancel := context.WithTimeout(ctx, installationDetailTimeout)
	defer detailCancel()
	if jsonOutput {
		return writeInstallationStatusJSON(detailCtx, c, status, includeDetail, out)
	}
	printInstallationSummary(out, status)
	return renderInstallationStatus(detailCtx, c, status, includeDetail, out)
}

// runStatusInspect reads an installation once and renders it in the selected format.
func runStatusInspect(ctx context.Context, c client.Client, installationID string, includeDetail, jsonOutput bool, out io.Writer) error {
	if jsonOutput {
		return inspectInstallationJSON(ctx, c, installationID, includeDetail, out)
	}
	return inspectInstallation(ctx, c, installationID, includeDetail, out)
}

// inspectInstallationJSON reads the current status once and writes a machine readable response.
func inspectInstallationJSON(ctx context.Context, c client.Client, installationID string, includeDetail bool, out io.Writer) error {
	status, err := readInstallationStatus(ctx, c, installationID)
	if err != nil {
		return err
	}
	return writeInstallationStatusJSON(ctx, c, status, includeDetail, out)
}

// writeInstallationStatusJSON writes status and optional sanitized installation detail as one JSON document.
func writeInstallationStatusJSON(ctx context.Context, c client.Client, status installationStatus, includeDetail bool, out io.Writer) error {
	result := installationStatusOutput{Installation: safeInstallationStatus(status)}
	report, reportErr := retrieveInstallationReport(ctx, c, status, includeDetail)
	if reportErr != nil {
		if !errors.Is(reportErr, errInstallationDetailUnavailable) {
			result.DetailError = safeErrorText(reportErr.Error())
		}
	} else {
		result.Detail = report
	}
	if err := writeInstallationStatusOutput(result, out); err != nil {
		return err
	}
	if isUnsuccessfulInstallStatus(status.Status) {
		return formatInstallFailureWithDetail(status, result.Detail, reportErr)
	}
	if reportErr != nil && !errors.Is(reportErr, errInstallationDetailUnavailable) {
		return reportErr
	}
	return nil
}

// writeKnownInstallationStatusJSON writes status without making another API request.
func writeKnownInstallationStatusJSON(status installationStatus, out io.Writer) error {
	return writeInstallationStatusOutput(installationStatusOutput{Installation: safeInstallationStatus(status)}, out)
}

// writeInstallationStatusOutput encodes one status command JSON document.
func writeInstallationStatusOutput(result installationStatusOutput, out io.Writer) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return fmt.Errorf("writing installation status JSON: %w", err)
	}
	return nil
}

// safeInstallationStatus removes control characters and URL tokens from JSON status fields.
func safeInstallationStatus(status installationStatus) installationStatus {
	status.InstallationID = safeErrorText(status.InstallationID)
	status.PackageID = safeErrorText(status.PackageID)
	status.Version = safeErrorText(status.Version)
	status.Status = safeErrorText(status.Status)
	status.Created = safeErrorText(status.Created)
	status.Modified = safeErrorText(status.Modified)
	status.ErrorCode = safeErrorText(status.ErrorCode)
	status.ErrorMessage = safeErrorText(status.ErrorMessage)
	if status.Progress != nil {
		progress := *status.Progress
		progress.Stage = safeErrorText(progress.Stage)
		progress.Summary = safeErrorText(progress.Summary)
		status.Progress = &progress
	}
	if len(status.Findings) > 0 {
		status.Findings = append([]installationFinding(nil), status.Findings...)
		for i := range status.Findings {
			status.Findings[i] = status.Findings[i].sanitizedCopy()
		}
	}
	return status
}

// inspectInstallation prints the current status and optional installation detail without waiting.
func inspectInstallation(ctx context.Context, c client.Client, installationID string, includeDetail bool, out io.Writer) error {
	status, err := readInstallationStatus(ctx, c, installationID)
	if err != nil {
		return err
	}

	printInstallationSummary(out, status)
	return renderInstallationStatus(ctx, c, status, includeDetail, out)
}

// readInstallationStatus validates the status response used by a single human or JSON inspection.
func readInstallationStatus(ctx context.Context, c client.Client, installationID string) (installationStatus, error) {
	status, code, err := getInstallation(ctx, c, installationID, inspectStatusCommand(installationID))
	if err != nil {
		return installationStatus{}, err
	}
	if code == http.StatusNotFound {
		return installationStatus{}, installationNotFoundError(installationID)
	}
	return normalizeInstallationStatus(status, installationID)
}

// renderInstallationStatus prints optional findings and returns an error only when the installation failed.
func renderInstallationStatus(ctx context.Context, c client.Client, status installationStatus, includeDetail bool, out io.Writer) error {
	report, reportErr := retrieveInstallationReport(ctx, c, status, includeDetail)
	if report != nil && !isUnsuccessfulInstallStatus(status.Status) {
		_, _ = fmt.Fprintln(out, formatInstallationDetail(*report))
	}
	if reportErr != nil && !isUnsuccessfulInstallStatus(status.Status) {
		if includeDetail && errors.Is(reportErr, errInstallationDetailUnavailable) {
			_, _ = fmt.Fprintf(out, "Installation findings are unavailable for installation %s.\n", safeErrorText(status.InstallationID))
		}
	}

	if isUnsuccessfulInstallStatus(status.Status) {
		return formatInstallFailureWithDetail(status, report, reportErr)
	}
	switch status.Status {
	case statusAwaitingAnswers:
		_, _ = fmt.Fprintln(out, awaitingAnswersGuidance(status.InstallationID, status.Remaining))
	case statusPreviewReady:
		detailState := detailNotRequested
		if report != nil {
			detailState = detailPrinted
		} else if includeDetail && errors.Is(reportErr, errInstallationDetailUnavailable) {
			detailState = detailRequestedUnavailable
		} else if includeDetail {
			detailState = detailRequestFailed
		}
		_, _ = fmt.Fprintln(out, previewReadyGuidance(status.InstallationID, detailState))
	case statusComplete:
		// COMPLETE remains successful when SailPoint reports that no detail exists.
	default:
		_, _ = fmt.Fprintf(out, "The installation is still running. Run %s to continue waiting.\n", waitStatusCommand(status.InstallationID))
	}
	if reportErr != nil && !errors.Is(reportErr, errInstallationDetailUnavailable) {
		return reportErr
	}
	return nil
}

// retrieveInstallationReport applies the shared detail policy and merges status findings into the report.
func retrieveInstallationReport(ctx context.Context, c client.Client, status installationStatus, includeDetail bool) (*installationDetailResponse, error) {
	if !shouldFetchInstallationDetail(status.Status, includeDetail) {
		return nil, nil
	}
	retryCommand := ""
	if includeDetail && !isUnsuccessfulInstallStatus(status.Status) {
		retryCommand = detailStatusCommand(status.InstallationID)
	}
	report, err := getInstallationDetail(ctx, c, status.InstallationID, retryCommand)
	if err != nil {
		return nil, err
	}
	return installationDetailWithStatusFindings(status, &report), nil
}

// shouldFetchInstallationDetail requests detail for unsuccessful installs and explicit requests.
// A completed install may include warning findings, but they are requested only with --preview.
func shouldFetchInstallationDetail(status string, includeDetail bool) bool {
	return includeDetail || isUnsuccessfulInstallStatus(status)
}

// printInstallationSummary prints the fields needed to identify an installation in support and automation logs.
func printInstallationSummary(out io.Writer, status installationStatus) {
	_, _ = fmt.Fprintf(
		out,
		"Installation %s (package %s, version %s, status %s)\n",
		safeErrorText(status.InstallationID),
		safeErrorText(status.PackageID),
		safeErrorText(status.Version),
		safeErrorText(status.Status),
	)
}
