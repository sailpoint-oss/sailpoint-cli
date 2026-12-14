// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testBaseURL = "https://acmetest.api.cloud.sailpoint.com"

var expectedPackageFiles = []string{
	"metadata.json",
	"manifest.lock.json",
	"README.md",
	"CHANGELOG.md",
}

var expectedPackageDirectories = []string{
	"assets",
}

// TestInitWarnsThatAppDevelopmentPlatformRequiresALicense prints the same product-license
// sentence on init that marketplace and init help show.
func TestInitWarnsThatAppDevelopmentPlatformRequiresALicense(t *testing.T) {
	t.Setenv(sailBaseURLEnvVar, testBaseURL)

	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("could not get wd: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}

	root := &cobra.Command{Use: "sail", Version: "2.2.12"}
	root.AddCommand(newInitCommand())
	var outBuf bytes.Buffer
	root.SetOut(&outBuf)
	root.SetErr(&outBuf)
	root.SetIn(strings.NewReader(""))
	root.SetArgs([]string{"init", "employee-lifecycle"})

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(outBuf.String(), "Warning: "+appDevelopmentPlatformLicenseNotice) {
		t.Fatalf("stdout %q does not contain the product license warning", outBuf.String())
	}

	for _, cmd := range []*cobra.Command{NewMarketplaceCommand(), newInitCommand()} {
		// Help is rendered markdown, so the sentence can be wrapped mid-phrase.
		long := strings.Join(strings.Fields(cmd.Long), " ")
		if !strings.Contains(long, appDevelopmentPlatformLicense+" product license") || !strings.Contains(long, "provisioned for this tenant") {
			t.Errorf("%s help %q does not tell the publisher the product license must be provisioned", cmd.Name(), long)
		}
	}
}

func TestNewInitCommand(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		preCreateDirs []string
		setup         func(t *testing.T, workdir string)
		stdin         string
		promptRel     string
		forbidPrompt  bool
		baseURL       string
		wantErr       bool
		wantOutSubstr string
		wantErrSubstr string
		verify        func(t *testing.T, workdir string)
	}{
		{
			name:          "success",
			args:          []string{"employee-lifecycle-1.2.0"},
			baseURL:       testBaseURL,
			wantErr:       false,
			wantOutSubstr: "Successfully created marketplace package 'employee-lifecycle-1.2.0'",
			verify: func(t *testing.T, workdir string) {
				projectPath := filepath.Join(workdir, "employee-lifecycle-1.2.0")
				info, err := os.Stat(projectPath)
				if err != nil {
					t.Fatalf("expected project dir, got error: %v", err)
				}
				if !info.IsDir() {
					t.Errorf("expected %q to be a directory", projectPath)
				}

				if _, err := os.Stat(filepath.Join(projectPath, metadataJsonName)); err != nil {
					t.Errorf("expected metadata.json in %s, got error: %v", projectPath, err)
				}

				for _, file := range expectedPackageFiles {
					if _, err := os.Stat(filepath.Join(projectPath, file)); err != nil {
						t.Errorf("expected %s in %s, got error: %v", file, projectPath, err)
					}
				}

				for _, dir := range expectedPackageDirectories {
					dirPath := filepath.Join(projectPath, dir)
					dirInfo, err := os.Stat(dirPath)
					if err != nil {
						t.Errorf("expected %s in %s, got error: %v", dir, projectPath, err)
						continue
					}
					if !dirInfo.IsDir() {
						t.Errorf("expected %q to be a directory", dirPath)
					}

					entries, err := os.ReadDir(dirPath)
					if err != nil {
						t.Fatalf("read dir %s: %v", dirPath, err)
					}
					if len(entries) != 0 {
						t.Errorf("expected %s to be empty, found %d entries", dirPath, len(entries))
					}
				}

				metadataPath := filepath.Join(projectPath, metadataJsonName)
				metadataBytes, err := os.ReadFile(metadataPath)
				if err != nil {
					t.Fatalf("read metadata.json: %v", err)
				}

				var metadata Metadata
				if err := json.Unmarshal(metadataBytes, &metadata); err != nil {
					t.Fatalf("parse metadata.json: %v", err)
				}

				if metadata.Publisher != "acmetest" {
					t.Errorf("expected publisher acmetest, got %v", metadata.Publisher)
				}
				if metadata.Version != defaultVersion {
					t.Errorf("expected version %s, got %v", defaultVersion, metadata.Version)
				}
				if metadata.Description != "employee-lifecycle-1.2.0" {
					t.Errorf("expected description to default to the package name, got %v", metadata.Description)
				}
				var raw map[string]json.RawMessage
				if err := json.Unmarshal(metadataBytes, &raw); err != nil {
					t.Fatalf("parse metadata.json: %v", err)
				}
				for _, key := range []string{"name", "category", "tags"} {
					if _, found := raw[key]; found {
						t.Errorf("expected metadata.json to have no %q entry", key)
					}
				}

				var visibility map[string]json.RawMessage
				if err := json.Unmarshal(raw["visibility"], &visibility); err != nil {
					t.Fatalf("parse visibility: %v", err)
				}
				for _, key := range []string{"regions", "notBefore", "notAfter"} {
					if _, found := visibility[key]; found {
						t.Errorf("expected visibility to have no %q entry", key)
					}
				}
				if metadata.Integrity.Digest != placeholderDigest {
					t.Errorf("expected digest %q, got %v", placeholderDigest, metadata.Integrity.Digest)
				}
				if metadata.Integrity.Algorithm != "SHA-256" {
					t.Errorf("expected algorithm SHA-256, got %v", metadata.Integrity.Algorithm)
				}
				if metadata.Integrity.SignedBy != "sp-cli/2.2.12" {
					t.Errorf("expected signedBy sp-cli/2.2.12, got %v", metadata.Integrity.SignedBy)
				}
				if !metadata.Visibility.Hidden {
					t.Errorf("expected hidden true, got %v", metadata.Visibility.Hidden)
				}

				readmeBytes, err := os.ReadFile(filepath.Join(projectPath, readmeFileName))
				if err != nil {
					t.Fatalf("read README.md: %v", err)
				}
				readme := string(readmeBytes)
				if !strings.Contains(readme, "employee-lifecycle-1.2.0") {
					t.Errorf("expected README to contain package name, got %q", readme)
				}
				if !strings.Contains(readme, "acmetest") {
					t.Errorf("expected README to contain publisher, got %q", readme)
				}

				changelogBytes, err := os.ReadFile(filepath.Join(projectPath, changelogFileName))
				if err != nil {
					t.Fatalf("read CHANGELOG.md: %v", err)
				}
				changelog := string(changelogBytes)
				if !strings.Contains(changelog, defaultVersion) {
					t.Errorf("expected CHANGELOG to contain version, got %q", changelog)
				}
			},
		},
		{
			name:          "existing empty directory",
			args:          []string{"exists"},
			baseURL:       testBaseURL,
			preCreateDirs: []string{"exists"},
			forbidPrompt:  true,
			wantErr:       false,
			wantOutSubstr: "Successfully created marketplace package 'exists'",
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, "exists", metadataJsonName)); err != nil {
					t.Errorf("expected metadata.json in existing dir, got error: %v", err)
				}
			},
		},
		{
			name:          "existing directory with git metadata",
			args:          []string{"with-git"},
			baseURL:       testBaseURL,
			stdin:         "y\n",
			promptRel:     "with-git",
			wantErr:       false,
			wantOutSubstr: "Successfully created marketplace package 'with-git'",
			setup: func(t *testing.T, workdir string) {
				t.Helper()
				root := filepath.Join(workdir, "with-git")
				if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
					t.Fatalf("mkdir .git: %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.zip\n"), 0o644); err != nil {
					t.Fatalf("write .gitignore: %v", err)
				}
				if err := os.MkdirAll(filepath.Join(root, "CVS"), 0o755); err != nil {
					t.Fatalf("mkdir CVS: %v", err)
				}
				if err := os.MkdirAll(filepath.Join(root, ".svn"), 0o755); err != nil {
					t.Fatalf("mkdir .svn: %v", err)
				}
			},
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, "with-git", metadataJsonName)); err != nil {
					t.Errorf("expected metadata.json beside VCS files, got error: %v", err)
				}
				if _, err := os.Stat(filepath.Join(workdir, "with-git", ".git")); err != nil {
					t.Errorf("expected .git to remain, got error: %v", err)
				}
			},
		},
		{
			name:          "hidden file requires confirmation",
			args:          []string{"hidden-only"},
			baseURL:       testBaseURL,
			stdin:         "n\n",
			promptRel:     "hidden-only",
			wantErr:       true,
			wantErrSubstr: "left unchanged",
			setup: func(t *testing.T, workdir string) {
				t.Helper()
				root := filepath.Join(workdir, "hidden-only")
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatalf("mkdir hidden-only: %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("bin/\n"), 0o644); err != nil {
					t.Fatalf("write .gitignore: %v", err)
				}
			},
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, "hidden-only", metadataJsonName)); !os.IsNotExist(err) {
					t.Errorf("expected no metadata.json after declining, stat err=%v", err)
				}
				if _, err := os.Stat(filepath.Join(workdir, "hidden-only", ".gitignore")); err != nil {
					t.Errorf("expected .gitignore to remain, got error: %v", err)
				}
			},
		},
		{
			name:          "blank answer declines non-empty directory",
			args:          []string{"."},
			baseURL:       testBaseURL,
			stdin:         "\n",
			promptRel:     ".",
			wantErr:       true,
			wantErrSubstr: "left unchanged",
			setup: func(t *testing.T, workdir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(workdir, ".git"), []byte("gitdir: nope\n"), 0o644); err != nil {
					t.Fatalf("write .git: %v", err)
				}
			},
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, metadataJsonName)); !os.IsNotExist(err) {
					t.Errorf("expected no metadata.json after a blank answer, stat err=%v", err)
				}
			},
		},
		{
			name:      "current directory",
			args:      []string{"."},
			baseURL:   testBaseURL,
			stdin:     "yes\n",
			promptRel: ".",
			wantErr:   false,
			setup: func(t *testing.T, workdir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(workdir, ".gitignore"), []byte("bin/\n"), 0o644); err != nil {
					t.Fatalf("write .gitignore: %v", err)
				}
			},
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, metadataJsonName)); err != nil {
					t.Errorf("expected metadata.json in current dir, got error: %v", err)
				}
				name := filepath.Base(workdir)
				readmeBytes, err := os.ReadFile(filepath.Join(workdir, readmeFileName))
				if err != nil {
					t.Fatalf("read README.md: %v", err)
				}
				if !strings.Contains(string(readmeBytes), name) {
					t.Errorf("expected README to contain directory base name %q, got %q", name, readmeBytes)
				}
			},
		},
		{
			name:          "existing bootstrap file blocks init",
			args:          []string{"blocked"},
			baseURL:       testBaseURL,
			stdin:         "y\n",
			promptRel:     "blocked",
			wantErr:       true,
			wantErrSubstr: "README.md already exists",
			setup: func(t *testing.T, workdir string) {
				t.Helper()
				root := filepath.Join(workdir, "blocked")
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatalf("mkdir blocked: %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, readmeFileName), []byte("keep me"), 0o644); err != nil {
					t.Fatalf("write README.md: %v", err)
				}
			},
			verify: func(t *testing.T, workdir string) {
				if _, err := os.Stat(filepath.Join(workdir, "blocked", metadataJsonName)); !os.IsNotExist(err) {
					t.Errorf("expected no metadata.json when bootstrap conflict, stat err=%v", err)
				}
			},
		},
		{
			name:          "no args",
			args:          []string{},
			wantErr:       true,
			wantErrSubstr: "accepts 1 arg(s), received 0",
		},
		{
			name:          "missing base url",
			args:          []string{"employee-lifecycle-1.2.0"},
			baseURL:       "",
			wantErr:       true,
			wantErrSubstr: "no base URL configured",
		},
		{
			name:          "default version without semver suffix",
			args:          []string{"my-package"},
			baseURL:       testBaseURL,
			wantErr:       false,
			wantOutSubstr: "Successfully created marketplace package 'my-package'",
			verify: func(t *testing.T, workdir string) {
				metadataPath := filepath.Join(workdir, "my-package", metadataJsonName)
				metadataBytes, err := os.ReadFile(metadataPath)
				if err != nil {
					t.Fatalf("read metadata.json: %v", err)
				}

				var metadata Metadata
				if err := json.Unmarshal(metadataBytes, &metadata); err != nil {
					t.Fatalf("parse metadata.json: %v", err)
				}

				if metadata.Publisher != "acmetest" {
					t.Errorf("expected publisher acmetest, got %v", metadata.Publisher)
				}
				if metadata.Version != defaultVersion {
					t.Errorf("expected version %s, got %v", defaultVersion, metadata.Version)
				}
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if tc.name != "no args" {
				t.Setenv(sailBaseURLEnvVar, tc.baseURL)
			}

			origWd, err := os.Getwd()
			if err != nil {
				t.Fatalf("could not get wd: %v", err)
			}
			defer func() {
				_ = os.Chdir(origWd)
			}()

			workdir := origWd
			if tc.name != "no args" {
				workdir = t.TempDir()
				if err := os.Chdir(workdir); err != nil {
					t.Fatalf("chdir failed: %v", err)
				}
				for _, d := range tc.preCreateDirs {
					if err := os.Mkdir(d, 0o755); err != nil {
						t.Fatalf("pre-create dir %q: %v", d, err)
					}
				}
				if tc.setup != nil {
					tc.setup(t, workdir)
				}
			}

			// Mirror production wiring: init is a subcommand of a root that carries the
			// CLI version. The root owns the built-in bool --version flag, so init's own
			// string --version flag does not collide with it.
			root := &cobra.Command{Use: "sail", Version: "2.2.12"}
			root.AddCommand(newInitCommand())
			var outBuf, errBuf bytes.Buffer
			root.SetOut(&outBuf)
			root.SetErr(&errBuf)
			root.SetIn(strings.NewReader(tc.stdin))
			root.SetArgs(append([]string{"init"}, tc.args...))

			err = root.Execute()
			out := outBuf.String()
			if tc.forbidPrompt && strings.Contains(out, "not empty") {
				t.Errorf("empty directory prompted: %q", out)
			}
			if tc.promptRel != "" {
				promptPath := workdir
				if tc.promptRel != "." {
					promptPath = filepath.Join(workdir, tc.promptRel)
				}
				abs, absErr := filepath.Abs(promptPath)
				if absErr != nil {
					t.Fatalf("abs %s: %v", promptPath, absErr)
				}
				if !strings.Contains(out, abs) || !strings.Contains(out, "not empty") {
					t.Errorf("prompt %q does not show %q as a non-empty directory", out, abs)
				}
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil; stderr=%q", errBuf.String())
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstr) &&
					!strings.Contains(errBuf.String(), tc.wantErrSubstr) {
					t.Errorf("error %q does not contain %q", err, tc.wantErrSubstr)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v; stderr=%q", err, errBuf.String())
				}
				out := outBuf.String()
				if tc.wantOutSubstr != "" && !strings.Contains(out, tc.wantOutSubstr) {
					t.Errorf("stdout %q does not contain %q", out, tc.wantOutSubstr)
				}
				if tc.wantErrSubstr != "" && !strings.Contains(errBuf.String(), tc.wantErrSubstr) {
					t.Errorf("stderr %q does not contain %q", errBuf.String(), tc.wantErrSubstr)
				}
			}

			if tc.verify != nil {
				tc.verify(t, workdir)
			}
		})
	}
}
