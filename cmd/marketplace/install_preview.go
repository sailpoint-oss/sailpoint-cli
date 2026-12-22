// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/sailpoint-oss/sailpoint-cli/internal/client"
)

const (
	// installationDetailPath is appended to an installation resource to request its detailed report.
	installationDetailPath = "/preview"
)

// errInstallationDetailUnavailable means the response has neither preview object data nor package findings.
var errInstallationDetailUnavailable = errors.New("no installation detail or findings are available")

// installationDetailResponse contains all detail available for an installation.
type installationDetailResponse struct {
	InstallationID string                     `json:"installationId"`
	Status         string                     `json:"status"`
	PackageID      string                     `json:"packageId"`
	Version        string                     `json:"version"`
	Preview        *installationPreviewDetail `json:"preview,omitempty"`
	Findings       []installationFinding      `json:"findings,omitempty"`
	// Created and Modified remain strings so their values can be sanitized before output.
	Created  string `json:"created,omitempty"`
	Modified string `json:"modified,omitempty"`
}

// installationFinding describes one package check and the asset associated with it.
type installationFinding struct {
	Module   string `json:"module"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Path     string `json:"path,omitempty"`
}

// sanitizedCopy returns a finding with safe printable fields without changing the source value.
func (f installationFinding) sanitizedCopy() installationFinding {
	return installationFinding{
		Module:   safeErrorText(f.Module),
		Severity: safeErrorText(f.Severity),
		Code:     safeErrorText(f.Code),
		Message:  safeErrorText(f.Message),
		Path:     safeErrorText(f.Path),
	}
}

// MarshalJSON removes control characters and URL tokens from finding text.
func (f installationFinding) MarshalJSON() ([]byte, error) {
	type safeFinding struct {
		Module   string `json:"module"`
		Severity string `json:"severity"`
		Code     string `json:"code"`
		Message  string `json:"message"`
		Path     string `json:"path,omitempty"`
	}
	safe := f.sanitizedCopy()
	return json.Marshal(safeFinding(safe))
}

// MarshalJSON removes controls and URL tokens from installation detail identity fields.
func (r installationDetailResponse) MarshalJSON() ([]byte, error) {
	type safeResponse struct {
		InstallationID string                     `json:"installationId"`
		Status         string                     `json:"status"`
		PackageID      string                     `json:"packageId"`
		Version        string                     `json:"version"`
		Preview        *installationPreviewDetail `json:"preview,omitempty"`
		Findings       []installationFinding      `json:"findings,omitempty"`
		Created        string                     `json:"created,omitempty"`
		Modified       string                     `json:"modified,omitempty"`
	}
	return json.Marshal(safeResponse{
		InstallationID: safeErrorText(r.InstallationID),
		Status:         safeErrorText(r.Status),
		PackageID:      safeErrorText(r.PackageID),
		Version:        safeErrorText(r.Version),
		Preview:        r.Preview,
		Findings:       r.Findings,
		Created:        safeErrorText(r.Created),
		Modified:       safeErrorText(r.Modified),
	})
}

// installationPreviewDetail is the preview document returned by GET .../preview.
type installationPreviewDetail struct {
	Modules []installationPreviewModule `json:"modules"`
}

// installationPreviewModule combines findings and packaged content for one install module.
type installationPreviewModule struct {
	Module   string                      `json:"module"`
	Findings []installationModuleFinding `json:"findings"`
	Objects  []installationPreviewObject `json:"objects"`
}

// installationModuleFinding is one preview error or warning from a module.
type installationModuleFinding struct {
	Code     string                    `json:"code"`
	Severity string                    `json:"severity"`
	Message  string                    `json:"message"`
	Target   installationFindingTarget `json:"target"`
}

// installationFindingTarget identifies the package asset, type, or module a finding refers to.
type installationFindingTarget struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

// installationPreviewObject identifies package content considered during preview.
type installationPreviewObject struct {
	Type   string                    `json:"objectType"`
	Action string                    `json:"action"`
	Target installationFindingTarget `json:"target"`
}

// UnmarshalJSON reads objectType and falls back to type. A non-blank objectType wins.
func (o *installationPreviewObject) UnmarshalJSON(data []byte) error {
	var wire struct {
		ObjectType string                    `json:"objectType"`
		Type       string                    `json:"type"`
		Action     string                    `json:"action"`
		Target     installationFindingTarget `json:"target"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	o.Type = firstNonEmpty(wire.ObjectType, wire.Type)
	o.Action = wire.Action
	o.Target = wire.Target
	return nil
}

// MarshalJSON sanitizes module preview data before writing JSON.
func (d installationPreviewDetail) MarshalJSON() ([]byte, error) {
	type safeTarget struct {
		Kind string `json:"kind"`
		Ref  string `json:"ref"`
	}
	type safeModuleFinding struct {
		Code     string     `json:"code"`
		Severity string     `json:"severity"`
		Message  string     `json:"message"`
		Target   safeTarget `json:"target"`
	}
	type safePreviewObject struct {
		Type   string     `json:"objectType"`
		Action string     `json:"action"`
		Target safeTarget `json:"target"`
	}
	type safePreviewModule struct {
		Module   string              `json:"module"`
		Findings []safeModuleFinding `json:"findings"`
		Objects  []safePreviewObject `json:"objects"`
	}
	type safePreviewDetail struct {
		Modules []safePreviewModule `json:"modules"`
	}
	modules := make([]safePreviewModule, len(d.Modules))
	for i, module := range d.Modules {
		safeModule := safePreviewModule{
			Module:   safeErrorText(module.Module),
			Findings: make([]safeModuleFinding, len(module.Findings)),
			Objects:  make([]safePreviewObject, len(module.Objects)),
		}
		for j, finding := range module.Findings {
			safeModule.Findings[j] = safeModuleFinding{
				Code:     safeErrorText(finding.Code),
				Severity: safeErrorText(finding.Severity),
				Message:  safeErrorText(finding.Message),
				Target: safeTarget{
					Kind: safeErrorText(finding.Target.Kind),
					Ref:  safeErrorText(finding.Target.Ref),
				},
			}
		}
		for j, object := range module.Objects {
			safeModule.Objects[j] = safePreviewObject{
				Type:   safeErrorText(object.Type),
				Action: safeErrorText(object.Action),
				Target: safeTarget{
					Kind: safeErrorText(object.Target.Kind),
					Ref:  safeErrorText(object.Target.Ref),
				},
			}
		}
		modules[i] = safeModule
	}
	return json.Marshal(safePreviewDetail{Modules: modules})
}

// installationDetailBreakdown contains findings and accepted objects for one object type.
type installationDetailBreakdown struct {
	Infos           []installationDetailMessage  `json:"infos"`
	Warnings        []installationDetailMessage  `json:"warnings"`
	Errors          []installationDetailMessage  `json:"errors"`
	AcceptedObjects []installationAcceptedObject `json:"importedObjects"`
}

// installationDetailMessage describes one object finding.
type installationDetailMessage struct {
	Key    string         `json:"key"`
	Text   string         `json:"text"`
	Detail map[string]any `json:"detail"`
}

// MarshalJSON omits detail fields that may contain credentials or signed URLs.
func (m installationDetailMessage) MarshalJSON() ([]byte, error) {
	type safeMessage struct {
		Key    string         `json:"key"`
		Text   string         `json:"text"`
		Detail map[string]any `json:"detail,omitempty"`
	}
	return json.Marshal(safeMessage{Key: safeErrorText(m.Key), Text: safeErrorText(m.Text), Detail: safeInstallationDetail(m.Detail)})
}

// installationAcceptedObject identifies one object accepted by the package validation.
type installationAcceptedObject struct {
	Type string `json:"objectType"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// UnmarshalJSON reads objectType and falls back to type. A non-blank objectType wins.
func (r *installationAcceptedObject) UnmarshalJSON(data []byte) error {
	var wire struct {
		ObjectType string `json:"objectType"`
		Type       string `json:"type"`
		ID         string `json:"id"`
		Name       string `json:"name"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	r.Type = firstNonEmpty(wire.ObjectType, wire.Type)
	r.ID = wire.ID
	r.Name = wire.Name
	return nil
}

// MarshalJSON removes controls and URL tokens from accepted object references.
func (r installationAcceptedObject) MarshalJSON() ([]byte, error) {
	type safeObjectRef struct {
		Type string `json:"objectType"`
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	return json.Marshal(safeObjectRef{Type: safeErrorText(r.Type), ID: safeErrorText(r.ID), Name: safeErrorText(r.Name)})
}

// getInstallationDetail downloads all available detail for an installation.
func getInstallationDetail(ctx context.Context, c client.Client, installationID, retryCommand string) (installationDetailResponse, error) {
	headers := map[string]string{
		"Accept":                   "application/json",
		"X-SailPoint-Experimental": "true",
	}
	endpoint := installationsEndpoint + "/" + url.PathEscape(installationID) + installationDetailPath
	resp, err := c.Get(ctx, endpoint, headers)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return installationDetailResponse{}, unreachableErrorf("retrieve installation detail", retryCommand, err)
	}
	defer resp.Body.Close()

	body, err := readMarketplaceResponse(ctx, resp.Body, opInstallationDetail, "retrieve installation detail", retryCommand)
	if err != nil {
		return installationDetailResponse{}, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return installationDetailResponse{}, errInstallationDetailUnavailable
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return installationDetailResponse{}, apiErrorf(opInstallationDetail, resp, body)
	}

	var report installationDetailResponse
	if err := json.Unmarshal(body, &report); err != nil {
		return installationDetailResponse{}, fmt.Errorf("parsing installation detail response: %w", err)
	}
	if !installationDetailHasContent(report) {
		return installationDetailResponse{}, errInstallationDetailUnavailable
	}
	if strings.TrimSpace(report.InstallationID) == "" {
		report.InstallationID = installationID
	} else if report.InstallationID != installationID {
		return installationDetailResponse{}, fmt.Errorf(
			"installation detail response returned id %q instead of %q",
			safeErrorText(report.InstallationID),
			safeErrorText(installationID),
		)
	}
	return report, nil
}

// installationDetailHasContent reports whether the detail response includes findings or preview content.
func installationDetailHasContent(report installationDetailResponse) bool {
	if len(report.Findings) > 0 {
		return true
	}
	if report.Preview == nil {
		return false
	}
	for i := range report.Preview.Modules {
		module := report.Preview.Modules[i]
		if len(module.Findings) > 0 || len(module.Objects) > 0 {
			return true
		}
	}
	return false
}

// formatInstallationDetail renders every finding in a stable order for command output.
func formatInstallationDetail(report installationDetailResponse) string {
	var b strings.Builder
	b.WriteString("Installation findings\n")

	writeBreakdowns(&b, "Package checks", installationFindingBreakdowns(report.Findings))
	if report.Preview != nil {
		for _, module := range sortedPreviewModules(report.Preview.Modules) {
			writeModuleDetail(&b, module)
		}
	}

	if !installationDetailHasContent(report) {
		b.WriteString("  No findings were returned.\n")
	}

	return strings.TrimSuffix(b.String(), "\n")
}

// sortedPreviewModules returns modules in a stable order for display.
func sortedPreviewModules(modules []installationPreviewModule) []installationPreviewModule {
	if len(modules) == 0 {
		return nil
	}
	sorted := append([]installationPreviewModule(nil), modules...)
	sort.Slice(sorted, func(i, j int) bool {
		return safeErrorText(sorted[i].Module) < safeErrorText(sorted[j].Module)
	})
	return sorted
}

// writeModuleDetail prints one module's findings and packaged objects.
func writeModuleDetail(b *strings.Builder, module installationPreviewModule) {
	moduleName := safeErrorText(module.Module)
	findings := moduleFindingBreakdown(module.Findings)
	if len(findings.Errors)+len(findings.Warnings)+len(findings.Infos) > 0 {
		label := "Package checks"
		if moduleName != "" {
			label += " (" + moduleName + ")"
		}
		fmt.Fprintf(b, "  %s\n", label)
		writeDetailMessages(b, "Error", findings.Errors)
		writeDetailMessages(b, "Warning", findings.Warnings)
		writeDetailMessages(b, "Info", findings.Infos)
	}
	if len(module.Objects) > 0 {
		label := "Package objects"
		if moduleName != "" {
			label += " (" + moduleName + ")"
		}
		fmt.Fprintf(b, "  %s\n", label)
		writePreviewObjects(b, module.Objects)
	}
}

// moduleFindingBreakdown groups one module's findings by severity.
func moduleFindingBreakdown(findings []installationModuleFinding) installationDetailBreakdown {
	var breakdown installationDetailBreakdown
	for _, finding := range findings {
		message := installationDetailMessage{
			Key:    safeErrorText(finding.Code),
			Text:   safeErrorText(finding.Message),
			Detail: findingTargetDetail(finding.Target),
		}
		switch strings.ToUpper(strings.TrimSpace(finding.Severity)) {
		case "ERROR":
			breakdown.Errors = append(breakdown.Errors, message)
		case "WARNING", "WARN":
			breakdown.Warnings = append(breakdown.Warnings, message)
		default:
			breakdown.Infos = append(breakdown.Infos, message)
		}
	}
	return breakdown
}

// findingTargetDetail maps a preview target to safe detail fields for display.
func findingTargetDetail(target installationFindingTarget) map[string]any {
	ref := strings.TrimSpace(target.Ref)
	if ref == "" {
		return nil
	}
	if containsSensitiveToken(ref) {
		return nil
	}
	ref = safeErrorText(ref)
	switch strings.ToUpper(strings.TrimSpace(target.Kind)) {
	case "ASSET":
		return map[string]any{"path": ref}
	case "TYPE":
		return map[string]any{"type": ref}
	default:
		return map[string]any{"ref": ref}
	}
}

// installationFindingBreakdowns groups package findings under the source name returned by the API.
func installationFindingBreakdowns(findings []installationFinding) map[string]installationDetailBreakdown {
	if len(findings) == 0 {
		return nil
	}
	breakdowns := make(map[string]installationDetailBreakdown, len(findings))
	for _, finding := range findings {
		finding = finding.sanitizedCopy()
		source := finding.Module
		if source == "" {
			source = "package"
		}
		message := installationDetailMessage{Key: finding.Code, Text: finding.Message}
		if path := strings.TrimSpace(finding.Path); path != "" {
			message.Detail = map[string]any{"path": path}
		}
		breakdown := breakdowns[source]
		switch strings.ToUpper(strings.TrimSpace(finding.Severity)) {
		case "ERROR":
			breakdown.Errors = append(breakdown.Errors, message)
		case "WARNING", "WARN":
			breakdown.Warnings = append(breakdown.Warnings, message)
		default:
			breakdown.Infos = append(breakdown.Infos, message)
		}
		breakdowns[source] = breakdown
	}
	return breakdowns
}

// writeBreakdowns writes each named group in a stable order with a user facing source label.
func writeBreakdowns(b *strings.Builder, group string, breakdowns map[string]installationDetailBreakdown) {
	names := make([]string, 0, len(breakdowns))
	for name := range breakdowns {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		result := breakdowns[name]
		safeName := safeErrorText(name)
		if safeName == "" || strings.EqualFold(safeName, "package") {
			fmt.Fprintf(b, "  %s\n", group)
		} else {
			fmt.Fprintf(b, "  %s (%s)\n", group, safeName)
		}
		writeDetailMessages(b, "Error", result.Errors)
		writeDetailMessages(b, "Warning", result.Warnings)
		writeDetailMessages(b, "Info", result.Infos)
		writeAcceptedObjects(b, result.AcceptedObjects)
	}
}

// writeDetailMessages writes one severity of installation findings.
func writeDetailMessages(b *strings.Builder, severity string, messages []installationDetailMessage) {
	for _, message := range messages {
		key := safeErrorText(message.Key)
		text := safeErrorText(message.Text)
		identity := detailMessageIdentity(message.Detail)
		switch {
		case key != "" && text != "":
			fmt.Fprintf(b, "    %s [%s] %s%s\n", severity, key, text, identity)
		case key != "":
			fmt.Fprintf(b, "    %s [%s]%s\n", severity, key, identity)
		case text != "":
			fmt.Fprintf(b, "    %s %s%s\n", severity, text, identity)
		default:
			fmt.Fprintf(b, "    %s%s\n", severity, identity)
		}
	}
}

// writePreviewObjects writes packaged objects the preview would create or update.
func writePreviewObjects(b *strings.Builder, objects []installationPreviewObject) {
	for _, object := range objects {
		objectType := safeErrorText(object.Type)
		action := strings.ToUpper(strings.TrimSpace(safeErrorText(object.Action)))
		ref := targetRefLabel(object.Target)
		switch {
		case objectType != "" && action != "":
			fmt.Fprintf(b, "    %s %s%s\n", action, objectType, ref)
		case objectType != "":
			fmt.Fprintf(b, "    %s%s\n", objectType, ref)
		default:
			fmt.Fprintf(b, "    Object%s\n", ref)
		}
	}
}

// targetRefLabel formats a preview target for human output.
func targetRefLabel(target installationFindingTarget) string {
	ref := safeErrorText(target.Ref)
	if ref == "" {
		return ""
	}
	kind := strings.ToLower(safeErrorText(target.Kind))
	if kind != "" {
		return fmt.Sprintf(" (%s=%s)", kind, ref)
	}
	return " (" + ref + ")"
}

// writeAcceptedObjects writes object references accepted by the package validation.
func writeAcceptedObjects(b *strings.Builder, objects []installationAcceptedObject) {
	for _, object := range objects {
		objectType := safeErrorText(object.Type)
		objectID := safeErrorText(object.ID)
		identity := firstNonEmpty(safeErrorText(object.Name), objectID, "unknown")
		switch {
		case objectType != "" && objectID != "":
			fmt.Fprintf(b, "    Accepted %s %s (id %s)\n", objectType, identity, objectID)
		case objectType != "":
			fmt.Fprintf(b, "    Accepted %s %s\n", objectType, identity)
		default:
			fmt.Fprintf(b, "    Accepted %s\n", identity)
		}
	}
}

// detailMessageIdentity formats identifiers that help locate a package asset.
func detailMessageIdentity(detail map[string]any) string {
	safeDetail := safeInstallationDetail(detail)
	keys := make([]string, 0, len(safeDetail))
	for key := range safeDetail {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := safeDetail[key]
		text := safeErrorText(fmt.Sprint(value))
		if text != "" && text != "<nil>" {
			parts = append(parts, key+"="+text)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// safeInstallationDetail keeps identifiers that locate an object without exposing credentials.
func safeInstallationDetail(detail map[string]any) map[string]any {
	allowed := []string{"alias", "file", "fileName", "id", "name", "objectId", "objectName", "path", "previousInstallationId", "ref", "type"}
	safe := make(map[string]any, len(allowed))
	for _, key := range allowed {
		if value, ok := detail[key]; ok {
			if scalar, safeValue := safeInstallationDetailScalar(value); safeValue {
				safe[key] = scalar
			}
		}
	}
	return safe
}

// safeInstallationDetailScalar accepts simple identifiers and rejects nested or URL values.
func safeInstallationDetailScalar(value any) (any, bool) {
	switch typed := value.(type) {
	case string:
		if containsSensitiveToken(typed) {
			return nil, false
		}
		return safeErrorText(typed), true
	case bool, float64:
		return typed, true
	default:
		return nil, false
	}
}
