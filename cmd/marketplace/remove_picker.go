// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

// removePickerConfig lists the assets in the package for `remove --interactive`. It reads the
// same merged view of manifest.lock.json and assets/ that runRemove matches against, so every
// row is an asset that remove can find. Only types with assets get a tab. count is the
// number of assets.
func removePickerConfig(packageDir string) (cfg pickerConfig, count int, err error) {
	// init writes an empty lock, and nothing has been added yet. runRemove cannot work on
	// an empty lock either, so this is a package with nothing to remove.
	if data, readErr := os.ReadFile(filepath.Join(packageDir, manifestLockJsonName)); readErr == nil &&
		len(strings.TrimSpace(string(data))) == 0 {
		return pickerConfig{}, 0, nil
	}

	manifest, err := loadManifest(packageDir)
	if err != nil {
		return pickerConfig{}, 0, err
	}
	candidates, err := manifestAssetsForRemove(packageDir, manifest)
	if err != nil {
		return pickerConfig{}, 0, err
	}

	byType := make(map[string][]listedObject)
	for i := range candidates {
		asset := candidates[i]
		apiType := marketplaceTypeForAPI(asset.MarketplaceType)
		byType[apiType] = append(byType[apiType], removeListedObject(asset))
	}

	cfg = pickerConfig{
		listers: make(map[string]objectLister),
		action:  "remove",
		source:  "the package",
	}
	for _, ot := range objectTypes {
		objects := byType[ot.APIType]
		if len(objects) == 0 {
			continue
		}
		cfg.types = append(cfg.types, ot)
		cfg.listers[ot.APIType] = func(_ context.Context, _ client.Client, emit func([]listedObject)) (bool, error) {
			emit(objects)
			return false, nil
		}
		count += len(objects)
	}
	return cfg, count, nil
}

// removeListedObject is the picker row for one package asset. The row id is the asset's
// path, which is unique in the package, and the row carries the asset itself.
func removeListedObject(asset ManifestAsset) listedObject {
	path := strings.TrimSpace(asset.Path)
	id := path
	if id == "" {
		id = removeAssetKey(asset)
	}
	name := strings.TrimSpace(asset.Name)
	if name == "" {
		name = strings.TrimSpace(asset.ID)
	}
	if name == "" {
		name = id
	}
	return listedObject{ID: id, Name: name, Description: path, asset: &asset}
}

// confirmRemove asks before the picked objects move to .trash/. Only "y" or "yes" confirms.
func confirmRemove(in io.Reader, out io.Writer, count int) bool {
	_, _ = fmt.Fprintf(out, "Move the %d picked object(s) to %s/? [y/N]: ", count, trashDirName)
	line, _ := bufio.NewReader(in).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}
