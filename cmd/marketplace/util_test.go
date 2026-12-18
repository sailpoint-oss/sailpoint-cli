// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

//go:embed testdata/valid.tmpl
var testTemplates embed.FS

func TestCreateDir(t *testing.T) {
	base := t.TempDir()
	nested := filepath.Join(base, "a", "b", "c")

	if err := createDir(nested); err != nil {
		t.Fatalf("createDir: %v", err)
	}

	info, err := os.Stat(nested)
	if err != nil {
		t.Fatalf("stat %s: %v", nested, err)
	}
	if !info.IsDir() {
		t.Errorf("expected %s to be a directory", nested)
	}
}

func TestCreateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.txt")
	want := []byte("hello world")

	if err := createFile(path, want); err != nil {
		t.Fatalf("createFile: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestWriteJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meta.json")

	if err := writeJSON(path, map[string]string{"name": "demo"}); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}

	want := "{\n  \"name\": \"demo\"\n}\n"
	if string(got) != want {
		t.Errorf("expected %q (2-space indent + trailing newline), got %q", want, string(got))
	}
}

func TestWriteJSONMarshalError(t *testing.T) {
	// A channel cannot be marshalled to JSON; writeJSON must surface the error
	// and must not create the file.
	path := filepath.Join(t.TempDir(), "bad.json")

	if err := writeJSON(path, make(chan int)); err == nil {
		t.Fatal("expected marshal error, got nil")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected no file to be written, stat err=%v", err)
	}
}

func TestCopyTemplate(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out.txt")

	err := copyTemplate(testTemplates, "testdata/valid.tmpl", dest, struct{ Name string }{Name: "world"})
	if err != nil {
		t.Fatalf("copyTemplate: %v", err)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if want := "Hello world\n"; string(got) != want {
		t.Errorf("expected %q, got %q", want, string(got))
	}
}

func TestCopyTemplateMissingTemplate(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out.txt")
	if err := copyTemplate(testTemplates, "testdata/does-not-exist.tmpl", dest, nil); err == nil {
		t.Fatal("expected error for missing template, got nil")
	}
}

func TestValidatePackageDir(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, metadataJsonName), []byte("{}"), 0o644); err != nil {
			t.Fatalf("write metadata: %v", err)
		}
		if err := validatePackageDir(dir); err != nil {
			t.Fatalf("validatePackageDir: %v", err)
		}
	})

	t.Run("missing metadata", func(t *testing.T) {
		dir := t.TempDir()
		if err := validatePackageDir(dir); err == nil {
			t.Fatal("expected error for missing metadata.json")
		}
	})
}

func TestLoadAndSaveMetadata(t *testing.T) {
	dir := t.TempDir()
	meta := Metadata{
		Version:     "1.0.0",
		Description: "A demo package",
	}

	if err := saveMetadata(dir, meta); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	got, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	if got.Version != meta.Version || got.Description != meta.Description {
		t.Errorf("expected %+v, got %+v", meta, got)
	}
}

func TestPrintDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	var buf bytes.Buffer
	printDir(&buf, root, 0)
	out := buf.String()

	// The tree lists the root, its entries, and nested children at increasing depth.
	for _, want := range []string{
		"|-- " + filepath.Base(root),
		"|   |-- metadata.json",
		"|   |-- assets",
		"|   |   |-- note.txt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected tree output to contain %q, got:\n%s", want, out)
		}
	}
}
