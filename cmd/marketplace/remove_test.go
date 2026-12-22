// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestRemoveWidgetByID(t *testing.T) {
	output := initializedPackage(t)
	widgetPath := filepath.Join(output, assetsDirName, "widgets", "DemoAccessRequestsToReview.json")
	if err := os.MkdirAll(filepath.Dir(widgetPath), 0o755); err != nil {
		t.Fatalf("mkdir widgets: %v", err)
	}
	if err := os.WriteFile(widgetPath, []byte(`{"widgetUniqueName":"Demo.AccessRequestsToReview"}`), 0o644); err != nil {
		t.Fatalf("write widget: %v", err)
	}
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "WIDGET",
		ID:              "Demo.AccessRequestsToReview",
		Name:            "Access Requests",
		Path:            "assets/widgets/DemoAccessRequestsToReview.json",
		Files:           []string{"assets/widgets/DemoAccessRequestsToReview.json"},
	}})
	if err := saveMetadata(output, Metadata{
		Version: "1.0.0", Description: "d",
		Compatibility: Compatibility{SupportedObjectTypes: []string{"WORKFLOW", "WIDGET"}},
	}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	var out bytes.Buffer
	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "widget"), value: "Demo.AccessRequestsToReview"}}, &out)
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if _, err := os.Stat(widgetPath); !os.IsNotExist(err) {
		t.Fatalf("expected widget file removed from assets, stat err=%v", err)
	}
	if !fileExistsUnderTrash(output, "DemoAccessRequestsToReview.json") {
		t.Fatalf("expected widget file under %s", trashDirName)
	}

	manifest, err := loadManifest(output)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(manifest.Assets) != 0 {
		t.Fatalf("expected empty manifest assets, got %#v", manifest.Assets)
	}

	meta, err := loadMetadata(output)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if strings.Contains(strings.Join(meta.Compatibility.SupportedObjectTypes, ","), "WIDGET") {
		t.Fatalf("expected WIDGET pruned from supportedObjectTypes, got %#v", meta.Compatibility.SupportedObjectTypes)
	}
}

func TestRemoveWidgetByFilename(t *testing.T) {
	output := initializedPackage(t)
	widgetPath := filepath.Join(output, assetsDirName, "widgets", "DemoAccessRequestsToReview.json")
	if err := os.MkdirAll(filepath.Dir(widgetPath), 0o755); err != nil {
		t.Fatalf("mkdir widgets: %v", err)
	}
	if err := os.WriteFile(widgetPath, []byte(`{"widgetUniqueName":"Demo.AccessRequestsToReview"}`), 0o644); err != nil {
		t.Fatalf("write widget: %v", err)
	}
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "WIDGET",
		ID:              "Demo.AccessRequestsToReview",
		Name:            "Access Requests",
		Path:            "assets/widgets/DemoAccessRequestsToReview.json",
		Files:           []string{"assets/widgets/DemoAccessRequestsToReview.json"},
	}})

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "widget"), value: "DemoAccessRequestsToReview.json"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if !fileExistsUnderTrash(output, "DemoAccessRequestsToReview.json") {
		t.Fatalf("expected widget file under %s", trashDirName)
	}
}

func TestRemoveWidgetByAssetsFolderPath(t *testing.T) {
	output := initializedPackage(t)
	widgetPath := filepath.Join(output, assetsDirName, "widgets", "DemoAccessRequestsToReview.json")
	if err := os.MkdirAll(filepath.Dir(widgetPath), 0o755); err != nil {
		t.Fatalf("mkdir widgets: %v", err)
	}
	if err := os.WriteFile(widgetPath, []byte(`{"widgetUniqueName":"Demo.AccessRequestsToReview"}`), 0o644); err != nil {
		t.Fatalf("write widget: %v", err)
	}
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "WIDGET",
		ID:              "Demo.AccessRequestsToReview",
		Name:            "Access Requests",
		Path:            "assets/widgets/DemoAccessRequestsToReview.json",
		Files:           []string{"assets/widgets/DemoAccessRequestsToReview.json"},
	}})

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "widget"), value: "widgets/DemoAccessRequestsToReview.json"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
}

func TestRemoveWorkflowBySRN(t *testing.T) {
	output := initializedPackage(t)
	wfPath := filepath.Join(output, assetsDirName, "workflows", "wfout.json")
	if err := os.MkdirAll(filepath.Dir(wfPath), 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	if err := os.WriteFile(wfPath, []byte(`{"id":"wfout","name":"Onboarding"}`), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		ID:              "wfout",
		Name:            "Onboarding",
		SourceSRN:       "srn:tenant:marketplace:workflow:wfout",
		Path:            "assets/workflows/wfout.json",
		Files:           []string{"assets/workflows/wfout.json"},
	}})
	if err := savePackageQuestions(output, packageQuestions{Questions: []parameterQuestion{{
		ID: "owner", Label: "Owner", InputType: "IDENTITY",
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
	}}}); err != nil {
		t.Fatalf("seed questions: %v", err)
	}

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "workflow"), value: "srn:acme:isc:workflows:wfout"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if _, err := os.Stat(wfPath); !os.IsNotExist(err) {
		t.Fatalf("expected workflow file removed from assets")
	}
	if !fileExistsUnderTrash(output, "wfout.json") {
		t.Fatalf("expected workflow file under %s", trashDirName)
	}
	if _, err := os.Stat(questionsPath(output)); !os.IsNotExist(err) {
		t.Fatalf("expected workflow questions removed, stat err=%v", err)
	}
}

func TestRemoveAllOfType(t *testing.T) {
	output := initializedPackage(t)
	for _, name := range []string{"a.json", "b.json"} {
		path := filepath.Join(output, assetsDirName, "transforms", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(`{"id":"`+strings.TrimSuffix(name, ".json")+`"}`), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	seedManifestLock(t, output, []ManifestAsset{
		{MarketplaceType: "TRANSFORM", ID: "a", Name: "a", Path: "assets/transforms/a.json", Files: []string{"assets/transforms/a.json"}},
		{MarketplaceType: "TRANSFORM", ID: "b", Name: "b", Path: "assets/transforms/b.json", Files: []string{"assets/transforms/b.json"}},
	})

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "transform"), value: "*"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 removed, got %d", count)
	}
}

func TestRemoveUnknownAsset(t *testing.T) {
	output := initializedPackage(t)
	seedManifestLock(t, output, nil)

	_, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "workflow"), value: "missing-id"}}, ioDiscard())
	if err == nil || !strings.Contains(err.Error(), "no workflow asset matches") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestRemoveTrashConflictSuffixesTimestamp(t *testing.T) {
	output := initializedPackage(t)
	widgetPath := filepath.Join(output, assetsDirName, "widgets", "DemoAccessRequestsToReview.json")
	if err := os.MkdirAll(filepath.Dir(widgetPath), 0o755); err != nil {
		t.Fatalf("mkdir widgets: %v", err)
	}
	if err := os.WriteFile(widgetPath, []byte(`{"widgetUniqueName":"Demo.AccessRequestsToReview"}`), 0o644); err != nil {
		t.Fatalf("write widget: %v", err)
	}
	existingTrash := filepath.Join(output, trashDirName, "assets", "widgets", "DemoAccessRequestsToReview.json")
	if err := os.MkdirAll(filepath.Dir(existingTrash), 0o755); err != nil {
		t.Fatalf("mkdir trash: %v", err)
	}
	if err := os.WriteFile(existingTrash, []byte("old copy"), 0o644); err != nil {
		t.Fatalf("write existing trash file: %v", err)
	}
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "WIDGET",
		ID:              "Demo.AccessRequestsToReview",
		Name:            "Access Requests",
		Path:            "assets/widgets/DemoAccessRequestsToReview.json",
		Files:           []string{"assets/widgets/DemoAccessRequestsToReview.json"},
	}})

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "widget"), value: "Demo.AccessRequestsToReview"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if _, err := os.Stat(existingTrash); err != nil {
		t.Fatalf("expected original trash file to remain: %v", err)
	}
	if !fileExistsUnderTrashWithPrefix(output, "DemoAccessRequestsToReview.json", "-") {
		t.Fatalf("expected timestamp-prefixed copy under %s", trashDirName)
	}
}

func TestRemoveCommandNoObjects(t *testing.T) {
	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newRemoveCommand())
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"remove"})

	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "no objects specified") {
		t.Fatalf("expected no-objects error, got %v", err)
	}
}

func TestRemoveCommandRegistersRmAlias(t *testing.T) {
	cmd := newRemoveCommand()
	for _, alias := range cmd.Aliases {
		if alias == nameRm {
			return
		}
	}
	t.Fatalf("expected alias %q, got %v", nameRm, cmd.Aliases)
}

// TestRemoveUIPluginByAliasLeavesSibling removes one UI plugin by alias and leaves the other.
func TestRemoveUIPluginByAliasLeavesSibling(t *testing.T) {
	output := initializedPackage(t)
	seedTwoUIPlugins(t, output)

	count, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "ui-plugin"), value: "plugin-a"}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if _, err := os.Stat(filepath.Join(output, assetsDirName, uiPluginAssetFolder, "plugin-a")); !os.IsNotExist(err) {
		t.Fatalf("expected plugin-a removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(output, assetsDirName, uiPluginAssetFolder, "plugin-b")); err != nil {
		t.Fatalf("expected plugin-b to remain: %v", err)
	}

	manifest, err := loadManifest(output)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(manifest.Assets) != 1 || manifest.Assets[0].Alias != "plugin-b" {
		t.Fatalf("expected only plugin-b in lock, got %#v", manifest.Assets)
	}
}

// TestRemoveUIPluginSingleFile removes one file under a UI plugin and leaves the other plugin files in place.
func TestRemoveUIPluginSingleFile(t *testing.T) {
	output := initializedPackage(t)
	root := filepath.Join(output, assetsDirName, uiPluginAssetFolder, "plugin-a")
	writeUIPlugin(t, root, "plugin-a", "Plugin A", map[string]string{
		"dist/index.html": "<html></html>",
		"dist/extra.js":   "console.log(1)",
	})
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "UI_PLUGIN",
		Alias:           "plugin-a",
		Name:            "Plugin A",
		Path:            "assets/ui-plugins/plugin-a",
		Files: []string{
			"assets/ui-plugins/plugin-a/sp-ui-plugin.json",
			"assets/ui-plugins/plugin-a/dist/index.html",
			"assets/ui-plugins/plugin-a/dist/extra.js",
		},
	}})

	count, err := runRemove(context.Background(), output, []selection{{
		ot:    otByFlag(t, "ui-plugin"),
		value: "assets/ui-plugins/plugin-a/dist/extra.js",
	}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 removed, got %d", count)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "extra.js")); !os.IsNotExist(err) {
		t.Fatalf("expected extra.js removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "index.html")); err != nil {
		t.Fatalf("expected index.html to remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, uiPluginConfigFileName)); err != nil {
		t.Fatalf("expected sp-ui-plugin.json to remain: %v", err)
	}
	if !fileExistsUnderTrash(output, "extra.js") {
		t.Fatalf("expected extra.js under %s", trashDirName)
	}

	manifest, err := loadManifest(output)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(manifest.Assets) != 1 {
		t.Fatalf("expected plugin lock entry to remain, got %#v", manifest.Assets)
	}
	for _, rel := range manifest.Assets[0].Files {
		if strings.HasSuffix(rel, "extra.js") {
			t.Fatalf("expected extra.js dropped from lock files, got %#v", manifest.Assets[0].Files)
		}
	}
}

// TestRemoveUIPluginSharedBasenameIsAmbiguous rejects index.html when it matches more than one plugin.
// TestRemoveUIPluginLastFileRemovesPlugin drops the plugin when its last tracked file is removed.
func TestRemoveUIPluginLastFileRemovesPlugin(t *testing.T) {
	output := initializedPackage(t)
	root := filepath.Join(output, assetsDirName, uiPluginAssetFolder, "plugin-a")
	writeUIPlugin(t, root, "plugin-a", "Plugin A", map[string]string{
		"dist/index.html": "<html></html>",
	})
	seedManifestLock(t, output, []ManifestAsset{{
		MarketplaceType: "UI_PLUGIN",
		Alias:           "plugin-a",
		Name:            "Plugin A",
		Path:            "assets/ui-plugins/plugin-a",
		Files: []string{
			"assets/ui-plugins/plugin-a/sp-ui-plugin.json",
			"assets/ui-plugins/plugin-a/dist/index.html",
		},
	}})

	_, err := runRemove(context.Background(), output, []selection{{
		ot:    otByFlag(t, "ui-plugin"),
		value: "assets/ui-plugins/plugin-a/dist/index.html",
	}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove index.html: %v", err)
	}
	_, err = runRemove(context.Background(), output, []selection{{
		ot:    otByFlag(t, "ui-plugin"),
		value: "assets/ui-plugins/plugin-a/sp-ui-plugin.json",
	}}, ioDiscard())
	if err != nil {
		t.Fatalf("runRemove sp-ui-plugin.json: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("expected plugin folder removed after last file, stat err=%v", err)
	}
	manifest, err := loadManifest(output)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(manifest.Assets) != 0 {
		t.Fatalf("expected empty lock, got %#v", manifest.Assets)
	}
}

func TestRemoveUIPluginSharedBasenameIsAmbiguous(t *testing.T) {
	output := initializedPackage(t)
	seedTwoUIPlugins(t, output)

	_, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "ui-plugin"), value: "index.html"}}, ioDiscard())
	if err == nil || !strings.Contains(err.Error(), "matches files in") {
		t.Fatalf("expected ambiguous-file error, got %v", err)
	}
	for _, alias := range []string{"plugin-a", "plugin-b"} {
		if _, err := os.Stat(filepath.Join(output, assetsDirName, uiPluginAssetFolder, alias)); err != nil {
			t.Fatalf("expected %s to remain after ambiguous remove: %v", alias, err)
		}
	}
}

func seedManifestLock(t *testing.T, dir string, assets []ManifestAsset) {
	t.Helper()
	manifest := newManifest(Metadata{PackageID: "pkg-1", Version: "1.0.0", Publisher: "acme"}, assets, testManifestTime())
	if err := saveManifest(dir, manifest); err != nil {
		t.Fatalf("saveManifest: %v", err)
	}
}

func testManifestTime() time.Time {
	return time.Date(2026, 9, 4, 9, 0, 0, 0, time.UTC)
}

func ioDiscard() *bytes.Buffer {
	return &bytes.Buffer{}
}

func fileExistsUnderTrash(dir, basename string) bool {
	return fileExistsUnderTrashWithPrefix(dir, basename, "")
}

func fileExistsUnderTrashWithPrefix(dir, basename, namePrefix string) bool {
	trashRoot := filepath.Join(dir, trashDirName)
	var found bool
	_ = filepath.WalkDir(trashRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if namePrefix == "" {
			if name == basename {
				found = true
				return filepath.SkipAll
			}
			return nil
		}
		if strings.HasSuffix(name, basename) && strings.Contains(name, namePrefix) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// seedTwoUIPlugins writes two UI plugins and records both in manifest.lock.json.
func seedTwoUIPlugins(t *testing.T, output string) {
	t.Helper()
	var assets []ManifestAsset
	for _, alias := range []string{"plugin-a", "plugin-b"} {
		root := filepath.Join(output, assetsDirName, uiPluginAssetFolder, alias)
		writeUIPlugin(t, root, alias, alias, map[string]string{
			"dist/index.html": "<html></html>",
		})
		assets = append(assets, ManifestAsset{
			MarketplaceType: "UI_PLUGIN",
			Alias:           alias,
			Name:            alias,
			Path:            "assets/ui-plugins/" + alias,
			Files: []string{
				"assets/ui-plugins/" + alias + "/sp-ui-plugin.json",
				"assets/ui-plugins/" + alias + "/dist/index.html",
			},
		})
	}
	seedManifestLock(t, output, assets)
}

// writeUIPlugin writes sp-ui-plugin.json and the given relative files under root.
func writeUIPlugin(t *testing.T, root, alias, title string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir plugin root: %v", err)
	}
	manifest := `{"manifest":{"alias":"` + alias + `","name":{"en":"` + title + `"},"slots":[{"id":"home"}]}}`
	if err := os.WriteFile(filepath.Join(root, uiPluginConfigFileName), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write sp-ui-plugin.json: %v", err)
	}
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
}
