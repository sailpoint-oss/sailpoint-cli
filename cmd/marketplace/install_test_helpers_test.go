// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// runInstall starts an installation with the default timeout for focused command tests.
func runInstall(ctx context.Context, c client.Client, packageID, version string, out io.Writer) (installationStatus, error) {
	return runInstallWithInput(ctx, c, packageID, version, strings.NewReader(""), out, false)
}

func runInstallWithInput(
	ctx context.Context,
	c client.Client,
	packageID, version string,
	in io.Reader,
	out io.Writer,
	autoConfirm bool,
) (installationStatus, error) {
	force := false
	return runInstallWithTimeout(ctx, c, packageID, version, in, out, defaultPollTimeout, force, autoConfirm, noInstallWait)
}

// noInstallWait lets polling tests advance immediately.
func noInstallWait(context.Context, time.Duration) error {
	return nil
}

// pollInstallationForTest applies a timeout around the production polling loop.
func pollInstallationForTest(
	ctx context.Context,
	c client.Client,
	installationID string,
	out io.Writer,
	interval, timeout time.Duration,
	options installPollOptions,
) (installationStatus, error) {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return pollInstallationUntil(pollCtx, ctx, c, installationID, out, interval, timeout, options, noInstallWait)
}
