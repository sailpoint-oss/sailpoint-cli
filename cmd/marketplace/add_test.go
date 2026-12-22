// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// initializedPackage returns a temp dir scaffolded like `sail marketplace init` output, so runAdd
// accepts it as a valid package.
func initializedPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, metadataJsonName), []byte("{}"), 0o644); err != nil {
		t.Fatalf("seed metadata.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestLockJsonName), nil, 0o644); err != nil {
		t.Fatalf("seed manifest.lock.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, readmeFileName), []byte("# demo"), 0o644); err != nil {
		t.Fatalf("seed README.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, changelogFileName), []byte("# changelog"), 0o644); err != nil {
		t.Fatalf("seed CHANGELOG.md: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, assetsDirName), 0o755); err != nil {
		t.Fatalf("seed assets: %v", err)
	}
	return dir
}

func otByFlag(t *testing.T, flag string) objectType {
	t.Helper()
	for _, ot := range objectTypes {
		for _, f := range ot.Flags {
			if f == flag {
				return ot
			}
		}
	}
	t.Fatalf("unknown flag %q", flag)
	return objectType{}
}

func TestIdentifierFromSRN(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"srn:acme-solar:isc:sources:ec09267e895a41ec82435ed11ef1f534", "ec09267e895a41ec82435ed11ef1f534"},
		{"srn:acme-solar:isc:sources:source_1", "source_1"},
		{"srn:acme-solar:isc:workflows:ff1f14d86c8c4941b5c9955ebed38296", "ff1f14d86c8c4941b5c9955ebed38296"},
		{"no-colon-id", "no-colon-id"},
		{"source_1", "source_1"},
	}
	for _, tc := range tests {
		if got := identifierFromSRN(tc.in); got != tc.want {
			t.Errorf("identifierFromSRN(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsSRN(t *testing.T) {
	if !isSRN("srn:acme:isc:workflows:x") {
		t.Error("expected srn:... to be recognized as an SRN")
	}
	for _, v := range []string{"./file.json", "../connectors.zip", "ec09267e", ""} {
		if isSRN(v) {
			t.Errorf("expected %q not to be an SRN", v)
		}
	}
}

func TestIdFromData(t *testing.T) {
	if got := idFromData(json.RawMessage(`{"id":"abc","name":"x"}`)); got != "abc" {
		t.Errorf("expected abc, got %q", got)
	}
	if got := idFromData(json.RawMessage(`{"name":"no id here"}`)); got != "" {
		t.Errorf("expected empty id, got %q", got)
	}
	if got := idFromData(json.RawMessage(`{"widgetUniqueName":"AcmeSolar.UsageTrend"}`)); got != "AcmeSolarUsageTrend" {
		t.Errorf("expected sanitized widget file name, got %q", got)
	}
	if got := manifestIDFromData(json.RawMessage(`{"widgetUniqueName":"AcmeSolar.UsageTrend"}`), "fallback"); got != "AcmeSolar.UsageTrend" {
		t.Errorf("expected raw widgetUniqueName in manifest, got %q", got)
	}
}

// TestFolderForAPIType covers the known types and refuses anything else, since the type comes
// from an API response and becomes a directory name under assets/.
func TestFolderForAPIType(t *testing.T) {
	got, err := folderForAPIType("WORKFLOW")
	if err != nil || got != "workflows" {
		t.Errorf("expected workflows, got %q (%v)", got, err)
	}
	got, err = folderForAPIType("FORM_DEFINITION")
	if err != nil || got != "forms" {
		t.Errorf("expected forms, got %q (%v)", got, err)
	}
	got, err = folderForAPIType("WIDGET")
	if err != nil || got != "widgets" {
		t.Errorf("expected widgets, got %q (%v)", got, err)
	}
	got, err = folderForAPIType("WIDGET_SPEC")
	if err != nil || got != "widgets" {
		t.Errorf("expected widgets for WIDGET_SPEC, got %q (%v)", got, err)
	}

	// An unknown type used to become the folder name, so a type like ../../.. escaped the package.
	for _, unknown := range []string{"UNMAPPED", "../../../.config/application", "/etc"} {
		if _, err := folderForAPIType(unknown); err == nil {
			t.Errorf("expected %q to be refused", unknown)
		}
	}
}

// TestWriteResultsRefusesEscapingObjectType covers an export response whose type would write
// outside assets/. Nothing may be created when that happens.
func TestWriteResultsRefusesEscapingObjectType(t *testing.T) {
	output := initializedPackage(t)
	resp := &exportResponse{Results: []exportResult{{
		ObjectType: "../../../.config/application",
		Objects:    []exportObjectItem{{Data: json.RawMessage(`{"id":"settings"}`)}},
	}}}

	_, _, _, err := writeResults(output, resp, io.Discard, func(string, []byte) int { return fileWrite })
	if err == nil {
		t.Fatal("expected an escaping object type to be refused")
	}
	escaped := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(output))), ".config", "application")
	if _, statErr := os.Stat(escaped); statErr == nil {
		t.Fatalf("wrote outside the package at %s", escaped)
	}
}

// TestAddUIPluginWorkspaceRefusesEscapingAlias covers an alias from sp-ui-plugin.json that would
// place the plugin outside assets/ui-plugins.
func TestAddUIPluginWorkspaceRefusesEscapingAlias(t *testing.T) {
	output := initializedPackage(t)
	workspace := uiPluginWorkspaceDir(t, "../../../../tmp/escaped", "dist")

	_, _, err := addUIPluginWorkspace(output, workspace, io.Discard, func(string, []byte) int { return fileWrite })
	if err == nil {
		t.Fatal("expected an escaping alias to be refused")
	}
	if !strings.Contains(err.Error(), "UI plugin alias") {
		t.Errorf("expected the error to name the alias, got %v", err)
	}
}

func TestExportObjectsCallsEndpoint(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"workflowId":"wf-x","results":[]}`), nil
	}}

	req := exportRequest{ObjectTypes: map[string][]string{"WORKFLOW": {"a"}}}
	resp, err := exportObjects(context.Background(), c, req)
	if err != nil {
		t.Fatalf("exportObjects: %v", err)
	}
	if !strings.HasSuffix(c.lastURL, exportEndpoint) {
		t.Errorf("expected POST path %q, got %q", exportEndpoint, c.lastURL)
	}
	if resp.WorkflowID != "wf-x" {
		t.Errorf("expected workflowId wf-x, got %q", resp.WorkflowID)
	}
	if c.lastHeaders["X-SailPoint-Experimental"] != "true" {
		t.Errorf("expected X-SailPoint-Experimental: true header, got %q", c.lastHeaders["X-SailPoint-Experimental"])
	}

	var sent exportRequest
	if err := json.Unmarshal(c.postBody, &sent); err != nil {
		t.Fatalf("request body not valid JSON: %v", err)
	}
	if !reflect.DeepEqual(sent.ObjectTypes, req.ObjectTypes) {
		t.Errorf("request body mismatch: got %+v", sent.ObjectTypes)
	}
}

func TestExportObjectsAPIError(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusInternalServerError, `{"message":"boom"}`), nil
	}}
	if _, err := exportObjects(context.Background(), c, exportRequest{}); err == nil || !strings.Contains(err.Error(), "Adding objects to the package failed") {
		t.Fatalf("expected export failed error, got %v", err)
	}
}

func TestRunAddRemoteBatchesAndWrites(t *testing.T) {
	output := initializedPackage(t)
	c := &fakeClient{}
	c.postFn = func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		var sent exportRequest
		if err := json.Unmarshal(c.postBody, &sent); err != nil {
			t.Fatalf("request body: %v", err)
		}
		if _, ok := sent.ObjectTypes["WORKFLOW"]; ok {
			return jsonResponse(http.StatusOK, `{"workflowId":"wf-1","status":"COMPLETE","results":[{"type":"WORKFLOW","objects":[{"data":{"id":"wfout","name":"t"}}]}]}`), nil
		}
		return jsonResponse(http.StatusOK, `{"workflowId":"wf-2","status":"COMPLETE","results":[{"type":"TRANSFORM","objects":[{"data":{"id":"srcout","name":"G-TOTP"}}]}]}`), nil
	}

	selections := []selection{
		{ot: otByFlag(t, "workflow"), value: "srn:acme:isc:workflows:WF1"},
		{ot: otByFlag(t, "transform"), value: "srn:acme-solar:isc:transforms:source_1"},
		{ot: otByFlag(t, "transform"), value: "ec09267e895a41ec82435ed11ef1f534"},
	}

	var out bytes.Buffer
	count, err := runAdd(context.Background(), c, output, selections, &out, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 added, got %d", count)
	}

	if len(c.postBodies) != 2 {
		t.Fatalf("expected 2 POSTs (one type each), got %d", len(c.postBodies))
	}
	want := []map[string][]string{
		{"WORKFLOW": {"WF1"}},
		{"TRANSFORM": {"source_1", "ec09267e895a41ec82435ed11ef1f534"}},
	}
	for i, body := range c.postBodies {
		var sent exportRequest
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatalf("request body %d: %v", i, err)
		}
		if !reflect.DeepEqual(sent.ObjectTypes, want[i]) {
			t.Errorf("request %d mismatch: got %+v, want %+v", i, sent.ObjectTypes, want[i])
		}
	}

	for _, path := range []string{
		filepath.Join(output, assetsDirName, "workflows", "wfout.json"),
		filepath.Join(output, assetsDirName, "transforms", "srcout.json"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("expected artifact %s: %v", path, err)
			continue
		}
		if !strings.HasPrefix(string(data), "{\n") {
			t.Errorf("expected pretty-printed JSON in %s, got %q", path, string(data))
		}
	}
}

func TestRunAddAllUsesEmptyIDList(t *testing.T) {
	output := initializedPackage(t)
	resp := `{"workflowId":"w","results":[{"type":"WORKFLOW","objects":[{"data":{"id":"a"}},{"data":{"id":"b"}}]}]}`
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, resp), nil
	}}

	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "*"}}, io.Discard, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 added, got %d", count)
	}

	var sent exportRequest
	if err := json.Unmarshal(c.postBody, &sent); err != nil {
		t.Fatalf("request body: %v", err)
	}
	if got, ok := sent.ObjectTypes["WORKFLOW"]; !ok || len(got) != 0 {
		t.Errorf("expected WORKFLOW -> [] (all), got %+v", sent.ObjectTypes)
	}
	if !strings.Contains(string(c.postBody), `"WORKFLOW":[]`) {
		t.Errorf("expected empty array on the wire, got body: %s", string(c.postBody))
	}

	for _, name := range []string{"a.json", "b.json"} {
		if _, err := os.Stat(filepath.Join(output, assetsDirName, "workflows", name)); err != nil {
			t.Errorf("expected %s: %v", name, err)
		}
	}
}

func TestRunAddCopiesLocalFile(t *testing.T) {
	output := initializedPackage(t)

	srcPath := filepath.Join(t.TempDir(), "connectors.zip")
	wantContent := []byte("PK\x03\x04 fake zip bytes")
	if err := os.WriteFile(srcPath, wantContent, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	posted := false
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		posted = true
		return nil, errors.New("API must not be called for a local-only add")
	}}

	var out bytes.Buffer
	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: srcPath}}, &out, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if posted {
		t.Error("expected no API call for a local-only add")
	}
	if count != 1 {
		t.Errorf("expected 1 added, got %d", count)
	}

	dest := filepath.Join(output, assetsDirName, "workflows", "connectors.zip")
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("expected copied file %s: %v", dest, err)
	}
	if !bytes.Equal(got, wantContent) {
		t.Errorf("copied content mismatch: got %q want %q", got, wantContent)
	}
	if !strings.Contains(out.String(), "without Config Hub parameterization") {
		t.Errorf("expected local-file parameterization warning, got %q", out.String())
	}
}

func TestRunAddRequiresInitializedPackage(t *testing.T) {
	output := t.TempDir() // no metadata.json
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{}`), nil
	}}

	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "srn:x:wf1"}}, io.Discard, nil, true)
	if err == nil || !strings.Contains(err.Error(), "not a valid marketplace package") {
		t.Fatalf("expected not-a-valid-package error, got %v", err)
	}
	if count != 0 {
		t.Errorf("expected 0 added, got %d", count)
	}
}

func TestRunAddAPIError(t *testing.T) {
	output := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusInternalServerError, `{"message":"boom"}`), nil
	}}

	_, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "srn:x:wf1"}}, io.Discard, nil, true)
	if err == nil || !strings.Contains(err.Error(), "Adding objects to the package failed") {
		t.Fatalf("expected export failed error, got %v", err)
	}
}

func TestRunAddAppendsSupportedObjectTypes(t *testing.T) {
	dir := initializedPackage(t)
	if err := saveMetadata(dir, Metadata{
		Version: "1.0.0", Description: "d",
		Compatibility: Compatibility{SupportedObjectTypes: []string{"WORKFLOW"}},
	}); err != nil {
		t.Fatalf("saveMetadata: %v", err)
	}

	resp := `{"results":[{"type":"TRANSFORM","objects":[{"data":{"id":"s1"}}]}]}`
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, resp), nil
	}}

	if _, err := runAdd(context.Background(), c, dir, []selection{{ot: otByFlag(t, "transform"), value: "*"}}, io.Discard, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}

	meta, err := loadMetadata(dir)
	if err != nil {
		t.Fatalf("loadMetadata: %v", err)
	}
	// Existing type preserved, new type appended (no duplicate).
	if !reflect.DeepEqual(meta.Compatibility.SupportedObjectTypes, []string{"WORKFLOW", "TRANSFORM"}) {
		t.Errorf("unexpected supportedObjectTypes: %v", meta.Compatibility.SupportedObjectTypes)
	}
}

func TestRunAddOverwritePrompt(t *testing.T) {
	output := initializedPackage(t)
	existing := filepath.Join(output, assetsDirName, "workflows", "wfout.json")
	if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(existing, []byte("OLD"), 0o644); err != nil {
		t.Fatalf("seed existing: %v", err)
	}

	resp := `{"results":[{"type":"WORKFLOW","objects":[{"data":{"id":"wfout"}}]}]}`
	newClient := func() *fakeClient {
		return &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, resp), nil
		}}
	}
	sel := []selection{{ot: otByFlag(t, "workflow"), value: "*"}}

	// Decline (answer "n"): file left untouched, nothing written.
	var out bytes.Buffer
	count, err := runAdd(context.Background(), newClient(), output, sel, &out, strings.NewReader("n\n"), false)
	if err != nil {
		t.Fatalf("runAdd (decline): %v", err)
	}
	if count != 0 {
		t.Errorf("expected 0 written on decline, got %d", count)
	}
	if b, _ := os.ReadFile(existing); string(b) != "OLD" {
		t.Errorf("expected file unchanged on decline, got %q", string(b))
	}
	if !strings.Contains(out.String(), "already exists") || !strings.Contains(out.String(), "skipped") {
		t.Errorf("expected overwrite prompt and skip message, got %q", out.String())
	}

	// Accept (answer "y"): file overwritten.
	count, err = runAdd(context.Background(), newClient(), output, sel, io.Discard, strings.NewReader("y\n"), false)
	if err != nil {
		t.Fatalf("runAdd (accept): %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 written on accept, got %d", count)
	}
	if b, _ := os.ReadFile(existing); string(b) == "OLD" {
		t.Errorf("expected file overwritten on accept")
	}
}

func TestRunAddSkipsIdenticalFile(t *testing.T) {
	output := initializedPackage(t)

	// Pre-create the artifact with exactly the bytes the add would write.
	destDir := filepath.Join(output, assetsDirName, "workflows")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	destPath := filepath.Join(destDir, "wfout.json")
	if err := writeJSON(destPath, json.RawMessage(`{"id":"wfout"}`)); err != nil {
		t.Fatalf("seed identical file: %v", err)
	}

	resp := `{"results":[{"type":"WORKFLOW","objects":[{"data":{"id":"wfout"}}]}]}`
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, resp), nil
	}}

	// An identical file must be detected without prompting.
	var out bytes.Buffer
	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "*"}}, &out, nil, false)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count != 0 {
		t.Errorf("expected 0 written for identical file, got %d", count)
	}
	if !strings.Contains(out.String(), "identical") {
		t.Errorf("expected identical-content notice, got %q", out.String())
	}
	if strings.Contains(out.String(), "overwrite?") {
		t.Errorf("did not expect an overwrite prompt for identical content, got %q", out.String())
	}
}

// TestWriteResultsNormalizesWidgetSpec records widgets under WIDGET even when the export API
// answers with the Config Hub DtoType WIDGET_SPEC.
func TestWriteResultsNormalizesWidgetSpec(t *testing.T) {
	output := initializedPackage(t)
	resp := &exportResponse{Results: []exportResult{{
		ObjectType: "WIDGET_SPEC",
		Objects:    []exportObjectItem{{Data: json.RawMessage(`{"widgetUniqueName":"AcmeSolar.UsageTrend","widgetType":"STANDARD"}`)}},
	}}}

	count, types, assets, err := writeResults(output, resp, &bytes.Buffer{}, func(string, []byte) int { return fileWrite })
	if err != nil {
		t.Fatalf("writeResults: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 written file, got %d", count)
	}
	if !types["WIDGET"] {
		t.Fatalf("expected WIDGET in written types, got %#v", types)
	}
	if len(assets) != 1 || assets[0].MarketplaceType != "WIDGET" || assets[0].ID != "AcmeSolar.UsageTrend" {
		t.Fatalf("unexpected manifest asset: %#v", assets)
	}
	destPath := filepath.Join(output, assetsDirName, "widgets", "AcmeSolarUsageTrend.json")
	if _, err := os.Stat(destPath); err != nil {
		t.Fatalf("expected widget file at %s: %v", destPath, err)
	}
}

func TestCollectSelections(t *testing.T) {
	wf := []string{"srn:x:wf1", "  ", "srn:x:wf2"} // blank entry should be skipped
	tr := []string{"srn:x:tr1"}
	typeFlags := map[string]*[]string{"workflow": &wf, "transform": &tr}

	got := collectSelections(typeFlags)
	if len(got) != 3 {
		t.Fatalf("expected 3 selections, got %d: %+v", len(got), got)
	}
	// Order follows objectTypes: workflows before transforms.
	if got[0].ot.Folder != "workflows" || got[2].ot.Folder != "transforms" {
		t.Errorf("unexpected order: %+v", got)
	}
}

// TestAddCommandResolvesFlagAliases checks plural spellings resolve to the flag registered for
// that object type. The aliases are not registered flags: the FlagSet normalizer folds them onto
// the canonical name, so Lookup and Parse both see them.
func TestAddCommandResolvesFlagAliases(t *testing.T) {
	cmd := newAddCommand()
	tests := []struct {
		alias   string
		primary string
		folder  string
	}{
		{alias: "workflows", primary: "workflow", folder: "workflows"},
		{alias: "transforms", primary: "transform", folder: "transforms"},
		{alias: "forms", primary: "form", folder: "forms"},
		{alias: "widgets", primary: "widget", folder: "widgets"},
		{alias: "widget-spec", primary: "widget", folder: "widgets"},
		{alias: "widget-specs", primary: "widget", folder: "widgets"},
		{alias: "ui-plugins", primary: "ui-plugin", folder: "ui-plugins"},
	}
	for _, tc := range tests {
		flag := cmd.Flags().Lookup(tc.alias)
		if flag == nil {
			t.Errorf("--%s does not resolve to a flag", tc.alias)
			continue
		}
		if flag.Name != tc.primary {
			t.Errorf("--%s resolved to --%s, want --%s", tc.alias, flag.Name, tc.primary)
		}
		ot := otByFlag(t, tc.alias)
		if ot.Folder != tc.folder {
			t.Errorf("--%s folder = %q, want %q", tc.alias, ot.Folder, tc.folder)
		}
	}
}

// TestAddCommandParsesAliasesOntoPrimary checks an alias and its canonical name accumulate into
// the same slice, in argument order.
func TestAddCommandParsesAliasesOntoPrimary(t *testing.T) {
	cmd := newAddCommand()
	if err := cmd.Flags().Parse([]string{"--widgets", "a", "--widget", "b", "--widget-specs", "c", "--workflows", "d"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}

	widgets, err := cmd.Flags().GetStringArray("widget")
	if err != nil {
		t.Fatalf("GetStringArray(widget): %v", err)
	}
	if len(widgets) != 3 || widgets[0] != "a" || widgets[1] != "b" || widgets[2] != "c" {
		t.Errorf("widget = %v, want [a b c]", widgets)
	}

	workflows, err := cmd.Flags().GetStringArray("workflow")
	if err != nil {
		t.Fatalf("GetStringArray(workflow): %v", err)
	}
	if len(workflows) != 1 || workflows[0] != "d" {
		t.Errorf("workflow = %v, want [d]", workflows)
	}
}

// TestAddCommandHelpListsEachTypeOnce guards the help output the "Object flags" section exists
// to produce: one line per object type naming every spelling, and no alias rows in the default
// flag block.
func TestAddCommandHelpListsEachTypeOnce(t *testing.T) {
	cmd := newAddCommand()
	cmd.InitDefaultHelpFlag() // cobra registers --help during Execute, not construction

	flagBlock := cmd.LocalFlags().FlagUsages()
	for _, ot := range objectTypes {
		if strings.Contains(flagBlock, "--"+ot.primaryFlag()) {
			t.Errorf("default flag block lists --%s; object-type flags should be hidden and rendered by objectFlagUsages", ot.primaryFlag())
		}
	}
	for _, want := range []string{"--force", "--help"} {
		if !strings.Contains(flagBlock, want) {
			t.Errorf("default flag block is missing %s", want)
		}
	}

	section := objectFlagUsages(cmd)
	lines := strings.Split(strings.TrimRight(section, "\n"), "\n")
	if len(lines) != len(objectTypes) {
		t.Fatalf("objectFlagUsages produced %d lines, want %d:\n%s", len(lines), len(objectTypes), section)
	}
	for i, ot := range objectTypes {
		for _, flag := range ot.Flags {
			if !strings.Contains(lines[i], "--"+flag) {
				t.Errorf("line %d does not name --%s: %q", i, flag, lines[i])
			}
		}
		// Each line keeps pflag's value type and the type's own usage text.
		if !strings.Contains(lines[i], "stringArray") {
			t.Errorf("line %d is missing the stringArray value type: %q", i, lines[i])
		}
		if !strings.Contains(lines[i], ot.usage()) {
			t.Errorf("line %d is missing usage %q: %q", i, ot.usage(), lines[i])
		}
	}
}

// TestObjectFlagUsagesCoversEveryRegisteredFlag keeps the hand-rendered section from drifting
// away from the FlagSet: every hidden flag must appear in it, and it must name nothing else.
func TestObjectFlagUsagesCoversEveryRegisteredFlag(t *testing.T) {
	cmd := newAddCommand()
	section := objectFlagUsages(cmd)

	registered := map[string]bool{}
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			registered[f.Name] = true
			if !strings.Contains(section, "--"+f.Name) {
				t.Errorf("hidden flag --%s is not documented in the Object flags section", f.Name)
			}
		}
	})

	for _, ot := range objectTypes {
		if !registered[ot.primaryFlag()] {
			t.Errorf("--%s is documented but not registered as a hidden flag", ot.primaryFlag())
		}
	}
}

func TestAddCommandNoObjects(t *testing.T) {
	root := &cobra.Command{Use: "sail"}
	root.AddCommand(newAddCommand())
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"add"})

	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "no objects specified") {
		t.Fatalf("expected no-objects error, got %v", err)
	}
}

func TestBuildExportBatches(t *testing.T) {
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%d", i)
	}
	got := buildExportBatches(map[string][]string{
		"WORKFLOW":        ids,
		"TRANSFORM":       {"s1"},
		"FORM_DEFINITION": {},
	})
	if len(got) != 4 {
		t.Fatalf("expected 4 batches (2 workflow + 1 transform + 1 form), got %d", len(got))
	}
	if !reflect.DeepEqual(got[0].ObjectTypes, map[string][]string{"WORKFLOW": ids[:50]}) {
		t.Errorf("batch 0 = %+v", got[0].ObjectTypes)
	}
	if !reflect.DeepEqual(got[1].ObjectTypes, map[string][]string{"WORKFLOW": ids[50:]}) {
		t.Errorf("batch 1 = %+v", got[1].ObjectTypes)
	}
	// Order follows objectTypes: transform (index 1) before form (index 2).
	if !reflect.DeepEqual(got[2].ObjectTypes, map[string][]string{"TRANSFORM": {"s1"}}) {
		t.Errorf("batch 2 = %+v", got[2].ObjectTypes)
	}
	if !reflect.DeepEqual(got[3].ObjectTypes, map[string][]string{"FORM_DEFINITION": {}}) {
		t.Errorf("batch 3 (form empty) = %+v", got[3].ObjectTypes)
	}
}

// TestRunAddItemLimit covers the 50-item package limit that build enforces. add refuses before
// it writes anything, counting what is already in the package once, and counting a "*" export
// after it resolves.
func TestRunAddItemLimit(t *testing.T) {
	tests := []struct {
		name      string
		existing  int
		refs      []string
		exported  int // objects a "*" export returns; used when refs is nil
		wantErr   string
		wantPosts int
	}{
		{name: "new ids over the limit", refs: workflowIDs(0, 51), wantErr: "bring the package to 51 items", wantPosts: 0},
		{name: "existing items plus new ids over the limit", existing: 49, refs: workflowIDs(49, 51), wantErr: "bring the package to 51 items, and a package can hold at most 50 (it has 49 now)", wantPosts: 0},
		{name: "ids already in the package are not counted again", existing: 50, refs: []string{"wf-00", "Workflow wf-01"}, wantPosts: 1},
		{name: "a wildcard that resolves over the limit", exported: 51, wantErr: "bring the package to 51 items", wantPosts: 1},
		{name: "a wildcard that fits", existing: 10, exported: 40, wantPosts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := initializedPackage(t)
			seedWorkflowFiles(t, output, tt.existing)
			before := workflowFileCount(t, output)

			c := &fakeClient{}
			c.postFn = func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
				var sent exportRequest
				if err := json.Unmarshal(c.postBody, &sent); err != nil {
					return nil, err
				}
				var ids []string
				for _, ref := range sent.ObjectTypes["WORKFLOW"] {
					// A name resolves to the object's id, as the export does.
					ids = append(ids, strings.TrimPrefix(ref, "Workflow "))
				}
				if len(ids) == 0 {
					ids = workflowIDs(0, tt.exported)
				}
				return jsonResponse(http.StatusOK, workflowExportBody(ids)), nil
			}
			sels := []selection{{ot: otByFlag(t, "workflow"), value: allObjects}}
			if tt.refs != nil {
				sels = nil
				for _, ref := range tt.refs {
					sels = append(sels, selection{ot: otByFlag(t, "workflow"), value: ref})
				}
			}

			_, err := runAdd(context.Background(), c, output, sels, io.Discard, nil, true)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("runAdd: %v", err)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "Nothing was added") {
					t.Fatalf("runAdd error = %v, want it to contain %q", err, tt.wantErr)
				}
				if got := workflowFileCount(t, output); got != before {
					t.Errorf("a refused add wrote files: %d workflow files, had %d", got, before)
				}
			}
			if got := len(c.postBodies); got != tt.wantPosts {
				t.Errorf("export POSTs = %d, want %d", got, tt.wantPosts)
			}
		})
	}
}

// TestRunAddRecordsLockWhenAWriteFails covers a write that fails partway: the objects already
// written still get lock entries, so build does not reject them as files add never recorded.
func TestRunAddRecordsLockWhenAWriteFails(t *testing.T) {
	output := initializedPackage(t)
	// A directory where the second object's file goes makes that write fail.
	if err := os.MkdirAll(filepath.Join(output, assetsDirName, "workflows", "wf-01.json"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, workflowExportBody([]string{"wf-00", "wf-01"})), nil
	}}
	sels := []selection{{ot: otByFlag(t, "workflow"), value: "wf-00"}, {ot: otByFlag(t, "workflow"), value: "wf-01"}}

	_, err := runAdd(context.Background(), c, output, sels, io.Discard, nil, true)
	if err == nil {
		t.Fatal("expected the second write to fail")
	}

	lock, loadErr := loadManifest(output)
	if loadErr != nil {
		t.Fatalf("loadManifest: %v", loadErr)
	}
	var paths []string
	for _, a := range lock.Assets {
		paths = append(paths, a.Path)
	}
	want := []string{assetsDirName + "/workflows/wf-00.json"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("lock paths = %v, want %v", paths, want)
	}
}

// workflowIDs returns wf-<from> through wf-<to-1>.
func workflowIDs(from, to int) []string {
	var ids []string
	for i := from; i < to; i++ {
		ids = append(ids, fmt.Sprintf("wf-%02d", i))
	}
	return ids
}

// workflowExportBody is an export response with one workflow per id, named "Workflow <id>".
func workflowExportBody(ids []string) string {
	objs := make([]string, 0, len(ids))
	for _, id := range ids {
		objs = append(objs, fmt.Sprintf(`{"data":{"id":%q,"name":"Workflow %s"}}`, id, id))
	}
	return fmt.Sprintf(`{"status":"COMPLETE","results":[{"objectType":"WORKFLOW","objects":[%s]}]}`, strings.Join(objs, ","))
}

// seedWorkflowFiles writes n workflow files, wf-00 onwards, as an earlier add would have.
func seedWorkflowFiles(t *testing.T, output string, n int) {
	t.Helper()
	dir := filepath.Join(output, assetsDirName, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, id := range workflowIDs(0, n) {
		body := fmt.Sprintf(`{"id":%q,"name":"Workflow %s"}`, id, id)
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o644); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
}

func workflowFileCount(t *testing.T, output string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(output, assetsDirName, "workflows"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("read workflows: %v", err)
	}
	return len(entries)
}

// TestRunAddChunksExplicitIDs covers more ids than one export batch takes. The last id repeats
// the first, so the package stays within the 50-item limit while 51 ids are sent.
func TestRunAddChunksExplicitIDs(t *testing.T) {
	output := initializedPackage(t)
	ids := append(workflowIDs(0, 50), "wf-00")
	sels := make([]selection, len(ids))
	for i := range ids {
		sels[i] = selection{ot: otByFlag(t, "workflow"), value: ids[i]}
	}
	c := &fakeClient{}
	c.postFn = func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		var sent exportRequest
		if err := json.Unmarshal(c.postBody, &sent); err != nil {
			return nil, err
		}
		var objs []string
		for _, id := range sent.ObjectTypes["WORKFLOW"] {
			objs = append(objs, fmt.Sprintf(`{"data":{"id":%q}}`, id))
		}
		body := fmt.Sprintf(`{"status":"COMPLETE","results":[{"type":"WORKFLOW","objects":[%s]}]}`, strings.Join(objs, ","))
		return jsonResponse(http.StatusOK, body), nil
	}

	count, err := runAdd(context.Background(), c, output, sels, io.Discard, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count != 50 {
		t.Errorf("expected 50 added, got %d", count)
	}
	if len(c.postBodies) != 2 {
		t.Fatalf("expected 2 POSTs, got %d", len(c.postBodies))
	}
	var first, second exportRequest
	if err := json.Unmarshal(c.postBodies[0], &first); err != nil {
		t.Fatalf("first body: %v", err)
	}
	if err := json.Unmarshal(c.postBodies[1], &second); err != nil {
		t.Fatalf("second body: %v", err)
	}
	if !reflect.DeepEqual(first.ObjectTypes["WORKFLOW"], ids[:50]) {
		t.Errorf("first batch = %v", first.ObjectTypes["WORKFLOW"])
	}
	if !reflect.DeepEqual(second.ObjectTypes["WORKFLOW"], ids[50:]) {
		t.Errorf("second batch = %v", second.ObjectTypes["WORKFLOW"])
	}
}

func TestExportObjectsFailedStatus(t *testing.T) {
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"workflowId":"w","status":"FAILED","errorMessage":"job blew up"}`), nil
	}}
	_, err := exportObjects(context.Background(), c, exportRequest{ObjectTypes: map[string][]string{"WORKFLOW": {"a"}}})
	if err == nil || !strings.Contains(err.Error(), "FAILED") || !strings.Contains(err.Error(), "job blew up") {
		t.Fatalf("expected failed-status error, got %v", err)
	}
}

func TestExportObjectsPrintsWarning(t *testing.T) {
	output := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"status":"COMPLETE","warning":"missing id x","results":[]}`), nil
	}}
	var out bytes.Buffer
	_, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "x"}}, &out, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if !strings.Contains(out.String(), "Warning: missing id x") {
		t.Errorf("expected warning, got %q", out.String())
	}
}

func TestExportObjectsPartialCompleteWarnsWithoutWarningField(t *testing.T) {
	output := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"status":"PARTIALLY_COMPLETE","results":[]}`), nil
	}}
	var out bytes.Buffer
	_, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "x"}}, &out, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if !strings.Contains(out.String(), "Warning: export completed partially") {
		t.Errorf("expected partial-completion warning, got %q", out.String())
	}
}

func TestRunAddSendsParameterAndWritesQuestion(t *testing.T) {
	output := initializedPackage(t)
	parameter := exportParameter{
		ID: "workflow.http.url", ObjectType: "WORKFLOW", ObjectID: "wf-1",
		Path: "$.definition.url", Label: "Events URL", InputType: "STRING", Required: true,
	}
	if err := saveParameterDefinition(output, parameter); err != nil {
		t.Fatalf("save parameter: %v", err)
	}

	response := `{
		"status":"COMPLETE",
		"results":[{"type":"WORKFLOW","objects":[{"data":{
			"id":"wf-1","name":"Onboarding","definition":{"url":"sp:param:v1:workflow.http.url"}
		}}]}],
		"parameterQuestions":[{
			"id":"workflow.http.url","label":"Events URL","inputType":"STRING","required":true,"secret":false,
			"appliesTo":[{"type":"WORKFLOW","name":"Onboarding"}]
		}]
	}`
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, response), nil
	}}

	var out bytes.Buffer
	if _, err := runAdd(context.Background(), c, output,
		[]selection{{ot: otByFlag(t, "workflow"), value: "wf-1"}}, &out, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	var sent exportRequest
	if err := json.Unmarshal(c.postBody, &sent); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if len(sent.Parameters) != 1 || sent.Parameters[0].ID != parameter.ID {
		t.Fatalf("parameters = %#v, want %#v", sent.Parameters, parameter)
	}
	asset, err := os.ReadFile(filepath.Join(output, assetsDirName, "workflows", "wf-1.json"))
	if err != nil {
		t.Fatalf("read asset: %v", err)
	}
	if !strings.Contains(string(asset), "sp:param:v1:workflow.http.url") {
		t.Fatalf("token was changed or omitted: %s", asset)
	}
	questions, err := loadPackageQuestions(output)
	if err != nil {
		t.Fatalf("load questions: %v", err)
	}
	if len(questions.Questions) != 1 || questions.Questions[0].ID != parameter.ID {
		t.Fatalf("questions = %#v", questions.Questions)
	}
	if got := questions.Questions[0].AppliesTo; len(got) != 1 || got[0] != (questionTarget{Type: "WORKFLOW", Name: "Onboarding"}) {
		t.Fatalf("appliesTo = %#v", got)
	}
	raw, err := os.ReadFile(questionsPath(output))
	if err != nil {
		t.Fatalf("read questions.json: %v", err)
	}
	if strings.Contains(string(raw), "objectType") || !strings.Contains(string(raw), `"type": "WORKFLOW"`) {
		t.Fatalf("questions.json scan shape:\n%s", raw)
	}
	if !strings.Contains(out.String(), "Install questions from this export") {
		t.Fatalf("expected question summary, got %q", out.String())
	}
}

func TestBuildParameterizedExportBatchesFiltersParameters(t *testing.T) {
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("wf-%02d", i)
	}
	parameters := []exportParameter{
		{ID: "first", ObjectType: "WORKFLOW", ObjectID: ids[0]},
		{ID: "last", ObjectType: "WORKFLOW", ObjectID: ids[50]},
		{ID: "form", ObjectType: "FORM_DEFINITION", ObjectID: "form-1"},
		{ID: "widget", ObjectType: "WIDGET", ObjectID: "widget-1"},
	}

	batches := buildParameterizedExportBatches(map[string][]string{
		"WORKFLOW": ids,
		"WIDGET":   {"widget-1"},
	}, parameters)
	if len(batches) != 3 {
		t.Fatalf("batches = %d, want 3", len(batches))
	}
	if got := parameterIDs(batches[0].Parameters); !reflect.DeepEqual(got, []string{"first"}) {
		t.Fatalf("first batch parameter ids = %v", got)
	}
	if got := parameterIDs(batches[1].Parameters); !reflect.DeepEqual(got, []string{"last"}) {
		t.Fatalf("second batch parameter ids = %v", got)
	}
	if len(batches[2].Parameters) != 0 {
		t.Fatalf("widget parameters must be omitted: %#v", batches[2].Parameters)
	}
}

func TestBuildParameterizedExportBatchesIncludesTypeWideParameters(t *testing.T) {
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("wf-%02d", i)
	}
	parameters := []exportParameter{
		{ID: "all", ObjectType: "WORKFLOW"},
		{ID: "first", ObjectType: "WORKFLOW", ObjectID: ids[0]},
		{ID: "last", ObjectType: "WORKFLOW", ObjectID: ids[50]},
	}

	batches := buildParameterizedExportBatches(map[string][]string{"WORKFLOW": ids}, parameters)
	if len(batches) != 2 {
		t.Fatalf("batches = %d, want 2", len(batches))
	}
	if got := parameterIDs(batches[0].Parameters); !reflect.DeepEqual(got, []string{"all", "first"}) {
		t.Fatalf("first batch parameter ids = %v", got)
	}
	if got := parameterIDs(batches[1].Parameters); !reflect.DeepEqual(got, []string{"all", "last"}) {
		t.Fatalf("second batch parameter ids = %v", got)
	}
}

// TestLooksLikeLocalPath checks Unix and Windows path spellings, and ids that are not paths.
func TestLooksLikeLocalPath(t *testing.T) {
	for _, value := range []string{
		"./file.json",
		"../file.json",
		".file.json",
		`.\file.json`,
		`..\file.json`,
		"~/file.json",
		"/tmp/file.json",
		`C:\file.json`,
		"C:/file.json",
		"C:file.json",
		`\\server\share\file.json`,
		"dir/file.json",
		`dir\file.json`,
	} {
		if !looksLikeLocalPath(value) {
			t.Errorf("expected %q to look like a filesystem path", value)
		}
	}
	for _, value := range []string{
		"Onboarding",
		"ec09267e895a41ec82435ed11ef1f534",
		"v1.2",
		"*",
		"srn:acme:isc:workflows:abc",
	} {
		if looksLikeLocalPath(value) {
			t.Errorf("expected %q to stay a bare id", value)
		}
	}
}

// TestRunAddPathLikeValueDoesNotExport checks a missing filesystem path for a non-plugin type.
// Add fails locally and does not post the path to the export API.
func TestRunAddPathLikeValueDoesNotExport(t *testing.T) {
	t.Chdir(t.TempDir())
	pkg := initializedPackage(t)

	values := []string{
		"./missing.json",
		"../missing-mp-add.json",
		".missing.json",
		`.\missing.json`,
		`..\missing.json`,
		"~/missing-mp-add.json",
		filepath.Join(t.TempDir(), "missing.json"),
		`C:\missing-mp-add.json`,
		"C:/missing-mp-add.json",
		"C:missing-mp-add.json",
		"dir/missing.json",
	}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
				t.Fatal("export must not be called for a filesystem path")
				return nil, nil
			}}

			selections := []selection{{ot: otByFlag(t, "workflow"), value: value}}
			_, err := runAdd(context.Background(), c, pkg, selections, io.Discard, strings.NewReader(""), false)
			if err == nil || !strings.Contains(err.Error(), "does not exist") {
				t.Fatalf("expected a missing-path error, got %v", err)
			}
			if len(c.postBodies) != 0 {
				t.Fatalf("expected no export request, got %d", len(c.postBodies))
			}
		})
	}
}

// TestRunAddDirectoryPathDoesNotExport checks a directory path. Add does not fetch it by id.
func TestRunAddDirectoryPathDoesNotExport(t *testing.T) {
	pkg := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		t.Fatal("export must not be called for a directory path")
		return nil, nil
	}}

	selections := []selection{{ot: otByFlag(t, "workflow"), value: t.TempDir()}}
	_, err := runAdd(context.Background(), c, pkg, selections, io.Discard, strings.NewReader(""), false)
	if err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("expected a directory error, got %v", err)
	}
	if len(c.postBodies) != 0 {
		t.Fatalf("expected no export request, got %d", len(c.postBodies))
	}
}

func TestExportResultReadsObjectTypeOrType(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "objectType", body: `{"objectType":"WORKFLOW","objects":[]}`, want: "WORKFLOW"},
		{name: "type", body: `{"type":"WORKFLOW","objects":[]}`, want: "WORKFLOW"},
		{name: "objectType wins", body: `{"objectType":"WORKFLOW","type":"TRANSFORM","objects":[]}`, want: "WORKFLOW"},
		{name: "blank objectType", body: `{"objectType":"  ","type":"TRANSFORM","objects":[]}`, want: "TRANSFORM"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var result exportResult
			if err := json.Unmarshal([]byte(test.body), &result); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if result.ObjectType != test.want {
				t.Fatalf("ObjectType = %q, want %q", result.ObjectType, test.want)
			}
		})
	}
}

func TestExportResultRejectsNonStringObjectType(t *testing.T) {
	var result exportResult
	if err := json.Unmarshal([]byte(`{"objectType":1,"objects":[]}`), &result); err == nil {
		t.Fatal("expected a decode error for a non-string objectType")
	}
}

func TestRunAddStoresObjectTypeWorkflow(t *testing.T) {
	output := initializedPackage(t)
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"status":"COMPLETE","results":[{"objectType":"WORKFLOW","objects":[{"data":{"id":"wf-1","name":"Onboarding"}}]}]}`), nil
	}}

	if _, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "wf-1"}}, io.Discard, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, assetsDirName, "workflows", "wf-1.json")); err != nil {
		t.Fatalf("workflow asset: %v", err)
	}
}

func parameterIDs(parameters []exportParameter) []string {
	ids := make([]string, len(parameters))
	for i, parameter := range parameters {
		ids[i] = parameter.ID
	}
	return ids
}
