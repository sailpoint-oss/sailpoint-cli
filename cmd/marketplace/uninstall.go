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
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed uninstall.md
var uninstallHelp string

const (
	statusUninstalled       = "UNINSTALLED"
	uninstallStatusPreview  = "PREVIEWING"
	uninstallStatusReady    = "PREVIEW_READY"
	uninstallStatusRemoving = "REMOVING"
	uninstallStatusEnded    = "ENDED"
	uninstallStatusRemoved  = "REMOVED"

	errUninstallReportNotReady    = "UNINSTALL_REPORT_NOT_READY"
	errUninstallReportExpired     = "UNINSTALL_REPORT_EXPIRED"
	errUninstallReportUnavailable = "UNINSTALL_REPORT_UNAVAILABLE"
	errUninstallStartFailed       = "UNINSTALL_START_FAILED"
	errWorkflowStartUnresolved    = "WORKFLOW_START_UNRESOLVED"
	errInstallationNotComplete    = "INSTALLATION_NOT_COMPLETE"
	errAlreadyUninstalled         = "ALREADY_UNINSTALLED"
	errInstallationSuperseded     = "INSTALLATION_SUPERSEDED"
	errUninstallIncomplete        = "UNINSTALL_INCOMPLETE"
)

// errUninstallPreviewNotReady means the preview GET raced a status change and the poll should continue.
var errUninstallPreviewNotReady = errors.New("uninstall preview is not ready")

// uninstallInstallation is the poll body. It is separate from installationStatus so status JSON stays unchanged.
type uninstallInstallation struct {
	InstallationID     string     `json:"installationId"`
	PackageID          string     `json:"packageId"`
	Version            string     `json:"version"`
	Status             string     `json:"status"`
	UninstallStatus    string     `json:"uninstallStatus,omitempty"`
	UninstallErrorCode string     `json:"uninstallErrorCode,omitempty"`
	PartlyRemoved      bool       `json:"partlyRemoved,omitempty"`
	RemovedAt          *time.Time `json:"removedAt,omitempty"`
	ErrorCode          string     `json:"errorCode,omitempty"`
	ErrorMessage       string     `json:"errorMessage,omitempty"`
}

// uninstallObject is one preview or result-report entry.
type uninstallObject struct {
	ObjectType string `json:"objectType"`
	ObjectID   string `json:"objectId"`
	ObjectName string `json:"objectName"`
	Action     string `json:"action,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// uninstallReport is GET .../uninstall/preview or .../uninstall/result.
type uninstallReport struct {
	InstallationID     string            `json:"installationId"`
	Status             string            `json:"status"`
	UninstallStatus    string            `json:"uninstallStatus"`
	UninstallErrorCode string            `json:"uninstallErrorCode,omitempty"`
	PackageID          string            `json:"packageId"`
	Version            string            `json:"version"`
	Objects            []uninstallObject `json:"objects"`
}

type listedInstall struct {
	InstallationID string `json:"installationId"`
	PackageID      string `json:"packageId"`
	Version        string `json:"version"`
	Status         string `json:"status"`
	Created        string `json:"created"`
}

func newUninstallCommand() *cobra.Command {
	help := util.ParseHelp(uninstallHelp)
	var packageID string
	var timeout time.Duration
	var autoConfirm bool

	cmd := &cobra.Command{
		Use:     nameUninstall,
		Short:   "Remove an installed marketplace package from the current tenant",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolved, err := resolveUninstallPackageID(".", packageID)
			if err != nil {
				return err
			}
			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}
			return runUninstall(cmd.Context(), client.NewSpClient(cfg), resolved, cmd.InOrStdin(), cmd.OutOrStdout(), timeout, autoConfirm, waitForInstallPoll)
		},
	}
	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Published package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().BoolVar(&autoConfirm, flagAutoConfirm, false, "Skip the confirmation prompt after the uninstall preview is printed")
	cmd.Flags().DurationVar(&timeout, flagTimeout, defaultPollTimeout, "Maximum time for the local CLI to wait for the uninstall")
	return cmd
}

// resolveUninstallPackageID uses the flag or packageId from metadata.json in dir.
func resolveUninstallPackageID(dir, packageID string) (string, error) {
	packageID = strings.TrimSpace(packageID)
	if packageID != "" {
		return packageID, nil
	}
	metadataPath := filepath.Join(dir, metadataJsonName)
	if !fileExists(metadataPath) {
		return "", fmt.Errorf("--%s is required outside a marketplace package directory", flagPackageID)
	}
	meta, err := loadMetadata(dir)
	if err != nil {
		return "", err
	}
	packageID = strings.TrimSpace(meta.PackageID)
	if packageID == "" {
		return "", fmt.Errorf("%s has no packageId. Run '%s' before installing the local package", metadataJsonName, cmdPush)
	}
	return packageID, nil
}

// runUninstall starts an uninstall and polls it until the package is removed or the attempt ends.
func runUninstall(
	ctx context.Context,
	c client.Client,
	packageID string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	autoConfirm bool,
	wait func(context.Context, time.Duration) error,
) error {
	current, err := currentInstall(ctx, c, packageID)
	if err != nil {
		return err
	}
	if current.Status == statusUninstalled {
		return packageNotInstalled(packageID)
	}
	started, followed, trackingID, err := startUninstall(ctx, c, current.InstallationID, true)
	if err != nil {
		return err
	}
	if followed {
		printUninstallFollowing(out, started, current, trackingID)
		// This command did not open the preview, so a delete still needs an answer here.
		autoConfirm = false
	} else {
		printUninstallStarted(out, started, current)
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	final, declined, err := pollUninstall(pollCtx, ctx, c, started.InstallationID, in, out, timeout, autoConfirm, wait)
	if err != nil {
		return err
	}
	return finishUninstall(ctx, c, started.InstallationID, final, declined, out)
}

func packageNotInstalled(packageID string) error {
	return fmt.Errorf("package %s is not installed", safeErrorText(packageID))
}

func currentInstall(ctx context.Context, c client.Client, packageID string) (listedInstall, error) {
	rows, err := listPackageInstallations(ctx, c, packageID)
	if err != nil {
		return listedInstall{}, err
	}
	current, ok := selectCurrentInstall(rows)
	if !ok {
		return listedInstall{}, packageNotInstalled(packageID)
	}
	return current, nil
}

// selectCurrentInstall returns the first COMPLETE or UNINSTALLED row. The API list is newest first.
func selectCurrentInstall(rows []listedInstall) (listedInstall, bool) {
	for _, row := range rows {
		row.InstallationID = strings.TrimSpace(row.InstallationID)
		if row.InstallationID == "" {
			continue
		}
		if row.Status == statusComplete || row.Status == statusUninstalled {
			return row, true
		}
	}
	return listedInstall{}, false
}

func listPackageInstallations(ctx context.Context, c client.Client, packageID string) ([]listedInstall, error) {
	endpoint := installationsEndpoint + "?packageId=" + url.QueryEscape(packageID)
	body, resp, err := uninstallGET(ctx, c, endpoint, opListTenantInstallations, "list installations", cmdUninstall)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, apiErrorf(opListTenantInstallations, resp, body)
	}
	var rows []listedInstall
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("parsing installation list: %w", err)
	}
	return rows, nil
}

// startUninstall posts the preview. allowRetry follows one COMPLETE currentInstallationId.
func startUninstall(ctx context.Context, c client.Client, installationID string, allowRetry bool) (uninstallInstallation, bool, string, error) {
	endpoint := installationPath(installationID) + "/uninstall"
	body, resp, err := uninstallPOST(ctx, c, endpoint, opUninstall, "start the uninstall", cmdUninstall)
	if err != nil {
		return uninstallInstallation{}, false, "", err
	}
	if resp.StatusCode == http.StatusAccepted {
		var started uninstallInstallation
		if err := json.Unmarshal(body, &started); err != nil {
			return uninstallInstallation{}, false, "", fmt.Errorf("parsing uninstall response for installation %s. Run %s to continue waiting: %w", safeErrorText(installationID), cmdUninstall, err)
		}
		if strings.TrimSpace(started.InstallationID) == "" {
			started.InstallationID = installationID
		}
		started, err = sameInstallation(started, installationID)
		if err != nil {
			return uninstallInstallation{}, false, "", err
		}
		return started, false, "", nil
	}
	return uninstallPostError(ctx, c, installationID, allowRetry, resp, body)
}

func uninstallPostError(ctx context.Context, c client.Client, installationID string, allowRetry bool, resp *http.Response, body []byte) (uninstallInstallation, bool, string, error) {
	message, detailCode, _ := parseAPIError(body)
	switch {
	case apiCode(message, detailCode, errInstallationSuperseded) && allowRetry:
		return retrySupersededUninstall(ctx, c, message, resp, body)
	case apiCode(message, detailCode, errInstallInProgress):
		return adoptStartedUninstall(ctx, c, installationID, resp, body, message)
	case apiCode(message, detailCode, errWorkflowStartUnresolved):
		return unresolvedUninstallStart(ctx, c, installationID, resp, body)
	default:
		return uninstallInstallation{}, false, "", uninstallAPIErrorf(resp, body, installationID)
	}
}

func retrySupersededUninstall(ctx context.Context, c client.Client, message string, resp *http.Response, body []byte) (uninstallInstallation, bool, string, error) {
	currentID := installationFieldFromMessage(message, "currentInstallationId")
	if currentID == "" {
		return stopFollow(supersededStop(resp, body, fmt.Errorf("%s did not name currentInstallationId", errInstallationSuperseded)))
	}
	current, code, err := getUninstallInstallation(ctx, c, currentID)
	if err != nil {
		return uninstallInstallation{}, false, "", err
	}
	if code == http.StatusNotFound {
		return stopFollow(supersededStop(resp, body, installationNotFoundError(currentID)))
	}
	current, err = sameInstallation(current, currentID)
	if err != nil {
		return uninstallInstallation{}, false, "", err
	}
	if current.Status == statusUninstalled {
		pkg := strings.TrimSpace(current.PackageID)
		if pkg == "" {
			return stopFollow(supersededStop(resp, body, fmt.Errorf("installation %s is not installed", safeErrorText(currentID))))
		}
		return stopFollow(supersededStop(resp, body, packageNotInstalled(pkg)))
	}
	if current.Status != statusComplete {
		return stopFollow(supersededStop(resp, body, fmt.Errorf("current installation %s is %s", safeErrorText(currentID), safeErrorText(current.Status))))
	}
	return startUninstall(ctx, c, currentID, false)
}

func stopFollow(current uninstallInstallation, err error) (uninstallInstallation, bool, string, error) {
	return current, false, "", err
}

func supersededStop(resp *http.Response, body []byte, reason error) (uninstallInstallation, error) {
	return uninstallInstallation{}, fmt.Errorf("%s\n%w", reason.Error(), uninstallAPIErrorf(resp, body, ""))
}

// adoptStartedUninstall continues only when this POST's installation already has an uninstall in flight.
// A 409 that names a different installation stays a stop, because that conflict is not this command's start.
func adoptStartedUninstall(ctx context.Context, c client.Client, installationID string, resp *http.Response, body []byte, message string) (uninstallInstallation, bool, string, error) {
	named := installationFieldFromMessage(message, "installationId")
	if named != "" && named != installationID {
		return uninstallInstallation{}, false, "", uninstallAPIErrorf(resp, body, installationID)
	}
	return continueInFlightUninstall(ctx, c, installationID, resp, body)
}

func unresolvedUninstallStart(ctx context.Context, c client.Client, installationID string, resp *http.Response, body []byte) (uninstallInstallation, bool, string, error) {
	return continueInFlightUninstall(ctx, c, installationID, resp, body)
}

func continueInFlightUninstall(ctx context.Context, c client.Client, installationID string, resp *http.Response, body []byte) (uninstallInstallation, bool, string, error) {
	current, code, err := getUninstallInstallation(ctx, c, installationID)
	if err != nil {
		return uninstallInstallation{}, false, "", err
	}
	if code == http.StatusNotFound || !uninstallInFlight(current.UninstallStatus) {
		return uninstallInstallation{}, false, "", uninstallAPIErrorf(resp, body, installationID)
	}
	current, err = sameInstallation(current, installationID)
	if err != nil {
		return uninstallInstallation{}, false, "", err
	}
	_, _, trackingID := parseAPIError(body)
	if trackingID == "" && resp != nil {
		trackingID = trackingIDFromHeaders(resp.Header)
	}
	return current, true, trackingID, nil
}

func uninstallInFlight(status string) bool {
	switch strings.TrimSpace(status) {
	case uninstallStatusPreview, uninstallStatusReady, uninstallStatusRemoving:
		return true
	default:
		return false
	}
}

func sameInstallation(current uninstallInstallation, installationID string) (uninstallInstallation, error) {
	got := strings.TrimSpace(current.InstallationID)
	want := strings.TrimSpace(installationID)
	if got != "" && got != want {
		return uninstallInstallation{}, fmt.Errorf("installation %s response named installation %s", safeErrorText(want), safeErrorText(got))
	}
	current.InstallationID = want
	return current, nil
}

func pollUninstall(
	pollCtx, parent context.Context,
	c client.Client,
	installationID string,
	in io.Reader,
	out io.Writer,
	timeout time.Duration,
	autoConfirm bool,
	wait func(context.Context, time.Duration) error,
) (uninstallInstallation, bool, error) {
	var last uninstallInstallation
	var lastStatus string
	decided := false
	declined := false
	for {
		if err := pollCtx.Err(); err != nil {
			return last, declined, uninstallWaitEnd(parent, pollCtx, timeout, installationID, lastStatus, err)
		}
		current, code, err := getUninstallInstallation(pollCtx, c, installationID)
		if err != nil {
			if pollCtx.Err() != nil {
				return last, declined, uninstallWaitEnd(parent, pollCtx, timeout, installationID, lastStatus, err)
			}
			return last, declined, err
		}
		if code == http.StatusNotFound {
			// A new uninstall can be invisible to the first status read. Keep waiting, as install does.
			if strings.TrimSpace(last.Status) != "" || strings.TrimSpace(last.UninstallStatus) != "" {
				return last, declined, installationNotFoundError(installationID)
			}
			if err := wait(pollCtx, defaultPollInterval); err != nil {
				return last, declined, uninstallWaitEnd(parent, pollCtx, timeout, installationID, lastStatus, err)
			}
			continue
		}
		current, err = sameInstallation(current, installationID)
		if err != nil {
			return last, declined, err
		}
		last = current
		lastStatus = printUninstallStatus(out, lastStatus, current.UninstallStatus)
		if current.UninstallStatus == uninstallStatusReady && !decided {
			choiceDeclined, err := decideUninstallPreview(parent, c, installationID, in, out, autoConfirm)
			if err != nil {
				if errors.Is(err, errUninstallPreviewNotReady) {
					if err := wait(pollCtx, defaultPollInterval); err != nil {
						return last, declined, uninstallWaitEnd(parent, pollCtx, timeout, installationID, lastStatus, err)
					}
					continue
				}
				return last, declined, err
			}
			decided = true
			declined = choiceDeclined
			continue
		}
		switch current.UninstallStatus {
		case uninstallStatusEnded:
			return current, declined, nil
		case uninstallStatusRemoved:
			if current.Status == statusUninstalled {
				return current, declined, nil
			}
		}
		if err := wait(pollCtx, defaultPollInterval); err != nil {
			return last, declined, uninstallWaitEnd(parent, pollCtx, timeout, installationID, lastStatus, err)
		}
	}
}

func printUninstallStarted(out io.Writer, started uninstallInstallation, current listedInstall) {
	_, _ = fmt.Fprintf(out, "Uninstall started: %s\n", uninstallAttemptLine(started, current))
}

func printUninstallFollowing(out io.Writer, started uninstallInstallation, current listedInstall, trackingID string) {
	_, _ = fmt.Fprintf(out, "Following uninstall already in progress %s\n", uninstallAttemptLine(started, current))
	if strings.TrimSpace(trackingID) != "" {
		_, _ = fmt.Fprintf(out, "Tracking ID: %s\n", safeErrorText(trackingID))
	}
}

func uninstallAttemptLine(started uninstallInstallation, current listedInstall) string {
	status := firstNonEmpty(started.UninstallStatus, started.Status)
	return fmt.Sprintf("%s (package %s, version %s, status %s)",
		safeErrorText(started.InstallationID),
		safeErrorText(firstNonEmpty(started.PackageID, current.PackageID)),
		safeErrorText(firstNonEmpty(started.Version, current.Version)),
		safeErrorText(status))
}

func printUninstallStatus(out io.Writer, previous, current string) string {
	current = strings.TrimSpace(current)
	if current == "" || current == previous {
		return previous
	}
	_, _ = fmt.Fprintf(out, "Status: %s\n", safeErrorText(current))
	return current
}

func decideUninstallPreview(ctx context.Context, c client.Client, installationID string, in io.Reader, out io.Writer, autoConfirm bool) (bool, error) {
	report, err := getUninstallPreview(ctx, c, installationID)
	expired := err != nil && strings.Contains(err.Error(), errUninstallReportExpired)
	if err != nil && !expired {
		return false, err
	}
	if expired {
		_, _ = fmt.Fprintln(out, err.Error())
	} else {
		printPreviewObjects(out, report.Objects)
	}
	if autoConfirm {
		if expired {
			return false, err
		}
		return false, postUninstallChoice(ctx, c, installationID, out, true)
	}
	confirmed, readErr := readLineConfirmation(in, out, "Preview is ready. Proceed with uninstall? [y/N]: ")
	if errors.Is(readErr, errPreviewDecisionUnavailable) {
		return false, fmt.Errorf("installation %s is waiting at %s. Re-run %s from an interactive terminal to confirm or cancel: %w", safeErrorText(installationID), uninstallStatusReady, cmdUninstall, errPreviewDecisionUnavailable)
	}
	if readErr != nil {
		return false, readErr
	}
	if expired && confirmed {
		return false, fmt.Errorf("the uninstall preview expired (%s). Answer n to decline it, then run %s again: %w", errUninstallReportExpired, cmdUninstall, err)
	}
	if err := postUninstallChoice(ctx, c, installationID, out, confirmed); err != nil {
		return false, err
	}
	return !confirmed, nil
}

// postUninstallChoice confirms or cancels only while the preview is still waiting.
func postUninstallChoice(ctx context.Context, c client.Client, installationID string, out io.Writer, confirmed bool) error {
	awaiting, err := uninstallAwaitingDecision(ctx, c, installationID, out)
	if err != nil || !awaiting {
		return err
	}
	path, op := installationCancelPath, opUninstallCancel
	action := "cancel the uninstall"
	if confirmed {
		path, op = installationConfirmPath, opUninstallConfirm
		action = "confirm the uninstall"
	}
	return postUninstallDecision(ctx, c, installationID, path, op, action, out)
}

// postUninstallDecision posts confirm or cancel. A preview another session already decided is not a failure.
func postUninstallDecision(ctx context.Context, c client.Client, installationID, path, op, action string, out io.Writer) error {
	_, err := postInstallationDecision(ctx, c, installationID, path, op, action)
	var decided *installationNotAwaitingDecisionError
	if !errors.As(err, &decided) {
		return err
	}
	awaiting, statusErr := uninstallAwaitingDecision(ctx, c, installationID, out)
	if statusErr != nil {
		return statusErr
	}
	if !awaiting {
		return nil
	}
	return err
}

// uninstallAwaitingDecision refreshes the installation before or after a decision request.
func uninstallAwaitingDecision(ctx context.Context, c client.Client, installationID string, out io.Writer) (bool, error) {
	current, code, err := getUninstallInstallation(ctx, c, installationID)
	if err != nil {
		return false, err
	}
	if code == http.StatusNotFound {
		return false, installationNotFoundError(installationID)
	}
	current, err = sameInstallation(current, installationID)
	if err != nil {
		return false, err
	}
	if current.UninstallStatus == uninstallStatusReady {
		return true, nil
	}
	_, _ = fmt.Fprintf(out, "Uninstall is no longer waiting for confirmation (status: %s). Another session may have handled it.\n", safeErrorText(current.UninstallStatus))
	return false, nil
}

func getUninstallPreview(ctx context.Context, c client.Client, installationID string) (uninstallReport, error) {
	endpoint := installationPath(installationID) + "/uninstall/preview"
	body, resp, err := uninstallGET(ctx, c, endpoint, opUninstallPreview, "read the uninstall preview", cmdUninstall)
	if err != nil {
		return uninstallReport{}, err
	}
	if resp.StatusCode == http.StatusNotFound && apiBodyHasCode(body, errUninstallReportNotReady) {
		return uninstallReport{}, errUninstallPreviewNotReady
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return uninstallReport{}, uninstallReportErrorf(opUninstallPreview, resp, body, installationID)
	}
	var report uninstallReport
	if err := json.Unmarshal(body, &report); err != nil {
		return uninstallReport{}, fmt.Errorf("parsing uninstall preview: %w", err)
	}
	return report, nil
}

func printPreviewObjects(out io.Writer, objects []uninstallObject) {
	printPackageObjects(out, objects, false)
}

func finishUninstall(ctx context.Context, c client.Client, installationID string, final uninstallInstallation, declined bool, out io.Writer) error {
	if final.UninstallStatus == uninstallStatusRemoved && final.Status == statusUninstalled {
		return printUninstallSuccess(ctx, c, installationID, final, out)
	}
	if final.PartlyRemoved {
		_, _ = fmt.Fprintln(out, "An earlier attempt may already have removed objects.")
	}
	if strings.TrimSpace(final.UninstallErrorCode) == "" {
		if declined {
			_, _ = fmt.Fprintf(out, "Uninstall cancelled. Package %s is still installed.\n", safeErrorText(final.PackageID))
			return nil
		}
		_, _ = fmt.Fprintf(out, "Uninstall ended. Package %s is still installed.\n", safeErrorText(final.PackageID))
		return fmt.Errorf("uninstall ended. Package %s is still installed", safeErrorText(final.PackageID))
	}
	_, _ = fmt.Fprintf(out, "Uninstall ended: %s\n", safeErrorText(final.UninstallErrorCode))
	if final.UninstallErrorCode == errUninstallIncomplete {
		if err := printIncompleteReport(ctx, c, installationID, final, out); err != nil {
			return err
		}
		return fmt.Errorf("uninstall ended: %s", safeErrorText(final.UninstallErrorCode))
	}
	_, _ = fmt.Fprintf(out, "Package %s is still installed.\n", safeErrorText(final.PackageID))
	return fmt.Errorf("uninstall ended: %s", safeErrorText(final.UninstallErrorCode))
}

func printUninstallSuccess(ctx context.Context, c client.Client, installationID string, final uninstallInstallation, out io.Writer) error {
	_, _ = fmt.Fprintf(out, "Uninstalled package %s (version %s, installation %s, status %s)\n",
		safeErrorText(final.PackageID), safeErrorText(final.Version), safeErrorText(installationID), safeErrorText(firstNonEmpty(final.UninstallStatus, final.Status)))
	if final.RemovedAt != nil {
		_, _ = fmt.Fprintf(out, "Removed at %s\n", final.RemovedAt.UTC().Format(time.RFC3339))
	}
	report, body, resp, err := getUninstallResult(ctx, c, installationID)
	if err != nil {
		_, _ = fmt.Fprintln(out, err.Error())
		return nil
	}
	if resp.StatusCode == http.StatusGone && apiBodyHasCode(body, errUninstallReportExpired) {
		printReportExpired(out, body, resp)
		return nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = fmt.Fprintln(out, apiErrorf(opUninstallResult, resp, body).Error())
		return nil
	}
	printResultObjects(out, report.Objects)
	return nil
}

func printIncompleteReport(ctx context.Context, c client.Client, installationID string, final uninstallInstallation, out io.Writer) error {
	report, body, resp, err := getUninstallResult(ctx, c, installationID)
	if err != nil {
		printPackageStillInstalled(out)
		return err
	}
	if resp.StatusCode == http.StatusGone && apiBodyHasCode(body, errUninstallReportExpired) {
		printReportExpired(out, body, resp)
		printPackageStillInstalled(out)
		return nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		printPackageStillInstalled(out)
		return apiErrorf(opUninstallResult, resp, body)
	}
	printResultObjects(out, report.Objects)
	printPackageStillInstalled(out)
	return nil
}

func printPackageStillInstalled(out io.Writer) {
	_, _ = fmt.Fprintln(out, "The package is still installed. Run uninstall again to remove what is left.")
}

func printResultObjects(out io.Writer, objects []uninstallObject) {
	printPackageObjects(out, objects, true)
}

// printPackageObjects writes preview or result objects in the same shape as an install preview.
func printPackageObjects(out io.Writer, objects []uninstallObject, result bool) {
	if len(objects) == 0 {
		return
	}
	_, _ = fmt.Fprintln(out, "  Package objects")
	for _, object := range objects {
		verb := object.Action
		if result {
			verb = object.Outcome
		}
		action := strings.ToUpper(strings.TrimSpace(safeErrorText(verb)))
		objectType := safeErrorText(object.ObjectType)
		ref := uninstallObjectRef(object)
		switch {
		case objectType != "" && action != "":
			_, _ = fmt.Fprintf(out, "    %s %s%s\n", action, objectType, ref)
		case objectType != "":
			_, _ = fmt.Fprintf(out, "    %s%s\n", objectType, ref)
		default:
			_, _ = fmt.Fprintf(out, "    Object%s\n", ref)
		}
		if result && strings.TrimSpace(object.Detail) != "" {
			_, _ = fmt.Fprintf(out, "      %s\n", safeErrorText(object.Detail))
		}
	}
}

func uninstallObjectRef(object uninstallObject) string {
	name := safeErrorText(object.ObjectName)
	if name != "" {
		return " (name=" + name + ")"
	}
	id := safeErrorText(object.ObjectID)
	if id != "" {
		return " (object=" + id + ")"
	}
	return ""
}

func printReportExpired(out io.Writer, body []byte, resp *http.Response) {
	_, _ = fmt.Fprintln(out, errUninstallReportExpired)
	_, _, trackingID := parseAPIError(body)
	if trackingID == "" && resp != nil {
		trackingID = trackingIDFromHeaders(resp.Header)
	}
	if trackingID != "" {
		_, _ = fmt.Fprintf(out, "Tracking ID: %s\n", safeErrorText(trackingID))
	}
}

func getUninstallResult(ctx context.Context, c client.Client, installationID string) (uninstallReport, []byte, *http.Response, error) {
	endpoint := installationPath(installationID) + "/uninstall/result"
	body, resp, err := uninstallGET(ctx, c, endpoint, opUninstallResult, "read the uninstall report", cmdUninstall)
	if err != nil {
		return uninstallReport{}, nil, nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return uninstallReport{}, body, resp, nil
	}
	var report uninstallReport
	if err := json.Unmarshal(body, &report); err != nil {
		return uninstallReport{}, body, resp, fmt.Errorf("parsing uninstall report: %w", err)
	}
	return report, body, resp, nil
}

func getUninstallInstallation(ctx context.Context, c client.Client, installationID string) (uninstallInstallation, int, error) {
	body, resp, err := uninstallGET(ctx, c, installationPath(installationID), opInstallStatus, "check uninstall status", cmdUninstall)
	if err != nil {
		return uninstallInstallation{}, 0, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if resp.StatusCode == http.StatusNotFound {
			return uninstallInstallation{}, resp.StatusCode, nil
		}
		return uninstallInstallation{}, resp.StatusCode, apiErrorf(opInstallStatus, resp, body)
	}
	var current uninstallInstallation
	if err := json.Unmarshal(body, &current); err != nil {
		return uninstallInstallation{}, resp.StatusCode, fmt.Errorf("parsing uninstall status: %w", err)
	}
	return current, resp.StatusCode, nil
}

func installationPath(installationID string) string {
	return installationsEndpoint + "/" + url.PathEscape(installationID)
}

func uninstallGET(ctx context.Context, c client.Client, endpoint, op, action, retryCommand string) ([]byte, *http.Response, error) {
	resp, err := c.Get(ctx, endpoint, marketplaceJSONHeaders())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, nil, unreachableErrorf(action, retryCommand, err)
	}
	defer resp.Body.Close()
	body, err := readMarketplaceResponse(ctx, resp.Body, op, action, retryCommand)
	if err != nil {
		return nil, nil, err
	}
	return body, resp, nil
}

func uninstallPOST(ctx context.Context, c client.Client, endpoint, op, action, retryCommand string) ([]byte, *http.Response, error) {
	resp, err := c.Post(ctx, endpoint, "application/json", strings.NewReader(""), marketplaceJSONHeaders())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, nil, unreachableErrorf(action, retryCommand, err)
	}
	defer resp.Body.Close()
	body, err := readMarketplaceResponse(ctx, resp.Body, op, action, retryCommand)
	if err != nil {
		return nil, nil, err
	}
	return body, resp, nil
}

func uninstallAPIErrorf(resp *http.Response, body []byte, installationID string) error {
	return formatAPIError(opUninstall, resp, body, func(statusCode int, message, detailCode string) string {
		return uninstallPostHint(statusCode, message, detailCode, installationID)
	})
}

func uninstallPostHint(statusCode int, message, detailCode, installationID string) string {
	switch {
	case statusCode == http.StatusNotFound:
		return "This installation is not in this tenant."
	case statusCode == http.StatusConflict && apiCode(message, detailCode, errInstallInProgress):
		id := firstNonEmpty(installationFieldFromMessage(message, "installationId"), installationID)
		status := installationFieldFromMessage(message, "uninstallStatus")
		return "Installation " + safeErrorText(id) + " is in progress (uninstall status " + safeErrorText(status) + "). Run " + cmdUninstall + " to continue waiting."
	case statusCode == http.StatusServiceUnavailable && apiCode(message, detailCode, errUninstallStartFailed):
		return "The uninstall did not start. Run " + cmdUninstall + " again."
	case statusCode == http.StatusServiceUnavailable && apiCode(message, detailCode, errWorkflowStartUnresolved):
		return "The uninstall start was not confirmed. Run " + cmdUninstall + " to continue waiting. A retry inside the 1-minute hold is " + errInstallInProgress + "."
	case statusCode == http.StatusConflict && apiCode(message, detailCode, errAlreadyUninstalled):
		return "This installation is already uninstalled."
	case statusCode == http.StatusConflict && apiCode(message, detailCode, errInstallationNotComplete):
		return "This installation never installed the package."
	default:
		return statusHint(opUninstall, statusCode)
	}
}

func uninstallReportErrorf(op string, resp *http.Response, body []byte, installationID string) error {
	return formatAPIError(op, resp, body, func(statusCode int, message, detailCode string) string {
		if statusCode == http.StatusGone {
			return "The report expired (" + errUninstallReportExpired + ") for installation " + safeErrorText(installationID) + ". Run " + cmdUninstall + " to continue waiting."
		}
		hint := statusHint(op, statusCode)
		code := strings.TrimSpace(detailCode)
		if strings.HasPrefix(code, "UNINSTALL_") && !strings.Contains(message, code) {
			if hint != "" {
				hint = code + ". " + hint
			} else {
				hint = code
			}
		}
		next := "Run " + cmdUninstall + " to continue waiting."
		if hint == "" {
			return next
		}
		return hint + " " + next
	})
}

func uninstallWaitEnd(parent, pollCtx context.Context, timeout time.Duration, installationID, lastStatus string, cause error) error {
	if errors.Is(pollCtx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
		message := fmt.Sprintf("CLI wait timed out after %s for installation %s (last uninstall status %q). The uninstall may still be running in the tenant. Run %s to continue waiting.",
			timeout, safeErrorText(installationID), safeErrorText(lastStatus), cmdUninstall)
		return contextMessageError(message, context.DeadlineExceeded)
	}
	if pollCtx.Err() != nil {
		cause = pollCtx.Err()
	} else if parent.Err() != nil {
		cause = parent.Err()
	}
	reason := "was interrupted"
	if errors.Is(cause, context.DeadlineExceeded) {
		reason = "reached its deadline"
	}
	message := fmt.Sprintf("CLI wait %s for installation %s (last uninstall status %q). The uninstall may still be running in the tenant. Run %s to continue waiting.",
		reason, safeErrorText(installationID), safeErrorText(lastStatus), cmdUninstall)
	return contextMessageError(message, cause)
}

func apiCode(message, detailCode, code string) bool {
	return strings.TrimSpace(detailCode) == code || strings.Contains(message, code)
}

func apiBodyHasCode(body []byte, code string) bool {
	message, detailCode, _ := parseAPIError(body)
	return apiCode(message, detailCode, code)
}
