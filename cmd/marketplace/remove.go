// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

//go:embed remove.md
var removeHelp string

// newRemoveCommand builds the command that drops selected objects from the current package.
func newRemoveCommand() *cobra.Command {
	help := util.ParseHelp(removeHelp)

	typeFlags := make(map[string]*[]string, len(objectTypes))
	var interactive, yes bool

	cmd := &cobra.Command{
		Use:     nameRemove,
		Aliases: []string{nameRm},
		Short:   "Remove marketplace objects from the current package",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			selections := collectSelections(typeFlags)
			in, out := cmd.InOrStdin(), cmd.OutOrStdout()

			usePicker, err := shouldRunPicker(interactive, len(selections) > 0, isTerminal(in) && isTerminal(out))
			if err != nil {
				return err
			}
			if !usePicker && len(selections) == 0 {
				return fmt.Errorf("no objects specified; pass at least one of %s, or --interactive", flagList())
			}

			packageDir := "."
			if usePicker {
				picked, err := pickRemoveObjects(cmd.Context(), packageDir, in, out, yes)
				if err != nil {
					return err
				}
				selections = append(selections, picked...)
				if len(selections) == 0 {
					_, _ = fmt.Fprintln(out, "No objects removed")
					return nil
				}
			}

			count, err := runRemove(cmd.Context(), packageDir, selections, out)
			if err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed %d object(s) from the current package\n", count)
			return nil
		},
	}

	for _, ot := range objectTypes {
		dst := new([]string)
		typeFlags[ot.primaryFlag()] = dst
		cmd.Flags().StringArrayVar(dst, ot.primaryFlag(), nil, ot.usage())
		if err := cmd.Flags().MarkHidden(ot.primaryFlag()); err != nil {
			panic(err)
		}
	}

	cmd.Flags().BoolVarP(&interactive, "interactive", "i", false,
		"pick the package's objects to remove from a list (the default in a terminal when no object flags are given)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "with the picker, remove the picked objects without asking first")

	aliases := objectFlagAliases()
	cmd.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, name string) pflag.NormalizedName {
		if primary, ok := aliases[name]; ok {
			return pflag.NormalizedName(primary)
		}
		return pflag.NormalizedName(name)
	})
	cmd.SetUsageTemplate(addUsageTemplate)

	return cmd
}

// pickRemoveObjects runs the picker over the package's assets and asks before it returns
// them. It returns nil when the package is empty, the user cancels, or the user says no.
func pickRemoveObjects(ctx context.Context, packageDir string, in io.Reader, out io.Writer, yes bool) ([]selection, error) {
	if err := validateInitializedPackage(packageDir); err != nil {
		return nil, err
	}
	cfg, count, err := removePickerConfig(packageDir)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		_, _ = fmt.Fprintln(out, "The package has no objects to remove")
		return nil, nil
	}

	picked, err := pickObjects(ctx, nil, cfg, in, out)
	if err != nil || len(picked) == 0 {
		return nil, err
	}
	if !yes && !confirmRemove(in, out, len(picked)) {
		return nil, nil
	}
	return picked, nil
}

// removeOp is one remove action: a whole asset, or selected files from a UI plugin.
type removeOp struct {
	asset ManifestAsset
	// fileRels lists package-relative paths to trash when a UI plugin keeps other files.
	// An empty list removes the whole asset.
	fileRels []string
}

// runRemove moves matching assets into .trash, updates the lock, and prunes supported object types.
func runRemove(_ context.Context, packageDir string, selections []selection, out io.Writer) (int, error) {
	if err := validateInitializedPackage(packageDir); err != nil {
		return 0, err
	}

	manifest, err := loadManifest(packageDir)
	if err != nil {
		return 0, err
	}

	candidates, err := manifestAssetsForRemove(packageDir, manifest)
	if err != nil {
		return 0, err
	}

	ops, err := findRemoveOps(packageDir, selections, candidates)
	if err != nil {
		return 0, err
	}
	if len(ops) == 0 {
		return 0, nil
	}

	var whole []ManifestAsset
	partialByKey := make(map[string][]string)

	for _, op := range ops {
		if len(op.fileRels) == 0 {
			if err := trashManifestAssetFiles(packageDir, op.asset); err != nil {
				return 0, err
			}
			_, _ = fmt.Fprintf(out, "Removed %s (moved to %s)\n", describeManifestAsset(op.asset), trashDirName)
			whole = append(whole, op.asset)
			continue
		}

		for _, rel := range op.fileRels {
			if err := trashPackageRelativePath(packageDir, rel); err != nil {
				return 0, err
			}
			_, _ = fmt.Fprintf(out, "Removed %s from %s (moved to %s)\n", rel, describeManifestAsset(op.asset), trashDirName)
		}
		key := manifestAssetPathKey(op.asset)
		if key == "" {
			key = manifestAssetKey(op.asset)
		}
		partialByKey[key] = append(partialByKey[key], op.fileRels...)
	}

	if err := removeManifestAssets(packageDir, manifest, whole); err != nil {
		return 0, err
	}
	if err := removeFilesFromManifestAssets(packageDir, partialByKey); err != nil {
		return 0, err
	}
	if err := pruneSupportedObjectTypes(packageDir); err != nil {
		return 0, err
	}
	if err := pruneQuestionsForAssets(packageDir, whole); err != nil {
		return 0, err
	}

	return len(ops), nil
}

// manifestAssetsForRemove returns lock entries merged with anything on disk under assets/.
func manifestAssetsForRemove(packageDir string, manifest Manifest) ([]ManifestAsset, error) {
	discovered, err := collectManifestAssets(packageDir)
	if err != nil {
		return nil, err
	}

	byPath := make(map[string]ManifestAsset, len(manifest.Assets)+len(discovered))
	var order []string
	add := func(asset ManifestAsset) {
		key := manifestAssetPathKey(asset)
		if key == "" {
			key = manifestAssetKey(asset)
		}
		if existing, ok := byPath[key]; ok {
			byPath[key] = mergeManifestAssetFields(existing, asset)
			return
		}
		byPath[key] = asset
		order = append(order, key)
	}

	for _, asset := range manifest.Assets {
		add(asset)
	}
	for _, asset := range discovered {
		add(asset)
	}

	out := make([]ManifestAsset, 0, len(order))
	for _, key := range order {
		out = append(out, byPath[key])
	}
	sortManifestAssets(out)
	return out, nil
}

// findRemoveOps returns whole-asset and single-file remove actions for the publisher's selections.
func findRemoveOps(packageDir string, selections []selection, candidates []ManifestAsset) ([]removeOp, error) {
	var ops []removeOp
	seenWhole := make(map[string]bool)
	seenFile := make(map[string]bool)

	rememberWhole := func(asset ManifestAsset) {
		key := manifestAssetPathKey(asset)
		if key == "" {
			key = manifestAssetKey(asset)
		}
		if seenWhole[key] {
			return
		}
		seenWhole[key] = true
		ops = append(ops, removeOp{asset: asset})
	}

	rememberFile := func(asset ManifestAsset, rel string) {
		rel = filepath.ToSlash(strings.TrimSpace(rel))
		if rel == "" || seenFile[rel] {
			return
		}
		seenFile[rel] = true
		ops = append(ops, removeOp{asset: asset, fileRels: []string{rel}})
	}

	for _, sel := range selections {
		// The picker names one asset exactly, so no value matching is needed. The asset is
		// looked up again in case the package changed after the picker listed it.
		if sel.asset != nil {
			asset, ok := findCandidateAsset(candidates, *sel.asset)
			if !ok {
				return nil, fmt.Errorf("%s is no longer in the package", describeManifestAsset(*sel.asset))
			}
			rememberWhole(asset)
			continue
		}

		if sel.value == allObjects {
			for _, asset := range candidates {
				if !assetTypeMatchesSelection(asset, sel) {
					continue
				}
				rememberWhole(asset)
			}
			continue
		}

		if sel.ot.APIType == "UI_PLUGIN" {
			matched, err := appendUIPluginRemoveOps(packageDir, sel, candidates, rememberWhole, rememberFile)
			if err != nil {
				return nil, err
			}
			if !matched {
				return nil, fmt.Errorf("no %s asset matches %q", sel.ot.primaryFlag(), sel.value)
			}
			continue
		}

		var matched bool
		for _, asset := range candidates {
			if !selectionMatchesAsset(packageDir, sel, asset) {
				continue
			}
			rememberWhole(asset)
			matched = true
		}
		if !matched {
			return nil, fmt.Errorf("no %s asset matches %q", sel.ot.primaryFlag(), sel.value)
		}
	}

	return ops, nil
}

// removeAssetKey is the key that manifestAssetsForRemove merges assets on.
func removeAssetKey(asset ManifestAsset) string {
	if key := manifestAssetPathKey(asset); key != "" {
		return key
	}
	return manifestAssetKey(asset)
}

// findCandidateAsset returns the candidate with the same key as want.
func findCandidateAsset(candidates []ManifestAsset, want ManifestAsset) (ManifestAsset, bool) {
	key := removeAssetKey(want)
	for _, asset := range candidates {
		if removeAssetKey(asset) == key {
			return asset, true
		}
	}
	return ManifestAsset{}, false
}

// appendUIPluginRemoveOps matches one --ui-plugin value to a whole plugin or a single file under one plugin.
func appendUIPluginRemoveOps(
	packageDir string,
	sel selection,
	candidates []ManifestAsset,
	rememberWhole func(ManifestAsset),
	rememberFile func(ManifestAsset, string),
) (bool, error) {
	value := strings.TrimSpace(sel.value)
	if value == "" {
		return false, nil
	}

	if isUIPluginWorkspace(value) {
		ws, _, err := loadUIPluginWorkspace(value)
		if err != nil {
			return false, nil
		}
		alias := strings.TrimSpace(ws.Manifest.Alias)
		var matched bool
		for _, asset := range candidates {
			if !assetTypeMatchesSelection(asset, sel) {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(asset.Alias), alias) {
				rememberWhole(asset)
				matched = true
			}
		}
		return matched, nil
	}

	if rel, ok := resolveRemoveSelectionPath(packageDir, sel.ot, value); ok {
		return matchUIPluginPath(sel, candidates, rel, rememberWhole, rememberFile)
	}

	var wholeMatches []ManifestAsset
	for _, asset := range candidates {
		if !assetTypeMatchesSelection(asset, sel) {
			continue
		}
		if uiPluginIdentityMatches(value, asset) {
			wholeMatches = append(wholeMatches, asset)
		}
	}
	if len(wholeMatches) > 1 {
		return false, fmt.Errorf("%q matches %d UI plugins; pass an alias or a path under %s/%s/<alias>", value, len(wholeMatches), assetsDirName, uiPluginAssetFolder)
	}
	if len(wholeMatches) == 1 {
		rememberWhole(wholeMatches[0])
		return true, nil
	}

	type fileHit struct {
		asset ManifestAsset
		rel   string
	}
	var fileHits []fileHit
	for _, asset := range candidates {
		if !assetTypeMatchesSelection(asset, sel) {
			continue
		}
		for _, rel := range asset.Files {
			fileBase := filepath.Base(rel)
			stem := strings.TrimSuffix(fileBase, filepath.Ext(fileBase))
			if strings.EqualFold(value, fileBase) || strings.EqualFold(value, stem) {
				fileHits = append(fileHits, fileHit{asset: asset, rel: rel})
			}
		}
	}
	if len(fileHits) > 1 {
		return false, fmt.Errorf("%q matches files in %d UI plugins; pass a path under %s/%s/<alias>/...", value, len(fileHits), assetsDirName, uiPluginAssetFolder)
	}
	if len(fileHits) == 1 {
		rememberFile(fileHits[0].asset, fileHits[0].rel)
		return true, nil
	}
	return false, nil
}

// matchUIPluginPath maps a path under assets/ to either one plugin folder or one file in that plugin.
func matchUIPluginPath(
	sel selection,
	candidates []ManifestAsset,
	rel string,
	rememberWhole func(ManifestAsset),
	rememberFile func(ManifestAsset, string),
) (bool, error) {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	var matched bool
	for _, asset := range candidates {
		if !assetTypeMatchesSelection(asset, sel) {
			continue
		}
		root := filepath.ToSlash(asset.Path)
		if root == "" && asset.Alias != "" {
			root = filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, asset.Alias))
		}
		if root != "" && rel == root {
			rememberWhole(asset)
			matched = true
			continue
		}
		if root != "" && strings.HasPrefix(rel, root+"/") {
			rememberFile(asset, rel)
			matched = true
			continue
		}
		for _, file := range asset.Files {
			if filepath.ToSlash(file) == rel {
				rememberFile(asset, rel)
				matched = true
				break
			}
		}
	}
	return matched, nil
}

// uiPluginIdentityMatches is true when value equals the plugin alias, title, id, or sourceSrn id.
// Basename hits such as index.html are resolved in appendUIPluginRemoveOps so a shared filename cannot remove all plugins.
func uiPluginIdentityMatches(value string, asset ManifestAsset) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if asset.Alias != "" && strings.EqualFold(value, strings.TrimSpace(asset.Alias)) {
		return true
	}
	if strings.EqualFold(value, strings.TrimSpace(asset.Name)) {
		return true
	}
	if strings.EqualFold(value, strings.TrimSpace(asset.ID)) {
		return true
	}
	if srnIdent := identifierFromSourceSRN(asset.SourceSRN); srnIdent != "" && strings.EqualFold(value, srnIdent) {
		return true
	}
	if isSRN(value) {
		return identifierMatchesAsset(identifierFromSRN(value), asset)
	}
	return false
}

// removeFilesFromManifestAssets restamps UI plugin lock entries after selected files were trashed.
// A plugin folder that is gone or has no files left is dropped from the lock.
func removeFilesFromManifestAssets(packageDir string, filesByKey map[string][]string) error {
	if len(filesByKey) == 0 {
		return nil
	}

	manifest, err := loadManifest(packageDir)
	if err != nil {
		return err
	}

	var kept []ManifestAsset
	for _, asset := range manifest.Assets {
		key := manifestAssetPathKey(asset)
		if key == "" {
			key = manifestAssetKey(asset)
		}
		if _, touched := filesByKey[key]; !touched {
			kept = append(kept, asset)
			continue
		}

		root := filepath.ToSlash(asset.Path)
		if root == "" && asset.Alias != "" {
			root = filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, asset.Alias))
		}
		if root == "" {
			continue
		}

		abs := filepath.Join(packageDir, filepath.FromSlash(root))
		info, statErr := os.Stat(abs)
		if statErr != nil || !info.IsDir() {
			continue
		}

		files, listErr := pluginAssetFiles(abs, asset.Alias)
		if listErr != nil {
			return listErr
		}
		if len(files) == 0 {
			if trashErr := trashPackageRelativePath(packageDir, root); trashErr != nil {
				return trashErr
			}
			continue
		}

		asset.Files = files
		stamped, stampErr := stampManifestAsset(packageDir, manifest.PublisherTenantID, asset)
		if stampErr != nil {
			return stampErr
		}
		kept = append(kept, stamped)
	}

	manifest.Assets = kept
	sortManifestAssets(manifest.Assets)
	return saveManifest(packageDir, manifest)
}

// assetTypeMatchesSelection is true when the asset is the same marketplace type as the flag.
func assetTypeMatchesSelection(asset ManifestAsset, sel selection) bool {
	return asset.MarketplaceType == sel.ot.APIType
}

// selectionMatchesAsset is true when the selection type and value both match this asset.
func selectionMatchesAsset(packageDir string, sel selection, asset ManifestAsset) bool {
	if !assetTypeMatchesSelection(asset, sel) {
		return false
	}

	value := strings.TrimSpace(sel.value)
	if value == "" {
		return false
	}

	switch {
	case sel.ot.APIType == "UI_PLUGIN" && isUIPluginWorkspace(value):
		ws, _, err := loadUIPluginWorkspace(value)
		if err != nil {
			return false
		}
		return strings.EqualFold(strings.TrimSpace(ws.Manifest.Alias), strings.TrimSpace(asset.Alias))
	case isSRN(value):
		ident := identifierFromSRN(value)
		return identifierMatchesAsset(ident, asset)
	default:
		if rel, ok := resolveRemoveSelectionPath(packageDir, sel.ot, value); ok {
			return assetContainsPath(asset, rel)
		}
		return identifierMatchesAsset(value, asset)
	}
}

// identifierMatchesAsset is true when ident equals the asset id, display title, alias, SRN id, or file stem.
func identifierMatchesAsset(ident string, asset ManifestAsset) bool {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return false
	}
	if strings.EqualFold(ident, strings.TrimSpace(asset.ID)) {
		return true
	}
	if strings.EqualFold(ident, strings.TrimSpace(asset.Name)) {
		return true
	}
	if asset.Alias != "" && strings.EqualFold(ident, strings.TrimSpace(asset.Alias)) {
		return true
	}
	if srnIdent := identifierFromSourceSRN(asset.SourceSRN); srnIdent != "" && strings.EqualFold(ident, srnIdent) {
		return true
	}
	for _, rel := range asset.Files {
		fileBase := filepath.Base(rel)
		if strings.EqualFold(ident, fileBase) {
			return true
		}
		base := strings.TrimSuffix(fileBase, filepath.Ext(fileBase))
		if strings.EqualFold(ident, base) {
			return true
		}
	}
	return false
}

// resolveRemoveSelectionPath maps a copied assets path or filename to a package-relative path under assets/.
func resolveRemoveSelectionPath(packageDir string, ot objectType, value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}

	candidates := []string{value}
	slash := filepath.ToSlash(value)
	if !strings.HasPrefix(slash, assetsDirName+"/") {
		candidates = append(candidates, filepath.Join(assetsDirName, value))
	}
	if !strings.Contains(slash, "/") {
		candidates = append(candidates, filepath.Join(assetsDirName, ot.Folder, filepath.Base(value)))
	}

	for _, candidate := range candidates {
		if rel, ok := packageRelativeAssetsPath(packageDir, candidate); ok {
			return rel, true
		}
	}
	return "", false
}

// packageRelativeAssetsPath maps value to a path under assets/ that stays inside the package.
func packageRelativeAssetsPath(packageDir, value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}

	candidate := value
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(packageDir, candidate)
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(abs); err != nil {
		return "", false
	}

	pkgAbs, err := filepath.Abs(packageDir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(pkgAbs, abs)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	if !strings.HasPrefix(rel, assetsDirName+"/") {
		return "", false
	}
	if isTrashRelativePath(rel) {
		return "", false
	}
	return rel, true
}

// assetContainsPath is true when rel is the asset path, one of its files, or a file under its plugin folder.
func assetContainsPath(asset ManifestAsset, rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" {
		return false
	}
	if asset.Path != "" && filepath.ToSlash(asset.Path) == rel {
		return true
	}
	for _, file := range asset.Files {
		if filepath.ToSlash(file) == rel {
			return true
		}
	}
	if asset.Alias != "" {
		prefix := filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, asset.Alias))
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
	}
	return false
}

// pruneSupportedObjectTypes drops compatibility types that no longer have assets on disk.
func pruneSupportedObjectTypes(packageDir string) error {
	remaining, err := collectManifestAssets(packageDir)
	if err != nil {
		return err
	}

	stillHave := make(map[string]bool, len(remaining))
	for _, asset := range remaining {
		stillHave[asset.MarketplaceType] = true
	}

	meta, err := loadMetadata(packageDir)
	if err != nil {
		return err
	}

	var kept []string
	for _, t := range meta.Compatibility.SupportedObjectTypes {
		if stillHave[t] {
			kept = append(kept, t)
		}
	}
	if len(kept) == len(meta.Compatibility.SupportedObjectTypes) {
		return nil
	}

	meta.Compatibility.SupportedObjectTypes = kept
	return saveMetadata(packageDir, meta)
}
