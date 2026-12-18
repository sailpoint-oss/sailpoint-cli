// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"archive/zip"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed build.md
var buildHelp string

// fixedModTime is the zip epoch so identical contents produce an identical digest.
var fixedModTime = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

type buildResult struct {
	artifactPath string
	digest       string
	size         int64
}

func newBuildCommand() *cobra.Command {
	help := util.ParseHelp(buildHelp)

	var outputDir string

	cmd := &cobra.Command{
		Use:     nameBuild + " [package-dir]",
		Short:   "Build a zip artifact for a marketplace package",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			packageDir := "."
			if len(args) > 0 {
				packageDir = args[0]
			}

			result, err := runBuild(packageDir, outputDir)
			if err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Built %s (%d bytes, SHA-256 %s)\n",
				result.artifactPath, result.size, result.digest)
			return nil
		},
	}

	cmd.Flags().StringVar(&outputDir, "output-dir", "", "directory to write the zip artifact (default: package directory)")

	return cmd
}

// runBuild zips the package, computes SHA-256 of the artifact, and updates local metadata.json.
func runBuild(packageDir, outputDir string) (buildResult, error) {
	packageDir = filepath.Clean(packageDir)
	if err := validateInitializedPackage(packageDir); err != nil {
		return buildResult{}, err
	}

	meta, err := loadMetadata(packageDir)
	if err != nil {
		return buildResult{}, err
	}
	if strings.TrimSpace(meta.Version) == "" {
		return buildResult{}, fmt.Errorf("metadata version is required to build the package artifact")
	}

	if outputDir == "" {
		outputDir = packageDir
	}
	outputDir = filepath.Clean(outputDir)

	meta.Integrity.Algorithm = "SHA-256"

	zipMeta := meta
	zipMeta.Integrity.Digest = placeholderDigest

	// Refuse to package files that were not explicitly recorded by add, and refuse stale
	// lock entries whose files are no longer present. Recorded assets that pin no files yet
	// take the files found on disk.
	discovered, err := collectManifestAssets(packageDir)
	if err != nil {
		return buildResult{}, err
	}
	if len(discovered) == 0 {
		return buildResult{}, errNoPackagedAssets
	}
	if err := validateMarketplaceItemCount(len(discovered)); err != nil {
		return buildResult{}, err
	}
	zipManifest, err := loadManifest(packageDir)
	if err != nil {
		return buildResult{}, fmt.Errorf("load required %s: %w", manifestLockJsonName, err)
	}
	pinnedAssets, err := reconcileManifestAssets(zipManifest.Assets, discovered)
	if err != nil {
		return buildResult{}, err
	}
	zipManifest.Assets = pinnedAssets
	if err := validateMarketplaceExpandedSize(packageDir, pinnedAssets); err != nil {
		return buildResult{}, err
	}
	if err := stampManifestAssets(packageDir, &zipManifest); err != nil {
		return buildResult{}, err
	}
	zipManifest.PackageID = zipMeta.PackageID
	zipManifest.Version = zipMeta.Version
	zipManifest.Publisher = zipMeta.Publisher
	if zipManifest.BuiltAt.IsZero() {
		zipManifest.BuiltAt = time.Now().UTC().Truncate(time.Second)
	}
	zipManifest.SHA256 = ""
	if err := saveManifest(packageDir, zipManifest); err != nil {
		return buildResult{}, err
	}

	artifactPath, digest, size, err := buildPackageArtifact(packageDir, outputDir, zipMeta)
	if err != nil {
		return buildResult{}, err
	}

	meta.Integrity.Digest = digest
	if err := saveMetadata(packageDir, meta); err != nil {
		return buildResult{}, err
	}
	zipManifest.SHA256 = digest
	if err := saveManifest(packageDir, zipManifest); err != nil {
		return buildResult{}, err
	}
	// TODO(PLTTM-5): sign artifact with tenant private key when signing contract is defined.

	return buildResult{
		artifactPath: artifactPath,
		digest:       digest,
		size:         size,
	}, nil
}

// artifactFileName is fixed so renaming the catalogue listing does not change the archive.
const artifactFileName = "package.zip"

func buildPackageArtifact(packageDir, outputDir string, meta Metadata) (artifactPath, digest string, size int64, err error) {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", "", 0, err
	}

	artifactPath = filepath.Join(outputDir, artifactFileName)
	files, err := collectArtifactFiles(packageDir)
	if err != nil {
		return "", "", 0, err
	}

	zipFile, err := os.Create(artifactPath)
	if err != nil {
		return "", "", 0, err
	}
	defer zipFile.Close()

	zw := zip.NewWriter(zipFile)
	for _, rel := range files {
		// Fixed mod-time (and sorted file order from collectArtifactFiles) keep the archive
		// identical for identical inputs.
		hdr := &zip.FileHeader{
			Name:     filepath.ToSlash(rel),
			Method:   zip.Deflate,
			Modified: fixedModTime,
		}

		w, createErr := zw.CreateHeader(hdr)
		if createErr != nil {
			zw.Close()
			return "", "", 0, createErr
		}

		var copyErr error
		if rel == metadataJsonName {
			var data []byte
			data, copyErr = marshalJSON(meta)
			if copyErr == nil {
				_, copyErr = w.Write(data)
			}
		} else {
			abs := filepath.Join(packageDir, rel)
			var in *os.File
			in, copyErr = os.Open(abs)
			if copyErr == nil {
				_, copyErr = io.Copy(w, in)
				_ = in.Close()
			}
		}
		if copyErr != nil {
			zw.Close()
			return "", "", 0, copyErr
		}
	}

	if err := zw.Close(); err != nil {
		return "", "", 0, err
	}
	if err := zipFile.Close(); err != nil {
		return "", "", 0, err
	}

	info, err := os.Stat(artifactPath)
	if err != nil {
		return "", "", 0, err
	}
	size = info.Size()
	if err := validateMarketplaceArtifactSize(size); err != nil {
		_ = os.Remove(artifactPath)
		return "", "", 0, err
	}

	sum, err := sha256File(artifactPath)
	if err != nil {
		return "", "", 0, err
	}
	return artifactPath, sum, size, nil
}

func collectArtifactFiles(packageDir string) ([]string, error) {
	files := []string{metadataJsonName, manifestLockJsonName, readmeFileName, changelogFileName}

	assetCount := 0
	assetsPath := filepath.Join(packageDir, assetsDirName)
	err := filepath.WalkDir(assetsPath, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".zip") {
			return nil
		}

		rel, relErr := filepath.Rel(packageDir, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, rel)
		assetCount++
		return nil
	})
	if err != nil {
		return nil, err
	}

	if assetCount == 0 {
		return nil, errNoPackagedAssets
	}

	questions := filepath.Join(packageDir, installDirName, questionsJSONName)
	if info, statErr := os.Stat(questions); statErr == nil && !info.IsDir() {
		files = append(files, filepath.ToSlash(filepath.Join(installDirName, questionsJSONName)))
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return nil, statErr
	}

	// Sort for a deterministic archive layout (see fixedModTime).
	sort.Strings(files)
	return files, nil
}

func validateMarketplaceExpandedSize(packageDir string, assets []ManifestAsset) error {
	var total int64
	seen := map[string]struct{}{}
	for _, asset := range assets {
		for _, file := range asset.Files {
			if _, exists := seen[file]; exists {
				continue
			}
			seen[file] = struct{}{}

			info, err := os.Stat(filepath.Join(packageDir, filepath.FromSlash(file)))
			if err != nil {
				return err
			}
			total += info.Size()
			if total > maxMarketplaceArtifactBytes {
				return fmt.Errorf("expanded marketplace assets are %d bytes, maximum is %d bytes", total, maxMarketplaceArtifactBytes)
			}
		}
	}
	return nil
}
