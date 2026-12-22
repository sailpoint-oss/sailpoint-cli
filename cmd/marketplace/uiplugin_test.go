// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// uiPluginWorkspaceDir scaffolds a built UI plugin workspace: sp-ui-plugin.json plus compiled
// assets under build.outDir.
func uiPluginWorkspaceDir(t *testing.T, alias string, outDir string) string {
	t.Helper()
	dir := t.TempDir()

	config := map[string]any{
		"version": 1,
		"manifest": map[string]any{
			"alias":       alias,
			"name":        map[string]string{"en": "Demo Plugin One"},
			"description": map[string]string{"en": "Demo"},
			"slots":       []map[string]string{{"slotId": "full-page"}},
		},
		"build": map[string]any{"outDir": outDir},
	}
	raw, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, uiPluginConfigFileName), raw, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	dist := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(outDir, "./")))
	if err := os.MkdirAll(filepath.Join(dist, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "main.js"), []byte("console.log(1);"), 0o644); err != nil {
		t.Fatalf("write main.js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "nested", "chunk.js"), []byte("console.log(2);"), 0o644); err != nil {
		t.Fatalf("write chunk.js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatalf("write dotfile: %v", err)
	}

	return dir
}

func TestIsUIPluginWorkspace(t *testing.T) {
	workspace := uiPluginWorkspaceDir(t, "demo-plugin-one", "./dist/browser")
	if !isUIPluginWorkspace(workspace) {
		t.Error("expected workspace with sp-ui-plugin.json to be recognized")
	}

	if isUIPluginWorkspace(t.TempDir()) {
		t.Error("expected plain directory to be rejected")
	}

	file := filepath.Join(t.TempDir(), "onboarding.json")
	if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if isUIPluginWorkspace(file) {
		t.Error("expected regular file to be rejected")
	}
}

func TestLoadUIPluginWorkspaceRequiresAliasAndSlots(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, uiPluginConfigFileName),
		[]byte(`{"manifest":{"name":{"en":"x"},"slots":[{"slotId":"full-page"}]}}`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, _, err := loadUIPluginWorkspace(dir); err == nil || !strings.Contains(err.Error(), "manifest.alias") {
		t.Fatalf("expected alias error, got %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, uiPluginConfigFileName),
		[]byte(`{"manifest":{"alias":"a","name":{"en":"x"}}}`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, _, err := loadUIPluginWorkspace(dir); err == nil || !strings.Contains(err.Error(), "manifest.slots") {
		t.Fatalf("expected slots error, got %v", err)
	}
}

func TestUIPluginDistDirDefaultsToDist(t *testing.T) {
	var ws uiPluginWorkspace
	got := uiPluginDistDir("/pkg/plugin", ws)
	if want := filepath.Join("/pkg/plugin", "dist"); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}

	ws.Build.OutDir = "./dist/demo/browser"
	got = uiPluginDistDir("/pkg/plugin", ws)
	if want := filepath.Join("/pkg/plugin", "dist", "demo", "browser"); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestCollectUIPluginWorkspaceFilesRequiresIndexHTML(t *testing.T) {
	dir := t.TempDir()
	dist := filepath.Join(dir, "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dist, "main.js"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write main.js: %v", err)
	}

	_, err := collectUIPluginWorkspaceFiles(dir, dist, []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("expected index.html error, got %v", err)
	}
}

func TestCollectUIPluginWorkspaceFilesRejectsMissingDist(t *testing.T) {
	dir := t.TempDir()
	_, err := collectUIPluginWorkspaceFiles(dir, filepath.Join(dir, "dist"), []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected missing-dist error, got %v", err)
	}
}

func TestAddUIPluginWorkspaceLaysOutInstallerTree(t *testing.T) {
	pkg := initializedPackage(t)
	if err := saveMetadata(pkg, Metadata{Version: "1.0.0", Publisher: "acme"}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	workspace := uiPluginWorkspaceDir(t, "demo-plugin-one", "./dist/browser")

	var out bytes.Buffer
	selections := []selection{{ot: otByFlag(t, "ui-plugin"), value: workspace}}
	count, err := runAdd(context.Background(), nil, pkg, selections, &out, strings.NewReader(""), false)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count == 0 {
		t.Fatal("expected files to be written")
	}

	root := filepath.Join(pkg, assetsDirName, uiPluginAssetFolder, "demo-plugin-one")
	for _, rel := range []string{
		uiPluginConfigFileName,
		filepath.Join("dist", "index.html"),
		filepath.Join("dist", "main.js"),
		filepath.Join("dist", "nested", "chunk.js"),
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s in package: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "dist", ".DS_Store")); err == nil {
		t.Error("expected dotfiles to be skipped")
	}

	meta, err := loadMetadata(pkg)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if !containsString(meta.Compatibility.SupportedObjectTypes, "UI_PLUGIN") {
		t.Errorf("expected UI_PLUGIN in supportedObjectTypes, got %v", meta.Compatibility.SupportedObjectTypes)
	}

	lock, err := loadManifest(pkg)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(lock.Assets) != 1 {
		t.Fatalf("expected one manifest asset, got %#v", lock.Assets)
	}
	if lock.Assets[0].Alias != "demo-plugin-one" {
		t.Errorf("expected alias attribution, got %#v", lock.Assets[0])
	}
	if lock.Assets[0].MarketplaceType != "UI_PLUGIN" {
		t.Errorf("expected UI_PLUGIN type, got %q", lock.Assets[0].MarketplaceType)
	}
	if lock.Assets[0].Name != "Demo Plugin One" {
		t.Errorf("expected localized name, got %q", lock.Assets[0].Name)
	}
}

func TestAddUIPluginWorkspaceThenBuildProducesInstallableZip(t *testing.T) {
	pkg := initializedPackage(t)
	if err := saveMetadata(pkg, Metadata{
		Version: "1.0.0", Publisher: "acme", Description: "d",
		Integrity: Integrity{Algorithm: "SHA-256", Digest: placeholderDigest},
	}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	workspace := uiPluginWorkspaceDir(t, "demo-plugin-one", "./dist/browser")

	selections := []selection{{ot: otByFlag(t, "ui-plugin"), value: workspace}}
	if _, err := runAdd(context.Background(), nil, pkg, selections, &bytes.Buffer{}, strings.NewReader(""), false); err != nil {
		t.Fatalf("runAdd: %v", err)
	}

	result, err := runBuild(pkg, "")
	if err != nil {
		t.Fatalf("runBuild: %v", err)
	}

	entries := zipEntries(t, result.artifactPath)
	for _, want := range []string{
		metadataJsonName,
		manifestLockJsonName,
		"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json",
		"assets/ui-plugins/demo-plugin-one/dist/index.html",
		"assets/ui-plugins/demo-plugin-one/dist/nested/chunk.js",
	} {
		if !entries[want] {
			t.Errorf("expected zip entry %q, got %v", want, entries)
		}
	}

	lock, err := manifestFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("manifestFromZip: %v", err)
	}
	if len(lock.Assets) != 1 || lock.Assets[0].Alias != "demo-plugin-one" {
		t.Errorf("expected ui-plugin attribution in zip lock, got %#v", lock.Assets)
	}
	if lock.Publisher != "acme" || lock.Version != "1.0.0" {
		t.Errorf("expected publisher/version attribution, got %#v", lock)
	}
	if lock.BuiltAt.IsZero() {
		t.Error("expected builtAt to be set")
	}
}

// TestRunAddUIPluginMissingPathDoesNotExport checks a mistyped workspace path. Add fails
// locally and does not post the path to the export API as an object id.
func TestRunAddUIPluginMissingPathDoesNotExport(t *testing.T) {
	pkg := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		t.Fatal("export must not be called for a missing UI plugin path")
		return nil, nil
	}}

	missing := filepath.Join(t.TempDir(), "ui-plugin-")
	selections := []selection{{ot: otByFlag(t, "ui-plugin"), value: missing}}
	_, err := runAdd(context.Background(), c, pkg, selections, &bytes.Buffer{}, strings.NewReader(""), false)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected a missing-path error, got %v", err)
	}
	if len(c.postBodies) != 0 {
		t.Fatalf("expected no export request, got %d", len(c.postBodies))
	}
}

// TestRunAddUIPluginPlainDirectoryDoesNotExport checks a directory that exists but has no
// sp-ui-plugin.json. Add treats that directory as a local path and does not export it.
func TestRunAddUIPluginPlainDirectoryDoesNotExport(t *testing.T) {
	pkg := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		t.Fatal("export must not be called for a directory that is not a UI plugin workspace")
		return nil, nil
	}}

	dir := t.TempDir()
	selections := []selection{{ot: otByFlag(t, "ui-plugin"), value: dir}}
	_, err := runAdd(context.Background(), c, pkg, selections, &bytes.Buffer{}, strings.NewReader(""), false)
	if err == nil || !strings.Contains(err.Error(), uiPluginConfigFileName) {
		t.Fatalf("expected a workspace error, got %v", err)
	}
	if len(c.postBodies) != 0 {
		t.Fatalf("expected no export request, got %d", len(c.postBodies))
	}
}

// TestRunAddUIPluginNameStillExports checks a bare plugin name. Add still fetches it from the tenant.
func TestRunAddUIPluginNameStillExports(t *testing.T) {
	pkg := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"status":"COMPLETE","results":[{"type":"UI_PLUGIN","objects":[{"data":{"id":"demo-plugin-one","name":"Demo"}}]}]}`), nil
	}}

	selections := []selection{{ot: otByFlag(t, "ui-plugin"), value: "demo-plugin-one"}}
	if _, err := runAdd(context.Background(), c, pkg, selections, &bytes.Buffer{}, strings.NewReader(""), true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if len(c.postBodies) != 1 || !strings.Contains(string(c.postBody), `"UI_PLUGIN":["demo-plugin-one"]`) {
		t.Fatalf("expected one export of the plugin name, got %s", c.postBody)
	}
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
