// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

// installHelp contains the long help and examples for the install command.
//
//go:embed install.md
var installHelp string

const (
	installationsEndpoint = "/marketplace/v1/installations"
	defaultPollInterval   = 5 * time.Second
	defaultPollTimeout    = 15 * time.Minute
	// answerResumeHeartbeatDefault is how often a poll repeats that submitted answers are still
	// waiting on the installer.
	answerResumeHeartbeatDefault = 30 * time.Second
	// installationDetailTimeout bounds the detail request made after the polling deadline is no longer used.
	installationDetailTimeout = 2 * time.Second
)

// answerResumeHeartbeat is how often the poll repeats the wait. Zero prints on every poll.
var answerResumeHeartbeat = answerResumeHeartbeatDefault

type installRequest struct {
	PackageID string `json:"packageId"`
	Version   string `json:"version"`
}

type installCreateResponse struct {
	InstallationID string `json:"installationId"`
	PackageID      string `json:"packageId"`
	Version        string `json:"version"`
	Status         string `json:"status"`
	Reused         bool   `json:"reused"`
	Attached       bool   `json:"-"`
}

type installationStatus struct {
	InstallationID string                `json:"installationId"`
	PackageID      string                `json:"packageId"`
	Version        string                `json:"version"`
	Status         string                `json:"status"`
	Remaining      *int                  `json:"remaining,omitempty"`
	Created        string                `json:"created,omitempty"`
	Modified       string                `json:"modified,omitempty"`
	Managed        bool                  `json:"managed"`
	ErrorCode      string                `json:"errorCode,omitempty"`
	ErrorMessage   string                `json:"errorMessage,omitempty"`
	Findings       []installationFinding `json:"findings,omitempty"`
	Progress       *installationProgress `json:"progress,omitempty"`
	Reused         bool                  `json:"-"`
}

// installationProgress describes the latest work reported for an installation.
type installationProgress struct {
	Stage     string `json:"stage"`
	Summary   string `json:"summary"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
}

// MarshalJSON sanitizes every status field before it is written as JSON.
func (s installationStatus) MarshalJSON() ([]byte, error) {
	type statusJSON installationStatus
	safe := safeInstallationStatus(s)
	return json.Marshal(statusJSON(safe))
}

// installPollOptions controls behavior that differs between a newly created install and status inspection.
type installPollOptions struct {
	retryNotFound      bool
	stopAtPreviewReady bool
	handlePreviewReady bool
	handleAnswersPause bool
	unattended         bool
	answersFile        string
	previewDecisionIn  io.Reader
}

// newInstallCommand builds the command that starts and follows a package installation.
func newInstallCommand() *cobra.Command {
	help := util.ParseHelp(installHelp)
	var packageID, version string
	var answersFile string
	var timeout time.Duration
	var force, autoConfirm, unattended bool

	cmd := &cobra.Command{
		Use:     nameInstall,
		Short:   "Install a published marketplace package into the current tenant",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			packageID = strings.TrimSpace(packageID)
			version = strings.TrimSpace(version)
			if packageID == "" {
				localMetadataPath := filepath.Join(".", metadataJsonName)
				if !fileExists(localMetadataPath) {
					return fmt.Errorf("--%s is required outside a marketplace package directory", flagPackageID)
				}
				meta, err := loadMetadata(".")
				if err != nil {
					return err
				}
				packageID = strings.TrimSpace(meta.PackageID)
				if packageID == "" {
					return fmt.Errorf("%s has no packageId. Run '%s' before installing the local package", metadataJsonName, cmdPush)
				}
			}

			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)
			return runInstallCommandWithMode(cmd.Context(), spClient, packageID, version, cmd.InOrStdin(), cmd.OutOrStdout(), timeout, force, autoConfirm, unattended, answersFile, waitForInstallPoll)
		},
	}

	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Published package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().StringVar(&version, flagVersion, "", "Package version to install (defaults to latest)")
	cmd.Flags().DurationVar(&timeout, flagTimeout, defaultPollTimeout, "Maximum time for the local CLI to wait for the installation")
	cmd.Flags().BoolVar(&force, flagForce, false, "Reinstall unchanged published contents. Does not replace another tenant plugin that uses this package alias")
	cmd.Flags().BoolVar(&autoConfirm, flagAutoConfirm, false, "Skip the preview pause when the preview has no warnings or errors")
	cmd.Flags().BoolVar(&unattended, flagUnattended, false, "Do not prompt for installation answers")
	cmd.Flags().StringVar(&answersFile, flagAnswers, "", "JSON file containing installation answers")
	return cmd
}

// runInstallCommand starts an installation and writes the completion message selected from the final result.
func runInstallCommand(
	ctx context.Context,
	c client.Client,
	packageID, version string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	force, autoConfirm bool,
	wait func(context.Context, time.Duration) error,
) error {
	return runInstallCommandWithMode(ctx, c, packageID, version, in, out, timeout, force, autoConfirm, false, "", wait)
}

func runInstallCommandWithMode(
	ctx context.Context,
	c client.Client,
	packageID, version string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	force, autoConfirm, unattended bool,
	answersFile string,
	wait func(context.Context, time.Duration) error,
) error {
	result, err := runInstallWithTimeoutMode(ctx, c, packageID, version, in, out, timeout, force, autoConfirm, unattended, answersFile, wait)
	if err != nil {
		return err
	}
	writeInstallSuccess(out, result)
	return nil
}

// writeInstallSuccess writes one completion line for a new or reused installation.
func writeInstallSuccess(out io.Writer, result installationStatus) {
	if result.Reused {
		_, _ = fmt.Fprintf(out, "Package %s version %s is already installed (installation %s, status %s)\n",
			safeErrorText(result.PackageID), safeErrorText(result.Version), safeErrorText(result.InstallationID), safeErrorText(result.Status))
		return
	}
	_, _ = fmt.Fprintf(out, "Installed package %s (version %s, installation %s, status %s)\n",
		safeErrorText(result.PackageID), safeErrorText(result.Version), safeErrorText(result.InstallationID), safeErrorText(result.Status))
}

// runInstallWithTimeout starts an installation and polls it for the requested duration.
func runInstallWithTimeout(
	ctx context.Context,
	c client.Client,
	packageID, version string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	force, autoConfirm bool,
	wait func(context.Context, time.Duration) error,
) (installationStatus, error) {
	return runInstallWithTimeoutMode(ctx, c, packageID, version, in, out, timeout, force, autoConfirm, false, "", wait)
}

func runInstallWithTimeoutMode(
	ctx context.Context,
	c client.Client,
	packageID, version string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	force, autoConfirm, unattended bool,
	answersFile string,
	wait func(context.Context, time.Duration) error,
) (installationStatus, error) {
	version, err := resolveInstallVersion(ctx, c, packageID, version)
	if err != nil {
		return installationStatus{}, err
	}
	requestedVersion := version

	created, err := startInstallation(ctx, c, packageID, version, force, autoConfirm)
	if err != nil {
		return installationStatus{}, err
	}
	if strings.TrimSpace(created.PackageID) != "" {
		packageID = created.PackageID
	}
	if strings.TrimSpace(created.Version) != "" {
		version = created.Version
	}

	if created.Reused && created.Status == statusComplete {
		return installationStatus{
			InstallationID: created.InstallationID,
			PackageID:      packageID,
			Version:        version,
			Status:         created.Status,
			Reused:         true,
		}, nil
	}

	if created.Attached {
		_, _ = fmt.Fprintf(out, "Following active installation %s (package %s, version %s, status %s)\n",
			safeErrorText(created.InstallationID), safeErrorText(packageID), safeErrorText(version), safeErrorText(created.Status))
		if created.Version != "" && created.Version != requestedVersion {
			nextStep := "Wait for the active installation to finish before retrying the requested version."
			if created.Status == statusPreviewReady {
				nextStep = "Cancel the active installation at its preview prompt before retrying the requested version."
			}
			_, _ = fmt.Fprintf(out, "Requested version %s is blocked by active version %s. %s\n",
				safeErrorText(requestedVersion), safeErrorText(created.Version), nextStep)
		}
	} else if created.Reused {
		_, _ = fmt.Fprintf(out, "Following existing installation %s (package %s, version %s, status %s)\n",
			safeErrorText(created.InstallationID), safeErrorText(packageID), safeErrorText(version), safeErrorText(created.Status))
	} else {
		_, _ = fmt.Fprintf(out, "Installation started: %s (package %s, version %s, status %s)\n",
			safeErrorText(created.InstallationID), safeErrorText(packageID), safeErrorText(version), safeErrorText(created.Status))
	}

	status, err := pollInstallationWithMode(ctx, c, created.InstallationID, in, out, defaultPollInterval, timeout, unattended, answersFile, wait)
	status.Reused = created.Reused
	if strings.TrimSpace(status.PackageID) == "" {
		status.PackageID = packageID
	}
	if strings.TrimSpace(status.Version) == "" {
		status.Version = version
	}
	return status, err
}

// resolveInstallVersion returns the requested version or the latest published version.
func resolveInstallVersion(ctx context.Context, c client.Client, packageID, version string) (string, error) {
	if version != "" {
		return version, nil
	}

	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Get(ctx, publishEndpoint+"/"+url.PathEscape(packageID), headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return "", unreachableErrorf("look up the package", cmdInstall, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opGetPackage, "look up the package", cmdInstall)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", apiErrorf(opGetPackage, resp, body)
	}

	var pkg struct {
		LatestVersion string `json:"latestVersion"`
	}
	if err := json.Unmarshal(body, &pkg); err != nil {
		return "", fmt.Errorf("parsing package lookup response: %w", err)
	}
	latest := strings.TrimSpace(pkg.LatestVersion)
	if latest == "" {
		return "", fmt.Errorf(
			"package %s has no published version to install. Pass --%s with a specific version, or ask the publisher to publish one.",
			safeErrorText(packageID),
			flagVersion,
		)
	}
	return latest, nil
}

// startInstallation creates an installation for a published package version.
func startInstallation(ctx context.Context, c client.Client, packageID, version string, force, autoConfirm bool) (installCreateResponse, error) {
	reqBody, err := json.Marshal(installRequest{PackageID: packageID, Version: version})
	if err != nil {
		return installCreateResponse{}, err
	}

	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	query := url.Values{}
	if autoConfirm {
		query.Set("autoConfirm", "true")
	}
	if force {
		query.Set("force", "true")
	}
	endpoint := installationsEndpoint
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	resp, err := c.Post(ctx, endpoint, "application/json", bytes.NewReader(reqBody), headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return installCreateResponse{}, unreachableErrorf("start the install", cmdInstall, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opInstall, "start the install", cmdInstall)
	if err != nil {
		return installCreateResponse{}, err
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if active, ok := activeInstallationFromConflict(resp.StatusCode, body, packageID); ok {
			return active, nil
		}
		return installCreateResponse{}, installAPIErrorf(resp, body, packageID, version, force)
	}

	var out installCreateResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return installCreateResponse{}, fmt.Errorf("parsing install response: %w", err)
	}
	if strings.TrimSpace(out.InstallationID) == "" {
		return installCreateResponse{}, fmt.Errorf(
			"the install started but SailPoint did not return an installation id, so the CLI cannot follow it. " +
				"Check the package in Identity Security Cloud, and contact SailPoint support if it did not install.",
		)
	}
	// Status requests use the installation id because the API endpoint is stable and does not require a response supplied URL.
	return out, nil
}

// getInstallation reads one installation status response.
func getInstallation(ctx context.Context, c client.Client, installationID, retryCommand string) (installationStatus, int, error) {
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	endpoint := installationsEndpoint + "/" + url.PathEscape(installationID)
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return installationStatus{}, 0, unreachableErrorf("check install status", retryCommand, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opInstallStatus, "check install status", retryCommand)
	if err != nil {
		return installationStatus{}, resp.StatusCode, err
	}

	if resp.StatusCode == http.StatusNotFound {
		return installationStatus{}, resp.StatusCode, nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return installationStatus{}, resp.StatusCode, apiErrorf(opInstallStatus, resp, body)
	}

	var out installationStatus
	if err := json.Unmarshal(body, &out); err != nil {
		return installationStatus{}, resp.StatusCode, fmt.Errorf("parsing install status response: %w", err)
	}
	return out, resp.StatusCode, nil
}

// pollInstallation waits for an installation and retrieves detail for unsuccessful statuses.
func pollInstallation(
	ctx context.Context,
	c client.Client,
	installationID string,
	in io.Reader,
	out io.Writer,
	interval, timeout time.Duration,
	wait func(context.Context, time.Duration) error,
) (installationStatus, error) {
	return pollInstallationWithMode(ctx, c, installationID, in, out, interval, timeout, false, "", wait)
}

func pollInstallationWithMode(
	ctx context.Context,
	c client.Client,
	installationID string,
	in io.Reader,
	out io.Writer,
	interval, timeout time.Duration,
	unattended bool,
	answersFile string,
	wait func(context.Context, time.Duration) error,
) (installationStatus, error) {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	options := installPollOptions{
		retryNotFound:      true,
		handlePreviewReady: true,
		handleAnswersPause: true,
		unattended:         unattended,
		answersFile:        answersFile,
		previewDecisionIn:  in,
	}
	status, err := pollInstallationUntil(pollCtx, ctx, c, installationID, out, interval, timeout, options, wait)
	if err != nil {
		return status, err
	}
	if !shouldFetchInstallationDetail(status.Status, false) {
		return status, nil
	}
	detailCtx, detailCancel := context.WithTimeout(ctx, installationDetailTimeout)
	defer detailCancel()
	report, reportErr := retrieveInstallationReport(detailCtx, c, status, false)
	if reportErr != nil {
		return status, formatInstallFailureWithDetail(status, nil, reportErr)
	}
	return status, formatInstallFailureWithDetail(status, report, nil)
}

// pollInstallationUntil polls until the installation stops or the local wait ends.
func pollInstallationUntil(
	pollCtx, parentCtx context.Context,
	c client.Client,
	installationID string,
	out io.Writer,
	interval, timeout time.Duration,
	options installPollOptions,
	wait func(context.Context, time.Duration) error,
) (installationStatus, error) {
	var lastStatus, lastProgress string
	lastInstallation := installationStatus{InstallationID: installationID}
	previewDecided := false
	answersHandled := false
	answersSubmitted := false
	var resumeWait answerResumeWait

	for {
		if err := pollCtx.Err(); err != nil {
			return lastInstallation, formatInstallPollContextEnd(parentCtx, pollCtx, timeout, installationID, lastStatus, answersSubmitted, err)
		}

		status, code, err := getInstallation(pollCtx, c, installationID, waitStatusCommand(installationID))
		if err != nil {
			if pollCtx.Err() != nil {
				return lastInstallation, formatInstallPollContextEnd(parentCtx, pollCtx, timeout, installationID, lastStatus, answersSubmitted, err)
			}
			return lastInstallation, err
		}
		// A newly created installation may not be visible to status reads immediately.
		if code == http.StatusNotFound {
			if !options.retryNotFound || strings.TrimSpace(lastInstallation.Status) != "" {
				return lastInstallation, installationNotFoundError(installationID)
			}
			if err := wait(pollCtx, interval); err != nil {
				return lastInstallation, formatInstallPollContextEnd(parentCtx, pollCtx, timeout, installationID, lastStatus, answersSubmitted, err)
			}
			continue
		}
		status, err = normalizeInstallationStatus(status, installationID)
		if err != nil {
			return lastInstallation, err
		}
		lastInstallation = status

		if status.Status != lastStatus {
			_, _ = fmt.Fprintf(out, "Status: %s\n", safeErrorText(status.Status))
			lastStatus = status.Status
		}
		if progress := formatInstallationProgress(status.Progress); progress != "" && progress != lastProgress {
			_, _ = fmt.Fprintln(out, progress)
			lastProgress = progress
		}

		if status.Status == statusPreviewReady && options.handlePreviewReady && !previewDecided {
			if err := resolvePreviewReady(parentCtx, c, status, options.previewDecisionIn, out); err != nil {
				return status, err
			}
			previewDecided = true
			continue
		}
		if status.Status == statusAwaitingAnswers && options.handleAnswersPause && !answersHandled {
			if options.unattended && strings.TrimSpace(options.answersFile) == "" {
				return status, awaitingAnswersError(status, true)
			}
			if err := resolveAwaitingAnswers(
				parentCtx, c, status, options.previewDecisionIn, out, options.answersFile, options.unattended,
			); err != nil {
				return status, err
			}
			answersHandled = true
			answersSubmitted = true
			continue
		}

		if answersSubmitted {
			resumeWait.note(out, status.Status == statusAwaitingAnswers, time.Now(), answerResumeHeartbeat)
		}

		switch {
		case status.Status == statusComplete:
			return status, nil
		case status.Status == statusPreviewReady && options.stopAtPreviewReady:
			return status, nil
		case isUnsuccessfulInstallStatus(status.Status):
			return status, nil
		}

		if err := wait(pollCtx, interval); err != nil {
			return lastInstallation, formatInstallPollContextEnd(parentCtx, pollCtx, timeout, installationID, lastStatus, answersSubmitted, err)
		}
	}
}

// formatInstallationProgress renders the progress fields that are useful while waiting.
func formatInstallationProgress(progress *installationProgress) string {
	if progress == nil {
		return ""
	}
	stage := safeErrorText(progress.Stage)
	summary := safeErrorText(progress.Summary)
	parts := make([]string, 0, 3)
	if stage != "" {
		parts = append(parts, "stage "+stage)
	}
	if summary != "" {
		parts = append(parts, summary)
	}
	if progress.Completed != 0 || progress.Total != 0 {
		parts = append(parts, fmt.Sprintf("%d of %d complete", progress.Completed, progress.Total))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Progress " + strings.Join(parts, ", ")
}

// answerResumeWait remembers how long the poll has seen AWAITING_ANSWERS after the answers
// were submitted, so a missed wake is visible instead of a silent status that does not change.
type answerResumeWait struct {
	started time.Time
	last    time.Time
}

func (w *answerResumeWait) note(out io.Writer, stillWaiting bool, now time.Time, heartbeat time.Duration) {
	if !stillWaiting {
		*w = answerResumeWait{}
		return
	}
	if w.started.IsZero() {
		w.started = now
		w.last = now
		_, _ = fmt.Fprintln(out, "Waiting for the installation to continue.")
		return
	}
	if heartbeat > 0 && now.Sub(w.last) < heartbeat {
		return
	}
	_, _ = fmt.Fprintf(out, "Still waiting for the installer to continue after the submitted answers (%s elapsed).\n",
		now.Sub(w.started).Round(time.Second))
	w.last = now
}

// normalizeInstallationStatus binds a status response to the requested installation and requires a status value.
func normalizeInstallationStatus(status installationStatus, installationID string) (installationStatus, error) {
	if strings.TrimSpace(status.InstallationID) == "" {
		status.InstallationID = installationID
	} else if status.InstallationID != installationID {
		return installationStatus{}, fmt.Errorf(
			"installation status response returned id %q instead of %q",
			safeErrorText(status.InstallationID),
			safeErrorText(installationID),
		)
	}
	if strings.TrimSpace(status.Status) == "" {
		return installationStatus{}, fmt.Errorf("installation %s status response did not include a status", safeErrorText(installationID))
	}
	return status, nil
}

// waitForInstallPoll waits for the next status check or returns when the command stops.
func waitForInstallPoll(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
