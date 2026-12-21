// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const lockfileVersion = 1

// Manifest is the pinned artifact list in manifest.lock.json.
type Manifest struct {
	LockfileVersion   int    `json:"lockfileVersion"`
	PackageID         string `json:"packageId"`
	Version           string `json:"version"`
	Publisher         string `json:"publisher"`
	PublisherTenantID string `json:"publisherTenantId,omitempty"`
	// BuiltAt must be RFC 3339.
	BuiltAt time.Time `json:"builtAt"`
	// SHA256 is the zip digest. Empty inside the zip; filled on the package copy after build.
	SHA256 string          `json:"sha256"`
	Assets []ManifestAsset `json:"assets"`
}

// ManifestAsset is one pinned entry in a Manifest.
type ManifestAsset struct {
	MarketplaceType string `json:"marketplaceType"`
	SourceSRN       string `json:"sourceSrn,omitempty"`
	Name            string `json:"name"`
	// Alias is the UI plugin folder name under assets/ui-plugins/.
	Alias         string   `json:"alias,omitempty"`
	Path          string   `json:"path,omitempty"`
	SHA256        string   `json:"sha256,omitempty"`
	NativeVersion string   `json:"nativeVersion,omitempty"`
	ID            string   `json:"-"` // publisher object id; used for sourceSrn, not written to disk
	Files         []string `json:"-"` // in-memory paths for reconcile; lock stores path + sha256
}

func newManifest(meta Metadata, assets []ManifestAsset, now time.Time) Manifest {
	if assets == nil {
		assets = []ManifestAsset{}
	}
	tenantID, _ := resolvePublisherTenantID("")
	return Manifest{
		LockfileVersion:   lockfileVersion,
		PackageID:         meta.PackageID,
		Version:           meta.Version,
		Publisher:         meta.Publisher,
		PublisherTenantID: tenantID,
		BuiltAt:           now.UTC().Truncate(time.Second),
		Assets:            assets,
	}
}

// loadManifest reads manifest.lock.json. An empty file (from init) is an error.
func loadManifest(dir string) (Manifest, error) {
	path := filepath.Join(dir, manifestLockJsonName)
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", manifestLockJsonName, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return Manifest{}, fmt.Errorf("%s is empty", manifestLockJsonName)
	}

	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse %s: %w", manifestLockJsonName, err)
	}
	return m, nil
}

func saveManifest(dir string, m Manifest) error {
	if m.Assets == nil {
		m.Assets = []ManifestAsset{}
	}
	return writeJSON(filepath.Join(dir, manifestLockJsonName), m)
}

// manifestAssetKey identifies an asset across rebuilds: alias for UI plugins, otherwise sourceSrn id, then name.
func manifestAssetKey(a ManifestAsset) string {
	switch {
	case a.Alias != "":
		return a.MarketplaceType + "\x00alias\x00" + a.Alias
	case a.ID != "" || identifierFromSourceSRN(a.SourceSRN) != "":
		return a.MarketplaceType + "\x00id\x00" + assetIdentifier(a)
	default:
		return a.MarketplaceType + "\x00name\x00" + a.Name
	}
}

// manifestAssetPathKey groups lock and on-disk views of the same file or plugin folder.
func manifestAssetPathKey(a ManifestAsset) string {
	if a.Alias != "" {
		return a.MarketplaceType + "\x00alias\x00" + a.Alias
	}
	path := filepath.ToSlash(strings.TrimSpace(a.Path))
	if path != "" {
		return a.MarketplaceType + "\x00path\x00" + path
	}
	if len(a.Files) == 1 {
		return a.MarketplaceType + "\x00path\x00" + filepath.ToSlash(a.Files[0])
	}
	return ""
}

// mergeManifestAssetFields copies filled identity, path, and hash fields from src onto dst.
func mergeManifestAssetFields(dst, src ManifestAsset) ManifestAsset {
	if src.ID != "" {
		dst.ID = src.ID
	}
	if src.Name != "" {
		dst.Name = src.Name
	}
	if src.Alias != "" {
		dst.Alias = src.Alias
	}
	if src.Path != "" {
		dst.Path = src.Path
	}
	if src.SHA256 != "" {
		dst.SHA256 = src.SHA256
	}
	if src.SourceSRN != "" {
		dst.SourceSRN = src.SourceSRN
	}
	if src.NativeVersion != "" {
		dst.NativeVersion = src.NativeVersion
	}
	if len(src.Files) > 0 {
		dst.Files = src.Files
	}
	return dst
}

func sortManifestAssets(assets []ManifestAsset) {
	for i := range assets {
		sort.Strings(assets[i].Files)
	}
	sort.Slice(assets, func(i, j int) bool {
		if assets[i].MarketplaceType != assets[j].MarketplaceType {
			return assets[i].MarketplaceType < assets[j].MarketplaceType
		}
		if assets[i].Alias != assets[j].Alias {
			return assets[i].Alias < assets[j].Alias
		}
		return assets[i].Name < assets[j].Name
	})
}

// recordManifestAssets merges newly added assets into manifest.lock.json.
func recordManifestAssets(dir string, meta Metadata, added []ManifestAsset, now time.Time) error {
	if len(added) == 0 {
		return nil
	}

	manifest, err := loadManifest(dir)
	if err != nil {
		manifest = newManifest(meta, nil, now)
	}

	known := make(map[string]int, len(manifest.Assets))
	for i, a := range manifest.Assets {
		known[manifestAssetKey(a)] = i
	}

	for _, a := range added {
		key := manifestAssetKey(a)
		if i, ok := known[key]; ok {
			if a.ID != "" {
				manifest.Assets[i].ID = a.ID
			}
			if a.Name != "" {
				manifest.Assets[i].Name = a.Name
			}
			if a.Alias != "" {
				manifest.Assets[i].Alias = a.Alias
			}
			if a.Path != "" {
				manifest.Assets[i].Path = a.Path
			}
			if a.SHA256 != "" {
				manifest.Assets[i].SHA256 = a.SHA256
			}
			if a.SourceSRN != "" {
				manifest.Assets[i].SourceSRN = a.SourceSRN
			}
			if a.NativeVersion != "" {
				manifest.Assets[i].NativeVersion = a.NativeVersion
			}
			if len(a.Files) > 0 {
				manifest.Assets[i].Files = a.Files
			}
			continue
		}
		manifest.Assets = append(manifest.Assets, a)
		known[key] = len(manifest.Assets) - 1
	}

	if err := stampManifestAssets(dir, &manifest); err != nil {
		return err
	}
	sortManifestAssets(manifest.Assets)
	return saveManifest(dir, manifest)
}

// removeManifestAssets drops removed entries from manifest.lock.json.
func removeManifestAssets(dir string, manifest Manifest, removed []ManifestAsset) error {
	if len(removed) == 0 {
		return nil
	}

	dropKeys := make(map[string]bool, len(removed))
	dropPaths := make(map[string]bool, len(removed))
	for _, asset := range removed {
		dropKeys[manifestAssetKey(asset)] = true
		if pathKey := manifestAssetPathKey(asset); pathKey != "" {
			dropPaths[pathKey] = true
		}
	}

	var kept []ManifestAsset
	for _, asset := range manifest.Assets {
		if dropKeys[manifestAssetKey(asset)] {
			continue
		}
		if pathKey := manifestAssetPathKey(asset); pathKey != "" && dropPaths[pathKey] {
			continue
		}
		kept = append(kept, asset)
	}
	manifest.Assets = kept
	sortManifestAssets(manifest.Assets)
	return saveManifest(dir, manifest)
}

// collectManifestAssets derives lock entries from files under assets/.
func collectManifestAssets(packageDir string) ([]ManifestAsset, error) {
	assets, err := discoverManifestAssets(packageDir)
	if err != nil {
		return nil, err
	}
	m := Manifest{Assets: assets}
	if err := stampManifestAssets(packageDir, &m); err != nil {
		return nil, err
	}
	return m.Assets, nil
}

// discoverManifestAssets lists the assets on disk, one per file or UI plugin folder, without
// hashing them or resolving sourceSrn.
func discoverManifestAssets(packageDir string) ([]ManifestAsset, error) {
	assetsRoot := filepath.Join(packageDir, assetsDirName)
	typeDirs, err := os.ReadDir(assetsRoot)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", assetsDirName, err)
	}

	var assets []ManifestAsset
	for _, typeDir := range typeDirs {
		if !typeDir.IsDir() || strings.HasPrefix(typeDir.Name(), ".") {
			continue
		}

		apiType := apiTypeForFolder(typeDir.Name())
		if typeDir.Name() == uiPluginAssetFolder {
			pluginAssets, err := collectUIPluginManifestAssets(filepath.Join(assetsRoot, typeDir.Name()), apiType)
			if err != nil {
				return nil, err
			}
			assets = append(assets, pluginAssets...)
			continue
		}

		entries, err := os.ReadDir(filepath.Join(assetsRoot, typeDir.Name()))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", filepath.Join(assetsDirName, typeDir.Name()), err)
		}
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			// File stem is the id when the object JSON has none.
			stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
			id, name := identityFromAssetFile(filepath.Join(assetsRoot, typeDir.Name(), entry.Name()))
			if id == "" {
				id = stem
			}
			if name == "" {
				name = stem
			}
			rel := filepath.ToSlash(filepath.Join(assetsDirName, typeDir.Name(), entry.Name()))
			assets = append(assets, ManifestAsset{
				MarketplaceType: apiType,
				ID:              id,
				Name:            name,
				Path:            rel,
				Files:           []string{rel},
			})
		}
	}

	sortManifestAssets(assets)
	return assets, nil
}

// collectUIPluginManifestAssets reads one lock entry per alias folder.
func collectUIPluginManifestAssets(pluginsRoot, apiType string) ([]ManifestAsset, error) {
	aliasDirs, err := os.ReadDir(pluginsRoot)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", pluginsRoot, err)
	}

	var assets []ManifestAsset
	for _, aliasDir := range aliasDirs {
		if !aliasDir.IsDir() || strings.HasPrefix(aliasDir.Name(), ".") {
			continue
		}

		alias := aliasDir.Name()
		name := alias
		if ws, _, err := loadUIPluginWorkspace(filepath.Join(pluginsRoot, alias)); err == nil {
			name = ws.displayName(alias)
		}

		files, err := pluginAssetFiles(filepath.Join(pluginsRoot, alias), alias)
		if err != nil {
			return nil, err
		}
		assets = append(assets, ManifestAsset{
			MarketplaceType: apiType,
			Name:            name,
			Alias:           alias,
			Path:            filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, alias)),
			Files:           files,
		})
	}
	return assets, nil
}

func pluginAssetFiles(pluginRoot, alias string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(pluginRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != pluginRoot && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(strings.ToLower(d.Name()), ".zip") {
			return nil
		}
		rel, relErr := filepath.Rel(pluginRoot, path)
		if relErr != nil {
			return relErr
		}
		files = append(files, filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, alias, rel)))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// reconcileManifestAssets pins lock entries to disk: every asset/ path must be recorded, every recorded asset must exist.
func reconcileManifestAssets(locked, discovered []ManifestAsset) ([]ManifestAsset, error) {
	lockedByKey := make(map[string]ManifestAsset, len(locked))
	for _, asset := range locked {
		key := manifestAssetKey(asset)
		if _, exists := lockedByKey[key]; exists {
			return nil, fmt.Errorf("%s records %s twice, so it is unclear which entry owns its files", manifestLockJsonName, describeManifestAsset(asset))
		}
		lockedByKey[key] = asset
	}

	var problems []string
	discoveredByKey := make(map[string]ManifestAsset, len(discovered))
	for _, asset := range discovered {
		key := manifestAssetKey(asset)
		if prev, exists := discoveredByKey[key]; exists {
			problems = append(problems, fmt.Sprintf("%s appears more than once under %s/%s%s",
				describeManifestAsset(asset), assetsDirName, formatFileList("files", prev.Files), formatFileList("also", asset.Files)))
			continue
		}
		discoveredByKey[key] = asset
	}

	pinned := make([]ManifestAsset, 0, len(discovered))
	for key, actual := range discoveredByKey {
		expected, ok := lockedByKey[key]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s is under %s/ but was never added to %s%s",
				describeManifestAsset(actual), assetsDirName, manifestLockJsonName, formatFileList("files on disk", actual.Files)))
			continue
		}
		switch {
		case len(expected.Files) == 0:
			expected.Files = actual.Files
		case !sameFiles(expected.Files, actual.Files):
			problems = append(problems, describeFileChanges(expected, actual))
			continue
		}
		if expected.Path == "" {
			expected.Path = actual.Path
		} else if actual.Path != "" && expected.Path != actual.Path {
			problems = append(problems, fmt.Sprintf("%s path %q does not match %s on disk",
				describeManifestAsset(expected), expected.Path, actual.Path))
			continue
		}
		if expected.SHA256 == "" {
			expected.SHA256 = actual.SHA256
		} else if actual.SHA256 != "" && expected.SHA256 != actual.SHA256 {
			problems = append(problems, fmt.Sprintf("%s has different content than %s recorded",
				describeManifestAsset(expected), manifestLockJsonName))
			continue
		}
		if expected.SourceSRN == "" {
			expected.SourceSRN = actual.SourceSRN
		}
		if expected.NativeVersion == "" {
			expected.NativeVersion = actual.NativeVersion
		}
		pinned = append(pinned, expected)
	}
	for key, asset := range lockedByKey {
		if _, ok := discoveredByKey[key]; !ok {
			problems = append(problems, fmt.Sprintf("%s is recorded in %s but its files are gone from %s/%s",
				describeManifestAsset(asset), manifestLockJsonName, assetsDirName, formatFileList("recorded files", asset.Files)))
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s no longer matches %s/:%s\n\nFor anything you meant to include, run '%s' with the matching flag, then build again.\nFor anything you meant to remove, run '%s' with the matching flag, then build again.",
			manifestLockJsonName, assetsDirName, formatAssetProblems(problems), cmdAdd, cmdRemove)
	}

	sortManifestAssets(pinned)
	return pinned, nil
}

// errNoPackagedAssets is returned when assets/ is empty.
var errNoPackagedAssets = fmt.Errorf("no artifacts found under %s/. Add objects with '%s' before building.", assetsDirName, cmdAdd)

// validateManifestAssets checks lock vs assets/ without writing.
func validateManifestAssets(locked, discovered []ManifestAsset) error {
	_, err := reconcileManifestAssets(locked, discovered)
	return err
}

func validatePackageAssetLock(packageDir string) error {
	discovered, err := collectManifestAssets(packageDir)
	if err != nil {
		return err
	}
	if len(discovered) == 0 {
		return errNoPackagedAssets
	}
	manifest, err := loadManifest(packageDir)
	if err != nil {
		return fmt.Errorf("load required %s: %w", manifestLockJsonName, err)
	}
	if err := validateManifestAssets(manifest.Assets, discovered); err != nil {
		return err
	}
	return validateLockIntegrity(packageDir, manifest, discovered)
}

func validateLockIntegrity(packageDir string, manifest Manifest, discovered []ManifestAsset) error {
	if manifest.LockfileVersion != 0 && manifest.LockfileVersion != lockfileVersion {
		return fmt.Errorf("%s lockfileVersion %d is not supported (expected %d)", manifestLockJsonName, manifest.LockfileVersion, lockfileVersion)
	}
	tenantID, err := resolvePublisherTenantID(manifest.PublisherTenantID)
	if err != nil {
		return err
	}
	discoveredByKey := make(map[string]ManifestAsset, len(discovered))
	for _, a := range discovered {
		discoveredByKey[manifestAssetKey(a)] = a
	}
	for _, asset := range manifest.Assets {
		ident := assetIdentifier(asset)
		if asset.SourceSRN == "" {
			return fmt.Errorf("%s %s is missing sourceSrn", manifestLockJsonName, describeManifestAsset(asset))
		}
		if err := validateSourceSRN(asset.SourceSRN, tenantID, asset.MarketplaceType, ident); err != nil {
			return fmt.Errorf("%s %s: %w", manifestLockJsonName, describeManifestAsset(asset), err)
		}
		if asset.Alias != "" {
			wantPath := filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, asset.Alias))
			if asset.Path != wantPath {
				return fmt.Errorf("%s UI plugin %q path must be %s", manifestLockJsonName, asset.Alias, wantPath)
			}
		}
		actual, ok := discoveredByKey[manifestAssetKey(asset)]
		if !ok {
			continue
		}
		if asset.SHA256 != "" && actual.SHA256 != "" && asset.SHA256 != actual.SHA256 {
			return fmt.Errorf("%s has different content than %s recorded", describeManifestAsset(asset), manifestLockJsonName)
		}
		if asset.Path != "" && actual.Path != "" && asset.Path != actual.Path {
			return fmt.Errorf("%s path %q does not match %s on disk", describeManifestAsset(asset), asset.Path, actual.Path)
		}
	}
	_ = packageDir
	return nil
}

func stampManifestAssets(packageDir string, m *Manifest) error {
	// Best-effort tenant resolution: add (and offline build) can run before login. When the
	// tenant id is unknown, sourceSrn is left blank here and enforced later at push/publish,
	// where validateLockIntegrity requires it. Hashes and nativeVersion are still pinned.
	tenantID, _ := resolvePublisherTenantID(m.PublisherTenantID)
	if tenantID != "" {
		m.PublisherTenantID = tenantID
	}
	if m.LockfileVersion == 0 {
		m.LockfileVersion = lockfileVersion
	}
	for i := range m.Assets {
		stamped, stampErr := stampManifestAsset(packageDir, tenantID, m.Assets[i])
		if stampErr != nil {
			return stampErr
		}
		m.Assets[i] = stamped
	}
	return nil
}

func stampManifestAsset(packageDir, tenantID string, a ManifestAsset) (ManifestAsset, error) {
	if a.Path == "" {
		if a.Alias != "" {
			a.Path = filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, a.Alias))
		} else if len(a.Files) == 1 {
			a.Path = a.Files[0]
		}
	}
	if a.Path != "" {
		sum, err := hashManifestAsset(packageDir, a)
		if err != nil {
			return a, err
		}
		a.SHA256 = sum
		if a.NativeVersion == "" && a.Alias == "" {
			a.NativeVersion = nativeVersionFromFile(filepath.Join(packageDir, filepath.FromSlash(a.Path)))
		}
	}
	ident, identErr := sourceSrnIdentifier(a)
	if identErr != nil {
		if tenantID != "" && a.MarketplaceType != "" {
			return a, identErr
		}
	} else if tenantID != "" && ident != "" && a.MarketplaceType != "" {
		srn, err := buildSourceSRN(tenantID, a.MarketplaceType, ident)
		if err != nil {
			return a, err
		}
		a.SourceSRN = srn
	}
	return a, nil
}

func hashManifestAsset(packageDir string, a ManifestAsset) (string, error) {
	abs := filepath.Join(packageDir, filepath.FromSlash(a.Path))
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", a.Path, err)
	}
	if !info.IsDir() {
		return sha256File(abs)
	}
	files := a.Files
	if len(files) == 0 {
		var listErr error
		files, listErr = pluginAssetFiles(abs, a.Alias)
		if listErr != nil {
			return "", listErr
		}
	}
	h := sha256.New()
	for _, rel := range files {
		// rel and a.Path are both forward-slash paths (see pluginAssetFiles), so trim the
		// prefix directly instead of filepath.Rel, which splits on the OS separator and would
		// make the tree hash differ between platforms.
		inner := strings.TrimPrefix(rel, a.Path+"/")
		if _, err := h.Write([]byte(inner)); err != nil {
			return "", err
		}
		if _, err := h.Write([]byte{0}); err != nil {
			return "", err
		}
		data, readErr := os.ReadFile(filepath.Join(packageDir, filepath.FromSlash(rel)))
		if readErr != nil {
			return "", fmt.Errorf("hash %s: %w", rel, readErr)
		}
		if _, err := h.Write(data); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func nativeVersionFromFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	raw, ok := obj["version"]
	if !ok {
		return ""
	}
	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return strings.TrimSpace(asString)
	}
	var asNumber json.Number
	if json.Unmarshal(raw, &asNumber) == nil {
		return asNumber.String()
	}
	return ""
}

// describeManifestAsset is the publisher-facing name for an asset.
func describeManifestAsset(a ManifestAsset) string {
	name := strings.TrimSpace(a.Name)
	switch {
	case a.Alias != "":
		return fmt.Sprintf("UI plugin %q", a.Alias)
	case name != "" && name != a.ID:
		return fmt.Sprintf("%s %q", readableMarketplaceType(a.MarketplaceType), name)
	case a.ID != "":
		return fmt.Sprintf("%s %s", readableMarketplaceType(a.MarketplaceType), a.ID)
	default:
		return readableMarketplaceType(a.MarketplaceType)
	}
}

// readableMarketplaceType is the flag-style name for an API type.
func readableMarketplaceType(apiType string) string {
	if strings.TrimSpace(apiType) == "" {
		return "object"
	}
	return strings.ToLower(strings.ReplaceAll(apiType, "_", " "))
}

// describeFileChanges reports files added or removed since the asset was recorded.
func describeFileChanges(recorded, onDisk ManifestAsset) string {
	inLock := fileSet(recorded.Files)
	inAssets := fileSet(onDisk.Files)

	var added, removed []string
	for f := range inAssets {
		if !inLock[f] {
			added = append(added, f)
		}
	}
	for f := range inLock {
		if !inAssets[f] {
			removed = append(removed, f)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)

	return fmt.Sprintf("%s has different files than %s recorded%s%s",
		describeManifestAsset(recorded), manifestLockJsonName,
		formatFileList("added under "+assetsDirName+"/", added),
		formatFileList("no longer under "+assetsDirName+"/", removed))
}

func fileSet(files []string) map[string]bool {
	set := make(map[string]bool, len(files))
	for _, f := range files {
		set[filepath.ToSlash(f)] = true
	}
	return set
}

// formatFileList renders paths under a label. Empty lists render nothing.
func formatFileList(label string, files []string) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n      " + label + ":")
	for _, f := range files {
		b.WriteString("\n        " + filepath.ToSlash(f))
	}
	return b.String()
}

// formatAssetProblems puts each problem on its own line.
func formatAssetProblems(problems []string) string {
	sort.Strings(problems)
	var b strings.Builder
	for _, p := range problems {
		b.WriteString("\n  - " + p)
	}
	return b.String()
}

func sameFiles(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a = append([]string(nil), a...)
	b = append([]string(nil), b...)
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if filepath.ToSlash(a[i]) != filepath.ToSlash(b[i]) {
			return false
		}
	}
	return true
}

// identityFromAssetFile reads id and name from exported JSON.
func identityFromAssetFile(path string) (id, name string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}

	var obj struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		WidgetUniqueName string `json:"widgetUniqueName"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return "", ""
	}
	id = strings.TrimSpace(obj.ID)
	if id == "" {
		id = strings.TrimSpace(obj.WidgetUniqueName)
	}
	name = strings.TrimSpace(obj.Name)
	if name == "" {
		name = strings.TrimSpace(obj.WidgetUniqueName)
	}
	return id, name
}

// apiTypeForFolder is the inverse of folderForAPIType.
func apiTypeForFolder(folder string) string {
	for _, ot := range objectTypes {
		if ot.Folder == folder {
			return ot.APIType
		}
	}
	return strings.ToUpper(strings.TrimSuffix(folder, "s"))
}
