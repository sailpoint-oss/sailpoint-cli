// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// debugStage records one step of push or publish. Silent unless --debug lowered the log level.
func debugStage(command, stage string, keyvals ...interface{}) {
	log.Helper()
	log.Debug(command, append([]interface{}{"stage", stage}, keyvals...)...)
}

// debugTryingS3Upload records that a presigned URL came back and the CLI is about to PUT the
// package. The host is the only part of the URL written here. The query string carries the signature.
func debugTryingS3Upload(command string, target *uploadURL) {
	log.Helper()
	host := ""
	if target != nil {
		if parsed, err := url.Parse(target.URL); err == nil {
			host = parsed.Host
		}
	}
	log.Debug("trying to upload the package to S3", "command", command, "host", host)
}

// debugUploadFailed records an upload error. The text is passed through safeErrorText so a
// signed URL that leaked into a transport error is not written to the debug log.
func debugUploadFailed(command string, err error, keyvals ...interface{}) {
	log.Helper()
	if err == nil {
		return
	}
	args := append([]interface{}{"command", command}, keyvals...)
	args = append(args, "error", safeErrorText(err.Error()))
	log.Debug("package upload failed", args...)
}

// s3ErrorFields reads the Code and Message elements of an S3 error body. Other elements are
// ignored because a signature mismatch includes the canonical request, which contains the signature.
func s3ErrorFields(body []byte) (code, message string) {
	if len(body) == 0 {
		return "", ""
	}
	if len(body) > 8<<10 {
		body = body[:8<<10]
	}
	var parsed struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return "", ""
	}
	return strings.TrimSpace(parsed.Code), strings.TrimSpace(parsed.Message)
}

// freshUploadURLAdvice tells a publisher how to recover from a failed upload. The upload URL
// expires, so retrying the upload by itself would fail again. Both push and publish upload the
// artifact, so the caller passes the command the publisher actually ran.
func freshUploadURLAdvice(retryCommand string) string {
	return "Run '" + retryCommand + "' again to get a fresh upload URL and retry."
}

// uploadPackageArtifact PUTs the built artifact to the presigned URL from the submit response.
func uploadPackageArtifact(ctx context.Context, packageDir string, meta Metadata, resp submitResponse, out io.Writer, retryCommand string) error {
	if resp.UploadURL == nil || strings.TrimSpace(resp.UploadURL.URL) == "" {
		debugStage(namePublish, "artifact is already in S3")
		return nil
	}

	artifactPath := filepath.Join(packageDir, artifactFileName)
	if !fileExists(artifactPath) {
		return fmt.Errorf("the built artifact %s is missing. Run '%s' first.", artifactPath, cmdBuild)
	}

	if err := uploadArtifact(ctx, artifactPath, resp.UploadURL, retryCommand); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "Uploaded artifact %s\n", filepath.Base(artifactPath))
	return nil
}

// newUploadHTTPClient builds the client that uploads the artifact. Tests replace it so they can
// trust a local test certificate. It refuses redirects, because following one would hand the
// artifact and its signature to a host the CLI never approved.
var newUploadHTTPClient = func() *http.Client {
	httpClient := client.RetryingHTTPClient()
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("the upload location redirected the CLI to another host")
	}
	return httpClient
}

// checkUploadTarget approves the upload location before the CLI sends the package to it. The
// service chooses this URL and method, so a wrong or hostile answer would otherwise send the
// artifact somewhere else. Errors never repeat the URL, because it carries a signature.
func checkUploadTarget(target *uploadURL) (string, error) {
	if target == nil || strings.TrimSpace(target.URL) == "" {
		return "", fmt.Errorf("SailPoint did not return an upload location for the package artifact")
	}

	method := strings.TrimSpace(target.Method)
	if method == "" {
		method = http.MethodPut
	}
	if method != http.MethodPut {
		return "", fmt.Errorf("SailPoint asked the CLI to upload the artifact with %s, and only PUT is allowed", method)
	}

	parsed, err := url.Parse(target.URL)
	if err != nil {
		return "", fmt.Errorf("SailPoint returned an upload location the CLI could not read as a URL")
	}
	if parsed.Scheme != "https" {
		return "", fmt.Errorf("the upload location is not https, so the CLI will not send the package artifact to it")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("the upload location has no host, so the CLI cannot upload the package artifact")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("the upload location carries embedded credentials, so the CLI will not use it")
	}

	return method, nil
}

// uploadArtifact PUTs the file at artifactPath to the presigned target.
func uploadArtifact(ctx context.Context, artifactPath string, target *uploadURL, retryCommand string) error {
	debugTryingS3Upload(retryCommand, target)
	method, err := checkUploadTarget(target)
	if err != nil {
		debugUploadFailed(retryCommand, err)
		return err
	}

	f, err := os.Open(artifactPath)
	if err != nil {
		err = fmt.Errorf("open artifact %s: %w", artifactPath, err)
		debugUploadFailed(retryCommand, err)
		return err
	}
	info, err := f.Stat()
	_ = f.Close()
	if err != nil {
		err = fmt.Errorf("stat artifact %s: %w", artifactPath, err)
		debugUploadFailed(retryCommand, err)
		return err
	}

	req, err := http.NewRequestWithContext(ctx, method, target.URL, nil)
	if err != nil {
		// The error from this call quotes the URL, and the URL carries a signature.
		err = fmt.Errorf("SailPoint returned an upload location the CLI could not use")
		debugUploadFailed(retryCommand, err)
		return err
	}
	req.ContentLength = info.Size()
	req.GetBody = func() (io.ReadCloser, error) {
		return os.Open(artifactPath)
	}
	req.Body, err = req.GetBody()
	if err != nil {
		err = fmt.Errorf("open artifact %s: %w", artifactPath, err)
		debugUploadFailed(retryCommand, err)
		return err
	}

	resp, err := newUploadHTTPClient().Do(req)
	var timeoutErr *client.ResponseTimeoutError
	if errors.As(err, &timeoutErr) {
		err = fmt.Errorf("Could not upload the package artifact: the upload location did not respond within %s.\nTo wait longer, set %s, for example %s=5m.\n%s",
			timeoutErr.WaitText(), client.ResponseTimeoutEnvVar, client.ResponseTimeoutEnvVar, freshUploadURLAdvice(retryCommand))
		debugUploadFailed(retryCommand, err)
		return err
	}
	if err != nil {
		err = fmt.Errorf("Could not upload the package artifact. The CLI retried and still could not reach the upload location.\nCause: %s\n%s",
			transportCause(err), freshUploadURLAdvice(retryCommand))
		debugUploadFailed(retryCommand, err)
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(resp.Body)
		err = fmt.Errorf("%w\n%s", apiErrorf(opUpload, resp, body), freshUploadURLAdvice(retryCommand))
		code, message := s3ErrorFields(body)
		details := []interface{}{"status", resp.StatusCode}
		if code != "" {
			details = append(details, "code", safeErrorText(code))
		}
		if message != "" {
			details = append(details, "message", safeErrorText(message))
		}
		debugUploadFailed(retryCommand, err, details...)
		return err
	}

	return nil
}
