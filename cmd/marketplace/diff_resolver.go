// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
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

// versionStatusPublished is the status string for a fully published version. A diff against a
// non-published "latest" is annotated with the actual status, so the baseline is not mistaken for
// the latest published version.
const versionStatusPublished = "PUBLISHED"

// localContentResolver reads a package's inventory by walking the on-disk assets/ tree (not
// manifest.lock.json), so it reflects current on-disk content — including unbuilt or unpushed
// edits — and lines up with a published side.
type localContentResolver struct {
	dir string
}

func (r localContentResolver) resolve(ctx context.Context) ([]contentEntry, string, error) {
	entries, err := inventoryLocalAssets(r.dir)
	if err != nil {
		if errors.Is(err, errNoInventoriedAssets) {
			return nil, "", fmt.Errorf("no marketplace assets found under %s/%s. Add objects with '%s' before comparing.", r.dir, assetsDirName, cmdAdd)
		}
		return nil, "", err
	}
	return entries, "", nil
}

// apiContentResolver reads a published version's inventory from the contents endpoint.
type apiContentResolver struct {
	client    client.Client
	packageID string
	version   string
}

func (r apiContentResolver) resolve(ctx context.Context) ([]contentEntry, string, error) {
	// "latest" (or an empty ref) is sent as no version parameter: the endpoint defaults to the
	// package's latest version and echoes the one it read.
	explicit := false
	explicitVersion := ""
	endpoint := publishEndpoint + "/" + r.packageID + "/contents"
	if ref := strings.TrimSpace(r.version); ref != "" && !strings.EqualFold(ref, latestRef) {
		explicit = true
		explicitVersion = ref
		endpoint += "?version=" + url.QueryEscape(ref)
	}

	// Only the contents call names a missing version. The status lookup passes an empty version
	// so a best-effort 404 stays quiet.
	body, err := r.get(ctx, endpoint, "look up the published package contents", explicitVersion)
	if err != nil {
		return nil, "", err
	}

	// contentEntry's JSON tags match the response payload, so the contents array decodes straight
	// into the shared model the diff engine consumes.
	var result struct {
		Version  string         `json:"version"`
		Contents []contentEntry `json:"contents"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, "", fmt.Errorf("parsing contents response: %w", err)
	}

	label := strings.TrimSpace(result.Version)
	if label == "" {
		label = strings.TrimSpace(r.version)
	}
	// The default "latest" resolves to the newest version of ANY status, so a defaulted diff can
	// land on a draft or in-review version whose contents differ from what is actually published.
	// When no version was named, flag the status so the baseline is not mistaken for the latest
	// published one. Best-effort: a lookup failure just omits the note.
	if !explicit {
		if status := r.versionStatus(ctx, label); status != "" && !strings.EqualFold(status, versionStatusPublished) {
			label = fmt.Sprintf("%s (%s)", label, status)
		}
	}
	return result.Contents, label, nil
}

// versionStatus reads the lifecycle status of one version, best-effort context for the label, so
// any error yields an empty status rather than failing the diff.
func (r apiContentResolver) versionStatus(ctx context.Context, version string) string {
	if version == "" {
		return ""
	}
	body, err := r.get(ctx, publishEndpoint+"/"+r.packageID+"?version="+url.QueryEscape(version), "", "")
	if err != nil {
		return ""
	}
	var pkg struct {
		VersionDetails struct {
			Status string `json:"status"`
		} `json:"versionDetails"`
	}
	if err := json.Unmarshal(body, &pkg); err != nil {
		return ""
	}
	return strings.TrimSpace(pkg.VersionDetails.Status)
}

// get issues an authenticated GET and returns the 2xx body. When action is non-empty a transport
// failure is reported as an unreachable error naming that action; otherwise the raw error is
// returned (used for best-effort lookups whose failure should stay quiet).
//
// explicitVersion is the trimmed version this contents request asked for. Empty means the caller
// did not name a version, so a 404 keeps the generic hint. The printed sentence uses safeErrorText
// because the version is untrusted CLI input.
func (r apiContentResolver) get(ctx context.Context, endpoint, action, explicitVersion string) ([]byte, error) {
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := r.client.Get(ctx, endpoint, headers)
	if err != nil {
		if action == "" {
			return nil, err
		}
		return nil, unreachableErrorf(action, cmdDiff, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading contents response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		version := safeErrorText(explicitVersion)
		if resp.StatusCode == http.StatusNotFound && version != "" {
			return nil, formatAPIError(opDiff, resp, body, func(statusCode int, _, _ string) string {
				if statusCode != http.StatusNotFound {
					return statusHint(opDiff, statusCode)
				}
				return "Version " + version + " was not found.\n" + notFoundHint(opDiff)
			})
		}
		return nil, apiErrorf(opDiff, resp, body)
	}
	return body, nil
}
