// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// TestParseAPIError covers the trackingId field, requestId aliases, and bodies that are not JSON.
func TestParseAPIError(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantMessage string
		wantCode    string
		wantID      string
	}{
		{"string messages", `{"trackingId":"t1","messages":["boom"]}`, "boom", "", "t1"},
		{"object messages", `{"trackingId":"t2","messages":[{"text":"kaboom"}]}`, "kaboom", "", "t2"},
		{"requestId field", `{"requestId":"r1","message":"single"}`, "single", "", "r1"},
		{"request_id field", `{"request_id":"r2","message":"single"}`, "single", "", "r2"},
		{"message field", `{"message":"single","detailCode":"DOMAIN_CODE"}`, "single", "DOMAIN_CODE", ""},
		{"errorMessage field", `{"errorCode":"EXPORT_LICENSE_MISSING","errorMessage":"needs a license","trackingId":"t-lic"}`, "needs a license", "EXPORT_LICENSE_MISSING", "t-lic"},
		{"raw fallback", `not json`, "SailPoint returned an error with no details.", "", ""},
		{"empty body", ``, "SailPoint returned an error with no details.", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg, code, id := parseAPIError([]byte(tc.body))
			if msg != tc.wantMessage {
				t.Errorf("message: got %q want %q", msg, tc.wantMessage)
			}
			if code != tc.wantCode {
				t.Errorf("detail code: got %q want %q", code, tc.wantCode)
			}
			if id != tc.wantID {
				t.Errorf("tracking ID: got %q want %q", id, tc.wantID)
			}
		})
	}
}

// TestAPIErrorfIncludesStatusHintAndTrackingID prints Tracking ID so a publisher can paste it
// into a support ticket.
func TestAPIErrorfIncludesStatusHintAndTrackingID(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found"}
	err := apiErrorf(opSubmit, resp, []byte(`{"trackingId":"abc-123","messages":["nope"]}`))
	got := err.Error()
	for _, want := range []string{
		"Publish failed",
		"404 Not Found",
		"nope",
		"abc-123",
		metadataJsonName,
		cmdPush,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected error to contain %q, got %q", want, got)
		}
	}
	if strings.Contains(got, "request_id") {
		t.Errorf("expected the printed error to say Tracking ID, not request_id, got %q", got)
	}
	if strings.Contains(got, "packages API") || strings.Contains(got, "marketplace endpoint") {
		t.Errorf("expected no internal endpoint language, got %q", got)
	}
}

// TestAPIErrorfUsesRequestIDHeader covers a body that is not JSON, where the tracking id is
// only on the SLPT-Request-ID header. The printed label is still Tracking ID.
func TestAPIErrorfUsesRequestIDHeader(t *testing.T) {
	resp := jsonResponse(http.StatusInternalServerError, "<html>oops</html>")
	resp.Header.Set(slptRequestIDHeader, "hdr-99")

	err := apiErrorf(opPush, resp, []byte("<html>oops</html>"))
	got := err.Error()
	if !strings.Contains(got, "hdr-99") {
		t.Fatalf("expected header tracking id, got %q", got)
	}
	if strings.Contains(got, "bytes") || strings.Contains(got, "error body") {
		t.Fatalf("expected no byte count, got %q", got)
	}
}

// TestAPIErrorfRetryable5xxTellsUserCLIAlreadyRetried covers a 503 after retries are
// exhausted, which must not dump usage or look like the first failure.
func TestAPIErrorfRetryable5xxTellsUserCLIAlreadyRetried(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable"}
	err := apiErrorf(opPush, resp, []byte(`{"trackingId":"t-9","messages":["unavailable"]}`))
	got := err.Error()
	for _, want := range []string{
		"Push failed",
		"503 Service Unavailable",
		"unavailable",
		"Tracking ID: t-9",
		"The CLI retried this request and SailPoint is still unavailable",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected error to contain %q, got %q", want, got)
		}
	}
}

// TestAPIErrorfConflictHintAvoidsInternalStatusNames covers a 409 without saying DRAFT.
func TestAPIErrorfConflictHintAvoidsInternalStatusNames(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusConflict, Status: "409 Conflict"}
	err := apiErrorf(opPush, resp, []byte(`{"messages":["busy"]}`))
	got := err.Error()
	if strings.Contains(got, "DRAFT") {
		t.Fatalf("expected no DRAFT in the hint, got %q", got)
	}
	if !strings.Contains(got, metadataJsonName) || !strings.Contains(got, cmdPush) {
		t.Fatalf("expected metadata and push next steps, got %q", got)
	}
}

// TestStatusHintFitsTheFailedStep keeps push advice out of install and add failures. Telling
// someone to edit metadata.json and push is wrong when they ran install.
func TestStatusHintFitsTheFailedStep(t *testing.T) {
	tests := []struct {
		op       string
		code     int
		want     string
		unwanted string
	}{
		{op: opPush, code: http.StatusNotFound, want: "remove the packageId value", unwanted: ""},
		{op: opInstall, code: http.StatusNotFound, want: "Check the --package-id value", unwanted: cmdPush},
		{op: opGetPackage, code: http.StatusNotFound, want: "Check the --package-id value", unwanted: cmdPush},
		{op: opExport, code: http.StatusNotFound, want: "marketplace is not available on this tenant", unwanted: cmdPush},
		{op: opInstall, code: http.StatusConflict, want: "", unwanted: cmdPush},
		{op: opExport, code: http.StatusConflict, want: "", unwanted: cmdPush},
		{op: opUpload, code: http.StatusNotFound, want: "", unwanted: cmdPush},
	}
	for _, tc := range tests {
		t.Run(tc.op+"/"+http.StatusText(tc.code), func(t *testing.T) {
			got := statusHint(tc.op, tc.code)
			if tc.want == "" && got != "" {
				t.Fatalf("expected no hint for %s, got %q", tc.op, got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("expected %q in %q", tc.want, got)
			}
			if tc.unwanted != "" && strings.Contains(got, tc.unwanted) {
				t.Errorf("expected no mention of %q for a %s failure, got %q", tc.unwanted, tc.op, got)
			}
		})
	}
}

// TestAPIErrorfLicenseForbiddenNamesReturnedLicenses shows the product licenses a 403
// returned, in the same "is not provisioned" wording the UI plugins errors use.
func TestAPIErrorfLicenseForbiddenNamesReturnedLicenses(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden"}
	body := []byte(`{
		"errorCode":"EXPORT_LICENSE_MISSING",
		"errorMessage":"This tenant cannot export domain objects because it is missing required licenses: idn:app-development-platform. Nothing was exported.",
		"missingLicenses":["idn:app-development-platform"],
		"trackingId":"t-lic"
	}`)

	for _, op := range []string{opExport, opPush, opSubmit} {
		t.Run(op, func(t *testing.T) {
			got := apiErrorf(op, resp, body).Error()
			for _, want := range []string{
				describeAPIOp(op),
				"403 Forbidden",
				"The idn:app-development-platform product license is not provisioned for this tenant.",
				"Tracking ID: t-lic",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("expected error to contain %q, got %q", want, got)
				}
			}
			if strings.Contains(got, "no details") || strings.Contains(got, "missing required licenses") {
				t.Errorf("expected the CLI license sentence, got %q", got)
			}
		})
	}
}

// TestAPIErrorfLicenseForbiddenListsEveryReturnedLicense keeps the API's order when more than one license is missing.
func TestAPIErrorfLicenseForbiddenListsEveryReturnedLicense(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden"}
	body := []byte(`{"missingLicenses":["idn:app-development-platform","idn:workflow"]}`)

	got := apiErrorf(opPush, resp, body).Error()
	want := "The idn:app-development-platform, idn:workflow product licenses are not provisioned for this tenant."
	if !strings.Contains(got, want) {
		t.Fatalf("expected %q in %q", want, got)
	}
}

// TestAPIErrorfForbiddenWithoutLicensesStaysAuthorization covers a rights 403, which must not
// tell the publisher to obtain a product license.
func TestAPIErrorfForbiddenWithoutLicensesStaysAuthorization(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden"}
	body := []byte(`{"detailCode":"Forbidden","messages":[{"text":"missing right"}]}`)

	got := apiErrorf(opPush, resp, body).Error()
	if !strings.Contains(got, "missing right") {
		t.Fatalf("expected the API message, got %q", got)
	}
	if strings.Contains(got, "product license") {
		t.Fatalf("rights refusal was described as a product license, got %q", got)
	}
}

// TestAPIErrorfLicenseCodeWithoutIDsUsesAPIMessage keeps a license refusal readable when the
// body names the problem in errorMessage and omits missingLicenses.
func TestAPIErrorfLicenseCodeWithoutIDsUsesAPIMessage(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden"}
	body := []byte(`{"errorCode":"EXPORT_LICENSE_MISSING","errorMessage":"needs idn:app-development-platform"}`)

	got := apiErrorf(opExport, resp, body).Error()
	if !strings.Contains(got, "needs idn:app-development-platform") {
		t.Fatalf("expected the API sentence, got %q", got)
	}
}

// TestAPIErrorfOmitsTrackingIDWhenMissing leaves the Tracking ID line off when neither the
// body nor the headers included one.
func TestAPIErrorfOmitsTrackingIDWhenMissing(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}
	err := apiErrorf(opExport, resp, []byte(`{"messages":["bad input"]}`))
	got := err.Error()
	if strings.Contains(got, "Tracking ID") {
		t.Fatalf("expected no Tracking ID line when the API did not send one, got %q", got)
	}
	if !strings.Contains(got, "Adding objects to the package failed") {
		t.Fatalf("expected the add step to be named, got %q", got)
	}
}

// TestTransportCauseStripsURL covers a failed PUT whose url.Error must not print the
// presigned address.
func TestTransportCauseStripsURL(t *testing.T) {
	err := &url.Error{
		Op:  "Put",
		URL: "https://bucket.s3.amazonaws.com/obj?X-Amz-Signature=secret",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")},
	}
	got := transportCause(err)
	if strings.Contains(got, "http") || strings.Contains(got, "Signature") || strings.Contains(got, "Put") {
		t.Fatalf("expected no URL or method, got %q", got)
	}
	if got != "i/o timeout" {
		t.Fatalf("transportCause = %q, want i/o timeout", got)
	}
}

// TestAPIErrorfSanitizesServiceMessage verifies URLs, tokens, and controls cannot reach command output.
func TestAPIErrorfSanitizesServiceMessage(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}
	body := []byte("{\"message\":\"failed\\nStatus: fake https://signed.example/file?token=hidden\"}")

	got := apiErrorf(opPush, resp, body).Error()
	for _, omitted := range []string{"signed.example", "token=hidden", "\nStatus: fake"} {
		if strings.Contains(got, omitted) {
			t.Errorf("unsafe API text %q was printed in %q", omitted, got)
		}
	}
}

// TestInstallAPIErrorSanitizesServiceMessage verifies create errors remove URLs, tokens, and controls.
func TestInstallAPIErrorSanitizesServiceMessage(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}
	body := []byte("{\"message\":\"failed\\nStatus: fake https://signed.example/file?token=hidden\"}")
	force := false

	got := installAPIErrorf(resp, body, "pkg-1", "1.0.0", force).Error()
	for _, omitted := range []string{"signed.example", "token=hidden", "\nStatus: fake"} {
		if strings.Contains(got, omitted) {
			t.Errorf("unsafe install API text %q was printed in %q", omitted, got)
		}
	}
}

// TestAPIErrorfSanitizesTrackingID verifies a tracking id cannot add output lines or control characters.
func TestAPIErrorfSanitizesTrackingID(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}
	body := []byte("{\"trackingId\":\"track\\nInjected\\u001b[31m https://signed.example?token=hidden\",\"message\":\"failed\"}")

	got := apiErrorf(opPush, resp, body).Error()
	if strings.Contains(got, "\nInjected") || strings.Contains(got, "\x1b") || strings.Contains(got, "signed.example") || strings.Contains(got, "token=hidden") {
		t.Fatalf("tracking id added control output %q", got)
	}
	if !strings.Contains(got, "track") || !strings.Contains(got, "Injected") {
		t.Errorf("sanitized tracking id missing from %q", got)
	}
}

// TestUnreachableErrorQuotesOnlyCommandValues verifies retry advice remains copyable when an id contains a single quote.
func TestUnreachableErrorQuotesOnlyCommandValues(t *testing.T) {
	installationID := "inst'quoted"
	retryCommand := inspectStatusCommand(installationID)

	err := unreachableErrorf("check install status", retryCommand, context.Canceled)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation cause, got %v", err)
	}
	if !strings.Contains(err.Error(), "Run "+retryCommand+" again.") {
		t.Fatalf("retry command was not preserved in %q", err)
	}
	if strings.Contains(err.Error(), "Run '"+cmdStatus) {
		t.Fatalf("retry command had an extra outer quote in %q", err)
	}
	if strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatalf("raw context error was appended to %q", err)
	}

	networkErr := unreachableErrorf("check install status", retryCommand, errors.New("dial failed"))
	if !strings.Contains(networkErr.Error(), "then run "+retryCommand+" again.") {
		t.Fatalf("network retry command was not preserved in %q", networkErr)
	}
	if strings.Contains(networkErr.Error(), "run '"+cmdStatus) {
		t.Fatalf("network retry command had an extra outer quote in %q", networkErr)
	}
}

// TestInstallAPIErrorSanitizesTrackingID verifies a create response tracking id cannot add output lines or control characters.
func TestInstallAPIErrorSanitizesTrackingID(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request"}
	body := []byte("{\"requestId\":\"request\\r\\nInjected\\u0007\",\"message\":\"failed\"}")
	force := false

	got := installAPIErrorf(resp, body, "pkg-1", "1.0.0", force).Error()
	if strings.Contains(got, "\nInjected") || strings.Contains(got, "\r") || strings.Contains(got, "\a") {
		t.Fatalf("tracking id added control output %q", got)
	}
	if !strings.Contains(got, "request") || !strings.Contains(got, "Injected") {
		t.Errorf("sanitized request id missing from %q", got)
	}
}

// TestStatusHintForUnavailableStatuses covers the advice after the client gave up: 502 and 503
// were retried, a 504 may have finished on SailPoint and must be checked before a second run,
// and a 429 is rate limiting.
func TestStatusHintForUnavailableStatuses(t *testing.T) {
	tests := []struct {
		status  int
		want    string
		notWant string
	}{
		{http.StatusBadGateway, "The CLI retried this request", ""},
		{http.StatusServiceUnavailable, "The CLI retried this request", ""},
		{http.StatusGatewayTimeout, "check the result before you run it again", "The CLI retried"},
		{http.StatusTooManyRequests, "limiting the rate of requests", "The CLI retried"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			got := statusHint(opCreateAlias, tt.status)
			if !strings.Contains(got, tt.want) {
				t.Errorf("statusHint(%d) = %q, want it to contain %q", tt.status, got, tt.want)
			}
			if tt.notWant != "" && strings.Contains(got, tt.notWant) {
				t.Errorf("statusHint(%d) = %q, must not contain %q", tt.status, got, tt.notWant)
			}
		})
	}
}

// TestUnreachableErrorExplainsResponseTimeout covers a request SailPoint accepted but did not
// answer: the message names the wait and SAIL_HTTP_TIMEOUT instead of saying the CLI retried
// a connection, and for a write it says to check the result before running the command again.
func TestUnreachableErrorExplainsResponseTimeout(t *testing.T) {
	tests := []struct {
		method  string
		want    string
		notWant string
	}{
		{http.MethodPost, "check the result before you run sail marketplace alias list again", "Run sail"},
		{http.MethodGet, "Run sail marketplace alias list again.", "may still finish"},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			cause := &url.Error{Op: tt.method, URL: "https://tenant.example/x", Err: &client.ResponseTimeoutError{Method: tt.method, Wait: 2 * time.Minute}}
			err := unreachableErrorf("create the alias", "sail marketplace alias list", cause)
			got := err.Error()
			for _, want := range []string{"Could not create the alias: SailPoint did not respond within 2m0s.", tt.want, client.ResponseTimeoutEnvVar + "=5m"} {
				if !strings.Contains(got, want) {
					t.Errorf("message %q does not contain %q", got, want)
				}
			}
			for _, notWant := range []string{tt.notWant, "could not connect", "tenant.example"} {
				if strings.Contains(got, notWant) {
					t.Errorf("message %q must not contain %q", got, notWant)
				}
			}
			var timeoutErr *client.ResponseTimeoutError
			if !errors.As(err, &timeoutErr) {
				t.Error("the timeout error should stay in the chain")
			}
		})
	}
}
