// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

// infoHelp contains the long help and examples for the info command.
//
//go:embed info.md
var infoHelp string

// packageInfoResponse is the catalogue record returned by GET /marketplace/v1/packages/{id}.
type packageInfoResponse struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description,omitempty"`
	LatestVersion  string          `json:"latestVersion"`
	VersionDetails *versionDetails `json:"versionDetails"`
	Hidden         bool            `json:"hidden,omitempty"`
	PublisherRef   *publisherRef   `json:"publisherRef,omitempty"`
}

// packageContentsResponse is the inventory returned by GET /marketplace/v1/packages/{id}/contents.
type packageContentsResponse struct {
	PackageID string         `json:"packageId"`
	Version   string         `json:"version"`
	Contents  []contentEntry `json:"contents"`
}

// packageInfoOutput is the machine readable info command response.
type packageInfoOutput struct {
	Package  packageInfoResponse      `json:"package"`
	Contents *packageContentsResponse `json:"contents,omitempty"`
}

// newInfoCommand builds the command that looks up a published package.
func newInfoCommand() *cobra.Command {
	help := util.ParseHelp(infoHelp)
	var packageID, version string
	var includeContents, jsonOutput bool

	cmd := &cobra.Command{
		Use:     nameInfo,
		Short:   "Look up a published marketplace package",
		Long:    help.Long,
		Example: help.Example,
		Aliases: []string{nameGet},
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			packageID, err := resolvePackageIDFlag(packageID)
			if err != nil {
				return err
			}
			version = strings.TrimSpace(version)

			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)
			return runPackageInfo(cmd.Context(), spClient, packageID, version, includeContents, jsonOutput, cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Published package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().StringVar(&version, flagVersion, "", "Package version to inspect (defaults to the package latest version)")
	cmd.Flags().BoolVar(&includeContents, flagContents, false, "Include the asset inventory for the selected version")
	cmd.Flags().BoolVar(&jsonOutput, flagJSON, false, "Write machine readable JSON")
	return cmd
}

// resolvePackageIDFlag returns the flag value or packageId from the local workspace.
func resolvePackageIDFlag(flagValue string) (string, error) {
	id := strings.TrimSpace(flagValue)
	if id != "" {
		return id, nil
	}
	if !fileExists(filepath.Join(".", metadataJsonName)) {
		return "", fmt.Errorf("--%s is required outside a marketplace package directory", flagPackageID)
	}
	meta, err := loadMetadata(".")
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(meta.PackageID)
	if id == "" {
		return "", fmt.Errorf("%s has no packageId. Run '%s' before looking up the local package", metadataJsonName, cmdPush)
	}
	return id, nil
}

// runPackageInfo fetches package metadata and optional contents, then renders the result.
func runPackageInfo(ctx context.Context, c client.Client, packageID, version string, includeContents, jsonOutput bool, out io.Writer) error {
	pkg, err := fetchPackageInfo(ctx, c, packageID, version)
	if err != nil {
		return err
	}

	var contents *packageContentsResponse
	if includeContents {
		contentsVersion := version
		if contentsVersion == "" {
			contentsVersion = strings.TrimSpace(pkg.LatestVersion)
			if pkg.VersionDetails != nil && strings.TrimSpace(pkg.VersionDetails.Version) != "" {
				contentsVersion = strings.TrimSpace(pkg.VersionDetails.Version)
			}
		}
		contents, err = fetchPackageContents(ctx, c, packageID, contentsVersion)
		if err != nil {
			return err
		}
	}

	if jsonOutput {
		return writePackageInfoJSON(out, pkg, contents)
	}
	return writePackageInfoText(out, pkg, contents)
}

// fetchPackageInfo reads one package record from the catalogue.
func fetchPackageInfo(ctx context.Context, c client.Client, packageID, version string) (packageInfoResponse, error) {
	endpoint := publishEndpoint + "/" + url.PathEscape(packageID)
	if ref := strings.TrimSpace(version); ref != "" {
		endpoint += "?version=" + url.QueryEscape(ref)
	}

	body, err := marketplaceGET(ctx, c, endpoint, "look up the package", cmdInfo)
	if err != nil {
		return packageInfoResponse{}, err
	}

	var pkg packageInfoResponse
	if err := json.Unmarshal(body, &pkg); err != nil {
		return packageInfoResponse{}, fmt.Errorf("parsing package lookup response: %w", err)
	}
	return pkg, nil
}

// fetchPackageContents reads the asset inventory for one package version.
func fetchPackageContents(ctx context.Context, c client.Client, packageID, version string) (*packageContentsResponse, error) {
	endpoint := publishEndpoint + "/" + url.PathEscape(packageID) + "/contents"
	if ref := strings.TrimSpace(version); ref != "" {
		endpoint += "?version=" + url.QueryEscape(ref)
	}

	body, err := marketplaceGET(ctx, c, endpoint, "look up the package contents", cmdInfo)
	if err != nil {
		return nil, err
	}

	var result packageContentsResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parsing contents response: %w", err)
	}
	return &result, nil
}

// marketplaceGET issues an authenticated GET to the marketplace API and returns a 2xx body.
func marketplaceGET(ctx context.Context, c client.Client, endpoint, action, retryCommand string) ([]byte, error) {
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, unreachableErrorf(action, retryCommand, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, action, action, retryCommand)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, apiErrorf(opGetPackage, resp, body)
	}
	return body, nil
}

// writePackageInfoJSON writes the selected package fields as indented JSON.
func writePackageInfoJSON(out io.Writer, pkg packageInfoResponse, contents *packageContentsResponse) error {
	payload := packageInfoOutput{Package: pkg, Contents: contents}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

// writePackageInfoText writes a short human readable package summary.
func writePackageInfoText(out io.Writer, pkg packageInfoResponse, contents *packageContentsResponse) error {
	id := safeErrorText(strings.TrimSpace(pkg.ID))
	name := safeErrorText(strings.TrimSpace(pkg.Name))
	if name == "" {
		name = id
	}
	_, _ = fmt.Fprintf(out, "Package %s (%s)\n", id, name)

	if desc := strings.TrimSpace(pkg.Description); desc != "" {
		_, _ = fmt.Fprintf(out, "Description: %s\n", safeErrorText(desc))
	}
	if latest := strings.TrimSpace(pkg.LatestVersion); latest != "" {
		_, _ = fmt.Fprintf(out, "Latest version: %s\n", safeErrorText(latest))
	}
	if pkg.VersionDetails != nil {
		version := safeErrorText(strings.TrimSpace(pkg.VersionDetails.Version))
		status := safeErrorText(strings.TrimSpace(pkg.VersionDetails.Status))
		switch {
		case version != "" && status != "":
			_, _ = fmt.Fprintf(out, "Version: %s (%s)\n", version, status)
		case version != "":
			_, _ = fmt.Fprintf(out, "Version: %s\n", version)
		case status != "":
			_, _ = fmt.Fprintf(out, "Status: %s\n", status)
		}
	}
	if pkg.Hidden {
		_, _ = fmt.Fprintln(out, "Visibility: hidden")
	}

	if contents == nil {
		return nil
	}
	return writePackageContentsText(out, *contents)
}

// writePackageContentsText prints the contents inventory grouped by object type.
func writePackageContentsText(out io.Writer, contents packageContentsResponse) error {
	version := safeErrorText(strings.TrimSpace(contents.Version))
	if version != "" {
		_, _ = fmt.Fprintf(out, "\nContents for version %s:\n", version)
	} else {
		_, _ = fmt.Fprintln(out, "\nContents:")
	}
	if len(contents.Contents) == 0 {
		_, _ = fmt.Fprintln(out, "  (none)")
		return nil
	}

	groups := map[string][]contentEntry{}
	for _, entry := range contents.Contents {
		label := strings.TrimSpace(entry.ObjectType)
		if label == "" {
			label = "UNKNOWN"
		}
		groups[label] = append(groups[label], entry)
	}

	labels := make([]string, 0, len(groups))
	for label := range groups {
		labels = append(labels, label)
	}
	sort.Strings(labels)

	for _, label := range labels {
		entries := groups[label]
		sort.Slice(entries, func(i, j int) bool {
			return assetDisplayName(entries[i]) < assetDisplayName(entries[j])
		})
		_, _ = fmt.Fprintf(out, "  %s (%d)\n", label, len(entries))
		for _, entry := range entries {
			_, _ = fmt.Fprintf(out, "    %s\n", safeErrorText(assetDisplayName(entry)))
		}
	}
	return nil
}

// assetDisplayName picks the best label for one inventory entry.
func assetDisplayName(entry contentEntry) string {
	if name := strings.TrimSpace(entry.Name); name != "" {
		return name
	}
	if path := strings.TrimSpace(entry.AssetPath); path != "" {
		return path
	}
	return "(unknown asset)"
}
