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
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/output"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed alias.md
var aliasHelp string

//go:embed alias_list.md
var aliasListHelp string

//go:embed alias_create.md
var aliasCreateHelp string

//go:embed alias_delete.md
var aliasDeleteHelp string

// constraintTypeInstallCount limits how many installs an alias permits. It is the only constraint
// type the catalogue accepts today, and its payload is the install budget.
const constraintTypeInstallCount = "INSTALL_COUNT"

// aliasConstraintInput is one element of the constraints list sent when creating an alias.
// InstallCount is a pointer so an unset budget is left out of the request rather than sent as 0,
// which the catalogue rejects.
type aliasConstraintInput struct {
	Type         string `json:"constraintType"`
	InstallCount *int   `json:"installCount,omitempty"`
}

// createAliasRequest is the body of POST /marketplace/v1/packages/{id}/aliases. An empty
// constraints list creates an alias with no limit on how it is used.
type createAliasRequest struct {
	Constraints []aliasConstraintInput `json:"constraints"`
}

// aliasConstraint is one constraint as the catalogue reports it. The payload for a type is
// flattened next to the type itself, so an INSTALL_COUNT constraint reports the budget it was
// created with and the number of installs left.
type aliasConstraint struct {
	Type      string `json:"constraintType"`
	Original  *int   `json:"original,omitempty"`
	Remaining *int   `json:"remaining,omitempty"`
}

// UnmarshalJSON reads constraintType and falls back to type. A non-blank constraintType wins.
func (c *aliasConstraint) UnmarshalJSON(data []byte) error {
	var wire struct {
		ConstraintType string `json:"constraintType"`
		Type           string `json:"type"`
		Original       *int   `json:"original,omitempty"`
		Remaining      *int   `json:"remaining,omitempty"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	c.Type = firstNonEmpty(wire.ConstraintType, wire.Type)
	c.Original = wire.Original
	c.Remaining = wire.Remaining
	return nil
}

// aliasResponse is one alias record, returned by both the create and list alias endpoints.
type aliasResponse struct {
	ID          string            `json:"id"`
	PackageID   string            `json:"packageId"`
	Created     string            `json:"created"`
	Modified    string            `json:"modified"`
	Constraints []aliasConstraint `json:"constraints"`
}

// newAliasCommand builds the parent command for the alias subcommands.
func newAliasCommand() *cobra.Command {
	help := util.ParseHelp(aliasHelp)
	cmd := &cobra.Command{
		Use:     nameAlias,
		Short:   "Manage alternate ids for a package you publish",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			_ = cmd.Help()
		},
	}
	cmd.AddCommand(newAliasListCommand(), newAliasCreateCommand(), newAliasDeleteCommand())
	return cmd
}

// newAliasListCommand builds the command that lists the live aliases of one package.
func newAliasListCommand() *cobra.Command {
	help := util.ParseHelp(aliasListHelp)
	var packageID string
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:     nameList,
		Short:   "List the aliases of a package you publish",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := resolvePackageIDFlag(packageID)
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
			return runListAliases(cmd.Context(), client.NewSpClient(cfg), id, jsonOutput, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().BoolVar(&jsonOutput, flagJSON, false, "Write machine readable JSON")
	return cmd
}

// newAliasCreateCommand builds the command that mints one alias, with an optional install budget.
func newAliasCreateCommand() *cobra.Command {
	help := util.ParseHelp(aliasCreateHelp)
	var packageID string
	var installCount int
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:     nameCreate,
		Short:   "Create an alias for a package you publish",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := resolvePackageIDFlag(packageID)
			if err != nil {
				return err
			}
			constraints, err := buildAliasConstraints(cmd, installCount)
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
			return runCreateAlias(cmd.Context(), client.NewSpClient(cfg), id, constraints, jsonOutput, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().IntVar(&installCount, flagInstallCount, 0, "Number of installs the alias permits (omit for an alias with no limit)")
	cmd.Flags().BoolVar(&jsonOutput, flagJSON, false, "Write machine readable JSON")
	return cmd
}

// newAliasDeleteCommand builds the command that revokes one alias.
func newAliasDeleteCommand() *cobra.Command {
	help := util.ParseHelp(aliasDeleteHelp)
	var packageID string
	var aliasID string

	cmd := &cobra.Command{
		Use:     nameDelete,
		Short:   "Delete an alias from a package you publish",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := resolvePackageIDFlag(packageID)
			if err != nil {
				return err
			}
			if aliasID = strings.TrimSpace(aliasID); aliasID == "" {
				return fmt.Errorf("--%s is required", flagAliasID)
			}
			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}
			return runDeleteAlias(cmd.Context(), client.NewSpClient(cfg), id, aliasID, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&packageID, flagPackageID, "", "Package id (defaults to "+metadataJsonName+" in the current directory)")
	cmd.Flags().StringVar(&aliasID, flagAliasID, "", "Alias id to delete")
	return cmd
}

// buildAliasConstraints turns the constraint flags into the request list. A flag the publisher did
// not type produces no constraint, which is how an unlimited alias is asked for.
func buildAliasConstraints(cmd *cobra.Command, installCount int) ([]aliasConstraintInput, error) {
	constraints := make([]aliasConstraintInput, 0, 1)
	if !cmd.Flags().Changed(flagInstallCount) {
		return constraints, nil
	}
	if installCount < 1 {
		return nil, fmt.Errorf("--%s must be at least 1", flagInstallCount)
	}
	budget := installCount
	return append(constraints, aliasConstraintInput{Type: constraintTypeInstallCount, InstallCount: &budget}), nil
}

// aliasEndpoint is the alias collection under one package.
func aliasEndpoint(packageID string) string {
	return publishEndpoint + "/" + url.PathEscape(packageID) + "/aliases"
}

// aliasItemEndpoint is one alias under a package.
func aliasItemEndpoint(packageID, aliasID string) string {
	return aliasEndpoint(packageID) + "/" + url.PathEscape(aliasID)
}

// marketplaceJSONHeaders are the headers the marketplace API expects on a request.
func marketplaceJSONHeaders() map[string]string {
	return map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
}

// runListAliases reads the live aliases of one package and writes them to stdout.
func runListAliases(ctx context.Context, c client.Client, packageID string, jsonOutput bool, stdout io.Writer) error {
	resp, err := c.Get(ctx, aliasEndpoint(packageID), marketplaceJSONHeaders())
	if err != nil {
		return unreachableErrorf("list the package aliases", cmdAliasList, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opListAliases, "list aliases", cmdAliasList)
	if err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiErrorf(opListAliases, resp, body)
	}

	var aliases []aliasResponse
	if err := json.Unmarshal(body, &aliases); err != nil {
		return fmt.Errorf("parsing alias list response: %w", err)
	}

	if jsonOutput {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(aliases)
	}
	return writeAliasTable(stdout, aliases)
}

// runCreateAlias mints one alias and writes the record the catalogue assigned.
func runCreateAlias(ctx context.Context, c client.Client, packageID string, constraints []aliasConstraintInput, jsonOutput bool, stdout io.Writer) error {
	reqBody, err := json.Marshal(createAliasRequest{Constraints: constraints})
	if err != nil {
		return err
	}

	resp, err := c.Post(ctx, aliasEndpoint(packageID), "application/json", bytes.NewReader(reqBody), marketplaceJSONHeaders())
	if err != nil {
		return unreachableErrorf("create the package alias", cmdAliasCreate, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opCreateAlias, "create alias", cmdAliasCreate)
	if err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiErrorf(opCreateAlias, resp, body)
	}

	var alias aliasResponse
	if err := json.Unmarshal(body, &alias); err != nil {
		return fmt.Errorf("parsing alias create response: %w", err)
	}

	if jsonOutput {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(alias)
	}

	_, _ = fmt.Fprintf(stdout, "Created alias %s\n", safeErrorText(alias.ID))
	_, _ = fmt.Fprintf(stdout, "Constraints: %s\n", describeAliasConstraints(alias.Constraints))
	_, _ = fmt.Fprintf(stdout, "Share this id with the tenant that should install the package. It installs with '%s --%s %s'.\n",
		cmdInstall, flagPackageID, safeErrorText(alias.ID))
	return nil
}

// runDeleteAlias revokes one alias and confirms the id that was deleted.
func runDeleteAlias(ctx context.Context, c client.Client, packageID, aliasID string, stdout io.Writer) error {
	resp, err := c.Delete(ctx, aliasItemEndpoint(packageID, aliasID), nil, marketplaceJSONHeaders())
	if err != nil {
		return unreachableErrorf("delete the package alias", cmdAliasDelete, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opDeleteAlias, "delete alias", cmdAliasDelete)
	if err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiErrorf(opDeleteAlias, resp, body)
	}

	_, err = fmt.Fprintf(stdout, "Deleted alias %s\n", safeErrorText(aliasID))
	return err
}

// writeAliasTable prints one row per alias with the state of its constraints.
func writeAliasTable(stdout io.Writer, aliases []aliasResponse) error {
	if len(aliases) == 0 {
		_, _ = fmt.Fprintln(stdout, "This package has no aliases.")
		return nil
	}

	rows := make([][]string, 0, len(aliases))
	for _, alias := range aliases {
		rows = append(rows, []string{
			safeErrorText(alias.ID),
			describeAliasConstraints(alias.Constraints),
			safeErrorText(alias.Created),
		})
	}
	output.WriteTable(stdout, []string{"Alias ID", "Constraints", "Created"}, rows, "Created")
	return nil
}

// describeAliasConstraints summarizes the constraints on one alias. An alias with no constraints
// can be installed any number of times, and an INSTALL_COUNT alias reports what is left of its
// budget.
func describeAliasConstraints(constraints []aliasConstraint) string {
	if len(constraints) == 0 {
		return "none (unlimited installs)"
	}

	summaries := make([]string, 0, len(constraints))
	for _, constraint := range constraints {
		summaries = append(summaries, describeAliasConstraint(constraint))
	}

	summary := summaries[0]
	for _, next := range summaries[1:] {
		summary += ", " + next
	}
	return summary
}

// describeAliasConstraint summarizes one constraint, falling back to the bare type when the
// catalogue reports a type this CLI does not render yet.
func describeAliasConstraint(constraint aliasConstraint) string {
	if constraint.Type == constraintTypeInstallCount && constraint.Remaining != nil && constraint.Original != nil {
		return fmt.Sprintf("%s %d of %d installs left", constraintTypeInstallCount, *constraint.Remaining, *constraint.Original)
	}
	return safeErrorText(constraint.Type)
}
