// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestRunBuildCreatesArtifactAndDigest(t *testing.T) {
	dir := initializedPackage(t)
	meta := Metadata{
		Version:     "1.0.0",
		Description: "Demo",
		Integrity:   Integrity{Algorithm: "SHA-256", Digest: placeholderDigest},
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName, "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, assetsDirName, "workflows", "wf.json"), []byte(`{"id":"wf1"}`), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{{
		ID: "owner", Label: "Owner", InputType: "IDENTITY",
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Workflow One"}},
	}}}); err != nil {
		t.Fatalf("write questions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, marketplaceConfigDir), 0o755); err != nil {
		t.Fatalf("mkdir publisher config: %v", err)
	}
	if err := os.WriteFile(parameterDefinitionsPath(dir), []byte(`{"parameters":[]}`), 0o644); err != nil {
		t.Fatalf("write publisher parameters: %v", err)
	}
	lockCurrentAssets(t, dir, meta)

	result, err := runBuild(dir, "")
	if err != nil {
		t.Fatalf("runBuild: %v", err)
	}

	wantArtifact := filepath.Join(dir, artifactFileName)
	if result.artifactPath != wantArtifact {
		t.Errorf("expected artifact %q, got %q", wantArtifact, result.artifactPath)
	}
	if _, err := os.Stat(result.artifactPath); err != nil {
		t.Fatalf("expected artifact at %s: %v", result.artifactPath, err)
	}
	if result.digest == "" || result.digest == placeholderDigest {
		t.Errorf("expected computed digest, got %q", result.digest)
	}
	if result.size <= 0 {
		t.Errorf("expected positive artifact size, got %d", result.size)
	}
	second, err := runBuild(dir, "")
	if err != nil {
		t.Fatalf("second runBuild: %v", err)
	}
	if second.digest != result.digest {
		t.Errorf("unchanged package digest changed: %q vs %q", result.digest, second.digest)
	}

	artifactDigest, err := sha256File(result.artifactPath)
	if err != nil {
		t.Fatalf("sha256File artifact: %v", err)
	}
	if artifactDigest != result.digest {
		t.Errorf("expected result digest %q to match artifact hash %q", result.digest, artifactDigest)
	}

	onDisk, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	inZip, err := metadataFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("metadataFromZip: %v", err)
	}
	if onDisk.Integrity.Digest != artifactDigest {
		t.Errorf("on-disk digest %q != artifact hash %q", onDisk.Integrity.Digest, artifactDigest)
	}
	if inZip.Integrity.Digest != placeholderDigest {
		t.Errorf("expected zip metadata digest to stay %q, got %q", placeholderDigest, inZip.Integrity.Digest)
	}

	onDiskLock, err := loadManifest(dir)
	if err != nil {
		t.Fatalf("loadManifest: %v", err)
	}
	if onDiskLock.SHA256 != onDisk.Integrity.Digest {
		t.Errorf("on-disk lock sha256 %q != metadata digest %q", onDiskLock.SHA256, onDisk.Integrity.Digest)
	}
	inZipLock, err := manifestFromZip(result.artifactPath)
	if err != nil {
		t.Fatalf("manifestFromZip: %v", err)
	}
	if inZipLock.SHA256 != "" {
		t.Errorf("expected empty zip lock sha256, got %q", inZipLock.SHA256)
	}

	entries := zipEntries(t, result.artifactPath)
	for _, want := range []string{"metadata.json", "manifest.lock.json", "README.md", "assets/workflows/wf.json", "install/questions.json"} {
		if !entries[want] {
			t.Errorf("expected zip to contain %q, got entries %v", want, entries)
		}
	}
	if entries[".sailpoint/marketplace-parameters.json"] {
		t.Errorf("publisher parameter definitions must not be included in the package")
	}
}

// The catalogue owns the listing name, so metadata.json omits it and the directory name does not
// affect the digest.
func TestRunBuildDigestIndependentOfPackageName(t *testing.T) {
	dir, _ := seedPublishablePackage(t, true)
	first, err := runBuild(dir, "")
	if err != nil {
		t.Fatalf("runBuild: %v", err)
	}

	local, err := os.ReadFile(filepath.Join(dir, metadataJsonName))
	if err != nil {
		t.Fatalf("read metadata.json: %v", err)
	}
	for _, data := range [][]byte{local, zipFileBytes(t, first.artifactPath, metadataJsonName)} {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("parse metadata.json: %v", err)
		}
		if _, found := raw["name"]; found {
			t.Errorf("expected metadata.json to have no name, got %s", data)
		}
	}

	renamed := filepath.Join(filepath.Dir(dir), "renamed-listing")
	if err := os.Rename(dir, renamed); err != nil {
		t.Fatalf("rename package dir: %v", err)
	}
	second, err := runBuild(renamed, "")
	if err != nil {
		t.Fatalf("runBuild after rename: %v", err)
	}
	if second.digest != first.digest {
		t.Errorf("expected the digest to survive a rename, got %s then %s", first.digest, second.digest)
	}
	if filepath.Base(second.artifactPath) != artifactFileName {
		t.Errorf("expected artifact %s, got %s", artifactFileName, second.artifactPath)
	}
}

func TestRunBuildRejectsInvalidPackageDir(t *testing.T) {
	_, err := runBuild(t.TempDir(), "")
	if err == nil || !strings.Contains(err.Error(), "not a valid marketplace package") {
		t.Fatalf("expected not-a-valid-package error, got %v", err)
	}
}

func TestRunBuildRequiresAssets(t *testing.T) {
	dir := initializedPackage(t) // assets/ exists but is empty
	if err := saveMetadata(dir, Metadata{Version: "1.0.0", Description: "d"}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	_, err := runBuild(dir, "")
	if err == nil || !strings.Contains(err.Error(), "no artifacts found") {
		t.Fatalf("expected no-artifacts error, got %v", err)
	}
}

func TestRunBuildAcceptsMaximumMarketplaceItems(t *testing.T) {
	dir := packageWithMarketplaceItems(t, maxMarketplaceItems)

	if _, err := runBuild(dir, ""); err != nil {
		t.Fatalf("expected %d items to be accepted: %v", maxMarketplaceItems, err)
	}
}

func TestRunBuildRejectsTooManyMarketplaceItems(t *testing.T) {
	dir := packageWithMarketplaceItems(t, maxMarketplaceItems+1)

	_, err := runBuild(dir, "")
	if err == nil || !strings.Contains(err.Error(), "contains 51 items, maximum is 50") {
		t.Fatalf("expected item limit error, got %v", err)
	}
}

func TestValidateMarketplaceArtifactSize(t *testing.T) {
	tests := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "maximum", size: maxMarketplaceArtifactBytes},
		{name: "over maximum", size: maxMarketplaceArtifactBytes + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMarketplaceArtifactSize(tt.size)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateMarketplaceArtifactSize(%d) error = %v, wantErr %t", tt.size, err, tt.wantErr)
			}
		})
	}
}

func TestValidateMarketplaceExpandedSize(t *testing.T) {
	tests := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "maximum", size: maxMarketplaceArtifactBytes},
		{name: "over maximum", size: maxMarketplaceArtifactBytes + 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file, err := os.Create(filepath.Join(dir, "asset.json"))
			if err != nil {
				t.Fatalf("create asset: %v", err)
			}
			if err := file.Truncate(tt.size); err != nil {
				t.Fatalf("truncate asset: %v", err)
			}
			if err := file.Close(); err != nil {
				t.Fatalf("close asset: %v", err)
			}

			err = validateMarketplaceExpandedSize(dir, []ManifestAsset{{Files: []string{"asset.json"}}})
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateMarketplaceExpandedSize(%d) error = %v, wantErr %t", tt.size, err, tt.wantErr)
			}
		})
	}
}

func TestBuildArtifactDeterministic(t *testing.T) {
	dir := t.TempDir()
	meta := Metadata{
		Version:     "1.0.0",
		Description: "Demo",
		Integrity:   Integrity{Algorithm: "SHA-256", Digest: placeholderDigest},
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestLockJsonName), nil, 0o644); err != nil {
		t.Fatalf("write manifest.lock.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, readmeFileName), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, changelogFileName), []byte("# Changelog\n"), 0o644); err != nil {
		t.Fatalf("write changelog: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName, "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, assetsDirName, "workflows", "wf.json"), []byte(`{"id":"wf1"}`), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	// buildPackageArtifact does not mutate the package, so identical inputs must yield an
	// identical digest across two builds (into separate output dirs).
	_, digest1, _, err := buildPackageArtifact(dir, t.TempDir(), meta)
	if err != nil {
		t.Fatalf("build 1: %v", err)
	}
	_, digest2, _, err := buildPackageArtifact(dir, t.TempDir(), meta)
	if err != nil {
		t.Fatalf("build 2: %v", err)
	}
	if digest1 != digest2 {
		t.Errorf("expected deterministic digest, got %q vs %q", digest1, digest2)
	}
}

// TestBuildIgnoresPackageTrash keeps files under .trash out of the built zip.
func TestBuildIgnoresPackageTrash(t *testing.T) {
	dir := initializedPackage(t)
	meta := Metadata{
		Version: "1.0.0", Description: "d",
		Integrity: Integrity{Algorithm: "SHA-256", Digest: placeholderDigest},
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName, "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, assetsDirName, "workflows", "wf.json"), []byte(`{"id":"wf1"}`), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	trashFile := filepath.Join(dir, trashDirName, "assets", "workflows", "old-wf.json")
	if err := os.MkdirAll(filepath.Dir(trashFile), 0o755); err != nil {
		t.Fatalf("mkdir trash: %v", err)
	}
	if err := os.WriteFile(trashFile, []byte(`{"id":"old"}`), 0o644); err != nil {
		t.Fatalf("write trash file: %v", err)
	}
	lockCurrentAssets(t, dir, meta)

	result, err := runBuild(dir, "")
	if err != nil {
		t.Fatalf("runBuild: %v", err)
	}
	if zipContainsPath(result.artifactPath, trashDirName+"/") {
		t.Fatalf("expected %s to be omitted from package zip", trashDirName)
	}
}

func TestBuildCommand(t *testing.T) {
	dir := initializedPackage(t)
	meta := Metadata{
		Version: "0.0.1", Description: "d",
		Integrity: Integrity{Algorithm: "SHA-256", Digest: placeholderDigest},
	}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName, "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, assetsDirName, "workflows", "wf.json"), []byte(`{"id":"wf1"}`), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}
	lockCurrentAssets(t, dir, meta)

	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newBuildCommand())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"build", dir})

	if err := root.Execute(); err != nil {
		t.Fatalf("execute build: %v", err)
	}
	if !strings.Contains(out.String(), "Built ") {
		t.Errorf("expected build summary in stdout, got %q", out.String())
	}
	if !strings.Contains(out.String(), artifactFileName) {
		t.Errorf("expected artifact name %s in stdout, got %q", artifactFileName, out.String())
	}
}

func zipContainsPath(path, prefix string) bool {
	r, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.HasPrefix(f.Name, prefix) {
			return true
		}
	}
	return false
}

func metadataFromZip(path string) (Metadata, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return Metadata{}, err
	}
	defer r.Close()

	for _, f := range r.File {
		if f.Name != metadataJsonName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return Metadata{}, err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return Metadata{}, err
		}
		return metadataFromBytes(data)
	}
	return Metadata{}, fmt.Errorf("%s not found in zip", metadataJsonName)
}

func manifestFromZip(path string) (Manifest, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return Manifest{}, err
	}
	defer r.Close()

	for _, f := range r.File {
		if f.Name != manifestLockJsonName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return Manifest{}, err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return Manifest{}, err
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return Manifest{}, err
		}
		return m, nil
	}
	return Manifest{}, fmt.Errorf("%s not found in zip", manifestLockJsonName)
}

func metadataFromBytes(data []byte) (Metadata, error) {
	var meta Metadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return Metadata{}, err
	}
	return meta, nil
}

func zipFileBytes(t *testing.T, path, name string) []byte {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer r.Close()

	for _, f := range r.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s in zip: %v", name, err)
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %s in zip: %v", name, err)
		}
		return data
	}
	t.Fatalf("%s not found in zip", name)
	return nil
}

func zipEntries(t *testing.T, path string) map[string]bool {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer r.Close()

	out := make(map[string]bool, len(r.File))
	for _, f := range r.File {
		out[f.Name] = true
	}
	return out
}

func lockCurrentAssets(t *testing.T, dir string, meta Metadata) {
	t.Helper()
	assets, err := collectManifestAssets(dir)
	if err != nil {
		t.Fatalf("collect manifest assets: %v", err)
	}
	if err := saveManifest(dir, newManifest(meta, assets, time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC))); err != nil {
		t.Fatalf("save manifest: %v", err)
	}
}

func packageWithMarketplaceItems(t *testing.T, count int) string {
	t.Helper()

	dir := initializedPackage(t)
	meta := Metadata{Version: "1.0.0", Description: "d"}
	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("save metadata: %v", err)
	}

	workflowDir := filepath.Join(dir, assetsDirName, "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatalf("create workflow directory: %v", err)
	}
	for i := 0; i < count; i++ {
		path := filepath.Join(workflowDir, fmt.Sprintf("workflow-%02d.json", i))
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"id":"workflow-%02d"}`, i)), 0o644); err != nil {
			t.Fatalf("write workflow: %v", err)
		}
	}
	lockCurrentAssets(t, dir, meta)

	return dir
}
