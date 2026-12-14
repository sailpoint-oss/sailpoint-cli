// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed init.md
var initHelp string

//go:embed templates/*
var templates embed.FS

const (
	metadataJsonName     = "metadata.json"
	manifestLockJsonName = "manifest.lock.json"
	readmeFileName       = "README.md"
	changelogFileName    = "CHANGELOG.md"
	assetsDirName        = "assets"
	trashDirName         = ".trash"
	placeholderDigest    = "PLACEHOLDER"
	defaultVersion       = "1.0.0"
)

// appDevelopmentPlatformLicense is the Identity Security Cloud product license a tenant
// must hold to use the app development platform. Installer and catalog refusals return
// this id in missingLicenses.
const appDevelopmentPlatformLicense = "idn:app-development-platform"

// appDevelopmentPlatformLicenseNotice warns that publishing needs that product license.
// init and marketplace help print it because those commands do not call an API that
// can refuse the missing license itself. The wording matches the UI plugins license
// errors: a product license that must be "provisioned".
const appDevelopmentPlatformLicenseNotice = "the app development platform requires the " +
	appDevelopmentPlatformLicense + " product license to be provisioned for this tenant."

const (
	readmeTemplatePath    = "templates/README.md.tmpl"
	changelogTemplatePath = "templates/CHANGELOG.md.tmpl"
)

// initBootstrapFiles are written by createPackageStructure and must not already exist.
var initBootstrapFiles = []string{
	metadataJsonName,
	manifestLockJsonName,
	readmeFileName,
	changelogFileName,
}

func newInitCommand() *cobra.Command {
	help := util.ParseHelp(initHelp)

	cmd := &cobra.Command{
		Use:     nameInit + " <package-name|.>",
		Short:   "Initialize a new marketplace package",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Warning: %s\n", appDevelopmentPlatformLicenseNotice)

			target := strings.TrimSpace(args[0])
			if target == "" {
				return fmt.Errorf("marketplace package name cannot be empty")
			}

			dir, name, created, err := resolveInitTarget(target)
			if err != nil {
				return err
			}
			if err := confirmInitDir(cmd.InOrStdin(), cmd.OutOrStdout(), dir); err != nil {
				return err
			}
			if !created {
				if err := assertInitTargetWritable(dir); err != nil {
					return err
				}
			}

			publisher, err := publisherFromBaseURL(config.GetBaseUrl())
			if err != nil {
				return err
			}

			pkg := packageInit{
				Dir:        dir,
				Name:       name,
				Version:    defaultVersion,
				Publisher:  publisher,
				CLIVersion: cmd.Root().Version,
			}
			if err := createPackageStructure(pkg); err != nil {
				if created {
					_ = os.RemoveAll(dir)
				}
				return err
			}

			printDir(cmd.OutOrStdout(), dir, 0)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Successfully created marketplace package '%s'.\n", name)
			return nil
		},
	}

	return cmd
}

// resolveInitTarget maps the init argument to a directory and the title stored in metadata.
// "." means the current directory. A directory that does not exist yet must use a plain title.
func resolveInitTarget(target string) (dir, name string, created bool, err error) {
	if target == "." || target == "./" {
		dir = "."
	} else {
		dir = filepath.Clean(target)
	}

	abs, absErr := filepath.Abs(dir)
	if absErr != nil {
		return "", "", false, absErr
	}
	name = filepath.Base(abs)
	if name == "." || name == string(filepath.Separator) {
		name = abs
	}

	info, statErr := os.Stat(dir)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			if err := checkPathSegment("package name", name); err != nil {
				return "", "", false, err
			}
			return dir, name, true, nil
		}
		return "", "", false, statErr
	}
	if !info.IsDir() {
		return "", "", false, fmt.Errorf("%s exists and is not a directory", dir)
	}
	if err := checkPathSegment("package name", name); err != nil {
		name = abs
	}
	return dir, name, false, nil
}

// confirmInitDir prompts before writing when the directory already contains files or folders.
// Dot entries count, so .git or .gitignore still requires a yes. A missing or empty directory skips the prompt.
func confirmInitDir(in io.Reader, out io.Writer, dir string) error {
	nonEmpty, err := dirHasEntries(dir)
	if err != nil || !nonEmpty {
		return err
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	ok, err := readInitYesNo(in, out, fmt.Sprintf("Initialize a marketplace package into %s? This directory is not empty", abs))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("initialization cancelled, %s was left unchanged", abs)
	}
	return nil
}

// dirHasEntries is true when dir exists and has at least one entry. Dot entries count.
func dirHasEntries(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) > 0, nil
}

// readInitYesNo reads one answer. Only y or yes continues. A blank line or EOF does not.
func readInitYesNo(in io.Reader, out io.Writer, question string) (bool, error) {
	if in == nil {
		in = strings.NewReader("")
	}
	_, _ = fmt.Fprintf(out, "%s [y/N]: ", question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// assertInitTargetWritable rejects an existing directory when scaffold files would be overwritten.
// An empty assets/ directory is allowed. Other files, including VCS metadata, stay where they are.
func assertInitTargetWritable(dir string) error {
	for _, name := range initBootstrapFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("refusing to initialize %s: %s already exists", dir, name)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	assetsPath := filepath.Join(dir, assetsDirName)
	info, err := os.Stat(assetsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to initialize %s: %s exists and is not a directory", dir, assetsDirName)
	}
	entries, err := os.ReadDir(assetsPath)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("refusing to initialize %s: %s/ is not empty", dir, assetsDirName)
	}
	return nil
}

func createPackageStructure(pkg packageInit) error {
	root := pkg.Dir
	if root == "" {
		root = pkg.Name
	}

	if err := createDir(root); err != nil {
		return err
	}

	if err := createDir(filepath.Join(root, assetsDirName)); err != nil {
		return err
	}

	metadata := newDefaultMetadata(pkg)
	if err := writeJSON(filepath.Join(root, metadataJsonName), metadata); err != nil {
		return err
	}

	if err := createFile(filepath.Join(root, manifestLockJsonName), nil); err != nil {
		return err
	}

	templateData := packageTemplateData{
		PackageName: pkg.Name,
		Publisher:   pkg.Publisher,
		Version:     pkg.Version,
	}

	if err := copyTemplate(templates, readmeTemplatePath, filepath.Join(root, readmeFileName), templateData); err != nil {
		return err
	}

	if err := copyTemplate(templates, changelogTemplatePath, filepath.Join(root, changelogFileName), templateData); err != nil {
		return err
	}

	return nil
}

func publisherFromBaseURL(baseURL string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return "", fmt.Errorf("unable to determine publisher: no base URL configured (set %s or configure an environment with 'sail env create')", sailBaseURLEnvVar)
	}

	baseURL = strings.TrimPrefix(baseURL, "https://")
	baseURL = strings.TrimPrefix(baseURL, "http://")

	host := strings.SplitN(baseURL, "/", 2)[0]
	publisher := strings.SplitN(host, ".", 2)[0]
	if publisher == "" {
		return "", fmt.Errorf("unable to determine publisher from base URL %q", baseURL)
	}

	return publisher, nil
}
