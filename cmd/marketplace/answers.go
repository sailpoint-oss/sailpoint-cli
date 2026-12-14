// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed answers.md
var answersHelp string

func newAnswersCommand() *cobra.Command {
	help := util.ParseHelp(answersHelp)
	var installationID, filename string
	cmd := &cobra.Command{
		Use:     nameAnswers,
		Short:   "Answer questions for a waiting marketplace installation",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			installationID = strings.TrimSpace(installationID)
			if installationID == "" {
				return fmt.Errorf("--%s is required", flagInstallationID)
			}
			if err := config.InitConfig(); err != nil {
				return err
			}
			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}
			return runAnswersCommand(
				cmd.Context(),
				client.NewSpClient(cfg),
				installationID,
				filename,
				cmd.InOrStdin(),
				cmd.OutOrStdout(),
			)
		},
	}
	cmd.Flags().StringVar(&installationID, flagInstallationID, "", "Installation id returned when the install started")
	cmd.Flags().StringVar(&filename, flagFile, "", "JSON file containing installation answers")
	_ = cmd.MarkFlagRequired(flagInstallationID)
	return cmd
}

func runAnswersCommand(
	ctx context.Context,
	c client.Client,
	installationID, filename string,
	in io.Reader,
	out io.Writer,
) error {
	if strings.TrimSpace(filename) != "" {
		result, err := putInstallationAnswersFile(ctx, c, installationID, filename)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "Saved installation answers. Remaining required answers: %d.\n", result.Remaining)
		_, _ = fmt.Fprintf(out, "Run %s to continue waiting.\n", waitStatusCommand(installationID))
		return nil
	}
	err := resolveAwaitingAnswers(
		ctx,
		c,
		installationStatus{InstallationID: installationID, Status: statusAwaitingAnswers},
		in,
		out,
		"",
		false,
	)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Answers are complete. Run %s to continue waiting.\n", waitStatusCommand(installationID))
	return nil
}
