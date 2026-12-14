// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
)

//go:embed diff.md
var diffHelp string

const (
	outputText = "text"
	outputJSON = "json"

	// localRef is the reference a publisher passes to compare the current workspace, as opposed
	// to a published version. "." is accepted as an equivalent.
	localRef = "local"
	// latestRef selects the latest published version, resolved via the package lookup. It is the
	// default source when no references are given.
	latestRef = "latest"
)

// contentEntry is one top-level asset in a package version, normalized so the diff engine treats a
// local side and a published side identically. Digest covers the whole asset's content.
type contentEntry struct {
	ObjectType string    `json:"objectType"`
	AssetPath  string    `json:"assetPath"`
	Name       string    `json:"name,omitempty"`
	Digest     string    `json:"digest,omitempty"`
	Files      []subFile `json:"files,omitempty"`
}

// subFile is one file inside a multi-file asset (a UI plugin), with a per-file digest so the diff
// can report which files inside a plugin changed, not just that the plugin changed.
type subFile struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
}

// fileChange is one added, removed, or changed file inside a changed asset.
type fileChange struct {
	Status string `json:"status"` // "added", "removed", or "changed"
	Path   string `json:"path"`
}

type diffResult struct {
	Added   []contentEntry `json:"added"`
	Removed []contentEntry `json:"removed"`
	Changed []changedEntry `json:"changed"`
}

type changedEntry struct {
	From  contentEntry `json:"from"`
	To    contentEntry `json:"to"`
	Files []fileChange `json:"files,omitempty"`
}

func (r diffResult) empty() bool {
	return len(r.Added) == 0 && len(r.Removed) == 0 && len(r.Changed) == 0
}

// contentResolver fetches the normalized asset inventory for one side of a comparison. Local and
// API sources implement it so the engine and formatter work the same for either. resolvedLabel is
// the concrete identity the side resolved to (e.g. the actual version a "latest" ref resolved to);
// empty means keep the caller's label, otherwise it replaces it so the output names what was
// compared.
type contentResolver interface {
	resolve(ctx context.Context) (entries []contentEntry, resolvedLabel string, err error)
}

func newDiffCommand() *cobra.Command {
	help := util.ParseHelp(diffHelp)

	var packageID string
	var local bool
	var output string

	cmd := &cobra.Command{
		Use:     nameDiff + " [from] [to]",
		Short:   "Compare the contents of two marketplace package versions",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			output = strings.ToLower(strings.TrimSpace(output))
			if output != outputText && output != outputJSON {
				return fmt.Errorf("--output must be %q or %q", outputText, outputJSON)
			}

			// References default so that, run inside a package folder, `diff` (no args) compares
			// the latest published version against the current workspace, and `diff <version>`
			// compares that published version against the workspace. Added/removed/changed are
			// therefore relative to the local (unpushed) contents.
			fromRef, toRef, err := diffRefs(args, local)
			if err != nil {
				return err
			}

			// A client is only built when a side actually needs the API, so a purely local diff
			// works without a configured environment or network.
			var lazyClient func() (client.Client, error)
			{
				var spClient client.Client
				lazyClient = func() (client.Client, error) {
					if spClient != nil {
						return spClient, nil
					}
					if err := config.InitConfig(); err != nil {
						return nil, err
					}
					cfg, err := config.GetConfig()
					if err != nil {
						return nil, err
					}
					spClient = client.NewSpClient(cfg)
					return spClient, nil
				}
			}

			from, err := selectResolver(fromRef, local, packageID, lazyClient)
			if err != nil {
				return err
			}
			to, err := selectResolver(toRef, local, packageID, lazyClient)
			if err != nil {
				return err
			}

			return runDiff(cmd.Context(), from, to, refLabel(fromRef), refLabel(toRef), output, cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&packageID, "package-id", "", "Published marketplace package id (defaults to the packageId in the local workspace)")
	cmd.Flags().BoolVar(&local, "local", false, "Treat both references as local package directories")
	cmd.Flags().StringVar(&output, "output", outputText, "Output format: text or json")

	return cmd
}

// diffRefs turns the positional args into a (from, to) pair, applying the current-vs-latest
// defaults. With no args the comparison is latest published -> local workspace; with one arg it
// is that reference -> local workspace; with two it is exactly what the publisher passed.
func diffRefs(args []string, local bool) (from, to string, err error) {
	switch len(args) {
	case 2:
		return strings.TrimSpace(args[0]), strings.TrimSpace(args[1]), nil
	case 0, 1:
		if local {
			return "", "", fmt.Errorf("--local compares two local package directories: run '%s <dirA> <dirB> --local'", cmdDiff)
		}
		from = latestRef
		if len(args) == 1 {
			from = strings.TrimSpace(args[0])
		}
		return from, localRef, nil
	default:
		return "", "", fmt.Errorf("%s accepts at most two references", cmdDiff)
	}
}

// selectResolver decides where one side's content comes from. --local, ".", "local", and any
// existing directory resolve to the local manifest; anything else is a published version served
// by the contents API.
func selectResolver(ref string, local bool, packageID string, lazyClient func() (client.Client, error)) (contentResolver, error) {
	if local || isLocalRef(ref) {
		dir := ref
		if ref == "" || ref == localRef {
			dir = "."
		}
		return localContentResolver{dir: dir}, nil
	}

	id := strings.TrimSpace(packageID)
	if id == "" {
		// Infer the package id from the current workspace, the same source push and publish use.
		if meta, err := loadMetadata("."); err == nil {
			id = strings.TrimSpace(meta.PackageID)
		}
	}
	if id == "" {
		return nil, fmt.Errorf("could not determine the package id for published version %q. Pass --package-id, or run the command from a workspace whose metadata.json has a packageId.", ref)
	}

	c, err := lazyClient()
	if err != nil {
		return nil, err
	}
	return apiContentResolver{client: c, packageID: id, version: ref}, nil
}

func isLocalRef(ref string) bool {
	if ref == "" || ref == localRef || ref == "." {
		return true
	}
	info, err := os.Stat(ref)
	return err == nil && info.IsDir()
}

func refLabel(ref string) string {
	if ref == "" || ref == localRef || ref == "." {
		return localRef
	}
	return ref
}

// runDiff resolves both sides, diffs them, and renders the result. Resolvers are injected so the
// command is testable against local fixtures and a fake client.
func runDiff(ctx context.Context, from, to contentResolver, fromLabel, toLabel, output string, out io.Writer) error {
	fromEntries, fromResolved, err := from.resolve(ctx)
	if err != nil {
		return err
	}
	toEntries, toResolved, err := to.resolve(ctx)
	if err != nil {
		return err
	}
	if fromResolved != "" {
		fromLabel = fromResolved
	}
	if toResolved != "" {
		toLabel = toResolved
	}

	result := diffContents(fromEntries, toEntries)

	if output == outputJSON {
		return writeDiffJSON(out, fromLabel, toLabel, result)
	}

	// A side with no assets is usually a published version whose contents were never recorded, not
	// a genuinely empty package. Say so, so an all-added/all-removed diff is not mistaken for a
	// real change set.
	if len(fromEntries) == 0 && len(toEntries) > 0 {
		fmt.Fprintf(out, "note: %s reported no recorded assets, so everything is shown as added. If it is a published version, its contents may not have been recorded yet.\n", fromLabel)
	} else if len(toEntries) == 0 && len(fromEntries) > 0 {
		fmt.Fprintf(out, "note: %s reported no recorded assets, so everything is shown as removed. If it is a published version, its contents may not have been recorded yet.\n", toLabel)
	}
	return writeDiffText(out, result, fromLabel, toLabel)
}

// diffContents compares two inventories by asset path, then by digest. It is pure: no I/O, so the
// core logic stays deterministic and unit-testable.
func diffContents(from, to []contentEntry) diffResult {
	fromByKey := indexEntries(from)
	toByKey := indexEntries(to)

	var result diffResult
	for key, src := range fromByKey {
		dst, ok := toByKey[key]
		if !ok {
			result.Removed = append(result.Removed, src)
			continue
		}
		if src.Digest != dst.Digest {
			result.Changed = append(result.Changed, changedEntry{
				From:  src,
				To:    dst,
				Files: diffSubFiles(src.Files, dst.Files),
			})
		}
	}
	for key, dst := range toByKey {
		if _, ok := fromByKey[key]; !ok {
			result.Added = append(result.Added, dst)
		}
	}

	sortEntries(result.Added)
	sortEntries(result.Removed)
	sort.Slice(result.Changed, func(i, j int) bool {
		return entryLess(result.Changed[i].To, result.Changed[j].To)
	})
	return result
}

// diffSubFiles reports file-level changes inside a changed asset. It returns nil unless both sides
// carry per-file digests, so a plugin whose files we cannot see is still surfaced as changed at
// the top level (the "parent digest only" fallback).
func diffSubFiles(from, to []subFile) []fileChange {
	if len(from) == 0 || len(to) == 0 {
		return nil
	}
	fromByPath := make(map[string]string, len(from))
	for _, f := range from {
		fromByPath[f.Path] = f.Digest
	}
	toByPath := make(map[string]string, len(to))
	for _, f := range to {
		toByPath[f.Path] = f.Digest
	}

	var changes []fileChange
	for path, srcDigest := range fromByPath {
		dstDigest, ok := toByPath[path]
		if !ok {
			changes = append(changes, fileChange{Status: "removed", Path: path})
			continue
		}
		if srcDigest != dstDigest {
			changes = append(changes, fileChange{Status: "changed", Path: path})
		}
	}
	for path := range toByPath {
		if _, ok := fromByPath[path]; !ok {
			changes = append(changes, fileChange{Status: "added", Path: path})
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Path != changes[j].Path {
			return changes[i].Path < changes[j].Path
		}
		return changes[i].Status < changes[j].Status
	})
	return changes
}

func indexEntries(entries []contentEntry) map[string]contentEntry {
	byKey := make(map[string]contentEntry, len(entries))
	for _, e := range entries {
		byKey[entryKey(e)] = e
	}
	return byKey
}

// entryKey identifies an asset across versions. The asset path is the identity (both sides key on
// it, and no other stable id is guaranteed); it falls back to type+name only when a path is absent.
func entryKey(e contentEntry) string {
	if e.AssetPath != "" {
		return e.AssetPath
	}
	return e.ObjectType + "\x00" + e.Name
}

func sortEntries(entries []contentEntry) {
	sort.Slice(entries, func(i, j int) bool { return entryLess(entries[i], entries[j]) })
}

func entryLess(a, b contentEntry) bool {
	if a.ObjectType != b.ObjectType {
		return a.ObjectType < b.ObjectType
	}
	return a.AssetPath < b.AssetPath
}
