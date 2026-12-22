// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
	"github.com/sailpoint-oss/sailpoint-cli/internal/config"
	"github.com/sailpoint-oss/sailpoint-cli/internal/util"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

//go:embed add.md
var addHelp string

const exportEndpoint = "/marketplace/v1/export"

// allObjects requests every object of a type (empty list in the API request).
const allObjects = "*"

const (
	// exportBatchSize is how many refs go in one POST (below the installer's 200-per-type limit).
	exportBatchSize = 50
)

const (
	exportStatusComplete          = "COMPLETE"
	exportStatusPartiallyComplete = "PARTIALLY_COMPLETE"
)

const (
	fileWrite = iota
	fileUnchanged
	fileSkipped
)

// objectType maps CLI flags to an API type and assets/ folder.
// Flags lists accepted spellings; the first entry is the one registered with cobra and the one
// named in errors. The rest are aliases resolved by the flag normalizer in newAddCommand.
type objectType struct {
	Flags   []string
	APIType string // marketplace API object-type key, e.g. "WORKFLOW"
	Folder  string // destination subdirectory under assets/, e.g. "workflows"
	// Usage overrides objectFlagUsage for a type that accepts something extra. Empty means the
	// shared usage applies.
	Usage string
}

func (ot objectType) primaryFlag() string {
	return ot.Flags[0]
}

// aliases returns the accepted spellings other than the registered one.
func (ot objectType) aliases() []string {
	return ot.Flags[1:]
}

var objectTypes = []objectType{
	{Flags: []string{"workflow", "workflows"}, APIType: "WORKFLOW", Folder: "workflows"},
	{Flags: []string{"transform", "transforms"}, APIType: "TRANSFORM", Folder: "transforms"},
	{Flags: []string{"form", "forms"}, APIType: "FORM_DEFINITION", Folder: "forms"},
	{Flags: []string{"widget", "widgets", "widget-spec", "widget-specs"}, APIType: "WIDGET", Folder: "widgets"},
	{Flags: []string{"ui-plugin", "ui-plugins"}, APIType: "UI_PLUGIN", Folder: "ui-plugins",
		Usage: uiPluginFlagUsage},
}

const widgetSpecAPIType = "WIDGET_SPEC"

// marketplaceTypeForAPI maps an export response type to the marketplace type recorded in
// metadata.json and manifest.lock.json. Config Hub export may answer with WIDGET_SPEC while
// packages and the installer use WIDGET.
func marketplaceTypeForAPI(apiType string) string {
	if apiType == widgetSpecAPIType {
		return "WIDGET"
	}
	return apiType
}

// selection is one flag value and its object type.
type selection struct {
	ot    objectType
	value string
	// asset is set when the remove picker chose this package asset. remove then uses it
	// directly instead of matching value against the package.
	asset *ManifestAsset
}

// exportRequest is the POST /marketplace/v1/export body. Empty lists mean export-all.
type exportRequest struct {
	ObjectTypes map[string][]string `json:"objectTypes"`
	Parameters  []exportParameter   `json:"parameters,omitempty"`
}

type exportResponse struct {
	WorkflowID         string              `json:"workflowId"`
	Status             string              `json:"status"`
	Results            []exportResult      `json:"results"`
	ParameterQuestions []parameterQuestion `json:"parameterQuestions,omitempty"`
	Warning            string              `json:"warning,omitempty"`
	ErrorMessage       string              `json:"errorMessage,omitempty"`
}

type exportResult struct {
	ObjectType string             `json:"objectType"`
	Objects    []exportObjectItem `json:"objects"`
}

// UnmarshalJSON reads objectType and falls back to type. A non-blank objectType wins.
func (r *exportResult) UnmarshalJSON(data []byte) error {
	var wire struct {
		ObjectType string             `json:"objectType"`
		Type       string             `json:"type"`
		Objects    []exportObjectItem `json:"objects"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	r.ObjectType = firstNonEmpty(wire.ObjectType, wire.Type)
	r.Objects = wire.Objects
	return nil
}

// exportObjectItem is one exported object's raw JSON.
type exportObjectItem struct {
	Data json.RawMessage `json:"data"`
}

func newAddCommand() *cobra.Command {
	help := util.ParseHelp(addHelp)

	var force, interactive bool
	// One repeatable string-slice flag per supported object type, keyed by flag name so RunE
	// can read the parsed values back.
	typeFlags := make(map[string]*[]string, len(objectTypes))

	cmd := &cobra.Command{
		Use:     nameAdd,
		Short:   "Add marketplace objects to the current package",
		Long:    help.Long,
		Example: help.Example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			selections := collectSelections(typeFlags)
			in, out := cmd.InOrStdin(), cmd.OutOrStdout()

			usePicker, err := shouldRunPicker(interactive, len(selections) > 0, isTerminal(in) && isTerminal(out))
			if err != nil {
				return err
			}
			if !usePicker && len(selections) == 0 {
				return fmt.Errorf("no objects specified; pass at least one of %s, or --interactive", flagList())
			}

			// add always operates on the current directory, which must be an initialized package.
			packageDir := "."
			// Check the package before the picker, so nobody selects objects for a directory
			// that add then refuses.
			if err := validateInitializedPackage(packageDir); err != nil {
				return err
			}

			if err := config.InitConfig(); err != nil {
				return err
			}

			cfg, err := config.GetConfig()
			if err != nil {
				return err
			}

			spClient := client.NewSpClient(cfg)

			if usePicker {
				picked, err := pickObjects(cmd.Context(), spClient, addPickerConfig(), in, out)
				if err != nil {
					return err
				}
				selections = append(selections, picked...)
				if len(selections) == 0 {
					_, _ = fmt.Fprintln(out, "No objects selected")
					return nil
				}
			}

			count, err := runAdd(cmd.Context(), spClient, packageDir, selections, out, in, force)
			if err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Added %d object(s) to the current package\n", count)
			return nil
		},
	}

	// One flag per object type. Alternate spellings are not registered as their own flags:
	// they are folded onto the registered name by the normalizer below, so --help lists each
	// object type once. The flags are hidden because objectFlagUsages renders them, grouped
	// with their aliases, in the "Object flags" section of the usage template.
	for _, ot := range objectTypes {
		dst := new([]string)
		typeFlags[ot.primaryFlag()] = dst
		cmd.Flags().StringArrayVar(dst, ot.primaryFlag(), nil, ot.usage())
		if err := cmd.Flags().MarkHidden(ot.primaryFlag()); err != nil {
			panic(err) // the flag was registered on the line above
		}
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "overwrite existing files without prompting")
	cmd.Flags().BoolVarP(&interactive, "interactive", "i", false,
		"list the tenant's objects and pick the ones to add (the default in a terminal when no object flags are given)")

	// SetNormalizeFunc must run after the flags above are registered: pflag re-normalizes the
	// names already in the set when it is called.
	aliases := objectFlagAliases()
	cmd.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, name string) pflag.NormalizedName {
		if primary, ok := aliases[name]; ok {
			return pflag.NormalizedName(primary)
		}
		return pflag.NormalizedName(name)
	})

	cmd.SetUsageTemplate(addUsageTemplate)

	return cmd
}

// shouldRunPicker decides whether add opens the interactive picker. --interactive asks for it
// and needs a terminal. With no object flags in a terminal, the picker opens by default.
func shouldRunPicker(interactiveFlag, haveFlags, terminal bool) (bool, error) {
	if interactiveFlag {
		if !terminal {
			return false, fmt.Errorf("--interactive needs a terminal; pass object flags such as %s instead", flagList())
		}
		return true, nil
	}
	return !haveFlags && terminal, nil
}

// isTerminal reports whether stream is a terminal. Readers and writers that are not files,
// such as test buffers, are not terminals.
func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// collectSelections flattens the per-type flags into an ordered list of selections.
func collectSelections(typeFlags map[string]*[]string) []selection {
	var selections []selection
	for _, ot := range objectTypes {
		values := typeFlags[ot.primaryFlag()]
		if values == nil {
			continue
		}
		for _, v := range *values {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			selections = append(selections, selection{ot: ot, value: v})
		}
	}
	return selections
}

func runAdd(ctx context.Context, c client.Client, output string, selections []selection, out io.Writer, in io.Reader, force bool) (int, error) {
	if err := validateInitializedPackage(output); err != nil {
		return 0, err
	}

	req := exportRequest{ObjectTypes: map[string][]string{}}
	exportAll := map[string]bool{}
	type localCopy struct{ folder, apiType, path string }
	var locals []localCopy
	var pluginDirs []localCopy

	for _, s := range selections {
		switch {
		case s.value == allObjects:
			exportAll[s.ot.APIType] = true
			if _, ok := req.ObjectTypes[s.ot.APIType]; !ok {
				req.ObjectTypes[s.ot.APIType] = []string{}
			}
		case isUIPluginWorkspace(s.value):
			pluginDirs = append(pluginDirs, localCopy{folder: s.ot.Folder, apiType: s.ot.APIType, path: s.value})
		case isSRN(s.value):
			req.ObjectTypes[s.ot.APIType] = append(req.ObjectTypes[s.ot.APIType], identifierFromSRN(s.value))
		case fileExists(s.value):
			locals = append(locals, localCopy{folder: s.ot.Folder, apiType: s.ot.APIType, path: s.value})
		default:
			// A bare id or name is exported. A filesystem path stops here so a missing
			// file is not posted as an id
			if err := localPathError(s.ot.APIType, s.value); err != nil {
				return 0, err
			}
			req.ObjectTypes[s.ot.APIType] = append(req.ObjectTypes[s.ot.APIType], s.value)
		}
	}
	// "*" wins over specific ids or names of the same type.
	for apiType := range exportAll {
		req.ObjectTypes[apiType] = []string{}
	}
	// Check the item limit before the export, with what is already in the package and the ids and
	// names asked for. "*" is counted after the export, when it has been resolved.
	planned, err := newPackageItems(output)
	if err != nil {
		return 0, err
	}
	for _, p := range pluginDirs {
		planned.add(uiPluginItemKey(p.path))
	}
	for _, l := range locals {
		planned.add(fileItemKey(filepath.ToSlash(filepath.Join(assetsDirName, l.folder, filepath.Base(l.path)))))
	}
	if err := planned.checkLimit(planned.newRefs(req.ObjectTypes)); err != nil {
		return 0, err
	}

	var parameters []exportParameter
	if len(req.ObjectTypes) > 0 {
		definitions, err := loadParameterDefinitions(output)
		if err != nil {
			return 0, err
		}
		parameters = definitions.Parameters
	}

	if in == nil {
		in = strings.NewReader("")
	}
	reader := bufio.NewReader(in)
	decide := func(destPath string, content []byte) int {
		if !fileExists(destPath) {
			return fileWrite
		}
		existingHash, err := sha256File(destPath)
		if err == nil && existingHash == sha256Bytes(content) {
			_, _ = fmt.Fprintf(out, "%s is unchanged (identical content); skipping\n", destPath)
			return fileUnchanged
		}
		if force {
			return fileWrite
		}
		_, _ = fmt.Fprintf(out, "%s already exists (local or previously exported); overwrite? [y/N]: ", destPath)
		line, _ := reader.ReadString('\n')
		if ans := strings.ToLower(strings.TrimSpace(line)); ans == "y" || ans == "yes" {
			return fileWrite
		}
		_, _ = fmt.Fprintf(out, "skipped %s\n", destPath)
		return fileSkipped
	}

	// Export everything before writing anything, so a failed batch or a package that would go over
	// the item limit leaves the package as it was.
	// Ids of the TRANSFORMs the export returned, union across batches, so
	// explainSkippedTransforms can account for the ones it did not.
	exportedTransforms := map[string]bool{}
	var responses []*exportResponse
	for _, batch := range buildParameterizedExportBatches(req.ObjectTypes, parameters) {
		resp, err := exportObjects(ctx, c, batch)
		if err != nil {
			return 0, err
		}
		if w := strings.TrimSpace(resp.Warning); w != "" {
			_, _ = fmt.Fprintf(out, "Warning: %s\n", w)
		} else if strings.EqualFold(resp.Status, exportStatusPartiallyComplete) {
			_, _ = fmt.Fprintf(out, "Warning: export completed partially; some requested objects were not exported\n")
		}
		exportedTransformIDs(resp, exportedTransforms)
		responses = append(responses, resp)
	}
	for _, resp := range responses {
		keys, err := exportItemKeys(resp)
		if err != nil {
			return 0, err
		}
		for _, key := range keys {
			planned.add(key)
		}
	}
	if err := planned.checkLimit(0); err != nil {
		return 0, err
	}

	count := 0
	addedTypes := map[string]bool{}
	var manifestAssets []ManifestAsset

	for _, p := range pluginDirs {
		written, asset, err := addUIPluginWorkspace(output, p.path, out, decide)
		count += written
		if err != nil {
			return finishAdd(output, count, addedTypes, manifestAssets, err)
		}
		addedTypes[p.apiType] = true
		asset.MarketplaceType = p.apiType
		manifestAssets = append(manifestAssets, asset)
	}

	for _, l := range locals {
		_, _ = fmt.Fprintf(out, "Warning: %s is a local file; copying it without Config Hub parameterization\n", l.path)
		destDir := filepath.Join(output, assetsDirName, l.folder)
		if err := createDir(destDir); err != nil {
			return finishAdd(output, count, addedTypes, manifestAssets, err)
		}
		destPath := filepath.Join(destDir, filepath.Base(l.path))

		content, err := os.ReadFile(l.path)
		if err != nil {
			return finishAdd(output, count, addedTypes, manifestAssets, fmt.Errorf("reading %s: %w", l.path, err))
		}
		id, name := identityFromAssetFile(l.path)
		if id == "" {
			id = strings.TrimSuffix(filepath.Base(l.path), filepath.Ext(l.path))
		}
		if name == "" {
			name = id
		}
		rel := filepath.ToSlash(filepath.Join(assetsDirName, l.folder, filepath.Base(l.path)))
		asset := ManifestAsset{
			MarketplaceType: l.apiType,
			ID:              id,
			Name:            name,
			Path:            rel,
			Files:           []string{rel},
		}

		switch decide(destPath, content) {
		case fileWrite:
			if err := createFile(destPath, content); err != nil {
				return finishAdd(output, count, addedTypes, manifestAssets, fmt.Errorf("copying %s: %w", l.path, err))
			}
			_, _ = fmt.Fprintf(out, "Copied %s -> %s\n", l.path, destPath)
			count++
			addedTypes[l.apiType] = true
			manifestAssets = append(manifestAssets, asset)
		case fileUnchanged:
			addedTypes[l.apiType] = true
			manifestAssets = append(manifestAssets, asset)
		}
	}

	for _, resp := range responses {
		written, writtenTypes, writtenAssets, err := writeResults(output, resp, out, decide)
		count += written
		for t := range writtenTypes {
			addedTypes[t] = true
		}
		manifestAssets = append(manifestAssets, writtenAssets...)
		if err != nil {
			return finishAdd(output, count, addedTypes, manifestAssets, err)
		}
		if err := mergePackageQuestions(output, resp.ParameterQuestions, writtenAssets); err != nil {
			return finishAdd(output, count, addedTypes, manifestAssets, err)
		}
		printParameterQuestions(out, questionsForAssets(resp.ParameterQuestions, writtenAssets))
	}

	// After the loop, not inside it: explicit ids are split across batches, so
	// only the union of their results says what the add as a whole missed.
	if refs, requested := req.ObjectTypes[transformAPIType]; requested {
		explainSkippedTransforms(ctx, c, out, refs, exportAll[transformAPIType], exportedTransforms)
	}

	return finishAdd(output, count, addedTypes, manifestAssets, nil)
}

// finishAdd records the object types and lock entries for what was written. It runs when a
// later step failed too, so files already on disk are never left without the lock entries that
// build requires.
func finishAdd(output string, count int, addedTypes map[string]bool, assets []ManifestAsset, err error) (int, error) {
	if len(addedTypes) > 0 {
		if typesErr := addSupportedObjectTypes(output, addedTypes); typesErr != nil {
			return count, errors.Join(err, typesErr)
		}
	}
	if len(assets) > 0 {
		meta, metaErr := loadMetadata(output)
		if metaErr != nil {
			return count, errors.Join(err, metaErr)
		}
		if recordErr := recordManifestAssets(output, meta, assets, time.Now()); recordErr != nil {
			return count, errors.Join(err, recordErr)
		}
	}
	return count, err
}

// addUIPluginWorkspace copies a workspace into assets/ui-plugins/<alias>/.
func addUIPluginWorkspace(output, workspacePath string, out io.Writer, decide func(destPath string, content []byte) int) (int, ManifestAsset, error) {
	ws, rawConfig, err := loadUIPluginWorkspace(workspacePath)
	if err != nil {
		return 0, ManifestAsset{}, err
	}

	alias := strings.TrimSpace(ws.Manifest.Alias)
	if err := checkPathSegment("UI plugin alias", alias); err != nil {
		return 0, ManifestAsset{}, err
	}

	distDir := uiPluginDistDir(workspacePath, ws)
	files, err := collectUIPluginWorkspaceFiles(workspacePath, distDir, rawConfig)
	if err != nil {
		return 0, ManifestAsset{}, err
	}

	pluginRoot := filepath.Join(output, assetsDirName, uiPluginAssetFolder, alias)
	written := 0
	assetFiles := make([]string, 0, len(files))
	for _, f := range files {
		destPath := filepath.Join(pluginRoot, f.relPath)
		relPath, err := filepath.Rel(output, destPath)
		if err != nil {
			return written, ManifestAsset{}, err
		}
		assetFiles = append(assetFiles, filepath.ToSlash(relPath))
		if err := createDir(filepath.Dir(destPath)); err != nil {
			return written, ManifestAsset{}, err
		}

		if decide(destPath, f.content) == fileWrite {
			if err := createFile(destPath, f.content); err != nil {
				return written, ManifestAsset{}, fmt.Errorf("copying %s: %w", f.relPath, err)
			}
			written++
		}
	}

	_, _ = fmt.Fprintf(out, "Added UI plugin %q from %s -> %s\n", alias, workspacePath, pluginRoot)

	sort.Strings(assetFiles)
	return written, ManifestAsset{
		Name:  ws.displayName(alias),
		Alias: alias,
		Path:  filepath.ToSlash(filepath.Join(assetsDirName, uiPluginAssetFolder, alias)),
		Files: assetFiles,
	}, nil
}

// addSupportedObjectTypes appends new API types to metadata.json.
func addSupportedObjectTypes(output string, added map[string]bool) error {
	meta, err := loadMetadata(output)
	if err != nil {
		return err
	}

	have := make(map[string]bool, len(meta.Compatibility.SupportedObjectTypes))
	for _, t := range meta.Compatibility.SupportedObjectTypes {
		have[t] = true
	}

	var news []string
	for t := range added {
		if !have[t] {
			news = append(news, t)
		}
	}
	if len(news) == 0 {
		return nil
	}
	sort.Strings(news)

	meta.Compatibility.SupportedObjectTypes = append(meta.Compatibility.SupportedObjectTypes, news...)
	return saveMetadata(output, meta)
}

// exportObjects performs the single blocking export call and returns the parsed response.
func exportObjects(ctx context.Context, c client.Client, req exportRequest) (*exportResponse, error) {
	reqBody, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	resp, err := c.Post(ctx, exportEndpoint, "application/json", bytes.NewReader(reqBody), headers)
	if err != nil {
		return nil, unreachableErrorf("add objects to the package", cmdAdd, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading export response: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, apiErrorf(opExport, resp, body)
	}

	var out exportResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("parsing export response: %w", err)
	}
	if !exportSucceeded(out.Status) {
		msg := strings.TrimSpace(out.ErrorMessage)
		if msg == "" {
			msg = "export did not complete"
		}
		if out.Status != "" {
			return nil, fmt.Errorf("export failed (%s): %s", out.Status, msg)
		}
		return nil, fmt.Errorf("export failed: %s", msg)
	}

	return &out, nil
}

// buildExportBatches splits objectTypes into sequential POSTs of at most exportBatchSize ids each.
func buildExportBatches(types map[string][]string) []exportRequest {
	return buildParameterizedExportBatches(types, nil)
}

func buildParameterizedExportBatches(types map[string][]string, parameters []exportParameter) []exportRequest {
	var batches []exportRequest
	for _, ot := range objectTypes {
		ids, ok := types[ot.APIType]
		if !ok {
			continue
		}
		if len(ids) == 0 {
			batches = append(batches, exportRequest{
				ObjectTypes: map[string][]string{ot.APIType: {}},
				Parameters:  parametersForExportBatch(ot.APIType, nil, parameters),
			})
			continue
		}
		for start := 0; start < len(ids); start += exportBatchSize {
			end := start + exportBatchSize
			if end > len(ids) {
				end = len(ids)
			}
			chunk := append([]string(nil), ids[start:end]...)
			batches = append(batches, exportRequest{
				ObjectTypes: map[string][]string{ot.APIType: chunk},
				Parameters:  parametersForExportBatch(ot.APIType, chunk, parameters),
			})
		}
	}
	return batches
}

func parametersForExportBatch(apiType string, ids []string, parameters []exportParameter) []exportParameter {
	if apiType == "UI_PLUGIN" || apiType == "WIDGET" || apiType == widgetSpecAPIType {
		return nil
	}

	exportAll := len(ids) == 0
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}

	var matching []exportParameter
	for _, parameter := range parameters {
		if parameter.ObjectType != apiType {
			continue
		}
		if exportAll || parameter.ObjectID == "" || requested[parameter.ObjectID] {
			matching = append(matching, parameter)
		}
	}
	return matching
}

func exportSucceeded(status string) bool {
	if status == "" {
		return true
	}
	switch strings.ToUpper(status) {
	case exportStatusComplete, exportStatusPartiallyComplete:
		return true
	default:
		return false
	}
}

// writeResults writes each exported object to assets/<folder>/<id>.json.
func writeResults(output string, resp *exportResponse, out io.Writer, decide func(destPath string, content []byte) int) (int, map[string]bool, []ManifestAsset, error) {
	count := 0
	types := map[string]bool{}
	var assets []ManifestAsset
	for _, res := range resp.Results {
		folder, err := folderForAPIType(res.ObjectType)
		if err != nil {
			return count, types, assets, err
		}
		marketplaceType := marketplaceTypeForAPI(res.ObjectType)

		destDir := filepath.Join(output, assetsDirName, folder)
		if err := createDir(destDir); err != nil {
			return count, types, assets, err
		}

		for i, obj := range res.Objects {
			fileName := exportedFileName(obj, marketplaceType, i)
			manifestID := manifestIDFromData(obj.Data, fileName)

			destPath := filepath.Join(destDir, fileName+".json")
			data, err := marshalJSON(obj.Data)
			if err != nil {
				return count, types, assets, fmt.Errorf("marshaling %s %s: %w", marketplaceType, fileName, err)
			}

			rel := filepath.ToSlash(filepath.Join(assetsDirName, folder, fileName+".json"))
			asset := ManifestAsset{
				MarketplaceType: marketplaceType,
				ID:              manifestID,
				Name:            displayNameFromData(obj.Data, manifestID),
				Path:            rel,
				Files:           []string{rel},
			}

			switch decide(destPath, data) {
			case fileWrite:
				if err := createFile(destPath, data); err != nil {
					return count, types, assets, fmt.Errorf("writing %s %s: %w", marketplaceType, fileName, err)
				}
				_, _ = fmt.Fprintf(out, "Added %s %s -> %s\n", marketplaceType, manifestID, destPath)
				count++
				types[marketplaceType] = true
				assets = append(assets, asset)
			case fileUnchanged:
				types[marketplaceType] = true
				assets = append(assets, asset)
			}
		}
	}
	return count, types, assets, nil
}

// exportedFileName is the file stem an exported object is written under: its id, or its type and
// position when it has none.
func exportedFileName(obj exportObjectItem, marketplaceType string, i int) string {
	if name := idFromData(obj.Data); name != "" {
		return name
	}
	return fmt.Sprintf("%s-%d", strings.ToLower(marketplaceType), i)
}

// isSRN reports whether a value is a SailPoint resource name.
func isSRN(value string) bool {
	return strings.HasPrefix(value, "srn:")
}

// fileExists reports whether path points at an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// localPathError returns an error when value is written as a filesystem path but is not a
// local file or UI plugin workspace. A bare id or name returns nil so add can export it.
func localPathError(apiType, value string) error {
	if !looksLikeLocalPath(value) {
		return nil
	}

	info, err := os.Stat(value)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%s does not exist", value)
		}
		return fmt.Errorf("cannot read %s: %w", value, err)
	}
	if info.IsDir() && apiType == "UI_PLUGIN" {
		return fmt.Errorf("%s is not a UI plugin workspace because it has no %s", value, uiPluginConfigFileName)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", value)
	}
	return fmt.Errorf("%s cannot be added as a local file", value)
}

// looksLikeLocalPath reports a value written as a filesystem path.
// A Unix path starts with ".", "~", or "/", as in "./file", "../file", or "/tmp/file".
// A Windows path starts with ".", "\", or a drive letter, as in ".\file", "..\file", or "C:\file".
// A relative path that contains "/" or "\" counts too.
func looksLikeLocalPath(value string) bool {
	if value == "" {
		return false
	}
	if strings.HasPrefix(value, ".") || strings.HasPrefix(value, "~") || strings.HasPrefix(value, "/") || strings.HasPrefix(value, `\`) {
		return true
	}
	if strings.ContainsAny(value, `/\`) || windowsDrivePath(value) {
		return true
	}
	return false
}

// windowsDrivePath reports a Windows path that starts with a drive letter, such as "C:\file" or "C:file".
func windowsDrivePath(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	letter := value[0]
	return (letter >= 'A' && letter <= 'Z') || (letter >= 'a' && letter <= 'z')
}

// identifierFromSRN returns the last SRN segment (object id or name).
func identifierFromSRN(srn string) string {
	if idx := strings.LastIndex(srn, ":"); idx >= 0 && idx < len(srn)-1 {
		return srn[idx+1:]
	}
	return srn
}

// displayNameFromData returns the object's "name", or fallback if missing.
func displayNameFromData(data json.RawMessage, fallback string) string {
	var obj struct {
		Name             string `json:"name"`
		WidgetUniqueName string `json:"widgetUniqueName"`
	}
	_ = json.Unmarshal(data, &obj)
	if name := strings.TrimSpace(obj.Name); name != "" {
		return name
	}
	if name := strings.TrimSpace(obj.WidgetUniqueName); name != "" {
		return name
	}
	return fallback
}

// idFromData extracts a filesystem-safe artifact name from an object's id or widgetUniqueName.
// Returns "" when the object has neither (the caller supplies a fallback).
func idFromData(data json.RawMessage) string {
	id, widgetUniqueName := objectIdentityFields(data)
	if id != "" {
		return util.SanitizeFileName(id)
	}
	if widgetUniqueName != "" {
		return util.SanitizeFileName(widgetUniqueName)
	}
	return ""
}

// manifestIDFromData returns the object's logical id for manifest.lock.json. Widget specs use
// widgetUniqueName and keep dots in the manifest even when the on-disk file name is sanitized.
func manifestIDFromData(data json.RawMessage, fileFallback string) string {
	id, widgetUniqueName := objectIdentityFields(data)
	if id != "" {
		return id
	}
	if widgetUniqueName != "" {
		return widgetUniqueName
	}
	return fileFallback
}

func objectIdentityFields(data json.RawMessage) (id, widgetUniqueName string) {
	var meta struct {
		ID               string `json:"id"`
		WidgetUniqueName string `json:"widgetUniqueName"`
	}
	_ = json.Unmarshal(data, &meta)
	return strings.TrimSpace(meta.ID), strings.TrimSpace(meta.WidgetUniqueName)
}

// folderForAPIType returns the assets/ subfolder for an API type. Unknown types are refused.
func folderForAPIType(apiType string) (string, error) {
	lookup := marketplaceTypeForAPI(apiType)
	for _, ot := range objectTypes {
		if ot.APIType == lookup {
			return ot.Folder, nil
		}
	}
	return "", fmt.Errorf("SailPoint returned objects of type %q, which this CLI version does not know how to add. Update the CLI and try again.", apiType)
}

// objectFlagUsage describes what an object-type flag accepts. Unlike the flag names, this is
// shown per line, so each object type still documents its own accepted values.
var objectFlagUsage = fmt.Sprintf("SRN, id, or name; local file; or %q for all (repeatable)", allObjects)

// uiPluginFlagUsage is objectFlagUsage plus the workspace directory --ui-plugin also accepts.
var uiPluginFlagUsage = fmt.Sprintf("SRN, id, or name; local file or plugin workspace directory; or %q for all (repeatable)", allObjects)

// addUsageTemplate is cobra's default usage template with an "Object flags" section inserted
// ahead of the regular flag block. Object-type flags are hidden from that block so every type is
// listed exactly once, on a line naming each spelling it accepts.
var addUsageTemplate = `Usage:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if gt (len .Aliases) 0}}

Aliases:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

Examples:
{{.Example}}{{end}}

Object flags (each accepts every spelling listed on its line):
{{objectFlagUsages .}}{{if .HasAvailableLocalFlags}}
Flags:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

Global Flags:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}
`

func init() {
	cobra.AddTemplateFunc("objectFlagUsages", objectFlagUsages)
}

// usage is the flag's cobra usage string, which objectFlagUsages reads back out of the FlagSet
// when it renders the "Object flags" section.
func (ot objectType) usage() string {
	if ot.Usage == "" {
		return objectFlagUsage
	}
	return ot.Usage
}

// objectFlagAliases maps every accepted alternate spelling to the flag registered for that type.
func objectFlagAliases() map[string]string {
	aliases := make(map[string]string)
	for _, ot := range objectTypes {
		for _, alias := range ot.aliases() {
			aliases[alias] = ot.primaryFlag()
		}
	}
	return aliases
}

// objectFlagUsages renders one line per object type in pflag's own layout -- the flag names
// followed by the value type, then the usage text -- but with every accepted spelling on the
// line. pflag cannot group the spellings itself: the aliases are folded onto the registered flag
// by the normalizer rather than registered separately, so they never reach its usage renderer.
//
// The value type and usage text are read back out of the FlagSet so this section cannot drift
// from the flags that were actually registered.
func objectFlagUsages(cmd *cobra.Command) string {
	type row struct{ left, usage string }
	rows := make([]row, 0, len(objectTypes))
	width := 0

	for _, ot := range objectTypes {
		flag := cmd.Flags().Lookup(ot.primaryFlag())
		if flag == nil {
			continue // guarded by TestObjectFlagUsagesCoversEveryRegisteredFlag
		}
		spellings := make([]string, len(ot.Flags))
		for i, name := range ot.Flags {
			spellings[i] = "--" + name
		}
		left := strings.Join(spellings, ", ") + " " + flag.Value.Type()
		if len(left) > width {
			width = len(left)
		}
		rows = append(rows, row{left: left, usage: flag.Usage})
	}

	var b strings.Builder
	for _, r := range rows {
		_, _ = fmt.Fprintf(&b, "      %-*s   %s\n", width, r.left, r.usage)
	}
	return b.String()
}

// flagList renders the primary object-type flags for error messages, e.g. "--workflow, --form".
func flagList() string {
	names := make([]string, len(objectTypes))
	for i, ot := range objectTypes {
		names[i] = "--" + ot.primaryFlag()
	}
	return strings.Join(names, ", ")
}
