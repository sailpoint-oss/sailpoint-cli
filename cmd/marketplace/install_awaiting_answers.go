// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
	"strings"
)

func awaitingAnswersError(status installationStatus, unattended bool) error {
	prefix := "Installation is waiting for required answers."
	if unattended {
		prefix = "Unattended installation cannot continue while required answers are missing."
	}
	return fmt.Errorf("%s %s", prefix, awaitingAnswersGuidance(status.InstallationID, status.Remaining))
}

func submittedAnswersWaitGuidance(installationID string) string {
	return fmt.Sprintf("All required answers were submitted, but the installer has not continued yet. The answers remain saved.\n\nContinue waiting:\n%s",
		waitStatusCommand(installationID))
}

func awaitingAnswersGuidance(installationID string, remaining *int) string {
	var message strings.Builder
	fmt.Fprintf(&message, "Installation %s is still waiting for answers.", safeErrorText(installationID))
	if remaining != nil {
		fmt.Fprintf(&message, " Remaining required answers: %d.", *remaining)
	}
	fmt.Fprintf(
		&message,
		"\nContinue answers:\n%s\n\nContinue waiting:\n%s",
		answersCommand(installationID),
		waitStatusCommand(installationID),
	)
	return message.String()
}
