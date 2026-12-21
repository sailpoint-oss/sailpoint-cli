// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// packageItems counts the items build will find in a package, so add can refuse to go over
// maxMarketplaceItems before it writes anything. An item is one asset file or one UI plugin
// folder, the same unit validateMarketplaceItemCount counts.
type packageItems struct {
	// existing is the number of items already in the package.
	existing int
	keys     map[string]bool
	// refs holds the folder and id, and the folder and name, of every existing file asset, so an
	// id or name that is already in the package is not counted twice.
	refs map[string]bool
}

// newPackageItems reads the items already on disk in packageDir.
func newPackageItems(packageDir string) (*packageItems, error) {
	assets, err := discoverManifestAssets(packageDir)
	if err != nil {
		return nil, err
	}
	items := &packageItems{keys: map[string]bool{}, refs: map[string]bool{}}
	for _, a := range assets {
		if a.Alias != "" {
			items.add(aliasItemKey(a.Alias))
			continue
		}
		items.add(fileItemKey(a.Path))
		folder := path.Base(path.Dir(a.Path))
		items.refs[folder+"\x00"+a.ID] = true
		items.refs[folder+"\x00"+a.Name] = true
	}
	items.existing = len(items.keys)
	return items, nil
}

func (p *packageItems) add(key string) { p.keys[key] = true }

// newRefs counts the explicit ids and names in types that are not already in the package.
// Empty lists ("*") count nothing until the export resolves them.
func (p *packageItems) newRefs(types map[string][]string) int {
	n := 0
	for apiType, refs := range types {
		folder, err := folderForAPIType(apiType)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, ref := range refs {
			key := folder + "\x00" + ref
			if seen[key] || p.refs[key] {
				continue
			}
			seen[key] = true
			n++
		}
	}
	return n
}

// checkLimit returns an error when the planned items plus pending would exceed
// maxMarketplaceItems. pending counts items that have no key yet.
func (p *packageItems) checkLimit(pending int) error {
	total := len(p.keys) + pending
	if total <= maxMarketplaceItems {
		return nil
	}
	return fmt.Errorf("this add would bring the package to %d items, and a package can hold at most %d (it has %d now). Nothing was added. Add fewer objects, or run '%s' to make room",
		total, maxMarketplaceItems, p.existing, cmdRemove)
}

// exportItemKeys returns the item key of every object in resp, at the path writeResults writes it.
func exportItemKeys(resp *exportResponse) ([]string, error) {
	var keys []string
	for _, res := range resp.Results {
		folder, err := folderForAPIType(res.ObjectType)
		if err != nil {
			return nil, err
		}
		marketplaceType := marketplaceTypeForAPI(res.ObjectType)
		for i, obj := range res.Objects {
			name := exportedFileName(obj, marketplaceType, i)
			keys = append(keys, fileItemKey(path.Join(assetsDirName, folder, name+".json")))
		}
	}
	return keys, nil
}

// uiPluginItemKey is the item key of a UI plugin workspace: its alias, or the workspace path when
// the alias cannot be read yet, so it still counts as one item.
func uiPluginItemKey(workspacePath string) string {
	if ws, _, err := loadUIPluginWorkspace(workspacePath); err == nil {
		if alias := strings.TrimSpace(ws.Manifest.Alias); alias != "" {
			return aliasItemKey(alias)
		}
	}
	return "workspace\x00" + filepath.Clean(workspacePath)
}

func aliasItemKey(alias string) string { return "alias\x00" + alias }

func fileItemKey(rel string) string { return "path\x00" + filepath.ToSlash(rel) }
