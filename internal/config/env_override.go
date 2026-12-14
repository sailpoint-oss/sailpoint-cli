package config

import (
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
)

const (
	envBaseURL      = "SAIL_BASE_URL"
	envClientID     = "SAIL_CLIENT_ID"
	envClientSecret = "SAIL_CLIENT_SECRET"
)

// authEnvVars are the tenant credential variables. GetBaseUrl, GetPatClientID, and
// GetPatClientSecret read them before the active environment, so a value here decides which tenant
// a request reaches.
var authEnvVars = []string{envBaseURL, envClientID, envClientSecret}

// goos is the platform the clear command is written for. Tests set it to check both forms.
var goos = runtime.GOOS

// overrideWarning keeps the warning to one line per run. Validate runs on each authenticated
// request, and a command that makes several would otherwise repeat itself.
var overrideWarning sync.Once

// WarnEnvOverridesActiveEnvironmentOnce logs the override warning the first time it is called.
func WarnEnvOverridesActiveEnvironmentOnce() {
	overrideWarning.Do(WarnEnvOverridesActiveEnvironment)
}

// WarnEnvOverridesActiveEnvironment logs when SAIL_BASE_URL addresses a different tenant than the
// active environment. Requests go to SAIL_BASE_URL, so the two being out of step usually means a
// tenant is still hardcoded in the shell.
func WarnEnvOverridesActiveEnvironment() {
	active := GetActiveEnvironment()
	configured := trimURL(GetEnvBaseUrl(active))
	exported := trimURL(os.Getenv(envBaseURL))

	if configured == "" || exported == "" || strings.EqualFold(configured, exported) {
		return
	}

	log.Warn("Requests use SAIL_BASE_URL instead of the active environment",
		"env", active,
		"configured", configured,
		"SAIL_BASE_URL", exported,
		"clear", clearAuthEnvCommand(exportedAuthEnvVars()))
}

// WarnAuthEnvAfterSwitch logs when tenant credentials are exported while the active environment
// changes. Requests keep going to the exported tenant until those variables are cleared.
func WarnAuthEnvAfterSwitch() {
	exported := exportedAuthEnvVars()
	if len(exported) == 0 {
		return
	}

	log.Warn("Exported credentials take precedence over the environment you selected",
		"env", GetActiveEnvironment(),
		"clear", clearAuthEnvCommand(exported))
}

// exportedAuthEnvVars returns the credential variables that have a value in this process.
func exportedAuthEnvVars() []string {
	var exported []string
	for _, name := range authEnvVars {
		if os.Getenv(name) != "" {
			exported = append(exported, name)
		}
	}
	return exported
}

// clearAuthEnvCommand returns the shell command that removes the given variables from the session.
func clearAuthEnvCommand(vars []string) string {
	if goos == "windows" {
		return "Remove-Item Env:" + strings.Join(vars, ", Env:")
	}
	return "unset " + strings.Join(vars, " ")
}

// trimURL drops surrounding space and trailing slashes so two spellings of one tenant compare equal.
func trimURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}
