// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/output"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed parameter.md
var parameterHelp string

const (
	marketplaceConfigDir      = ".sailpoint"
	marketplaceParametersJSON = "marketplace-parameters.json"
)

// exportParameter is one publisher declaration stored in .sailpoint/marketplace-parameters.json.
type exportParameter struct {
	ID           string `json:"id"`
	ObjectType   string `json:"objectType"`
	ObjectID     string `json:"objectId,omitempty"`
	Path         string `json:"path"`
	Label        string `json:"label"`
	HelpText     string `json:"helpText,omitempty"`
	InputType    string `json:"inputType"`
	OutputFormat string `json:"outputFormat,omitempty"`
	Required     bool   `json:"required"`
	Secret       bool   `json:"secret"`
}

type parameterDefinitions struct {
	Parameters []exportParameter `json:"parameters"`
}

func newParameterCommand() *cobra.Command {
	help := util.ParseHelp(parameterHelp)
	cmd := &cobra.Command{
		Use:     nameParameter,
		Short:   "Manage custom parameters for marketplace exports",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			_ = cmd.Help()
		},
	}
	cmd.AddCommand(
		newParameterAddCommand(help),
		newParameterListCommand(help),
		newParameterRemoveCommand(help),
	)
	return cmd
}

func newParameterAddCommand(help util.Help) *cobra.Command {
	var parameter exportParameter
	cmd := &cobra.Command{
		Use:     nameAdd,
		Short:   "Add or update a custom marketplace parameter",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runParameterAdd(".", parameter, cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&parameter.ObjectType, "object-type", "", "Config Hub object type, for example WORKFLOW")
	cmd.Flags().StringVar(&parameter.ObjectID, "object-id", "", "Source tenant object id (omit to apply to every object of --object-type)")
	cmd.Flags().StringVar(&parameter.Path, "path", "", "JSONPath of the value to parameterize")
	cmd.Flags().StringVar(&parameter.ID, "id", "", "Stable question id")
	cmd.Flags().StringVar(&parameter.Label, "label", "", "Question label shown during installation")
	cmd.Flags().StringVar(&parameter.HelpText, "help-text", "", "Optional guidance shown with the question")
	cmd.Flags().StringVar(&parameter.InputType, "input-type", "", "Question input type, for example STRING or IDENTITY")
	cmd.Flags().StringVar(&parameter.OutputFormat, "output-format", "", "Optional value stored at the path. Use VALUE/ID/NAME/REFERENCE")
	cmd.Flags().BoolVar(&parameter.Required, "required", false, "Require an answer during installation")
	cmd.Flags().BoolVar(&parameter.Secret, "secret", false, "Treat the answer as a secret")
	for _, name := range []string{"object-type", "path", "id", "label", "input-type"} {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	return cmd
}

func newParameterListCommand(help util.Help) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     nameList,
		Aliases: []string{"ls"},
		Short:   "List custom marketplace parameters",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runParameterList(".", asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&asJSON, flagJSON, false, "Write machine-readable JSON")
	return cmd
}

func newParameterRemoveCommand(help util.Help) *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:     nameRemove,
		Aliases: []string{nameRm},
		Short:   "Remove a custom marketplace parameter",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runParameterRemove(".", id, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Question id to remove")
	if err := cmd.MarkFlagRequired("id"); err != nil {
		panic(err)
	}
	return cmd
}

func runParameterAdd(packageDir string, parameter exportParameter, out io.Writer) error {
	parameter.ID = strings.TrimSpace(parameter.ID)
	parameter.ObjectType = strings.ToUpper(strings.TrimSpace(parameter.ObjectType))
	parameter.ObjectID = strings.TrimSpace(parameter.ObjectID)
	parameter.Path = strings.TrimSpace(parameter.Path)
	parameter.Label = strings.TrimSpace(parameter.Label)
	parameter.HelpText = strings.TrimSpace(parameter.HelpText)
	parameter.InputType = strings.ToUpper(strings.TrimSpace(parameter.InputType))
	if err := saveParameterDefinition(packageDir, parameter); err != nil {
		return err
	}
	scope := "all " + parameter.ObjectType + " objects"
	if parameter.ObjectID != "" {
		scope = parameter.ObjectType + " " + parameter.ObjectID
	}
	_, _ = fmt.Fprintf(out, "Saved parameter %s for %s\n", parameter.ID, scope)
	_, _ = fmt.Fprintf(out, "Run '%s' for affected objects again to update tokens and install questions.\n", cmdAdd)
	return nil
}

func runParameterList(packageDir string, asJSON bool, out io.Writer) error {
	if err := validateInitializedPackage(packageDir); err != nil {
		return err
	}
	definitions, err := loadParameterDefinitions(packageDir)
	if err != nil {
		return err
	}
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(definitions.Parameters)
	}
	writeParameterList(out, definitions.Parameters)
	return nil
}

func runParameterRemove(packageDir, id string, out io.Writer) error {
	if err := removeParameterDefinition(packageDir, id); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Removed parameter %s\n", strings.TrimSpace(id))
	_, _ = fmt.Fprintf(out, "Run '%s' for affected objects again to remove stale tokens and install questions.\n", cmdAdd)
	return nil
}

func parameterDefinitionsPath(packageDir string) string {
	return filepath.Join(packageDir, marketplaceConfigDir, marketplaceParametersJSON)
}

func writeParameterList(w io.Writer, parameters []exportParameter) {
	rows := make([][]string, 0, len(parameters))
	for _, parameter := range parameters {
		objectID := parameter.ObjectID
		if objectID == "" {
			objectID = "*"
		}
		rows = append(rows, []string{
			parameter.ID,
			parameter.ObjectType,
			objectID,
			parameter.InputType,
			firstNonEmpty(parameter.OutputFormat, "default"),
		})
	}
	output.WriteTable(w,
		[]string{"ID", "Object Type", "Object ID", "Input Type", "Output Format"},
		rows,
		"ID",
	)
}

func loadParameterDefinitions(packageDir string) (parameterDefinitions, error) {
	path := parameterDefinitionsPath(packageDir)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return parameterDefinitions{Parameters: []exportParameter{}}, nil
	}
	if err != nil {
		return parameterDefinitions{}, fmt.Errorf("read %s: %w", path, err)
	}
	var definitions parameterDefinitions
	if err := json.Unmarshal(data, &definitions); err != nil {
		return parameterDefinitions{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if definitions.Parameters == nil {
		definitions.Parameters = []exportParameter{}
	}
	for i := range definitions.Parameters {
		outputFormat, formatErr := normalizeOutputFormat(definitions.Parameters[i].InputType, definitions.Parameters[i].OutputFormat)
		if formatErr != nil {
			return parameterDefinitions{}, fmt.Errorf("parameter %q: %w", definitions.Parameters[i].ID, formatErr)
		}
		definitions.Parameters[i].OutputFormat = outputFormat
	}
	return definitions, nil
}

func saveParameterDefinition(packageDir string, parameter exportParameter) error {
	if err := validateInitializedPackage(packageDir); err != nil {
		return err
	}
	required := []struct{ name, value string }{
		{"id", parameter.ID},
		{"object-type", parameter.ObjectType},
		{"path", parameter.Path},
		{"label", parameter.Label},
		{"input-type", parameter.InputType},
	}
	for _, field := range required {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("parameter %s is required", field.name)
		}
	}
	outputFormat, err := normalizeOutputFormat(parameter.InputType, parameter.OutputFormat)
	if err != nil {
		return err
	}
	parameter.OutputFormat = outputFormat

	definitions, err := loadParameterDefinitions(packageDir)
	if err != nil {
		return err
	}
	replaced := false
	for i := range definitions.Parameters {
		if definitions.Parameters[i].ID == parameter.ID {
			definitions.Parameters[i] = parameter
			replaced = true
			break
		}
	}
	if !replaced {
		definitions.Parameters = append(definitions.Parameters, parameter)
	}
	sort.Slice(definitions.Parameters, func(i, j int) bool {
		return definitions.Parameters[i].ID < definitions.Parameters[j].ID
	})
	path := parameterDefinitionsPath(packageDir)
	if err := createDir(filepath.Dir(path)); err != nil {
		return err
	}
	return writeJSON(path, definitions)
}

func removeParameterDefinition(packageDir, id string) error {
	if err := validateInitializedPackage(packageDir); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	definitions, err := loadParameterDefinitions(packageDir)
	if err != nil {
		return err
	}
	kept := definitions.Parameters[:0]
	for _, parameter := range definitions.Parameters {
		if parameter.ID != id {
			kept = append(kept, parameter)
		}
	}
	if len(kept) == len(definitions.Parameters) {
		return fmt.Errorf("parameter %q was not found", id)
	}
	definitions.Parameters = kept
	return writeJSON(parameterDefinitionsPath(packageDir), definitions)
}

func normalizeOutputFormat(inputType, outputFormat string) (string, error) {
	inputType = strings.ToUpper(strings.TrimSpace(inputType))
	outputFormat = strings.ToUpper(strings.TrimSpace(outputFormat))
	switch outputFormat {
	case "", "VALUE", "ID", "NAME", "REFERENCE":
	default:
		return "", fmt.Errorf("output-format must be VALUE/ID/NAME/REFERENCE")
	}

	manuallyEntered := inputType == "STRING" || inputType == "SECRET"
	if manuallyEntered && outputFormat != "" && outputFormat != "VALUE" {
		return "", fmt.Errorf("output-format %s cannot be used with %s. Use VALUE", outputFormat, inputType)
	}
	if !manuallyEntered && outputFormat == "VALUE" {
		return "", fmt.Errorf("output-format VALUE cannot be used with %s. Use ID/NAME/REFERENCE", inputType)
	}
	return outputFormat, nil
}
