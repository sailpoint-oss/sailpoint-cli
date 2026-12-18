package config

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
)

const (
	acmeSolarEnv     = "acme-solar"
	acmeSolarBaseURL = "https://acme-solar.api.cloud.sailpoint.com"
	acmeWindBaseURL  = "https://acme-wind.api.cloud.sailpoint.com"
)

// TestWarnEnvOverridesActiveEnvironmentReportsTheTenantInUse starts with an environment on one
// tenant and SAIL_BASE_URL on another, then the warning shows both URLs so the user can tell which
// one the request will reach.
func TestWarnEnvOverridesActiveEnvironmentReportsTheTenantInUse(t *testing.T) {
	// given
	givenGOOS(t, "linux")
	givenActiveEnvironment(t, acmeSolarEnv, acmeSolarBaseURL)
	givenAuthEnv(t, acmeWindBaseURL, "client-id", "client-secret")
	warnings := captureWarnings(t)

	// when
	WarnEnvOverridesActiveEnvironment()

	// then
	logged := warnings.String()
	if !strings.Contains(logged, acmeWindBaseURL) || !strings.Contains(logged, acmeSolarBaseURL) {
		t.Fatalf("warning does not show both tenants: %q", logged)
	}
	if !strings.Contains(logged, "unset SAIL_BASE_URL SAIL_CLIENT_ID SAIL_CLIENT_SECRET") {
		t.Fatalf("warning does not say how to clear the variables: %q", logged)
	}
}

// TestWarnEnvOverridesActiveEnvironmentAcceptsTrailingSlash starts with the same tenant written once
// with a trailing slash, then stays quiet because both spellings reach the same API.
func TestWarnEnvOverridesActiveEnvironmentAcceptsTrailingSlash(t *testing.T) {
	// given
	givenActiveEnvironment(t, acmeSolarEnv, acmeSolarBaseURL+"/")
	givenAuthEnv(t, acmeSolarBaseURL, "", "")
	warnings := captureWarnings(t)

	// when
	WarnEnvOverridesActiveEnvironment()

	// then
	if logged := warnings.String(); logged != "" {
		t.Fatalf("warned about one tenant written two ways: %q", logged)
	}
}

// TestWarnEnvOverridesActiveEnvironmentStaysQuietWithoutConfiguredURL starts with credentials in the
// environment and no tenant in config.yaml, then stays quiet because a pipeline is configured that
// way deliberately.
func TestWarnEnvOverridesActiveEnvironmentStaysQuietWithoutConfiguredURL(t *testing.T) {
	// given
	givenActiveEnvironment(t, "pipeline", "")
	givenAuthEnv(t, acmeWindBaseURL, "client-id", "client-secret")
	warnings := captureWarnings(t)

	// when
	WarnEnvOverridesActiveEnvironment()

	// then
	if logged := warnings.String(); logged != "" {
		t.Fatalf("warned when config.yaml has no tenant URL: %q", logged)
	}
}

// TestWarnEnvOverridesActiveEnvironmentStaysQuietWithoutExportedURL starts with a configured tenant
// with no variables exported, then stays quiet because the active environment already decides the tenant.
func TestWarnEnvOverridesActiveEnvironmentStaysQuietWithoutExportedURL(t *testing.T) {
	// given
	givenActiveEnvironment(t, acmeSolarEnv, acmeSolarBaseURL)
	givenAuthEnv(t, "", "", "")
	warnings := captureWarnings(t)

	// when
	WarnEnvOverridesActiveEnvironment()

	// then
	if logged := warnings.String(); logged != "" {
		t.Fatalf("warned with no exported tenant URL: %q", logged)
	}
}

// TestWarnAuthEnvAfterSwitchReportsCredentialsWithoutBaseURL starts with only a client id exported,
// then warns anyway because that credential authenticates against the old tenant even when
// SAIL_BASE_URL agrees with the environment.
func TestWarnAuthEnvAfterSwitchReportsCredentialsWithoutBaseURL(t *testing.T) {
	// given
	givenGOOS(t, "linux")
	givenActiveEnvironment(t, acmeSolarEnv, acmeSolarBaseURL)
	givenAuthEnv(t, "", "client-id", "")
	warnings := captureWarnings(t)

	// when
	WarnAuthEnvAfterSwitch()

	// then
	logged := warnings.String()
	if !strings.Contains(logged, acmeSolarEnv) {
		t.Fatalf("warning does not show the environment: %q", logged)
	}
	if !strings.Contains(logged, "unset SAIL_CLIENT_ID") || strings.Contains(logged, "SAIL_BASE_URL") {
		t.Fatalf("warning should clear only the exported variable: %q", logged)
	}
}

// TestWarnAuthEnvAfterSwitchStaysQuietWithNothingExported starts with a clean shell, then stays
// quiet because the environment the user selected is the one that applies.
func TestWarnAuthEnvAfterSwitchStaysQuietWithNothingExported(t *testing.T) {
	// given
	givenActiveEnvironment(t, acmeSolarEnv, acmeSolarBaseURL)
	givenAuthEnv(t, "", "", "")
	warnings := captureWarnings(t)

	// when
	WarnAuthEnvAfterSwitch()

	// then
	if logged := warnings.String(); logged != "" {
		t.Fatalf("warned with no credentials exported: %q", logged)
	}
}

// TestClearAuthEnvCommandWritesPowerShellOnWindows starts with the Windows platform, then returns
// Remove-Item because unset is not a PowerShell command.
func TestClearAuthEnvCommandWritesPowerShellOnWindows(t *testing.T) {
	// given
	givenGOOS(t, "windows")

	// when
	got := clearAuthEnvCommand([]string{envBaseURL, envClientID})

	// then
	want := "Remove-Item Env:SAIL_BASE_URL, Env:SAIL_CLIENT_ID"
	if got != want {
		t.Fatalf("clearAuthEnvCommand() = %q, want %q", got, want)
	}
}

// TestClearAuthEnvCommandWritesUnsetOnUnix starts with a Unix platform, then returns one unset call
// for the exported variables.
func TestClearAuthEnvCommandWritesUnsetOnUnix(t *testing.T) {
	// given
	givenGOOS(t, "darwin")

	// when
	got := clearAuthEnvCommand([]string{envBaseURL, envClientID})

	// then
	want := "unset SAIL_BASE_URL SAIL_CLIENT_ID"
	if got != want {
		t.Fatalf("clearAuthEnvCommand() = %q, want %q", got, want)
	}
}

// givenActiveEnvironment points the CLI at one environment and gives it a tenant URL. Pass an empty
// URL for an environment that config.yaml never gave a baseurl.
func givenActiveEnvironment(t *testing.T, name, baseURL string) {
	t.Helper()

	previousName := GetActiveEnvironment()
	previousURL := GetEnvBaseUrl(name)

	t.Cleanup(func() {
		SetActiveEnvironment(name)
		SetBaseUrl(previousURL)
		SetActiveEnvironment(previousName)
	})

	SetActiveEnvironment(name)
	SetBaseUrl(baseURL)
}

// givenAuthEnv sets the three credential variables for one test. An empty value clears a variable.
func givenAuthEnv(t *testing.T, baseURL, clientID, clientSecret string) {
	t.Helper()

	t.Setenv(envBaseURL, baseURL)
	t.Setenv(envClientID, clientID)
	t.Setenv(envClientSecret, clientSecret)
}

// givenGOOS runs the test as though it were on the given platform.
func givenGOOS(t *testing.T, platform string) {
	t.Helper()

	previous := goos
	t.Cleanup(func() { goos = previous })

	goos = platform
}

// captureWarnings redirects the logger into a buffer so a test can assert on the warnings.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	return &logged
}
