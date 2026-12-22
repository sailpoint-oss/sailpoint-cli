// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"

	"al.essio.dev/pkg/shellescape"
)

func validatePackageDir(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, metadataJsonName)); err != nil {
		return fmt.Errorf("%q is not a marketplace package (missing %s)", dir, metadataJsonName)
	}
	return nil
}

func validateInitializedPackage(dir string) error {
	required := []struct {
		name  string
		isDir bool
	}{
		{metadataJsonName, false},
		{readmeFileName, false},
		{changelogFileName, false},
		{assetsDirName, true},
	}

	var missing []string
	for _, r := range required {
		info, err := os.Stat(filepath.Join(dir, r.name))
		if err != nil || info.IsDir() != r.isDir {
			missing = append(missing, r.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%q is not a valid marketplace package, missing %s. Run '%s' first.",
			dir, strings.Join(missing, ", "), cmdInit)
	}
	return nil
}

// legacyMetadataName returns the listing name from metadata.json files created by an older CLI.
func legacyMetadataName(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, metadataJsonName))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", metadataJsonName, err)
	}
	var legacy struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return "", fmt.Errorf("parse %s: %w", metadataJsonName, err)
	}
	return strings.TrimSpace(legacy.Name), nil
}

func loadMetadata(dir string) (Metadata, error) {
	path := filepath.Join(dir, metadataJsonName)
	data, err := os.ReadFile(path)
	if err != nil {
		return Metadata{}, fmt.Errorf("read %s: %w", metadataJsonName, err)
	}

	var meta Metadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return Metadata{}, fmt.Errorf("parse %s: %w", metadataJsonName, err)
	}
	return meta, nil
}

func saveMetadata(dir string, meta Metadata) error {
	return writeJSON(filepath.Join(dir, metadataJsonName), meta)
}

// checkPathSegment rejects a name that would not stay inside the folder it is meant to sit in.
// Plugin aliases come from a workspace file and object types come from an API response, and both
// end up as a directory name under assets/, so neither can be trusted to be a plain name.
func checkPathSegment(kind, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("%s is empty, so the CLI cannot tell where its files belong", kind)
	}
	if trimmed != value {
		return fmt.Errorf("%s %q has leading or trailing spaces, which would create a confusing folder name", kind, value)
	}
	if trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, `/\`) || filepath.IsAbs(trimmed) || trimmed != filepath.Base(trimmed) {
		return fmt.Errorf("%s %q is not a plain name, so it would write outside the package", kind, value)
	}
	return nil
}

func createDir(path string) error {
	return os.MkdirAll(path, 0755)
}

func createFile(name string, data []byte) error {
	return os.WriteFile(name, data, 0644)
}

// marshalJSON renders v as indented JSON with a trailing newline for package artifacts and metadata.
func marshalJSON(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func writeJSON(path string, v any) error {
	data, err := marshalJSON(v)
	if err != nil {
		return err
	}
	return createFile(path, data)
}

func copyTemplate(fs embed.FS, templatePath, destPath string, data any) error {
	content, err := fs.ReadFile(templatePath)
	if err != nil {
		return err
	}

	t, err := template.New(filepath.Base(templatePath)).Parse(string(content))
	if err != nil {
		return err
	}

	rendered := &bytes.Buffer{}
	if err := t.Execute(rendered, data); err != nil {
		return err
	}

	return createFile(destPath, rendered.Bytes())
}

func printFile(w io.Writer, name string, depth int) {
	_, _ = fmt.Fprintf(w, "%s|-- %s\n", strings.Repeat("|   ", depth), filepath.Base(name))
}

func printDir(w io.Writer, path string, depth int) {
	entries, err := os.ReadDir(path)
	if err != nil {
		_, _ = fmt.Fprintf(w, "error reading %s: %v", path, err)
		return
	}

	printFile(w, path, depth)
	for _, entry := range entries {
		if entry.IsDir() {
			printDir(w, filepath.Join(path, entry.Name()), depth+1)
		} else {
			printFile(w, entry.Name(), depth+1)
		}
	}
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// shellArgument quotes one user or API supplied value for a command that can be pasted into a shell.
func shellArgument(value string) string {
	return shellescape.Quote(safeErrorText(value))
}

// printableText removes control characters from values before printing them.
func printableText(value string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value))
}

// containsSensitiveToken reports whether text includes a URL or credential token that must not be printed.
func containsSensitiveToken(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "://") || strings.Contains(lower, "x-amz-") || strings.Contains(lower, "signature=") || strings.Contains(lower, "token=")
}

// safeErrorText removes controls and URL or credential tokens from an API response value.
func safeErrorText(value string) string {
	fields := strings.Fields(printableText(value))
	for i, field := range fields {
		if containsSensitiveToken(field) {
			fields[i] = "[redacted]"
		}
	}
	return strings.Join(fields, " ")
}
