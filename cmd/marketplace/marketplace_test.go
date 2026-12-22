// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testPublisherTenantID = "53d33ead-140a-4fcd-a009-dbcafb1a9717"

func TestMain(m *testing.M) {
	publisherTenantIDForTest = testPublisherTenantID
	// Tests run the marketplace commands, so they open the experimental gate. The gate tests
	// below close it again with t.Setenv.
	_ = os.Setenv(experimentalMarketplaceEnvVar, "1")
	os.Exit(m.Run())
}

func TestMarketplaceCommandIsHidden(t *testing.T) {
	if !NewMarketplaceCommand().Hidden {
		t.Fatal("expected the marketplace command to be hidden while it is experimental")
	}
}

func TestMarketplaceGateDisabled(t *testing.T) {
	for _, value := range []string{"", "0", "true"} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv(experimentalMarketplaceEnvVar, value)
			cmd := NewMarketplaceCommand()
			cmd.SetArgs([]string{nameList, nameListPackages})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected the command to fail when the experimental gate is closed")
			}
			if !strings.Contains(err.Error(), "experimental") || !strings.Contains(err.Error(), experimentalMarketplaceEnvVar) {
				t.Fatalf("expected the error to name the experimental gate and %s, got: %s", experimentalMarketplaceEnvVar, err)
			}
		})
	}
}

func TestMarketplaceGateEnabled(t *testing.T) {
	t.Setenv(experimentalMarketplaceEnvVar, "1")
	cmd := NewMarketplaceCommand()
	cmd.SetArgs([]string{})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected the command to run when the gate is open, got: %v", err)
	}
}

// TestCommandTreeMatchesPrintedCommands checks that every command the CLI tells a publisher to
// run is a command that actually exists, and that the constants match the cobra command tree.
func TestCommandTreeMatchesPrintedCommands(t *testing.T) {
	registered := map[string]bool{}
	for _, sub := range NewMarketplaceCommand().Commands() {
		registered[sub.Name()] = true
	}

	for _, printed := range []string{cmdInit, cmdAdd, cmdRemove, cmdBuild, cmdPush, cmdPublish, cmdInstall, cmdUninstall, cmdStatus, cmdList, cmdInfo, cmdParameter} {
		leaf := printed[strings.LastIndex(printed, " ")+1:]
		if !registered[leaf] {
			t.Errorf("the CLI can print %q but %q is not a registered command", printed, leaf)
		}
		if !strings.HasPrefix(printed, marketplaceCommand+" ") {
			t.Errorf("%q does not start with %q", printed, marketplaceCommand)
		}
	}
}

// TestNoHardcodedCommandStrings keeps the CLI and command names in one place. Copying
// "sail marketplace ..." into a message means a later rename leaves stale advice behind in a
// file nobody thought to grep, so messages have to use the command constants instead.
func TestNoHardcodedCommandStrings(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := os.ReadFile(filepath.Clean(name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if strings.Contains(string(content), marketplaceCommand) {
			t.Errorf("%s writes %q by hand, use the command constants from marketplace.go instead", name, marketplaceCommand)
		}
	}
}

// TestHelpCommandsRunRealCommands checks commands in long help and examples against the command tree.
func TestHelpCommandsRunRealCommands(t *testing.T) {
	// The real root owns these, so an example may use them under any command.
	rootFlags := map[string]bool{"env": true, "debug": true, "help": true}

	byName := map[string]*cobra.Command{}
	for _, sub := range NewMarketplaceCommand().Commands() {
		byName[sub.Name()] = sub
	}

	helpFiles, err := filepath.Glob("*.md")
	if err != nil {
		t.Fatalf("look for help files: %v", err)
	}
	if len(helpFiles) == 0 {
		t.Fatal("found no help files to check, so this test is not proving anything")
	}

	for _, path := range helpFiles {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}

		for _, line := range helpCommandLines(string(content)) {
			fields := strings.Fields(line)
			if len(fields) < 3 || fields[0] != cliName || fields[1] != nameMarketplace {
				t.Errorf("%s documents %q, which does not start with %q", path, line, marketplaceCommand)
				continue
			}
			sub, ok := byName[fields[2]]
			if !ok {
				t.Errorf("%s documents %q, but %q is not a marketplace command", path, line, fields[2])
				continue
			}
			if sub.Hidden {
				t.Errorf("%s documents %q, but %q is hidden, so nobody can find it in help", path, line, sub.Name())
			}
			for _, field := range fields[3:] {
				if !strings.HasPrefix(field, "--") {
					for _, child := range sub.Commands() {
						if child.Name() == field {
							sub = child
							break
						}
					}
					continue
				}
				flag := strings.TrimPrefix(strings.SplitN(field, "=", 2)[0], "--")
				if rootFlags[flag] || sub.Flags().Lookup(flag) != nil {
					continue
				}
				t.Errorf("%s documents %q, but %q defines no --%s flag", path, line, sub.Name(), flag)
			}
		}
	}
}

// helpCommandLines returns commands from inline long help and runnable example lines.
func helpCommandLines(help string) []string {
	lines := exampleCommandLines(help)
	parts := strings.Split(help, "`")
	for i := 1; i < len(parts); i += 2 {
		line := strings.TrimSpace(parts[i])
		if strings.HasPrefix(line, marketplaceCommand+" ") {
			lines = append(lines, line)
		}
	}
	return lines
}

// exampleCommandLines pulls the runnable lines out of the example block of a help source file.
// It joins the lines a shell would join on a trailing backslash, keeps only what follows the
// last &&, and skips prose, comments, code fences, and cd lines that only set a directory.
func exampleCommandLines(help string) []string {
	const exampleMarker = "==Example=="
	const sectionEnd = "===="

	start := strings.Index(help, exampleMarker)
	if start < 0 {
		return nil
	}
	block := help[start+len(exampleMarker):]
	if end := strings.Index(block, sectionEnd); end >= 0 {
		block = block[:end]
	}

	var lines []string
	var continued string
	for _, raw := range strings.Split(block, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasSuffix(line, `\`) {
			continued += strings.TrimSuffix(line, `\`) + " "
			continue
		}
		line = strings.TrimSpace(continued + line)
		continued = ""

		if i := strings.LastIndex(line, "&&"); i >= 0 {
			line = strings.TrimSpace(line[i+len("&&"):])
		}
		if strings.HasPrefix(line, cliName+" ") {
			lines = append(lines, line)
		}
	}
	return lines
}
