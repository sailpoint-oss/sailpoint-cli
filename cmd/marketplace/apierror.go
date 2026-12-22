// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// slptRequestIDHeader names the SailPoint header that includes the tracking id.
// The same value is written as trackingId in the error JSON body.
const slptRequestIDHeader = "SLPT-Request-ID"

const trackingIDHint = " (include this in a SailPoint support ticket)"

// The step that failed, passed to apiErrorf. A publisher never sees these words, they choose
// the sentence and the next step, since a 404 while pushing means something different from a
// 404 while installing.
const (
	opExport                  = "export"
	opGetPackage              = "get package"
	opInstall                 = "install"
	opUninstall               = "uninstall"
	opUninstallPreview        = "uninstall preview"
	opUninstallResult         = "uninstall result report"
	opUninstallConfirm        = "confirm uninstall"
	opUninstallCancel         = "cancel uninstall"
	opInstallConfirm          = "confirm install"
	opInstallCancel           = "cancel install"
	opInstallationDetail      = "installation detail"
	opInstallStatus           = "install status"
	opInstallQuestions        = "installation questions"
	opInstallAnswers          = "installation answers"
	opUpload                  = "upload"
	opPush                    = "push"
	opSubmit                  = "submit"
	opDiff                    = "diff"
	opListPackages            = "list packages"
	opListInstallations       = "list installations"
	opListTenantInstallations = "list tenant installations"
	opListAliases             = "list aliases"
	opCreateAlias             = "create alias"
	opDeleteAlias             = "delete alias"
)

// apiErrorf formats an unsuccessful API response for a publisher, naming what failed, the HTTP status, a
// tracking ID they can paste into a ticket, and a next step.
func apiErrorf(op string, resp *http.Response, body []byte) error {
	return formatAPIError(op, resp, body, func(statusCode int, _, _ string) string {
		return statusHint(op, statusCode)
	})
}

// formatAPIError formats the shared response fields and appends advice selected for the failed operation.
func formatAPIError(op string, resp *http.Response, body []byte, hintFor func(int, string, string) string) error {
	parsed := parseAPIErrorDetails(body)
	message := safeErrorText(parsed.message)
	detailCode := safeErrorText(parsed.detailCode)
	trackingID := parsed.trackingID
	if trackingID == "" && resp != nil {
		trackingID = trackingIDFromHeaders(resp.Header)
	}
	trackingID = safeErrorText(trackingID)

	status := "unknown status"
	statusCode := 0
	if resp != nil {
		status = resp.Status
		statusCode = resp.StatusCode
	}

	if statusCode == http.StatusForbidden {
		if rewritten, ok := productLicenseFailureText(parsed.missingLicenses, parsed.detailCode, message); ok {
			message = rewritten
		}
	}

	msg := fmt.Sprintf("%s: %s", describeAPIOp(op), status)
	// Some services return a body that repeats the status text. "404 Not Found: Not Found"
	// says the same empty thing twice.
	if message != "" && !strings.EqualFold(message, http.StatusText(statusCode)) {
		msg += ": " + message
	}
	if trackingID != "" {
		msg += "\nTracking ID: " + trackingID + trackingIDHint
	}
	hint := hintFor(statusCode, message, detailCode)
	if hint != "" {
		msg += "\n" + hint
	}
	return fmt.Errorf("%s", msg)
}

// cliMessageError keeps a context cause available to errors.Is without adding the context error text to the CLI message.
type cliMessageError struct {
	message string
	cause   error
}

// Error returns the message written for the CLI.
func (e cliMessageError) Error() string {
	return e.message
}

// Unwrap returns the context cause for errors.Is and errors.As.
func (e cliMessageError) Unwrap() error {
	return e.cause
}

// contextMessageError creates a CLI error that retains its context cancellation or deadline cause.
func contextMessageError(message string, cause error) error {
	switch {
	case errors.Is(cause, context.Canceled):
		cause = context.Canceled
	case errors.Is(cause, context.DeadlineExceeded):
		cause = context.DeadlineExceeded
	}
	return cliMessageError{message: message, cause: cause}
}

// describeAPIOp names the failed step the way a publisher talks about the command they ran.
// Nothing here names submit, because that command is hidden and deprecated in favor of publish.
func describeAPIOp(op string) string {
	switch op {
	case opExport:
		return "Adding objects to the package failed"
	case opGetPackage:
		return "Looking up the package failed"
	case opInstall:
		return "Starting the install failed"
	case opUninstall:
		return "Starting the uninstall failed"
	case opUninstallPreview:
		return "Reading the uninstall preview failed"
	case opUninstallResult:
		return "Reading the uninstall report failed"
	case opUninstallConfirm:
		return "Confirming the uninstall failed"
	case opUninstallCancel:
		return "Cancelling the uninstall failed"
	case opInstallConfirm:
		return "Confirming the install failed"
	case opInstallCancel:
		return "Cancelling the install failed"
	case opInstallationDetail:
		return "Getting installation detail failed"
	case opInstallStatus:
		return "Checking the install status failed"
	case opInstallQuestions:
		return "Getting installation questions failed"
	case opInstallAnswers:
		return "Saving installation answers failed"
	case opUpload:
		return "Uploading the package file failed"
	case opPush:
		return "Push failed"
	case opSubmit:
		return "Publish failed"
	case opDiff:
		return "Comparing package versions failed"
	case opListPackages:
		return "Listing marketplace packages failed"
	case opListInstallations, opListTenantInstallations:
		return "Listing installations failed"
	case opListAliases:
		return "Listing the package aliases failed"
	case opCreateAlias:
		return "Creating the package alias failed"
	case opDeleteAlias:
		return "Deleting the package alias failed"
	default:
		return strings.TrimSpace(op) + " failed"
	}
}

// unreachableErrorf formats a transport failure after retries, without printing the URL.
func unreachableErrorf(action, retryCommand string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		msg := fmt.Sprintf("Could not %s because the command stopped.", action)
		if retryCommand != "" {
			msg += " Run " + retryCommand + " again."
		}
		return contextMessageError(msg, err)
	}
	var timeoutErr *client.ResponseTimeoutError
	if errors.As(err, &timeoutErr) {
		return contextMessageError(responseTimeoutMessage(action, retryCommand, timeoutErr), err)
	}
	msg := fmt.Sprintf("Could not reach SailPoint to %s. The CLI retried and still could not connect.\nCause: %s", action, transportCause(err))
	if retryCommand != "" {
		msg += "\nCheck your network connection and the environment set with '" + cmdEnv + "', then run " + retryCommand + " again."
	}
	return fmt.Errorf("%s", msg)
}

// responseTimeoutMessage explains a request that SailPoint accepted but did not answer in time.
// It is not retried, and a write may still finish, so the user is told to check first.
func responseTimeoutMessage(action, retryCommand string, err *client.ResponseTimeoutError) string {
	msg := fmt.Sprintf("Could not %s: SailPoint did not respond within %s.", action, err.WaitText())
	switch {
	case err.MayHaveApplied() && retryCommand != "":
		msg += " The request may still finish, so check the result before you run " + retryCommand + " again."
	case err.MayHaveApplied():
		msg += " The request may still finish, so check the result before you try again."
	case retryCommand != "":
		msg += " Run " + retryCommand + " again."
	}
	return msg + "\nTo wait longer, set " + client.ResponseTimeoutEnvVar + ", for example " + client.ResponseTimeoutEnvVar + "=5m."
}

// transportCause removes request URLs from transport errors.
func transportCause(err error) string {
	if err == nil {
		return "unknown error"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Err != nil {
		err = opErr.Err
	}
	return err.Error()
}

// apiErrorDetails is what an unsuccessful response tells the CLI to print.
type apiErrorDetails struct {
	message         string
	detailCode      string
	trackingID      string
	missingLicenses []string
}

// parseAPIError reads a message, detail code, and tracking id from an API error body. The response stores the tracking id in
// trackingId. Some payloads use requestId or request_id instead. The CLI always prints the
// value as a tracking ID.
func parseAPIError(body []byte) (message, detailCode, trackingID string) {
	parsed := parseAPIErrorDetails(body)
	return parsed.message, parsed.detailCode, parsed.trackingID
}

// parseAPIErrorDetails reads the fields parseAPIError returns, plus missingLicenses.
func parseAPIErrorDetails(body []byte) apiErrorDetails {
	var env struct {
		DetailCode      string          `json:"detailCode"`
		ErrorCode       string          `json:"errorCode"`
		TrackingID      string          `json:"trackingId"`
		RequestID       string          `json:"requestId"`
		RequestID2      string          `json:"request_id"`
		Messages        json.RawMessage `json:"messages"`
		Message         string          `json:"message"`
		ErrorMessage    string          `json:"errorMessage"`
		MissingLicenses json.RawMessage `json:"missingLicenses"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return apiErrorDetails{message: nonJSONBodyPlaceholder(body)}
	}

	parsed := apiErrorDetails{
		trackingID:      firstNonEmpty(env.TrackingID, env.RequestID, env.RequestID2),
		detailCode:      firstNonEmpty(env.DetailCode, env.ErrorCode),
		missingLicenses: parseMissingLicenses(env.MissingLicenses),
	}
	parsed.message = messageFromAPIBody(env.Messages, env.Message, env.ErrorMessage, body)
	return parsed
}

// messageFromAPIBody picks the first human-readable sentence the body carries.
func messageFromAPIBody(messages json.RawMessage, message, errorMessage string, body []byte) string {
	if len(messages) > 0 {
		var strs []string
		if json.Unmarshal(messages, &strs) == nil && len(strs) > 0 && strings.TrimSpace(strs[0]) != "" {
			return strs[0]
		}
		var objs []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(messages, &objs) == nil && len(objs) > 0 && objs[0].Text != "" {
			return objs[0].Text
		}
	}
	if text := firstNonEmpty(message, errorMessage); text != "" {
		return text
	}
	// The body parsed as JSON but included none of the fields we know how to read. Printing it
	// verbatim would print whatever the response included, including any signed URL.
	return nonJSONBodyPlaceholder(body)
}

// parseMissingLicenses reads missingLicenses as a list of ids. A single string is accepted
// so one license is not dropped because it was not wrapped in an array.
func parseMissingLicenses(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	return nil
}

// productLicenseFailureText reports a 403 whose body names missing product licenses.
// The wording matches the UI plugins errors: a product license "is not provisioned".
// An ordinary 403 has neither license ids nor a license error code, and stays an
// authorization failure. When the code says a license is missing but the id list is
// empty, a real API sentence is kept so the publisher still sees what the service said.
func productLicenseFailureText(missing []string, code, apiMessage string) (string, bool) {
	var licenses []string
	for _, license := range missing {
		license = safeErrorText(license)
		if license == "" {
			continue
		}
		licenses = append(licenses, license)
	}
	if len(licenses) > 0 {
		return productLicensesNotProvisioned(licenses), true
	}
	if isLicenseErrorCode(code) && (apiMessage == "" || apiMessage == nonJSONBodyPlaceholder(nil)) {
		return "A required product license is not provisioned for this tenant.", true
	}
	return "", false
}

// isLicenseErrorCode reports error codes such as EXPORT_LICENSE_MISSING. A rights
// refusal uses the HTTP status text and does not contain LICENSE.
func isLicenseErrorCode(code string) bool {
	return strings.Contains(strings.ToUpper(strings.TrimSpace(code)), "LICENSE")
}

// productLicensesNotProvisioned lists every license the API returned, in that order.
func productLicensesNotProvisioned(licenses []string) string {
	joined := strings.Join(licenses, ", ")
	if len(licenses) == 1 {
		return fmt.Sprintf("The %s product license is not provisioned for this tenant.", joined)
	}
	return fmt.Sprintf("The %s product licenses are not provisioned for this tenant.", joined)
}

// trackingIDFromHeaders reads the tracking id from headers when the body did not include one.
func trackingIDFromHeaders(h http.Header) string {
	if h == nil {
		return ""
	}
	return firstNonEmpty(h.Get(slptRequestIDHeader), h.Get("X-Request-Id"))
}

// firstNonEmpty returns the first value that contains a character other than whitespace.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// nonJSONBodyPlaceholder returns safe text for an unrecognized error response.
func nonJSONBodyPlaceholder(body []byte) string {
	return "SailPoint returned an error with no details."
}

// statusHint returns a short next step for common failure statuses. The advice depends on the
// step that failed as well as the status, since telling someone to edit metadata and push
// makes no sense when the command they ran was install.
func statusHint(op string, code int) string {
	switch code {
	case http.StatusUnauthorized:
		return "Authentication failed. Check your SailPoint environment and credentials and authenticate again."
	case http.StatusNotFound:
		return notFoundHint(op)
	case http.StatusForbidden:
		return forbiddenHint(op)
	case http.StatusConflict:
		return conflictHint(op)
	case http.StatusInternalServerError:
		return "SailPoint could not handle this request. Wait a moment and try again."
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "The CLI retried this request and SailPoint is still unavailable. Wait a moment and try again."
	case http.StatusGatewayTimeout:
		// POST and PATCH are not retried on 504, and the request may have finished anyway.
		return "SailPoint did not answer in time, but the request may still have finished. If this command creates or changes something, check the result before you run it again."
	case http.StatusTooManyRequests:
		return "SailPoint is limiting the rate of requests for this tenant. Wait a minute and try again."
	default:
		return ""
	}
}

// notFoundHint returns advice specific to the command step that found no resource.
func notFoundHint(op string) string {
	switch op {
	case opPush, opSubmit:
		return "Not found. If " + metadataJsonName + " lists a packageId, that package does not exist in this tenant, " +
			"so remove the packageId value and run '" + cmdPush + "' again. If there is no packageId, the marketplace is not available " +
			"on this tenant, so contact SailPoint support with the tracking ID above."
	case opGetPackage, opInstall:
		return "Not found. Check the --" + flagPackageID + " value. A package has to be published and visible to this tenant before it can be installed."
	case opDiff:
		return "Not found. Check the --" + flagPackageID + " value and the version references. Both versions must be published and visible to this tenant, or run '" + cmdDiff + " --local' to compare local package directories."
	case opExport:
		return "Not found. The marketplace is not available on this tenant. Contact SailPoint support with the tracking ID above."
	case opListAliases, opCreateAlias, opDeleteAlias:
		return "Not found. Check the --" + flagPackageID + " value. Aliases are only available to the tenant that publishes the package."
	case opUninstall:
		return "This installation is not in this tenant."
	case opUninstallPreview, opUninstallResult:
		return "The uninstall report was not found for this installation."
	default:
		return ""
	}
}

// forbiddenHint returns advice when the caller lacks the right for this step.
func forbiddenHint(op string) string {
	switch op {
	case opInstallCancel:
		return "Your token is missing the right to cancel a marketplace installation."
	case opListInstallations:
		return "Your token is missing the right to list installation counts for packages this tenant published."
	case opListTenantInstallations:
		return "Your token is missing the right to list installations in this tenant."
	case opUninstallConfirm:
		return "Your token is missing the right to confirm a marketplace uninstall."
	case opUninstallCancel:
		return "Your token is missing the right to cancel a marketplace uninstall."
	default:
		return ""
	}
}

// conflictHint returns advice specific to the command step that found a conflict.
func conflictHint(op string) string {
	switch op {
	case opInstallConfirm, opInstallCancel, opUninstallConfirm, opUninstallCancel:
		return "This installation is not waiting for a confirmation. Run " + cmdStatus +
			" --" + flagInstallationID + " <installation-id> to check the current status."
	case opPush, opSubmit:
		return "Conflict. This package version is already in review, or it has no new changes to publish. " +
			"Bump the version in " + metadataJsonName + " and run '" + cmdPush + "' again to start a new version."
	default:
		return ""
	}
}
