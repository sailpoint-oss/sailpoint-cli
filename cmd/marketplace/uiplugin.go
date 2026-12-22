// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// uiPluginConfigFileName is the file that makes a directory recognizable as a UI plugin
	// workspace. It is the same contract `sail ui-plugins` uses.
	uiPluginConfigFileName = "sp-ui-plugin.json"
	// uiPluginDistDirName is where the installer expects a plugin's compiled assets, and the
	// installer requires index.html directly inside it.
	uiPluginDistDirName = "dist"
	uiPluginAssetFolder = "ui-plugins"
	uiPluginIndexFile   = "index.html"
)

// uiPluginWorkspace is the subset of sp-ui-plugin.json this command needs. The full contract
// belongs to `sail ui-plugins`; the file is copied through verbatim.
type uiPluginWorkspace struct {
	Manifest struct {
		Alias string            `json:"alias"`
		Name  map[string]string `json:"name"`
		Slots []struct {
			SlotID string `json:"slotId"`
		} `json:"slots"`
	} `json:"manifest"`
	Build struct {
		OutDir string `json:"outDir"`
	} `json:"build"`
}

// displayName returns the plugin's English name, falling back to the alias.
func (w uiPluginWorkspace) displayName(fallback string) string {
	for _, locale := range []string{"en", "en-US"} {
		if v := strings.TrimSpace(w.Manifest.Name[locale]); v != "" {
			return v
		}
	}
	for _, v := range w.Manifest.Name {
		if v := strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return fallback
}

// uiPluginFile is one file to write under assets/ui-plugins/<alias>/.
type uiPluginFile struct {
	relPath string
	content []byte
}

// isUIPluginWorkspace reports whether path is a directory holding sp-ui-plugin.json. This is
// what lets `add --ui-plugin ./demo-plugin-one` be recognized as a plugin workspace rather
// than treated as a bare id.
func isUIPluginWorkspace(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	config, err := os.Stat(filepath.Join(path, uiPluginConfigFileName))
	return err == nil && !config.IsDir()
}

func loadUIPluginWorkspace(dir string) (uiPluginWorkspace, []byte, error) {
	path := filepath.Join(dir, uiPluginConfigFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return uiPluginWorkspace{}, nil, fmt.Errorf("read %s: %w", path, err)
	}

	var ws uiPluginWorkspace
	if err := json.Unmarshal(raw, &ws); err != nil {
		return uiPluginWorkspace{}, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.TrimSpace(ws.Manifest.Alias) == "" {
		return uiPluginWorkspace{}, nil, fmt.Errorf("%s is missing manifest.alias", path)
	}
	if len(ws.Manifest.Slots) == 0 {
		return uiPluginWorkspace{}, nil, fmt.Errorf("%s is missing manifest.slots", path)
	}

	return ws, raw, nil
}

// uiPluginDistDir resolves the compiled-asset directory for a workspace: build.outDir when
// set, otherwise a dist/ folder beside the config.
func uiPluginDistDir(workspaceDir string, ws uiPluginWorkspace) string {
	outDir := strings.TrimSpace(ws.Build.OutDir)
	if outDir == "" {
		outDir = uiPluginDistDirName
	}
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(workspaceDir, outDir)
	}
	return filepath.Clean(outDir)
}

// collectUIPluginWorkspaceFiles gathers the plugin config plus its compiled assets, laid out
// the way the installer reads them: sp-ui-plugin.json beside a dist/ tree containing
// index.html.
func collectUIPluginWorkspaceFiles(workspaceDir, distDir string, rawConfig []byte) ([]uiPluginFile, error) {
	info, err := os.Stat(distDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("build output %s does not exist; build the plugin before adding it", distDir)
		}
		return nil, fmt.Errorf("cannot access build output %s: %w", distDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("build output %s is not a directory", distDir)
	}

	files := []uiPluginFile{{relPath: uiPluginConfigFileName, content: rawConfig}}

	var totalBytes int64
	var distCount int
	hasIndex := false
	err = filepath.WalkDir(distDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != distDir {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if distCount >= pluginDistMaxFiles {
			return fmt.Errorf("asset bundle exceeds the maximum of %d files", pluginDistMaxFiles)
		}

		entryInfo, err := d.Info()
		if err != nil {
			return err
		}
		if entryInfo.Size() > pluginDistMaxFileBytes {
			return fmt.Errorf("file %q exceeds the maximum individual file size of %d bytes (%d MB)",
				d.Name(), pluginDistMaxFileBytes, pluginDistMaxFileBytes>>20)
		}
		totalBytes += entryInfo.Size()
		if totalBytes > pluginDistMaxTotalBytes {
			return fmt.Errorf("asset bundle exceeds the maximum total size of %d bytes (%d MB)",
				pluginDistMaxTotalBytes, pluginDistMaxTotalBytes>>20)
		}

		rel, err := filepath.Rel(distDir, path)
		if err != nil {
			return err
		}
		if filepath.ToSlash(rel) == uiPluginIndexFile {
			hasIndex = true
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, uiPluginFile{
			relPath: filepath.Join(uiPluginDistDirName, rel),
			content: content,
		})
		distCount++
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read build output %s: %w", distDir, err)
	}

	if !hasIndex {
		return nil, fmt.Errorf("build output %s has no %s; the installer requires %s/%s/%s",
			distDir, uiPluginIndexFile, uiPluginAssetFolder, "<alias>/"+uiPluginDistDirName, uiPluginIndexFile)
	}

	sort.Slice(files, func(i, j int) bool { return files[i].relPath < files[j].relPath })
	return files, nil
}
