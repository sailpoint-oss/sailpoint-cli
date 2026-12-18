// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// writeDiffJSON renders the diff as indented JSON for automation and scripting. The resolved
// from/to labels are included so a consumer knows exactly which versions were compared.
func writeDiffJSON(out io.Writer, fromLabel, toLabel string, result diffResult) error {
	payload := struct {
		From string `json:"from"`
		To   string `json:"to"`
		diffResult
	}{From: fromLabel, To: toLabel, diffResult: result}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(data))
	return err
}

// writeDiffText renders the diff grouped by object type, then by asset, with +/-/* markers. It
// shows the smallest meaningful unit of change: an asset path for most types, and file-level
// detail for UI plugins when it is available.
func writeDiffText(out io.Writer, result diffResult, fromLabel, toLabel string) error {
	if result.empty() {
		_, err := fmt.Fprintf(out, "No differences between %s and %s.\n", fromLabel, toLabel)
		return err
	}

	// Name exactly what was compared, so a "+"/"-" is read against the right baseline — in
	// particular the concrete published version a "latest" diff resolved to.
	var b strings.Builder
	fmt.Fprintf(&b, "%s -> %s\n", fromLabel, toLabel)

	groups := map[string][]assetRender{}
	place := func(e contentEntry, r assetRender) {
		g := groupLabel(e)
		groups[g] = append(groups[g], r)
	}

	for _, e := range result.Removed {
		place(e, renderTopLevel(e, "-"))
	}
	for _, e := range result.Added {
		place(e, renderTopLevel(e, "+"))
	}
	for _, c := range result.Changed {
		place(c.To, renderChanged(c))
	}

	labels := make([]string, 0, len(groups))
	for g := range groups {
		labels = append(labels, g)
	}
	sort.Strings(labels)

	for _, g := range labels {
		renders := groups[g]
		sort.Slice(renders, func(i, j int) bool { return renders[i].sortKey < renders[j].sortKey })
		b.WriteString(g + "\n")
		for _, r := range renders {
			for _, line := range r.lines {
				b.WriteString(line + "\n")
			}
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// assetRender is one asset's rendered block: a sort key and the lines to print under its group.
type assetRender struct {
	sortKey string
	lines   []string
}

func renderTopLevel(e contentEntry, marker string) assetRender {
	label := assetLabel(e)
	return assetRender{sortKey: label, lines: []string{"  " + marker + " " + label}}
}

func renderChanged(c changedEntry) assetRender {
	label := assetLabel(c.To)
	// No file-level detail (e.g. the published side, or a single-file asset): report the asset
	// itself as changed.
	if len(c.Files) == 0 {
		return assetRender{sortKey: label, lines: []string{"  * " + label}}
	}
	lines := []string{"  " + label}
	for _, f := range c.Files {
		lines = append(lines, "    "+statusMarker(f.Status)+" "+f.Path)
	}
	return assetRender{sortKey: label, lines: lines}
}

func statusMarker(status string) string {
	switch status {
	case "added":
		return "+"
	case "removed":
		return "-"
	default:
		return "*"
	}
}

// groupLabel is the assets/ folder the asset lives under (workflows, transforms, ui-plugins, …),
// taken from the asset path's leading segment so both sides group identically regardless of how
// objectType is named.
func groupLabel(e contentEntry) string {
	if e.AssetPath != "" {
		if folder, _, ok := strings.Cut(e.AssetPath, "/"); ok && folder != "" {
			return folder
		}
	}
	if e.ObjectType != "" {
		return strings.ToLower(e.ObjectType)
	}
	return "other"
}

// assetLabel is the short name shown for an asset: the UI plugin alias or the asset's file name.
func assetLabel(e contentEntry) string {
	if e.AssetPath != "" {
		return path.Base(e.AssetPath)
	}
	if e.Name != "" {
		return e.Name
	}
	return e.ObjectType
}
