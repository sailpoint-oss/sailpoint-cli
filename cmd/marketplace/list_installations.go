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
	"strconv"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/output"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed list_installations.md
var listInstallationsHelp string

const (
	publishedInstallationsEndpoint = installationsEndpoint + "/published"
	// publishedInstallationsPageLimit is the most package ids one response from the published
	// installations endpoint can carry. Asking for that many keeps the cursor walk short.
	publishedInstallationsPageLimit = 200
	// publishedInstallationsMaxPages stops a cursor that never ends from reading forever.
	publishedInstallationsMaxPages = 1000
)

// publishedInstallationsResponse is one page of GET /marketplace/v1/installations/published.
// NextCursor is empty on the last page.
type publishedInstallationsResponse struct {
	Packages   []publishedPackageInstalls `json:"packages"`
	Limit      int                        `json:"limit"`
	NextCursor string                     `json:"nextCursor,omitempty"`
}

// publishedPackageInstalls groups install counts under one package id.
type publishedPackageInstalls struct {
	PackageID string                  `json:"packageId"`
	Installs  []publishedInstallCount `json:"installs"`
}

// publishedInstallCount is one version and managed-state bucket. Status is present only when the
// request groups by status.
type publishedInstallCount struct {
	Version string `json:"version"`
	Managed bool   `json:"managed"`
	Status  string `json:"status,omitempty"`
	Count   int    `json:"count"`
}

type listInstallationsOptions struct {
	Package       string
	Status        string
	GroupByStatus bool
	JSON          bool
}

func newListInstallationsCommand() *cobra.Command {
	help := util.ParseHelp(listInstallationsHelp)
	var options listInstallationsOptions
	cmd := &cobra.Command{
		Use:     nameListInstallations,
		Short:   "List install counts for packages you published",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateListInstallationsOptions(&options); err != nil {
				return err
			}
			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}
			return runListInstallations(cmd.Context(), client.NewSpClient(cfg), options, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&options.Package, flagPackageID, "", "Limit the list to one package id")
	cmd.Flags().StringVar(&options.Status, flagStatus, "", "Installation status to count. Defaults to COMPLETE. Pass another status, such as FAILED, to count that status instead")
	cmd.Flags().BoolVar(&options.GroupByStatus, flagGroupByStatus, false, "Count each installation status separately. Omitting --status then includes every status, not only COMPLETE")
	cmd.Flags().BoolVar(&options.JSON, flagJSON, false, "Write machine-readable JSON")
	return cmd
}

// publishedInstallationStatuses is the installation status enum. The API rejects
// any other value.
var publishedInstallationStatuses = []string{
	"PENDING",
	"VALIDATING",
	"PREFLIGHTING",
	"AWAITING_ANSWERS",
	"PREVIEWING",
	"PREVIEW_READY",
	"PREVIEW_FAILED",
	"PENDING_APPROVAL",
	"INSTALLING",
	"SAVING",
	"COMPLETE",
	"FAILED",
	"CANCELLED",
	"DISCARDED",
}

func validateListInstallationsOptions(options *listInstallationsOptions) error {
	options.Package = strings.TrimSpace(options.Package)
	status := strings.ToUpper(strings.TrimSpace(options.Status))
	if status != "" && !knownInstallationStatus(status) {
		return fmt.Errorf("--%s must be one of %s", flagStatus, strings.Join(publishedInstallationStatuses, ", "))
	}
	options.Status = status
	return nil
}

func knownInstallationStatus(status string) bool {
	for _, known := range publishedInstallationStatuses {
		if status == known {
			return true
		}
	}
	return false
}

func runListInstallations(ctx context.Context, c client.Client, options listInstallationsOptions, stdout io.Writer) error {
	if err := validateListInstallationsOptions(&options); err != nil {
		return err
	}
	packages, header, err := fetchPublishedInstallations(ctx, c, options)
	if err != nil {
		return err
	}
	if options.JSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if packages == nil {
			packages = []publishedPackageInstalls{}
		}
		return encoder.Encode(packages)
	}

	headers := []string{"Package ID", "Version", "Managed", "Installed"}
	if options.GroupByStatus {
		headers = []string{"Package ID", "Version", "Managed", "Status", "Installed"}
	}
	rows := make([][]string, 0)
	for _, pkg := range packages {
		for _, install := range pkg.Installs {
			row := []string{pkg.PackageID, install.Version, strconv.FormatBool(install.Managed)}
			if options.GroupByStatus {
				row = append(row, install.Status)
			}
			row = append(row, strconv.Itoa(install.Count))
			rows = append(rows, row)
		}
	}
	// Leave the rows in the order the service returned them. Sorting by package id would
	// scramble the version buckets the service already grouped under each package.
	output.WriteTable(stdout, headers, rows, "")
	writePackageListCount(stdout, len(packages), header)
	return nil
}

// fetchPublishedInstallations follows nextCursor until the published installations endpoint
// has no further page. A packageId filter matches at most one package, and that endpoint
// rejects a cursor sent together with packageId, so that filter is a single request.
func fetchPublishedInstallations(ctx context.Context, c client.Client, options listInstallationsOptions) ([]publishedPackageInstalls, http.Header, error) {
	var (
		packages []publishedPackageInstalls
		header   http.Header
		cursor   string
		seen     = map[string]struct{}{}
	)
	for page := 1; ; page++ {
		if page > publishedInstallationsMaxPages {
			return nil, nil, fmt.Errorf("listing installations stopped after %d pages", publishedInstallationsMaxPages)
		}
		body, respHeader, err := getPublishedInstallationsPage(ctx, c, options, cursor)
		if err != nil {
			return nil, nil, err
		}
		if header == nil {
			header = respHeader
		}

		var pageBody publishedInstallationsResponse
		if err := json.Unmarshal(body, &pageBody); err != nil {
			return nil, nil, fmt.Errorf("parsing installation list response: %w", err)
		}
		packages = append(packages, pageBody.Packages...)

		next := strings.TrimSpace(pageBody.NextCursor)
		if next == "" || options.Package != "" {
			return packages, header, nil
		}
		if _, ok := seen[next]; ok {
			return nil, nil, fmt.Errorf("listing installations stopped because SailPoint repeated a results page")
		}
		seen[next] = struct{}{}
		cursor = next
	}
}

func getPublishedInstallationsPage(ctx context.Context, c client.Client, options listInstallationsOptions, cursor string) ([]byte, http.Header, error) {
	endpoint := publishedInstallationsEndpoint + "?" + publishedInstallationsQuery(options, cursor).Encode()
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		return nil, nil, unreachableErrorf("list installations", cmdListInstallations, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opListInstallations, "list installations", cmdListInstallations)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, nil, apiErrorf(opListInstallations, resp, body)
	}
	return body, resp.Header, nil
}

func publishedInstallationsQuery(options listInstallationsOptions, cursor string) url.Values {
	query := url.Values{
		"limit": []string{strconv.Itoa(publishedInstallationsPageLimit)},
		"count": []string{"true"},
	}
	if options.Package != "" {
		query.Set("packageId", options.Package)
	}
	if options.Status != "" {
		query.Set("status", options.Status)
	}
	if options.GroupByStatus {
		query.Set("groupByStatus", "true")
	}
	if cursor != "" && options.Package == "" {
		query.Set("cursor", cursor)
	}
	return query
}
