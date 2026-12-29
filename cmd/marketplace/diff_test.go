// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// staticResolver returns a fixed inventory, so engine and formatter tests do not touch disk.
type staticResolver struct {
	entries []contentEntry
	err     error
}

func (s staticResolver) resolve(ctx context.Context) ([]contentEntry, string, error) {
	return s.entries, "", s.err
}

func TestDiffContentsAddedRemovedChanged(t *testing.T) {
	from := []contentEntry{
		{ObjectType: "WORKFLOW", AssetPath: "workflows/wf-old.json", Digest: "sha256:a"},
		{ObjectType: "WORKFLOW", AssetPath: "workflows/shared.json", Digest: "sha256:s1"},
		{ObjectType: "TRANSFORM", AssetPath: "transforms/lowerCase.json", Digest: "sha256:t1"},
	}
	to := []contentEntry{
		{ObjectType: "WORKFLOW", AssetPath: "workflows/wf-new.json", Digest: "sha256:b"},
		{ObjectType: "WORKFLOW", AssetPath: "workflows/shared.json", Digest: "sha256:s2"},
	}

	result := diffContents(from, to)

	if len(result.Added) != 1 || result.Added[0].AssetPath != "workflows/wf-new.json" {
		t.Fatalf("added = %+v, want only wf-new", result.Added)
	}
	if len(result.Removed) != 2 {
		t.Fatalf("removed = %+v, want wf-old and lowerCase", result.Removed)
	}
	if len(result.Changed) != 1 || result.Changed[0].To.AssetPath != "workflows/shared.json" {
		t.Fatalf("changed = %+v, want only shared", result.Changed)
	}
}

func TestDiffContentsNoDifferences(t *testing.T) {
	entries := []contentEntry{{ObjectType: "WORKFLOW", AssetPath: "workflows/wf.json", Digest: "sha256:a"}}
	result := diffContents(entries, entries)
	if !result.empty() {
		t.Fatalf("expected no differences, got %+v", result)
	}
}

func TestDiffSubFilesForChangedPlugin(t *testing.T) {
	from := []contentEntry{{
		ObjectType: "UI_PLUGIN", AssetPath: "ui-plugins/demo", Digest: "sha256:d1",
		Files: []subFile{{Path: "manifest.json", Digest: "sha256:m1"}, {Path: "keep.js", Digest: "sha256:k1"}, {Path: "gone.png", Digest: "sha256:g1"}},
	}}
	to := []contentEntry{{
		ObjectType: "UI_PLUGIN", AssetPath: "ui-plugins/demo", Digest: "sha256:d2",
		Files: []subFile{{Path: "manifest.json", Digest: "sha256:m2"}, {Path: "keep.js", Digest: "sha256:k1"}, {Path: "added.js", Digest: "sha256:a1"}},
	}}

	result := diffContents(from, to)
	if len(result.Changed) != 1 {
		t.Fatalf("changed = %+v, want one plugin", result.Changed)
	}
	got := map[string]string{}
	for _, f := range result.Changed[0].Files {
		got[f.Path] = f.Status
	}
	want := map[string]string{"manifest.json": "changed", "gone.png": "removed", "added.js": "added"}
	for path, status := range want {
		if got[path] != status {
			t.Errorf("file %s = %q, want %q (all %+v)", path, got[path], status, result.Changed[0].Files)
		}
	}
	if _, ok := got["keep.js"]; ok {
		t.Errorf("unchanged keep.js should not be reported: %+v", result.Changed[0].Files)
	}
}

func TestWriteDiffTextGrouping(t *testing.T) {
	result := diffContents(
		[]contentEntry{
			{ObjectType: "WORKFLOW", AssetPath: "workflows/wf-old.json", Digest: "sha256:a"},
			{ObjectType: "WORKFLOW", AssetPath: "workflows/shared.json", Digest: "sha256:s1"},
			{ObjectType: "TRANSFORM", AssetPath: "transforms/lowerCase.json", Digest: "sha256:t1"},
		},
		[]contentEntry{
			{ObjectType: "WORKFLOW", AssetPath: "workflows/wf-new.json", Digest: "sha256:b"},
			{ObjectType: "WORKFLOW", AssetPath: "workflows/shared.json", Digest: "sha256:s2"},
		},
	)

	var buf bytes.Buffer
	if err := writeDiffText(&buf, result, "1.1.0", "1.0.0"); err != nil {
		t.Fatalf("writeDiffText: %v", err)
	}

	want := "1.1.0 -> 1.0.0\n" +
		"transforms\n" +
		"  - lowerCase.json\n" +
		"workflows\n" +
		"  * shared.json\n" +
		"  + wf-new.json\n" +
		"  - wf-old.json\n"
	if buf.String() != want {
		t.Fatalf("text output mismatch:\n got:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestWriteDiffTextNestedPlugin(t *testing.T) {
	result := diffContents(
		[]contentEntry{{ObjectType: "UI_PLUGIN", AssetPath: "ui-plugins/demo", Digest: "sha256:d1",
			Files: []subFile{{Path: "manifest.json", Digest: "sha256:m1"}, {Path: "gone.png", Digest: "sha256:g1"}}}},
		[]contentEntry{{ObjectType: "UI_PLUGIN", AssetPath: "ui-plugins/demo", Digest: "sha256:d2",
			Files: []subFile{{Path: "manifest.json", Digest: "sha256:m2"}, {Path: "added.js", Digest: "sha256:a1"}}}},
	)

	var buf bytes.Buffer
	if err := writeDiffText(&buf, result, "a", "b"); err != nil {
		t.Fatalf("writeDiffText: %v", err)
	}
	want := "a -> b\n" +
		"ui-plugins\n" +
		"  demo\n" +
		"    + added.js\n" +
		"    - gone.png\n" +
		"    * manifest.json\n"
	if buf.String() != want {
		t.Fatalf("nested output mismatch:\n got:\n%s\nwant:\n%s", buf.String(), want)
	}
}

func TestWriteDiffTextNoDifferences(t *testing.T) {
	var buf bytes.Buffer
	if err := writeDiffText(&buf, diffResult{}, "local", "1.0.0"); err != nil {
		t.Fatalf("writeDiffText: %v", err)
	}
	if got := buf.String(); got != "No differences between local and 1.0.0.\n" {
		t.Fatalf("no-diff message = %q", got)
	}
}

func TestRunDiffJSONOutput(t *testing.T) {
	from := staticResolver{entries: []contentEntry{{ObjectType: "WORKFLOW", AssetPath: "workflows/gone.json", Digest: "sha256:a"}}}
	to := staticResolver{entries: []contentEntry{{ObjectType: "WORKFLOW", AssetPath: "workflows/new.json", Digest: "sha256:b"}}}

	var buf bytes.Buffer
	if err := runDiff(context.Background(), from, to, "1.1.0", "1.0.0", outputJSON, &buf); err != nil {
		t.Fatalf("runDiff: %v", err)
	}

	var decoded diffResult
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, buf.String())
	}
	if len(decoded.Added) != 1 || decoded.Added[0].AssetPath != "workflows/new.json" {
		t.Fatalf("json added = %+v", decoded.Added)
	}
	if len(decoded.Removed) != 1 || decoded.Removed[0].AssetPath != "workflows/gone.json" {
		t.Fatalf("json removed = %+v", decoded.Removed)
	}
}

func TestRunDiffResolverErrorPropagates(t *testing.T) {
	from := staticResolver{err: context.Canceled}
	to := staticResolver{}
	if err := runDiff(context.Background(), from, to, "a", "b", outputText, &bytes.Buffer{}); err == nil {
		t.Fatal("expected resolver error to propagate")
	}
}

// TestInventoryLocalAssets is the golden test that locks the inventory format a published side
// must also produce: assets-relative paths, sha256: digests, and the plugin rollup.
func TestInventoryLocalAssets(t *testing.T) {
	dir := t.TempDir()
	transform := `{"name":"My Transform"}`
	pluginManifestJSON := `{"manifest":{"name":{"en":"Demo Plugin"}}}`
	indexHTML := `<html>hi</html>`
	writeFiles(t, dir, map[string]string{
		"assets/transforms/abc.json":               transform,
		"assets/ui-plugins/demo/sp-ui-plugin.json": pluginManifestJSON,
		"assets/ui-plugins/demo/dist/index.html":   indexHTML,
	})

	entries, err := inventoryLocalAssets(dir)
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d: %+v", len(entries), entries)
	}

	// Sorted by asset path: transforms/... before ui-plugins/...
	tr := entries[0]
	if tr.ObjectType != "TRANSFORM" || tr.AssetPath != "transforms/abc.json" || tr.Name != "My Transform" {
		t.Fatalf("transform entry wrong: %+v", tr)
	}
	if tr.Digest != sha256Prefixed(transform) {
		t.Fatalf("transform digest = %q, want %q", tr.Digest, sha256Prefixed(transform))
	}

	pl := entries[1]
	if pl.ObjectType != "UI_PLUGIN" || pl.AssetPath != "ui-plugins/demo" || pl.Name != "Demo Plugin" {
		t.Fatalf("plugin entry wrong: %+v", pl)
	}
	// Files sorted by path, relative to the plugin dir, each sha256:-prefixed.
	if len(pl.Files) != 2 || pl.Files[0].Path != "dist/index.html" || pl.Files[1].Path != "sp-ui-plugin.json" {
		t.Fatalf("plugin files wrong: %+v", pl.Files)
	}
	if pl.Files[0].Digest != sha256Prefixed(indexHTML) {
		t.Fatalf("plugin file digest = %q, want %q", pl.Files[0].Digest, sha256Prefixed(indexHTML))
	}
	if !strings.HasPrefix(pl.Digest, "sha256:") {
		t.Fatalf("plugin rollup digest missing sha256: prefix: %q", pl.Digest)
	}
}

// TestInventoryLocalAssetsForms locks the folder `add` writes forms into (assets/forms/, see add.go
// objectTypes and the installer's srnSegments) to FORM_DEFINITION, so forms are inventoried by diff
// rather than silently skipped as an unknown folder.
func TestInventoryLocalAssetsForms(t *testing.T) {
	dir := t.TempDir()
	form := `{"id":"f1","name":"My Form"}`
	writeFiles(t, dir, map[string]string{"assets/forms/f1.json": form})

	entries, err := inventoryLocalAssets(dir)
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 entry, got %d: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.ObjectType != "FORM_DEFINITION" || e.AssetPath != "forms/f1.json" || e.Name != "My Form" {
		t.Fatalf("form entry wrong: %+v", e)
	}
	if e.Digest != sha256Prefixed(form) {
		t.Fatalf("form digest = %q, want %q", e.Digest, sha256Prefixed(form))
	}
}

func TestLocalContentResolverReflectsDisk(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	writeFiles(t, dirA, map[string]string{"assets/workflows/wf.json": `{"id":"wf1","v":1}`})
	writeFiles(t, dirB, map[string]string{"assets/workflows/wf.json": `{"id":"wf1","v":2}`})

	var buf bytes.Buffer
	err := runDiff(context.Background(),
		localContentResolver{dir: dirA}, localContentResolver{dir: dirB},
		"local-a", "local-b", outputText, &buf)
	if err != nil {
		t.Fatalf("runDiff: %v", err)
	}
	if !strings.Contains(buf.String(), "workflows") || !strings.Contains(buf.String(), "* wf.json") {
		t.Fatalf("expected wf.json reported changed, got:\n%s", buf.String())
	}
}

func TestLocalContentResolverNoAssets(t *testing.T) {
	_, _, err := localContentResolver{dir: t.TempDir()}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected error for a directory with no assets")
	}
	if !strings.Contains(err.Error(), assetsDirName) {
		t.Fatalf("error should mention the assets directory, got: %v", err)
	}
}

func TestAPIContentResolverParsesContents(t *testing.T) {
	body := `{"packageId":"pkg","version":"1.0.0","contents":[
		{"objectType":"TRANSFORM","assetPath":"transforms/x.json","name":"X","digest":"sha256:aaa"},
		{"objectType":"UI_PLUGIN","assetPath":"ui-plugins/demo","name":"Demo","digest":"sha256:bbb",
		 "files":[{"path":"dist/index.html","digest":"sha256:ccc"}]}
	]}`
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, body), nil
	}}

	entries, label, err := apiContentResolver{client: fc, packageID: "pkg", version: "1.0.0"}.resolve(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if fc.lastURL != "/marketplace/v1/packages/pkg/contents?version=1.0.0" {
		t.Fatalf("unexpected URL: %q", fc.lastURL)
	}
	if label != "1.0.0" {
		t.Fatalf("resolved label = %q, want the echoed version 1.0.0", label)
	}
	if len(entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(entries))
	}
	if entries[0].AssetPath != "transforms/x.json" || entries[0].Digest != "sha256:aaa" {
		t.Fatalf("transform mapped wrong: %+v", entries[0])
	}
	if len(entries[1].Files) != 1 || entries[1].Files[0].Path != "dist/index.html" || entries[1].Files[0].Digest != "sha256:ccc" {
		t.Fatalf("plugin files mapped wrong: %+v", entries[1])
	}
}

func TestAPIContentResolverLatestSendsNoVersionAndEchoesResolved(t *testing.T) {
	// An explicit version is not requested; the contents endpoint resolves latest and echoes it,
	// and a follow-up package lookup reports the status (published here, so no annotation).
	fc := &fakeClient{getFn: func(ctx context.Context, u string, headers map[string]string) (*http.Response, error) {
		if strings.Contains(u, "/contents") {
			return jsonResponse(http.StatusOK, `{"packageId":"pkg","version":"2.0.0","contents":[]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"latestVersion":"2.0.0","versionDetails":{"status":"PUBLISHED"}}`), nil
	}}
	_, label, err := apiContentResolver{client: fc, packageID: "pkg", version: latestRef}.resolve(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if label != "2.0.0" {
		t.Fatalf("resolved label = %q, want the echoed latest version 2.0.0", label)
	}
}

func TestAPIContentResolverFlagsNonPublishedLatest(t *testing.T) {
	// The default "latest" can resolve to a draft; a defaulted diff must reveal that in the label
	// so the baseline is not mistaken for the latest published version.
	fc := &fakeClient{getFn: func(ctx context.Context, u string, headers map[string]string) (*http.Response, error) {
		if strings.Contains(u, "/contents") {
			return jsonResponse(http.StatusOK, `{"packageId":"pkg","version":"3.0.0","contents":[]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"latestVersion":"3.0.0","versionDetails":{"status":"DRAFT"}}`), nil
	}}
	_, label, err := apiContentResolver{client: fc, packageID: "pkg", version: latestRef}.resolve(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if label != "3.0.0 (DRAFT)" {
		t.Fatalf("resolved label = %q, want it to flag the DRAFT status", label)
	}
}

func TestAPIContentResolverNotFound(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "9.9.9"}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected a not-found error")
	}
	got := err.Error()
	for _, want := range []string{
		"Version 9.9.9 was not found.",
		"--local",
		"Check the --package-id value",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected error to contain %q, got: %s", want, got)
		}
	}
}

func TestAPIContentResolverNotFoundTrackingIDBeforeVersion(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"not found","trackingId":"t-404"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "1.1.1"}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected a not-found error")
	}
	got := err.Error()
	idAt := strings.Index(got, "Tracking ID: t-404")
	verAt := strings.Index(got, "Version 1.1.1 was not found.")
	if idAt < 0 || verAt < 0 || idAt > verAt {
		t.Fatalf("expected tracking ID before the version sentence, got: %s", got)
	}
}

func TestAPIContentResolverNotFoundKeepsAPIMessage(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"package missing"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "1.1.1"}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected a not-found error")
	}
	got := err.Error()
	for _, want := range []string{"package missing", "Version 1.1.1 was not found."} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected error to contain %q, got: %s", want, got)
		}
	}
}

func TestAPIContentResolverLatestNotFoundStaysGeneric(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: latestRef}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected a not-found error")
	}
	if strings.Contains(fc.lastURL, "version=") {
		t.Fatalf("latest request included a version query: %s", fc.lastURL)
	}
	got := err.Error()
	if !strings.Contains(got, "--local") || strings.Contains(got, "was not found.") {
		t.Fatalf("expected the generic not-found hint, got: %s", got)
	}
}

func TestRunDiffStopsOnMissingFromVersion(t *testing.T) {
	var urls []string
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		urls = append(urls, url)
		if strings.Contains(url, "version=1.0.0") {
			return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
		}
		return jsonResponse(http.StatusOK, `{"version":"1.1.0","contents":[]}`), nil
	}}
	err := runDiff(context.Background(),
		apiContentResolver{client: fc, packageID: "pkg", version: "1.0.0"},
		apiContentResolver{client: fc, packageID: "pkg", version: "1.1.0"},
		"1.0.0", "1.1.0", outputText, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "Version 1.0.0 was not found.") {
		t.Fatalf("expected the from version to be named, got: %v", err)
	}
	for _, url := range urls {
		if strings.Contains(url, "version=1.1.0") {
			t.Fatalf("requested the to version after from failed: %v", urls)
		}
	}
}

func TestAPIContentResolverNon404OmitsVersionSentence(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			const body = `{"message":"nope"}`
			fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
				return jsonResponse(code, body), nil
			}}
			_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "9.9.9"}.resolve(context.Background())
			if err == nil {
				t.Fatal("expected an error")
			}
			want := apiErrorf(opDiff, &http.Response{StatusCode: code, Status: http.StatusText(code)}, []byte(body)).Error()
			if err.Error() != want {
				t.Fatalf("got %q, want the current apiErrorf text %q", err.Error(), want)
			}
		})
	}
}

func TestAPIContentResolverRedactedVersion(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "https://example.com"}.resolve(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Version [redacted] was not found.") {
		t.Fatalf("expected the redacted version sentence, got: %v", err)
	}
}

func TestAPIContentResolverEmptySanitizedVersion(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	}}
	_, _, err := apiContentResolver{client: fc, packageID: "pkg", version: "\x00"}.resolve(context.Background())
	if err == nil {
		t.Fatal("expected a not-found error")
	}
	got := err.Error()
	if strings.Contains(got, "was not found.") || !strings.Contains(got, "--local") {
		t.Fatalf("expected the generic hint for an empty sanitized version, got: %s", got)
	}
}

func TestAPIContentResolverLatestStatusLookupNotFound(t *testing.T) {
	fc := &fakeClient{getFn: func(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
		if strings.Contains(url, "/contents") {
			return jsonResponse(http.StatusOK, `{"packageId":"pkg","version":"2.0.0","contents":[]}`), nil
		}
		return jsonResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	}}
	_, label, err := apiContentResolver{client: fc, packageID: "pkg", version: latestRef}.resolve(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if label != "2.0.0" || strings.Contains(label, "was not found.") {
		t.Fatalf("label = %q, want the echoed version without a not-found sentence", label)
	}
}

func TestDiffRefsDefaults(t *testing.T) {
	cases := []struct {
		name           string
		args           []string
		local          bool
		wantFrom, want string
		wantErr        bool
	}{
		{name: "no args", args: nil, wantFrom: latestRef, want: localRef},
		{name: "one arg", args: []string{"1.0.0"}, wantFrom: "1.0.0", want: localRef},
		{name: "two args", args: []string{"1.1.0", "1.0.0"}, wantFrom: "1.1.0", want: "1.0.0"},
		{name: "local needs two dirs", args: nil, local: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, to, err := diffRefs(tc.args, tc.local)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("diffRefs: %v", err)
			}
			if from != tc.wantFrom || to != tc.want {
				t.Fatalf("diffRefs = (%q,%q), want (%q,%q)", from, to, tc.wantFrom, tc.want)
			}
		})
	}
}

func TestDiffCommandLocal(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	writeFiles(t, dirA, map[string]string{"assets/workflows/wf.json": `{"id":"wf1","v":1}`})
	writeFiles(t, dirB, map[string]string{
		"assets/workflows/wf.json":  `{"id":"wf1","v":1}`,
		"assets/transforms/t1.json": `{"id":"t1"}`,
	})

	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newDiffCommand())
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{nameDiff, dirA, dirB, "--local"})

	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\n%s", err, buf.String())
	}
	// t1.json is in dirB only, so from=A to=B reports it added.
	if !strings.Contains(buf.String(), "transforms") || !strings.Contains(buf.String(), "+ t1.json") {
		t.Fatalf("expected transforms + t1.json, got:\n%s", buf.String())
	}
}

// writeFiles writes each path (forward-slash, relative to dir) with the given content.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
}

func sha256Prefixed(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}
