// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadManifestRejectsEmptyFile(t *testing.T) {
	dir := initializedPackage(t) // init writes manifest.lock.json empty
	if _, err := loadManifest(dir); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty-file error, got %v", err)
	}
}

func TestSaveAndLoadManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 8, 19, 12, 30, 0, 0, time.UTC)
	want := newManifest(Metadata{PackageID: "pkg-1", Version: "2.1.0", Publisher: "acme"}, []ManifestAsset{
		{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one"},
	}, now)

	if err := saveManifest(dir, want); err != nil {
		t.Fatalf("saveManifest: %v", err)
	}
	got, err := loadManifest(dir)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}

	if got.PackageID != "pkg-1" || got.Version != "2.1.0" || got.Publisher != "acme" {
		t.Errorf("unexpected attribution: %#v", got)
	}
	if !got.BuiltAt.Equal(now) {
		t.Errorf("expected builtAt %v, got %v", now, got.BuiltAt)
	}
	if len(got.Assets) != 1 || got.Assets[0].Alias != "demo-plugin-one" {
		t.Errorf("unexpected assets: %#v", got.Assets)
	}
	if got.LockfileVersion != lockfileVersion {
		t.Errorf("expected lockfileVersion %d, got %d", lockfileVersion, got.LockfileVersion)
	}
	if got.PublisherTenantID != testPublisherTenantID {
		t.Errorf("expected publisherTenantId %s, got %q", testPublisherTenantID, got.PublisherTenantID)
	}
	raw, err := os.ReadFile(filepath.Join(dir, manifestLockJsonName))
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if strings.Contains(string(raw), `"id"`) || strings.Contains(string(raw), `"files"`) {
		t.Errorf("lock must not persist id or files, got %s", raw)
	}
}

// TestReconcileManifestAssetsKeepsRecordedIdentity checks that ids and names captured by add
// stay on the pinned asset even when the files come from disk.
func TestReconcileManifestAssetsKeepsRecordedIdentity(t *testing.T) {
	locked := []ManifestAsset{
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1.json"}},
		{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one", Files: []string{"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json"}},
	}
	discovered := []ManifestAsset{
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "wf1", Files: []string{"assets/workflows/wf1.json"}},
		{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one", Files: []string{"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json"}},
	}

	pinned, err := reconcileManifestAssets(locked, discovered)
	if err != nil {
		t.Fatalf("reconcileManifestAssets: %v", err)
	}
	if len(pinned) != 2 {
		t.Fatalf("expected 2 assets, got %#v", pinned)
	}

	byKey := map[string]ManifestAsset{}
	for _, a := range pinned {
		byKey[manifestAssetKey(a)] = a
	}

	wf := byKey["WORKFLOW\x00id\x00wf1"]
	if wf.ID != "wf1" || wf.Name != "Onboarding" {
		t.Errorf("expected the recorded id and name, got %#v", wf)
	}

	plugin := byKey["UI_PLUGIN\x00alias\x00demo-plugin-one"]
	if plugin.Name != "Demo Plugin One" {
		t.Errorf("expected the recorded plugin name, got %q", plugin.Name)
	}
	if plugin.ID != "" {
		t.Errorf("expected UI plugin to carry no id, got %q", plugin.ID)
	}
}

// TestReconcileManifestAssetsFillsMissingFileList covers a lock written before assets pinned
// their files, where the recorded asset must take the files that are on disk instead of
// failing the build.
func TestReconcileManifestAssetsFillsMissingFileList(t *testing.T) {
	locked := []ManifestAsset{{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one"}}
	diskFiles := []string{
		"assets/ui-plugins/demo-plugin-one/dist/index.html",
		"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json",
	}
	discovered := []ManifestAsset{{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one", Files: diskFiles}}

	pinned, err := reconcileManifestAssets(locked, discovered)
	if err != nil {
		t.Fatalf("reconcileManifestAssets: %v", err)
	}
	if len(pinned) != 1 {
		t.Fatalf("expected 1 asset, got %#v", pinned)
	}
	if !sameFiles(pinned[0].Files, diskFiles) {
		t.Errorf("expected the files on disk, got %#v", pinned[0].Files)
	}
}

// TestReconcileManifestAssetsRejectsDuplicateEntry covers two lock entries claiming the same
// asset, where there is no way to tell which one owns the files.
func TestReconcileManifestAssetsRejectsDuplicateEntry(t *testing.T) {
	locked := []ManifestAsset{
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1.json"}},
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1.json"}},
	}

	_, err := reconcileManifestAssets(locked, nil)
	if err == nil || !strings.Contains(err.Error(), `records workflow "Onboarding" twice`) {
		t.Fatalf("expected duplicate entry error naming the workflow, got %v", err)
	}
}

// TestReconcileManifestAssetsRejectsDuplicateOnDisk covers two exported files that claim the
// same workflow id, which the lock cannot attribute to a single asset.
func TestReconcileManifestAssetsRejectsDuplicateOnDisk(t *testing.T) {
	locked := []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		ID:              "wf1",
		Name:            "Onboarding",
		Files:           []string{"assets/workflows/wf1.json"},
	}}
	discovered := []ManifestAsset{
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1.json"}},
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1-copy.json"}},
	}

	_, err := reconcileManifestAssets(locked, discovered)
	if err == nil || !strings.Contains(err.Error(), "appears more than once") {
		t.Fatalf("expected duplicate on disk error, got %v", err)
	}
	if !strings.Contains(err.Error(), "assets/workflows/wf1.json") || !strings.Contains(err.Error(), "assets/workflows/wf1-copy.json") {
		t.Fatalf("expected both file lists, got %v", err)
	}
}

// TestReconcileManifestAssetsErrorReadsPlainly checks the message a publisher sees: assets are
// named the way they appear in the package, paths are listed one per line, and no internal key
// or Go value shows up.
func TestReconcileManifestAssetsErrorReadsPlainly(t *testing.T) {
	locked := []ManifestAsset{{
		MarketplaceType: "UI_PLUGIN",
		Name:            "Demo Plugin One",
		Alias:           "demo-plugin-one",
		Files: []string{
			"assets/ui-plugins/demo-plugin-one/dist/main-OLD.js",
			"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json",
		},
	}}
	discovered := []ManifestAsset{
		{
			MarketplaceType: "UI_PLUGIN",
			Name:            "Demo Plugin One",
			Alias:           "demo-plugin-one",
			Files: []string{
				"assets/ui-plugins/demo-plugin-one/dist/main-NEW.js",
				"assets/ui-plugins/demo-plugin-one/sp-ui-plugin.json",
			},
		},
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Onboarding", Files: []string{"assets/workflows/wf1.json"}},
	}

	_, err := reconcileManifestAssets(locked, discovered)
	if err == nil {
		t.Fatal("expected the changed plugin files and the unrecorded workflow to fail")
	}
	msg := err.Error()

	// The internal asset key and Go slice formatting must never reach the terminal.
	for _, unwanted := range []string{"\x00", "\\x00", "UI_PLUGIN", "[assets/"} {
		if strings.Contains(msg, unwanted) {
			t.Errorf("expected no %q in the message, got:\n%s", unwanted, msg)
		}
	}

	wantLines := []string{
		`UI plugin "demo-plugin-one" has different files than manifest.lock.json recorded`,
		"added under assets/:",
		"        assets/ui-plugins/demo-plugin-one/dist/main-NEW.js",
		"no longer under assets/:",
		"        assets/ui-plugins/demo-plugin-one/dist/main-OLD.js",
		`workflow "Onboarding" is under assets/ but was never added to manifest.lock.json`,
		"For anything you meant to include, run 'sail marketplace add' with the matching flag",
		"For anything you meant to remove, run 'sail marketplace remove' with the matching flag",
	}
	for _, want := range wantLines {
		if !strings.Contains(msg, want) {
			t.Errorf("expected %q in the message, got:\n%s", want, msg)
		}
	}
}

// TestDescribeManifestAsset covers how each kind of asset is named in error output, including
// an entry that carries only a type.
func TestDescribeManifestAsset(t *testing.T) {
	tests := []struct {
		name  string
		asset ManifestAsset
		want  string
	}{
		{
			name:  "ui plugin uses its alias",
			asset: ManifestAsset{MarketplaceType: "UI_PLUGIN", Name: "Demo Plugin One", Alias: "demo-plugin-one"},
			want:  `UI plugin "demo-plugin-one"`,
		},
		{
			name:  "named object uses its name",
			asset: ManifestAsset{MarketplaceType: "EXTENSION_FUNCTION", ID: "ef1", Name: "Lookup Manager"},
			want:  `extension function "Lookup Manager"`,
		},
		{
			name:  "object named after its id shows the id once",
			asset: ManifestAsset{MarketplaceType: "RULE", ID: "rule-abc", Name: "rule-abc"},
			want:  "rule rule-abc",
		},
		{
			name:  "entry with only a type still reads as words",
			asset: ManifestAsset{MarketplaceType: "TRANSFORM"},
			want:  "transform",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeManifestAsset(tt.asset); got != tt.want {
				t.Errorf("describeManifestAsset() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCollectManifestAssetsScansAssetTree(t *testing.T) {
	pkg := initializedPackage(t)

	workflows := filepath.Join(pkg, assetsDirName, "workflows")
	if err := os.MkdirAll(workflows, 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflows, "wf1.json"), []byte(`{"id":"wf1","name":"Onboarding"}`), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	pluginRoot := filepath.Join(pkg, assetsDirName, uiPluginAssetFolder, "demo-plugin-one")
	if err := os.MkdirAll(filepath.Join(pluginRoot, "dist"), 0o755); err != nil {
		t.Fatalf("mkdir plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, uiPluginConfigFileName),
		[]byte(`{"manifest":{"alias":"demo-plugin-one","name":{"en":"Demo Plugin One"},"slots":[{"slotId":"full-page"}]}}`), 0o644); err != nil {
		t.Fatalf("write plugin config: %v", err)
	}

	assets, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collectManifestAssets: %v", err)
	}
	if len(assets) != 2 {
		t.Fatalf("expected 2 assets, got %#v", assets)
	}

	// Sorted by type: UI_PLUGIN before WORKFLOW.
	if assets[0].MarketplaceType != "UI_PLUGIN" || assets[0].Alias != "demo-plugin-one" {
		t.Errorf("unexpected plugin asset: %#v", assets[0])
	}
	if assets[0].Name != "Demo Plugin One" {
		t.Errorf("expected name from sp-ui-plugin.json, got %q", assets[0].Name)
	}
	if assets[1].MarketplaceType != "WORKFLOW" || assets[1].ID != "wf1" {
		t.Errorf("unexpected workflow asset: %#v", assets[1])
	}
	if assets[1].Name != "Onboarding" {
		t.Errorf("expected name read from the object, got %q", assets[1].Name)
	}
	wantWorkflowSRN := "srn:" + testPublisherTenantID + ":marketplace:workflow:wf1"
	if assets[1].SourceSRN != wantWorkflowSRN {
		t.Errorf("expected sourceSrn %q, got %q", wantWorkflowSRN, assets[1].SourceSRN)
	}
	if assets[1].Path != "assets/workflows/wf1.json" || assets[1].SHA256 == "" {
		t.Errorf("expected workflow path and sha256, got %#v", assets[1])
	}
	wantPluginSRN := "srn:" + testPublisherTenantID + ":marketplace:ui-plugin:demo-plugin-one"
	if assets[0].SourceSRN != wantPluginSRN || assets[0].Path != "assets/ui-plugins/demo-plugin-one" {
		t.Errorf("expected plugin sourceSrn and directory path, got %#v", assets[0])
	}
	if assets[0].SHA256 == "" {
		t.Error("expected plugin tree hash")
	}
}

// TestCollectManifestAssetsFallsBackToFileName covers an asset whose JSON carries no id/name,
// where the file stem is the only identity available.
func TestCollectManifestAssetsFallsBackToFileName(t *testing.T) {
	pkg := initializedPackage(t)
	rules := filepath.Join(pkg, assetsDirName, "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatalf("mkdir rules: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rules, "rule-abc.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatalf("write rule: %v", err)
	}

	assets, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collectManifestAssets: %v", err)
	}
	if len(assets) != 1 {
		t.Fatalf("expected 1 asset, got %#v", assets)
	}
	if assets[0].ID != "rule-abc" || assets[0].Name != "rule-abc" {
		t.Errorf("expected file-name fallback, got %#v", assets[0])
	}
}

// TestCollectManifestAssetsReadsWidgetUniqueName covers widget specs that identify themselves
// with widgetUniqueName instead of generic id and name fields.
func TestCollectManifestAssetsReadsWidgetUniqueName(t *testing.T) {
	pkg := initializedPackage(t)
	widgets := filepath.Join(pkg, assetsDirName, "widgets")
	if err := os.MkdirAll(widgets, 0o755); err != nil {
		t.Fatalf("mkdir widgets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(widgets, "AcmeSolar.UsageTrend.json"), []byte(`{"widgetUniqueName":"AcmeSolar.UsageTrend","widgetType":"STANDARD"}`), 0o644); err != nil {
		t.Fatalf("write widget: %v", err)
	}

	assets, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collectManifestAssets: %v", err)
	}
	if len(assets) != 1 {
		t.Fatalf("expected 1 asset, got %#v", assets)
	}
	if assets[0].MarketplaceType != "WIDGET" || assets[0].ID != "AcmeSolar.UsageTrend" || assets[0].Name != "AcmeSolar.UsageTrend" {
		t.Errorf("unexpected widget asset: %#v", assets[0])
	}
}

// TestValidateManifestAssetsRejectsUnrecordedFile covers a file that appeared next to an asset
// without going through add, which the build must not package.
func TestValidateManifestAssetsRejectsUnrecordedFile(t *testing.T) {
	locked := []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		ID:              "wf1",
		Name:            "Workflow",
		Files:           []string{"assets/workflows/wf1.json"},
	}}
	discovered := append([]ManifestAsset{}, locked...)
	discovered[0].Files = append(discovered[0].Files, "assets/workflows/extra.txt")

	err := validateManifestAssets(locked, discovered)
	if err == nil || !strings.Contains(err.Error(), "assets/workflows/extra.txt") {
		t.Fatalf("expected the unrecorded file to be named, got %v", err)
	}
}

// TestValidateManifestAssetsRejectsMissingRecordedAsset covers a lock entry whose files were
// deleted from the package.
func TestValidateManifestAssetsRejectsMissingRecordedAsset(t *testing.T) {
	locked := []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		ID:              "wf1",
		Name:            "Workflow",
		Files:           []string{"assets/workflows/wf1.json"},
	}}

	err := validateManifestAssets(locked, nil)
	if err == nil || !strings.Contains(err.Error(), `workflow "Workflow" is recorded in manifest.lock.json but its files are gone`) {
		t.Fatalf("expected the missing asset to be named, got %v", err)
	}
}

func TestApiTypeForFolder(t *testing.T) {
	tests := map[string]string{
		"ui-plugins": "UI_PLUGIN",
		"workflows":  "WORKFLOW",
		"transforms": "TRANSFORM",
		"widgets":    "WIDGET",
	}
	for folder, want := range tests {
		if got := apiTypeForFolder(folder); got != want {
			t.Errorf("apiTypeForFolder(%q) = %q, want %q", folder, got, want)
		}
	}
}

func TestBuildAndParseSourceSRN(t *testing.T) {
	srn, err := buildSourceSRN(testPublisherTenantID, "TRANSFORM", "ff1f14d86c8c4941b5c9955ebed38296")
	if err != nil {
		t.Fatalf("buildSourceSRN: %v", err)
	}
	want := "srn:" + testPublisherTenantID + ":marketplace:transform:ff1f14d86c8c4941b5c9955ebed38296"
	if srn != want {
		t.Errorf("got %q, want %q", srn, want)
	}
	if err := validateSourceSRN(srn, testPublisherTenantID, "TRANSFORM", "ff1f14d86c8c4941b5c9955ebed38296"); err != nil {
		t.Errorf("validateSourceSRN: %v", err)
	}
	if _, err := buildSourceSRN(testPublisherTenantID, "WORKFLOW", "id:with:colons"); err == nil {
		t.Error("expected identifier with colons to be rejected")
	}
	if _, _, _, _, err := parseSourceSRN("srn:acme:isc:workflow:wf1"); err == nil {
		t.Error("expected non-marketplace product to be rejected")
	}
}

func TestSourceSrnIdentifierKind(t *testing.T) {
	asset := ManifestAsset{MarketplaceType: "TRANSFORM", ID: "ff1f14d86c8c4941b5c9955ebed38296", Name: "UserNormalizer"}

	gotID, err := sourceSrnIdentifierFor(asset, srnIDByObjectID)
	if err != nil {
		t.Fatalf("id kind: %v", err)
	}
	if gotID != asset.ID {
		t.Errorf("id kind: got %q, want object id", gotID)
	}

	gotName, err := sourceSrnIdentifierFor(asset, srnIDByObjectName)
	if err != nil {
		t.Fatalf("name kind: %v", err)
	}
	if gotName != asset.Name {
		t.Errorf("name kind: got %q, want object name", gotName)
	}

	current, err := sourceSrnIdentifier(asset)
	if err != nil {
		t.Fatalf("current kind: %v", err)
	}
	if current != asset.ID {
		t.Errorf("current policy must stay object id until the marketplace contract switches; got %q", current)
	}

	plugin := ManifestAsset{MarketplaceType: "UI_PLUGIN", Alias: "access-request-plugin", Name: "Access Request Plugin", ID: "should-not-win"}
	gotAlias, err := sourceSrnIdentifierFor(plugin, srnIDByObjectName)
	if err != nil {
		t.Fatalf("plugin: %v", err)
	}
	if gotAlias != plugin.Alias {
		t.Errorf("UI plugin identifier must stay the alias under either kind, got %q", gotAlias)
	}
}

func TestCollectManifestAssetsReadsNativeVersion(t *testing.T) {
	pkg := initializedPackage(t)
	dir := filepath.Join(pkg, assetsDirName, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wf1.json"), []byte(`{"id":"wf1","name":"Onboarding","version":12}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	assets, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collectManifestAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].NativeVersion != "12" {
		t.Fatalf("expected nativeVersion 12, got %#v", assets)
	}
}

func TestValidatePackageAssetLockRejectsHashMismatch(t *testing.T) {
	dir := initializedPackage(t)
	meta := Metadata{Version: "1.0.0", Publisher: "acme"}
	wfDir := filepath.Join(dir, assetsDirName, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(wfDir, "wf1.json")
	if err := os.WriteFile(path, []byte(`{"id":"wf1","name":"Onboarding"}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	lockCurrentAssets(t, dir, meta)

	if err := os.WriteFile(path, []byte(`{"id":"wf1","name":"Onboarding","changed":true}`), 0o644); err != nil {
		t.Fatalf("mutate: %v", err)
	}
	err := validatePackageAssetLock(dir)
	if err == nil || !strings.Contains(err.Error(), "different content") {
		t.Fatalf("expected hash mismatch, got %v", err)
	}
}

// TestRecordManifestAssetsWithoutLoginPinsHashButNotSRN covers a local-only `add` run before
// login: stamping must not fail, the content hash is still pinned, and sourceSrn is left blank
// for push/publish to fill and enforce.
func TestRecordManifestAssetsWithoutLoginPinsHashButNotSRN(t *testing.T) {
	saved := publisherTenantIDForTest
	publisherTenantIDForTest = ""
	savedAuthToken := authToken
	authToken = func() (string, error) { return "", errors.New("not logged in") }
	t.Cleanup(func() {
		publisherTenantIDForTest = saved
		authToken = savedAuthToken
	})

	dir := initializedPackage(t)
	wfDir := filepath.Join(dir, assetsDirName, "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rel := filepath.ToSlash(filepath.Join(assetsDirName, "workflows", "wf1.json"))
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(`{"id":"wf1","name":"Onboarding"}`), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	added := []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		ID:              "wf1",
		Name:            "Onboarding",
		Path:            rel,
		Files:           []string{rel},
	}}
	if err := recordManifestAssets(dir, Metadata{Version: "1.0.0", Publisher: "acme"}, added, time.Unix(0, 0)); err != nil {
		t.Fatalf("recordManifestAssets without login: %v", err)
	}

	got, err := loadManifest(dir)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(got.Assets) != 1 {
		t.Fatalf("expected 1 asset, got %#v", got.Assets)
	}
	if got.Assets[0].SHA256 == "" {
		t.Error("expected content hash to be pinned even without login")
	}
	if got.Assets[0].SourceSRN != "" {
		t.Errorf("expected blank sourceSrn without a tenant, got %q", got.Assets[0].SourceSRN)
	}
}

func TestPluginTreeHashChangesWhenDistChanges(t *testing.T) {
	pkg := initializedPackage(t)
	pluginRoot := filepath.Join(pkg, assetsDirName, uiPluginAssetFolder, "demo-plugin-one")
	if err := os.MkdirAll(filepath.Join(pluginRoot, "dist"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, uiPluginConfigFileName),
		[]byte(`{"manifest":{"alias":"demo-plugin-one","name":{"en":"Demo Plugin One"},"slots":[{"slotId":"full-page"}]}}`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, "dist", "index.html"), []byte("v1"), 0o644); err != nil {
		t.Fatalf("write dist: %v", err)
	}
	before, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, "dist", "index.html"), []byte("v2"), 0o644); err != nil {
		t.Fatalf("change dist: %v", err)
	}
	after, err := collectManifestAssets(pkg)
	if err != nil {
		t.Fatalf("collect after: %v", err)
	}
	if before[0].SHA256 == after[0].SHA256 {
		t.Fatalf("expected tree hash to change, both %s", before[0].SHA256)
	}
}
