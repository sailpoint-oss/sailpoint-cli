// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	_ "embed"
	"fmt"
	"os"

	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed marketplace.md
var marketplaceHelp string

// experimentalMarketplaceEnvVar turns on the marketplace command group. Until the marketplace
// is generally available the group stays hidden, and every command in it refuses to run unless
// this variable is set to 1.
const experimentalMarketplaceEnvVar = "SAIL_EXPERIMENTAL_MARKETPLACE"

// cliName is the binary a publisher types, and the names below are the marketplace commands
// under it. Both the cobra command tree and every error that ends with "run this next" are
// built from these, so renaming a command cannot leave stale advice behind in another file.
const cliName = "sail"

const (
	nameMarketplace       = "marketplace"
	nameInit              = "init"
	nameAdd               = "add"
	nameRemove            = "remove"
	nameRm                = "rm"
	nameBuild             = "build"
	namePush              = "push"
	namePublish           = "publish"
	nameSubmit            = "submit"
	nameInstall           = "install"
	nameUninstall         = "uninstall"
	nameDiff              = "diff"
	nameStatus            = "status"
	nameList              = "list"
	nameListPackages      = "packages"
	nameListInstallations = "installations"
	nameInfo              = "info"
	nameGet               = "get"
	nameParameter         = "parameter"
	nameAnswers           = "answers"
	nameAlias             = "alias"
	nameCreate            = "create"
	nameDelete            = "delete"
)

// Marketplace flag names are shared by cobra registration, generated advice, and tests.
const (
	flagPackageID      = "package-id"
	flagVersion        = "version"
	flagInstallationID = "installation-id"
	flagPreview        = "preview"
	flagWait           = "wait"
	flagTimeout        = "timeout"
	flagJSON           = "json"
	flagContents       = "contents"
	flagForce          = "force"
	flagLimit          = "limit"
	flagOffset         = "offset"
	flagVisibility     = "visibility"
	flagAutoConfirm    = "auto-confirm"
	flagUnattended     = "unattended"
	flagAnswers        = "answers"
	flagFile           = "file"
	flagInstallCount   = "install-count"
	flagAliasID        = "alias-id"
	flagStatus         = "status"
	flagGroupByStatus  = "group-by-status"
)

// Whole commands, ready to quote when the CLI tells a publisher what to run.
const (
	marketplaceCommand = cliName + " " + nameMarketplace

	cmdInit              = marketplaceCommand + " " + nameInit
	cmdAdd               = marketplaceCommand + " " + nameAdd
	cmdRemove            = marketplaceCommand + " " + nameRemove
	cmdBuild             = marketplaceCommand + " " + nameBuild
	cmdPush              = marketplaceCommand + " " + namePush
	cmdPublish           = marketplaceCommand + " " + namePublish
	cmdSubmit            = marketplaceCommand + " " + nameSubmit
	cmdInstall           = marketplaceCommand + " " + nameInstall
	cmdUninstall         = marketplaceCommand + " " + nameUninstall
	cmdDiff              = marketplaceCommand + " " + nameDiff
	cmdStatus            = marketplaceCommand + " " + nameStatus
	cmdList              = marketplaceCommand + " " + nameList
	cmdListPackages      = cmdList + " " + nameListPackages
	cmdListInstallations = cmdList + " " + nameListInstallations
	cmdInfo              = marketplaceCommand + " " + nameInfo
	cmdParameter         = marketplaceCommand + " " + nameParameter
	cmdAnswers           = marketplaceCommand + " " + nameAnswers
	cmdAlias             = marketplaceCommand + " " + nameAlias
	cmdAliasList         = cmdAlias + " " + nameList
	cmdAliasCreate       = cmdAlias + " " + nameCreate
	cmdAliasDelete       = cmdAlias + " " + nameDelete
	cmdEnv               = cliName + " env"
)

func NewMarketplaceCommand() *cobra.Command {
	help := util.ParseHelp(marketplaceHelp)
	cmd := &cobra.Command{
		Use:          nameMarketplace,
		Short:        "Manage Identity Security Cloud marketplace packages",
		Long:         help.Long,
		Example:      help.Example,
		Aliases:      []string{"mp", "mkt"},
		SilenceUsage: true,
		Hidden:       true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if !isMarketplaceEnabled() {
				return experimentalDisabledError()
			}
			return nil
		},
		Run: func(cmd *cobra.Command, args []string) {
			cmd.Help()
		},
	}

	cmd.AddCommand(
		newInitCommand(),
		newAddCommand(),
		newRemoveCommand(),
		newBuildCommand(),
		newPushCommand(),
		newPublishCommand(),
		newSubmitCommand(),
		newInstallCommand(),
		newUninstallCommand(),
		newDiffCommand(),
		newStatusCommand(),
		newListCommand(),
		newInfoCommand(),
		newParameterCommand(),
		newAnswersCommand(),
		newAliasCommand(),
	)

	return cmd
}

func isMarketplaceEnabled() bool {
	return os.Getenv(experimentalMarketplaceEnvVar) == "1"
}

func experimentalDisabledError() error {
	return fmt.Errorf(
		"the `%s` command group is experimental and currently disabled. Enable it with `export %s=1`",
		marketplaceCommand,
		experimentalMarketplaceEnvVar,
	)
}
