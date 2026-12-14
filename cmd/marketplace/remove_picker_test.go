// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// pickerPackage makes a package with one workflow and two transforms that share a name, so
// matching by name alone would remove both transforms.
func pickerPackage(t *testing.T) string {
	t.Helper()
	output := initializedPackage(t)
	files := map[string]string{
		"assets/workflows/wf1.json": `{"id":"wf1","name":"Joiner"}`,
		"assets/transforms/t1.json": `{"id":"t1","name":"Lowercase"}`,
		"assets/transforms/t2.json": `{"id":"t2","name":"Lowercase"}`,
	}
	for rel, body := range files {
		path := filepath.Join(output, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	seedManifestLock(t, output, []ManifestAsset{
		{MarketplaceType: "WORKFLOW", ID: "wf1", Name: "Joiner", Path: "assets/workflows/wf1.json", Files: []string{"assets/workflows/wf1.json"}},
		{MarketplaceType: "TRANSFORM", ID: "t1", Name: "Lowercase", Path: "assets/transforms/t1.json", Files: []string{"assets/transforms/t1.json"}},
		{MarketplaceType: "TRANSFORM", ID: "t2", Name: "Lowercase", Path: "assets/transforms/t2.json", Files: []string{"assets/transforms/t2.json"}},
	})
	return output
}

// loadedRemovePicker builds the remove picker for output and runs its listers.
func loadedRemovePicker(t *testing.T, output string) pickerModel {
	t.Helper()
	cfg, _, err := removePickerConfig(output)
	if err != nil {
		t.Fatalf("removePickerConfig: %v", err)
	}
	m := newPickerModel(context.Background(), nil, cfg)
	m = runCmd(t, m, m.Init(), 0)
	return send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
}

func TestRemovePickerConfigListsOnlyTypesInThePackage(t *testing.T) {
	output := pickerPackage(t)
	cfg, count, err := removePickerConfig(output)
	if err != nil {
		t.Fatalf("removePickerConfig: %v", err)
	}
	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}
	var types []string
	for _, ot := range cfg.types {
		types = append(types, ot.APIType)
	}
	if got := strings.Join(types, ","); got != "WORKFLOW,TRANSFORM" {
		t.Fatalf("tabs = %s, want WORKFLOW,TRANSFORM", got)
	}
	if cfg.action != "remove" || cfg.source != "the package" {
		t.Fatalf("action=%q source=%q", cfg.action, cfg.source)
	}

	var objects []listedObject
	_, err = cfg.listers["TRANSFORM"](context.Background(), nil, func(page []listedObject) { objects = append(objects, page...) })
	if err != nil {
		t.Fatalf("lister: %v", err)
	}
	if len(objects) != 2 || objects[0].ID == objects[1].ID {
		t.Fatalf("transform rows = %+v, want two rows with different ids", objects)
	}
	for _, o := range objects {
		if o.asset == nil || o.ID != o.asset.Path {
			t.Fatalf("row %+v does not carry its asset path", o)
		}
	}
}

func TestRemovePickerRemovesOnlyThePickedAsset(t *testing.T) {
	output := pickerPackage(t)
	m := loadedRemovePicker(t, output)
	m = moveToTab(t, m, "TRANSFORM")
	m = send(t, m, key("down"))
	m = send(t, m, key(" "))

	picked := m.selections()
	if len(picked) != 1 {
		t.Fatalf("picked %d, want 1", len(picked))
	}
	sel := picked[0].sel
	if sel.asset == nil {
		t.Fatal("the picked selection has no asset")
	}

	var out bytes.Buffer
	count, err := runRemove(context.Background(), output, []selection{sel}, &out)
	if err != nil {
		t.Fatalf("runRemove: %v", err)
	}
	if count != 1 {
		t.Fatalf("removed %d, want 1", count)
	}

	removed := filepath.Join(output, filepath.FromSlash(sel.asset.Path))
	if _, err := os.Stat(removed); !os.IsNotExist(err) {
		t.Fatalf("%s still exists", sel.asset.Path)
	}
	other := "assets/transforms/t1.json"
	if sel.asset.Path == other {
		other = "assets/transforms/t2.json"
	}
	if _, err := os.Stat(filepath.Join(output, filepath.FromSlash(other))); err != nil {
		t.Fatalf("the other transform with the same name was removed: %v", err)
	}
	manifest, err := loadManifest(output)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if len(manifest.Assets) != 2 {
		t.Fatalf("manifest has %d assets, want 2", len(manifest.Assets))
	}
}

func TestRemovePickedAssetThatIsGone(t *testing.T) {
	output := pickerPackage(t)
	gone := ManifestAsset{MarketplaceType: "TRANSFORM", ID: "t9", Name: "Gone", Path: "assets/transforms/t9.json"}
	_, err := runRemove(context.Background(), output, []selection{{ot: otByFlag(t, "transform"), value: gone.Path, asset: &gone}}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no longer in the package") {
		t.Fatalf("err = %v, want 'no longer in the package'", err)
	}
}

func TestRemovePickerConfigEmptyPackage(t *testing.T) {
	output := initializedPackage(t)
	cfg, count, err := removePickerConfig(output)
	if err != nil {
		t.Fatalf("removePickerConfig: %v", err)
	}
	if count != 0 || len(cfg.types) != 0 {
		t.Fatalf("count=%d types=%d, want 0 and 0", count, len(cfg.types))
	}
}

func TestConfirmRemove(t *testing.T) {
	cases := map[string]bool{"y\n": true, "YES\n": true, "n\n": false, "\n": false, "": false, "yep\n": false}
	for input, want := range cases {
		var out bytes.Buffer
		if got := confirmRemove(strings.NewReader(input), &out, 2); got != want {
			t.Errorf("confirmRemove(%q) = %v, want %v", input, got, want)
		}
		if !strings.Contains(out.String(), "Move the 2 picked object(s) to .trash/?") {
			t.Errorf("prompt = %q", out.String())
		}
	}
}

func TestRemoveInteractiveWithoutTerminalFails(t *testing.T) {
	cmd := newRemoveCommand()
	cmd.SetArgs([]string{"--interactive"})
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--interactive needs a terminal") {
		t.Fatalf("err = %v, want the terminal error", err)
	}
}
