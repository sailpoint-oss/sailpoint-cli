// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// isTrashRelativePath is true when rel is inside the package .trash directory.
func isTrashRelativePath(rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" {
		return false
	}
	if rel == trashDirName || strings.HasPrefix(rel, trashDirName+"/") {
		return true
	}
	return strings.Contains(rel, "/"+trashDirName+"/") || strings.HasSuffix(rel, "/"+trashDirName)
}

// uniqueTrashPath returns dest when that path is free, or dest with a unix timestamp prefix when it is not.
func uniqueTrashPath(dest string) string {
	if _, err := os.Stat(dest); err != nil {
		if os.IsNotExist(err) {
			return dest
		}
	}
	return filepath.Join(filepath.Dir(dest), fmt.Sprintf("%d-%s", time.Now().Unix(), filepath.Base(dest)))
}

// trashPackageRelativePath moves rel under .trash, keeping the same path under that directory.
func trashPackageRelativePath(packageDir string, rel string) error {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" || isTrashRelativePath(rel) {
		return nil
	}

	src := filepath.Join(packageDir, filepath.FromSlash(rel))
	if _, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", rel, err)
	}

	trashRoot := filepath.Join(packageDir, trashDirName)
	if err := os.MkdirAll(trashRoot, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", trashDirName, err)
	}

	dest := uniqueTrashPath(filepath.Join(trashRoot, filepath.FromSlash(rel)))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("create trash parent for %s: %w", rel, err)
	}
	if err := os.Rename(src, dest); err != nil {
		return fmt.Errorf("move %s to trash: %w", rel, err)
	}
	return nil
}

// trashManifestAssetFiles moves the asset's files or plugin folder into .trash.
func trashManifestAssetFiles(packageDir string, asset ManifestAsset) error {
	if asset.Alias != "" {
		rootRel := filepath.ToSlash(asset.Path)
		if rootRel == "" || !strings.HasPrefix(rootRel, assetsDirName+"/") {
			rootRel = filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, asset.Alias))
		}
		return trashPackageRelativePath(packageDir, rootRel)
	}

	removed := make(map[string]bool)
	for _, rel := range asset.Files {
		rel = filepath.ToSlash(rel)
		if rel == "" || removed[rel] {
			continue
		}
		removed[rel] = true
		if err := trashPackageRelativePath(packageDir, rel); err != nil {
			return err
		}
	}
	if len(removed) == 0 && asset.Path != "" {
		return trashPackageRelativePath(packageDir, asset.Path)
	}
	return nil
}
