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

//go:embed list_packages.md
var listPackagesHelp string

const (
	defaultListLimit  = 50
	maxListLimit      = 250
	visibilityPublic  = "PUBLIC"
	visibilityPrivate = "PRIVATE"
)

// publisherRef is the catalog owner of a package (PLTTM-697). publisherType
// replaced type, and a non-blank publisherType wins. Name is the tenant display
// name and is absent when the catalog could not look it up, which it treats as a
// partial answer rather than an error.
type publisherRef struct {
	Type string `json:"publisherType,omitempty"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// UnmarshalJSON reads publisherType and falls back to type.
func (r *publisherRef) UnmarshalJSON(data []byte) error {
	var wire struct {
		PublisherType string `json:"publisherType"`
		Type          string `json:"type"`
		ID            string `json:"id"`
		Name          string `json:"name"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	r.Type = firstNonEmpty(wire.PublisherType, wire.Type)
	r.ID = wire.ID
	r.Name = wire.Name
	return nil
}

type packageListItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// PublisherRef is the only publisher field the CLI reads. The catalog still
	// sends the publisher's org name in publisher and publisherTenant until
	// PLTTM-1416 removes them; they are deliberately not declared here, so the
	// decoder drops them and neither the table nor --json shows the org name.
	// PublisherRef is absent for a package whose publisher tenant UUID was never
	// recorded.
	PublisherRef  *publisherRef `json:"publisherRef,omitempty"`
	LatestVersion string        `json:"latestVersion"`
	Status        string        `json:"status"`
	Visibility    string        `json:"visibility"`
	Created       string        `json:"created"`
	Modified      string        `json:"modified"`
}

type packageListAPIItem struct {
	packageListItem
	VersionDetails *packageListVersionDetails `json:"versionDetails"`
}

type packageListVersionDetails struct {
	Status     string `json:"status"`
	Hidden     bool   `json:"hidden"`
	Visibility string `json:"visibility"`
}

type listPackagesOptions struct {
	Visibility string
	Limit      int
	Offset     int
	JSON       bool
}

func newListPackagesCommand() *cobra.Command {
	help := util.ParseHelp(listPackagesHelp)
	options := listPackagesOptions{Limit: defaultListLimit}
	cmd := &cobra.Command{
		Use:     nameListPackages,
		Short:   "List marketplace packages",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateListPackagesOptions(&options); err != nil {
				return err
			}
			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}
			return runListPackages(cmd.Context(), client.NewSpClient(cfg), options, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&options.Visibility, flagVisibility, "", "Restrict to PUBLIC or PRIVATE packages, case-insensitive (omitted lists both)")
	cmd.Flags().IntVar(&options.Limit, flagLimit, defaultListLimit, "Maximum packages to return (1-250; larger values are capped at 250)")
	cmd.Flags().IntVar(&options.Offset, flagOffset, 0, "Packages to skip before returning results")
	cmd.Flags().BoolVar(&options.JSON, flagJSON, false, "Write machine-readable JSON")
	return cmd
}

func validateListPackagesOptions(options *listPackagesOptions) error {
	if options.Limit < 1 {
		return fmt.Errorf("--%s must be at least 1", flagLimit)
	}
	if options.Limit > maxListLimit {
		options.Limit = maxListLimit
	}
	if options.Offset < 0 {
		return fmt.Errorf("--%s must be at least 0", flagOffset)
	}
	visibility := strings.ToUpper(strings.TrimSpace(options.Visibility))
	if visibility == "" {
		options.Visibility = ""
		return nil
	}
	if visibility != visibilityPublic && visibility != visibilityPrivate {
		return fmt.Errorf("--%s must be %s or %s", flagVisibility, visibilityPublic, visibilityPrivate)
	}
	options.Visibility = visibility
	return nil
}

func runListPackages(ctx context.Context, c client.Client, options listPackagesOptions, stdout io.Writer) error {
	query := url.Values{
		"limit":  []string{fmt.Sprintf("%d", options.Limit)},
		"offset": []string{fmt.Sprintf("%d", options.Offset)},
		"count":  []string{"true"},
	}
	if visibility := strings.ToUpper(strings.TrimSpace(options.Visibility)); visibility != "" {
		query.Set(flagVisibility, visibility)
	}
	endpoint := publishEndpoint + "?" + query.Encode()
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		return unreachableErrorf("list marketplace packages", cmdListPackages, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opListPackages, "list packages", cmdListPackages)
	if err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiErrorf(opListPackages, resp, body)
	}

	var apiPackages []packageListAPIItem
	if err := json.Unmarshal(body, &apiPackages); err != nil {
		return fmt.Errorf("parsing package list response: %w", err)
	}
	packages := flattenPackageList(apiPackages)
	if options.JSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(packages)
	}

	rows := make([][]string, 0, len(packages))
	for _, pkg := range packages {
		rows = append(rows, []string{
			pkg.ID,
			pkg.Name,
			pkg.LatestVersion,
			publisherDisplayName(pkg),
			pkg.Status,
			pkg.Visibility,
		})
	}
	output.WriteTable(stdout,
		[]string{"ID", "Name", "Latest Version", "Publisher", "Status", "Visibility"},
		rows,
		"Name",
	)
	writePackageListCount(stdout, len(packages), resp.Header)
	return nil
}

func writePackageListCount(w io.Writer, shown int, header http.Header) {
	total, ok := totalCountFromHeader(header)
	if !ok {
		return
	}
	fmt.Fprintf(w, "Showing %d of %d\n", shown, total)
}

func totalCountFromHeader(header http.Header) (int, bool) {
	if header == nil {
		return 0, false
	}
	raw := strings.TrimSpace(header.Get("X-Total-Count"))
	if raw == "" {
		return 0, false
	}
	total, err := strconv.Atoi(raw)
	if err != nil || total < 0 {
		return 0, false
	}
	return total, true
}

func flattenPackageList(items []packageListAPIItem) []packageListItem {
	packages := make([]packageListItem, 0, len(items))
	for _, item := range items {
		pkg := item.packageListItem
		if pkg.Status == "" {
			pkg.Status = item.latestStatus()
		}
		if pkg.Visibility == "" {
			pkg.Visibility = item.latestVisibility()
		}
		packages = append(packages, pkg)
	}
	return packages
}

// publisherDisplayName is what the Publisher column shows: the tenant display
// name, or "" for a row with no recorded publisher tenant UUID or whose display
// name lookup failed. It never falls back to the org name, which is the
// identifier publisherRef exists to keep from customers (PLTTM-697).
func publisherDisplayName(pkg packageListItem) string {
	if pkg.PublisherRef == nil {
		return ""
	}
	return strings.TrimSpace(pkg.PublisherRef.Name)
}

func (item packageListAPIItem) latestStatus() string {
	if item.VersionDetails == nil {
		return ""
	}
	return item.VersionDetails.Status
}

func (item packageListAPIItem) latestVisibility() string {
	if item.VersionDetails == nil {
		return ""
	}
	if item.VersionDetails.Visibility != "" {
		return item.VersionDetails.Visibility
	}
	if item.VersionDetails.Status == "PUBLISHED" && !item.VersionDetails.Hidden {
		return "PUBLIC"
	}
	return "PRIVATE"
}
