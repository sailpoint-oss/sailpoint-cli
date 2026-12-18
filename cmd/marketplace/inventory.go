// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Inventories a package's assets/ tree into normalized content entries for diffing. The derived
// assetPath, objectType, and digest must match those a published version reports, so a local and a
// published side line up; a golden test locks this format. manifest.lock.json is intentionally not
// read here, so the inventory reflects actual on-disk content, including unbuilt edits.

const (
	assetsPrefix = assetsDirName + "/"

	// Per-file and whole-walk byte budgets, so an oversize file is skipped rather than hashed.
	maxAssetBytes int64 = 5 << 20
	maxTotalBytes int64 = 64 << 20

	// maxPluginFiles caps one plugin's file list; extras are dropped.
	maxPluginFiles = 256
)

// objectTypeByFolder maps a folder under assets/ to its objectType. Folders are plural and must match
// the folders `add` writes and the installer reads; the mapping is explicit and must stay in sync with
// the published-contents format. An unknown folder is skipped.
var objectTypeByFolder = map[string]string{
	"transforms": "TRANSFORM",
	"workflows":  "WORKFLOW",
	"forms":      "FORM_DEFINITION",
	"rules":      "RULE",
	"policies":   "POLICY",
	"widgets":    "WIDGET",
}

// errNoInventoriedAssets reports a package directory with no recognizable assets/ tree.
var errNoInventoriedAssets = errors.New("no recognized assets")

// inventoryLocalAssets walks dir/assets/ and returns one contentEntry per logical asset, sorted by
// asset path. Domain objects are one entry per file; each assets/ui-plugins/<dir> is one entry
// carrying its files. assetPath is relative to assets/ (no prefix); every digest is "sha256:"+hex.
func inventoryLocalAssets(dir string) ([]contentEntry, error) {
	assetsRoot := filepath.Join(dir, assetsDirName)
	if info, err := os.Stat(assetsRoot); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("no %s/ directory found at %s", assetsDirName, dir)
	}

	var (
		contents []contentEntry
		plugins  = map[string]*localPlugin{}
		budget   = maxTotalBytes
	)

	walkErr := filepath.WalkDir(assetsRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}

		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return relErr
		}
		name := filepath.ToSlash(rel)
		if !safeAssetName(name) || !strings.HasPrefix(name, assetsPrefix) {
			return nil
		}

		relative := strings.TrimPrefix(name, assetsPrefix)
		folder, remainder, nested := strings.Cut(relative, "/")
		if !nested || remainder == "" {
			// A loose file directly under assets/ belongs to no type folder.
			return nil
		}

		if folder == uiPluginAssetFolder {
			directory, filePath, ok := strings.Cut(remainder, "/")
			if !ok || filePath == "" {
				return nil
			}
			data, readErr := readAssetFile(p, &budget)
			if readErr != nil {
				return nil
			}
			assetPath := path.Join(uiPluginAssetFolder, directory)
			plugin := plugins[assetPath]
			if plugin == nil {
				plugin = &localPlugin{}
				plugins[assetPath] = plugin
			}
			plugin.files = append(plugin.files, subFile{Path: filePath, Digest: contentDigest(data)})
			if filePath == uiPluginConfigFileName {
				plugin.manifest = data
			}
			return nil
		}

		objectType, known := objectTypeByFolder[folder]
		if !known {
			return nil
		}
		data, readErr := readAssetFile(p, &budget)
		if readErr != nil {
			return nil
		}
		contents = append(contents, contentEntry{
			ObjectType: objectType,
			AssetPath:  relative,
			Name:       domainAssetName(data, relative),
			Digest:     contentDigest(data),
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	for assetPath, plugin := range plugins {
		contents = append(contents, plugin.entry(assetPath))
	}
	if len(contents) == 0 {
		return nil, errNoInventoriedAssets
	}

	sort.Slice(contents, func(i, j int) bool { return contents[i].AssetPath < contents[j].AssetPath })
	return contents, nil
}

// localPlugin accumulates one plugin directory's files during the walk.
type localPlugin struct {
	files    []subFile
	manifest []byte
}

// entry folds a plugin directory into one UI_PLUGIN asset whose digest rolls up its files'
// (path, digest) pairs, so identical plugins hash identically.
func (p *localPlugin) entry(assetPath string) contentEntry {
	files := p.files
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(files) > maxPluginFiles {
		files = files[:maxPluginFiles]
	}

	rollup := sha256.New()
	for _, file := range files {
		fmt.Fprintf(rollup, "%s\x00%s\n", file.Path, file.Digest)
	}

	return contentEntry{
		ObjectType: "UI_PLUGIN",
		AssetPath:  assetPath,
		Name:       pluginDisplayName(p.manifest, assetPath),
		Digest:     "sha256:" + hex.EncodeToString(rollup.Sum(nil)),
		Files:      files,
	}
}

// pluginDisplayName reads manifest.name["en"] from sp-ui-plugin.json, falling back to the directory
// name (which equals manifest.alias).
func pluginDisplayName(manifest []byte, assetPath string) string {
	directory := path.Base(assetPath)
	if manifest == nil {
		return directory
	}
	var doc struct {
		Manifest struct {
			Name map[string]string `json:"name"`
		} `json:"manifest"`
	}
	if err := json.Unmarshal(manifest, &doc); err != nil {
		return directory
	}
	if name := doc.Manifest.Name["en"]; name != "" {
		return name
	}
	return directory
}

// domainAssetName is the display name from a domain object's JSON. The filename is a UUID, so the
// name cannot come from the path; an unparseable file still yields an entry keyed on path + digest.
func domainAssetName(data []byte, assetPath string) string {
	var asset struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &asset); err != nil || asset.Name == "" {
		return path.Base(assetPath)
	}
	return asset.Name
}

// readAssetFile reads one file under a per-file and whole-walk byte budget, so an oversize file is
// skipped consistently.
func readAssetFile(absPath string, budget *int64) ([]byte, error) {
	limit := maxAssetBytes
	if *budget < limit {
		limit = *budget
	}
	if limit <= 0 {
		return nil, errors.New("assets exceed the total read budget")
	}

	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	*budget -= int64(len(data))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}

// contentDigest is the digest format used across a diff: sha256 over the file bytes, "sha256:"-prefixed.
func contentDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// safeAssetName rejects any name that is not the one canonical spelling of a relative,
// slash-separated path, blocking path traversal and duplicate keys.
func safeAssetName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" {
		return false
	}
	return path.Clean(trimmed) == trimmed
}
