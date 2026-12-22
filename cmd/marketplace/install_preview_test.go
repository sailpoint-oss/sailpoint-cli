// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestGetInstallationDetailReadsFullPreview verifies that each preview entry is decoded.
func TestGetInstallationDetailReadsFullPreview(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if !strings.HasSuffix(url, installationsEndpoint+"/inst-1"+installationDetailPath) {
			t.Fatalf("unexpected GET url %q", url)
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"status":"PREVIEW_FAILED",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"preview":{"modules":[{
				"module":"domain-objects",
				"findings":[
					{"code":"CHECKED","severity":"INFO","message":"Rule checked","target":{"kind":"TYPE","ref":"RULE"}},
					{"code":"DEPRECATED","severity":"WARNING","message":"Rule uses an older field","target":{"kind":"TYPE","ref":"RULE"}},
					{"code":"NAME_CONFLICT","severity":"ERROR","message":"Rule already exists","target":{"kind":"TYPE","ref":"RULE"}}
				],
				"objects":[{"type":"RULE","action":"CREATE","target":{"kind":"ASSET","ref":"assets/rules/accepted-rule"}}]
			}]}
		}`), nil
	}}

	report, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if err != nil {
		t.Fatalf("getInstallationDetail returned %v", err)
	}
	if len(report.Preview.Modules) != 1 {
		t.Fatalf("expected one preview module, got %+v", report.Preview.Modules)
	}
	module := report.Preview.Modules[0]
	if module.Module != "domain-objects" {
		t.Fatalf("unexpected module name %q", module.Module)
	}
	if len(module.Findings) != 3 || len(module.Objects) != 1 {
		t.Fatalf("expected every preview entry, got findings=%+v objects=%+v", module.Findings, module.Objects)
	}
}

// TestFormatInstallationDetailPrintsFindings verifies stable type ordering and full finding detail.
func TestFormatInstallationDetailPrintsFindings(t *testing.T) {
	report := installationDetailResponse{
		Findings: []installationFinding{{
			Module:   "https://signed.example/module?token=hidden",
			Severity: "ERROR",
			Code:     "SIGNED_URL",
			Message:  "see https://signed.example/finding?token=hidden",
			Path:     "https://signed.example/path?token=hidden",
		}},
		Preview: &installationPreviewDetail{Modules: []installationPreviewModule{
			{
				Module: "domain-objects",
				Findings: []installationModuleFinding{
					{Code: "WARN", Severity: "WARNING", Message: "Check this transform", Target: installationFindingTarget{Kind: "TYPE", Ref: "TRANSFORM"}},
					{Code: "NAME_CONFLICT", Severity: "ERROR", Message: "Rule already exists", Target: installationFindingTarget{Kind: "TYPE", Ref: "RULE"}},
				},
				Objects: []installationPreviewObject{
					{Type: "RULE", Action: "CREATE", Target: installationFindingTarget{Kind: "ASSET", Ref: "assets/rules/accepted-rule"}},
					{Type: "RULE", Action: "UPDATE", Target: installationFindingTarget{Kind: "ASSET", Ref: "assets/rules/existing-rule"}},
				},
			},
		}},
	}

	got := formatInstallationDetail(report)
	if strings.Count(got, "Installation findings") != 1 {
		t.Errorf("findings heading was not printed once in %q", got)
	}
	for _, want := range []string{
		"Package checks",
		"Package objects",
		"domain-objects",
		"NAME_CONFLICT",
		"accepted-rule",
		"WARN",
		"CREATE",
		"UPDATE",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
	for _, omitted := range []string{"do-not-print", "signed.example"} {
		if strings.Contains(got, omitted) {
			t.Errorf("did not expect unsafe detail %q in %q", omitted, got)
		}
	}
}

// TestPollInstallationIncludesDetail verifies that PREVIEW_FAILED returns preview findings.
func TestPollInstallationIncludesDetail(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusOK, `{
				"installationId":"inst-1",
				"status":"PREVIEW_FAILED",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"preview":{"modules":[{"module":"domain-objects","findings":[
					{"code":"NAME_CONFLICT","severity":"ERROR","message":"Rule already exists","target":{"kind":"TYPE","ref":"RULE"}}
				],"objects":[]}]}
			}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"PREVIEW_FAILED",
			"errorCode":"PREVIEW_ERRORS",
			"errorMessage":"installation preview reported errors"
		}`), nil
	}}

	interval := defaultPollInterval
	timeout := defaultPollTimeout
	_, err := pollInstallation(context.Background(), c, "inst-1", nil, io.Discard, interval, timeout, noInstallWait)
	if err == nil {
		t.Fatal("expected preview failure")
	}
	for _, want := range []string{"NAME_CONFLICT", "Rule already exists", "inst-1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
}

// TestPollInstallationKeepsFailureWhenDetailIsUnavailable verifies that missing detail adds no retrieval error.
func TestPollInstallationKeepsFailureWhenDetailIsUnavailable(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusNotFound, `{"messages":["installation findings are unavailable"],"trackingId":"trk-report"}`), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"status":"PREVIEW_FAILED",
			"errorCode":"PREVIEW_ERRORS",
			"errorMessage":"installation preview reported errors"
		}`), nil
	}}

	interval := defaultPollInterval
	timeout := defaultPollTimeout
	_, err := pollInstallation(context.Background(), c, "inst-1", nil, io.Discard, interval, timeout, noInstallWait)
	if err == nil {
		t.Fatal("expected preview failure")
	}
	for _, want := range []string{statusPreviewFailed, errPreviewErrors, "inst-1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
	if strings.Contains(err.Error(), "trk-report") {
		t.Errorf("detail tracking id was printed in %q", err)
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("unavailable detail was requested again in %q", err)
	}
}

// TestPollInstallationIncludesPackageFindings verifies findings without accepted object detail.
func TestPollInstallationIncludesPackageFindings(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
		if strings.HasSuffix(url, installationDetailPath) {
			return jsonResponse(http.StatusOK, fmt.Sprintf(`{
				"installationId":"inst-1",
				"status":"PREVIEW_FAILED",
				"packageId":"pkg-1",
				"version":"1.0.0",
				"preview":{"modules":[{"module":"ui-plugin","findings":[{
					"code":"%s",
					"severity":"ERROR",
					"message":"alias \"demo-plugin-one\" is already used by a plugin this package did not install",
					"target":{"kind":"ASSET","ref":"assets/ui-plugins/demo-plugin-one"}
				}],"objects":[]}]}
			}`, findingCodeUIPluginAliasUnmanaged)), nil
		}
		return jsonResponse(http.StatusOK, `{
			"installationId":"inst-1",
			"packageId":"pkg-1",
			"version":"1.0.0",
			"status":"PREVIEW_FAILED",
			"errorCode":"PREVIEW_ERRORS",
			"errorMessage":"installation preview reported errors"
		}`), nil
	}}

	interval := defaultPollInterval
	timeout := defaultPollTimeout
	_, err := pollInstallation(context.Background(), c, "inst-1", nil, io.Discard, interval, timeout, noInstallWait)
	if err == nil {
		t.Fatal("expected preview failure")
	}
	for _, want := range []string{
		findingCodeUIPluginAliasUnmanaged,
		"demo-plugin-one",
		"ui-plugin",
		"assets/ui-plugins/demo-plugin-one",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected %q in %q", want, err)
		}
	}
	if strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("findings output repeated the detail command in %q", err)
	}
}

// TestGetInstallationDetailReportsUnavailableForEmptyResponse verifies that an empty response is treated as missing detail.
func TestGetInstallationDetailReportsUnavailableForEmptyResponse(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"installationId":"inst-1","status":"PREVIEW_FAILED"}`), nil
	}}

	_, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if !errors.Is(err, errInstallationDetailUnavailable) {
		t.Fatalf("expected nothing available, got %v", err)
	}
}

// TestGetInstallationDetailReportsNotFoundAsUnavailable verifies that a missing response uses the expected sentinel.
func TestGetInstallationDetailReportsNotFoundAsUnavailable(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNotFound, `{"messages":["no installation findings are available"]}`), nil
	}}

	_, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if !errors.Is(err, errInstallationDetailUnavailable) {
		t.Fatalf("expected nothing available, got %v", err)
	}
}

// TestGetInstallationDetailReadsFindingsWithoutObjectPreview verifies findings without accepted objects.
func TestGetInstallationDetailReadsFindingsWithoutObjectPreview(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, fmt.Sprintf(`{
			"installationId":"inst-1",
			"status":"PREVIEW_FAILED",
			"preview":{"modules":[{"module":"ui-plugin","findings":[{
				"code":"%s",
				"severity":"ERROR",
				"message":"alias is taken",
				"target":{"kind":"ASSET","ref":"assets/ui-plugins/one"}
			}],"objects":[]}]}
		}`, findingCodeUIPluginAliasUnmanaged)), nil
	}}

	report, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if err != nil {
		t.Fatalf("getInstallationDetail returned %v", err)
	}
	if len(report.Preview.Modules) != 1 || len(report.Preview.Modules[0].Findings) != 1 {
		t.Fatalf("expected module findings, got %+v", report.Preview)
	}
	if report.Preview.Modules[0].Findings[0].Code != findingCodeUIPluginAliasUnmanaged {
		t.Fatalf("expected the package finding, got %+v", report.Preview.Modules[0].Findings)
	}
}

// TestFormatInstallationDetailPrintsPackageFindings verifies that findings print under the
// source that produced them, with the package path that locates the asset.
func TestFormatInstallationDetailPrintsPackageFindings(t *testing.T) {
	report := installationDetailResponse{
		Findings: []installationFinding{
			{Module: "ui-plugin", Severity: "ERROR", Code: findingCodeUIPluginAliasUnmanaged, Message: "alias is taken", Path: "assets/ui-plugins/one"},
			{Module: "ui-plugin", Severity: "WARNING", Code: "UI_PLUGIN_ASSET_LARGE", Message: "bundle is large"},
			{Severity: "INFO", Code: "PACKAGE_READ", Message: "package read"},
		},
	}

	breakdowns := installationFindingBreakdowns(report.Findings)
	plugin := breakdowns["ui-plugin"]
	if len(plugin.Errors) != 1 || plugin.Errors[0].Key != findingCodeUIPluginAliasUnmanaged {
		t.Fatalf("plugin error finding missing from %+v", plugin)
	}
	if plugin.Errors[0].Detail["path"] != "assets/ui-plugins/one" {
		t.Errorf("plugin finding path missing from %+v", plugin.Errors[0].Detail)
	}
	if len(plugin.Warnings) != 1 || plugin.Warnings[0].Key != "UI_PLUGIN_ASSET_LARGE" {
		t.Errorf("plugin warning finding missing from %+v", plugin)
	}
	pkg := breakdowns["package"]
	if len(pkg.Infos) != 1 || pkg.Infos[0].Key != "PACKAGE_READ" {
		t.Errorf("package info finding missing from %+v", pkg)
	}

	got := formatInstallationDetail(report)
	for _, want := range []string{
		"ui-plugin",
		findingCodeUIPluginAliasUnmanaged,
		"alias is taken",
		"UI_PLUGIN_ASSET_LARGE",
		"bundle is large",
		"package",
		"PACKAGE_READ",
		"package read",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected %q in %q", want, got)
		}
	}
	// A finding with no source name sorts before the UI plugin finding.
	packageIndex := strings.Index(got, "PACKAGE_READ")
	pluginIndex := strings.Index(got, findingCodeUIPluginAliasUnmanaged)
	if packageIndex < 0 || pluginIndex < 0 || packageIndex > pluginIndex {
		t.Errorf("expected finding sources in sorted order, got %q", got)
	}
}

// TestGetInstallationDetailRejectsDifferentInstallation verifies that reports cannot be attributed to the wrong installation.
func TestGetInstallationDetailRejectsDifferentInstallation(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"installationId":"inst-2","preview":{"modules":[{"module":"ui-plugin","findings":[{"code":"X","severity":"ERROR","message":"blocked","target":{"kind":"MODULE","ref":"ui-plugin"}}],"objects":[]}]}}`), nil
	}}

	_, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if err == nil || !strings.Contains(err.Error(), "inst-2") {
		t.Fatalf("expected installation mismatch, got %v", err)
	}
}

// TestGetInstallationDetailBindsMissingInstallationID verifies detail without an id is attributed to the requested installation.
func TestGetInstallationDetailBindsMissingInstallationID(t *testing.T) {
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"preview":{"modules":[{"module":"ui-plugin","findings":[{"code":"X","severity":"INFO","message":"ready","target":{"kind":"MODULE","ref":"ui-plugin"}}],"objects":[]}]}}`), nil
	}}

	report, err := getInstallationDetail(context.Background(), c, "inst-1", detailStatusCommand("inst-1"))
	if err != nil {
		t.Fatalf("getInstallationDetail returned %v", err)
	}
	if report.InstallationID != "inst-1" {
		t.Fatalf("detail installation id = %q, want inst-1", report.InstallationID)
	}
}

// TestGetInstallationDetailEscapesInstallationID verifies that an id cannot change the request path.
func TestGetInstallationDetailEscapesInstallationID(t *testing.T) {
	c := &fakeClient{getFn: func(_ context.Context, endpoint string, _ map[string]string) (*http.Response, error) {
		if strings.Contains(endpoint, "/inst/other/") || strings.Contains(endpoint, "?other") {
			t.Fatalf("installation id changed the request path %q", endpoint)
		}
		if !strings.Contains(endpoint, "inst%2Fother%3Fother") {
			t.Fatalf("installation id was not escaped in %q", endpoint)
		}
		return jsonResponse(http.StatusOK, `{"installationId":"inst/other?other","preview":{"modules":[{"module":"ui-plugin","findings":[{"code":"X","severity":"INFO","message":"ready","target":{"kind":"MODULE","ref":"ui-plugin"}}],"objects":[]}]}}`), nil
	}}

	_, err := getInstallationDetail(context.Background(), c, "inst/other?other", detailStatusCommand("inst/other?other"))
	if err != nil {
		t.Fatalf("getInstallationDetail returned %v", err)
	}
}

// TestFormatInstallationDetailRemovesControls verifies that API text cannot add commands or status lines.
func TestFormatInstallationDetailRemovesControls(t *testing.T) {
	report := installationDetailResponse{Preview: &installationPreviewDetail{Modules: []installationPreviewModule{{
		Module: "domain-objects\x1b[31m",
		Findings: []installationModuleFinding{{
			Code: "BAD\nStatus", Severity: "ERROR", Message: "line one\r\nline two\x1b[2J",
			Target: installationFindingTarget{Kind: "TYPE", Ref: "RULE"},
		}},
	}}}}

	got := formatInstallationDetail(report)
	for _, control := range []string{"\nStatus", "\x1b", "\r"} {
		if strings.Contains(got, control) {
			t.Errorf("did not expect control sequence %q in %q", control, got)
		}
	}
}

// TestSafeInstallationDetailRejectsNestedAndURLValues verifies that allowed keys cannot include opaque data.
func TestSafeInstallationDetailRejectsNestedAndURLValues(t *testing.T) {
	detail := map[string]any{
		"id":   map[string]any{"token": "hidden"},
		"name": "https://signed.example?token=hidden",
		"path": "assets/rules/rule-1.json",
	}

	safe := safeInstallationDetail(detail)
	if len(safe) != 1 || safe["path"] != "assets/rules/rule-1.json" {
		t.Fatalf("unexpected safe detail %+v", safe)
	}
}

// TestGetInstallationDetailUsesFinishedContext verifies client errors use the request context cause.
func TestGetInstallationDetailUsesFinishedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return nil, errors.New("client returned another error")
	}}

	_, err := getInstallationDetail(ctx, c, "inst-1", detailStatusCommand("inst-1"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation cause, got %v", err)
	}
	if !strings.Contains(err.Error(), detailStatusCommand("inst-1")) {
		t.Errorf("retry command missing from %q", err)
	}
}

// TestInstallationDetailWithStatusFindingsDoesNotMutateInputs verifies merged findings use copied data.
func TestInstallationDetailWithStatusFindingsDoesNotMutateInputs(t *testing.T) {
	status := installationStatus{Findings: []installationFinding{{Code: "STATUS_FINDING"}}}
	report := installationDetailResponse{Preview: &installationPreviewDetail{Modules: []installationPreviewModule{}}}

	merged := installationDetailWithStatusFindings(status, &report)
	if merged == &report || len(merged.Findings) != 1 || merged.Findings[0].Code != "STATUS_FINDING" {
		t.Fatalf("unexpected merged detail %+v", merged)
	}
	if report.Findings != nil {
		t.Fatalf("input detail was mutated %+v", report)
	}
	merged.Findings[0].Code = "CHANGED"
	if status.Findings[0].Code != "STATUS_FINDING" {
		t.Fatalf("input status finding was mutated %+v", status.Findings)
	}
}

// TestInstallationDetailWithStatusFindingsMergesAndDeduplicates verifies findings from both endpoints remain available.
func TestInstallationDetailWithStatusFindingsMergesAndDeduplicates(t *testing.T) {
	duplicate := installationFinding{Code: "DUPLICATE", Message: "same finding"}
	status := installationStatus{Findings: []installationFinding{duplicate, {Code: "STATUS_ONLY"}}}
	report := installationDetailResponse{Findings: []installationFinding{duplicate, {Code: "DETAIL_ONLY"}}}

	merged := installationDetailWithStatusFindings(status, &report)
	if len(merged.Findings) != 3 {
		t.Fatalf("merged findings = %+v, want three distinct entries", merged.Findings)
	}
	codes := map[string]bool{}
	for _, finding := range merged.Findings {
		codes[finding.Code] = true
	}
	for _, code := range []string{"DUPLICATE", "STATUS_ONLY", "DETAIL_ONLY"} {
		if !codes[code] {
			t.Errorf("finding code %s missing from %+v", code, merged.Findings)
		}
	}
	var missingReport *installationDetailResponse
	statusOnly := installationDetailWithStatusFindings(installationStatus{Findings: []installationFinding{duplicate, duplicate}}, missingReport)
	if statusOnly == nil || len(statusOnly.Findings) != 1 {
		t.Errorf("status fallback findings were not deduplicated %+v", statusOnly)
	}
}

// TestInstallationDetailWithStatusFindingsSkipsFlattenedPreviewFindings verifies object findings print once while package findings remain.
func TestInstallationDetailWithStatusFindingsSkipsFlattenedPreviewFindings(t *testing.T) {
	flattened := installationFinding{Module: "domain-objects", Severity: "ERROR", Code: "NAME_CONFLICT", Message: "Rule already exists", Path: "assets/rules/one.json"}
	packageFinding := installationFinding{Module: "package", Severity: "ERROR", Code: "NAME_CONFLICT", Message: "Rule already exists"}
	status := installationStatus{Findings: []installationFinding{flattened, packageFinding}}
	report := installationDetailResponse{
		Preview: &installationPreviewDetail{Modules: []installationPreviewModule{{
			Module: "domain-objects",
			Findings: []installationModuleFinding{{
				Code: "NAME_CONFLICT", Severity: "ERROR", Message: "Rule already exists",
				Target: installationFindingTarget{Kind: "ASSET", Ref: "assets/rules/one.json"},
			}},
		}}},
	}

	merged := installationDetailWithStatusFindings(status, &report)
	if len(merged.Findings) != 1 || merged.Findings[0] != packageFinding {
		t.Fatalf("merged findings did not preserve only the package finding %+v", merged.Findings)
	}
	formatted := formatInstallationDetail(*merged)
	if strings.Count(formatted, "NAME_CONFLICT") != 2 {
		t.Errorf("expected one package finding and one preview finding in %q", formatted)
	}
}

// TestInstallationFindingSanitizationDoesNotMutateSource verifies JSON and text rendering use copies of finding values.
func TestPreviewObjectReadsObjectTypeAndEncodesIt(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "objectType", body: `{"objectType":"RULE","action":"CREATE","target":{"kind":"ASSET","ref":"assets/rules/accepted-rule"}}`, want: "RULE"},
		{name: "type", body: `{"type":"RULE","action":"CREATE","target":{"kind":"ASSET","ref":"assets/rules/accepted-rule"}}`, want: "RULE"},
		{name: "objectType wins", body: `{"objectType":"RULE","type":"TRANSFORM","action":"CREATE","target":{"kind":"ASSET","ref":"x"}}`, want: "RULE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var object installationPreviewObject
			if err := json.Unmarshal([]byte(test.body), &object); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if object.Type != test.want || object.Action != "CREATE" {
				t.Fatalf("object = %+v", object)
			}
			encoded, err := json.Marshal(installationPreviewDetail{Modules: []installationPreviewModule{{
				Objects: []installationPreviewObject{object},
			}}})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !strings.Contains(string(encoded), `"objectType":"`+test.want+`"`) {
				t.Fatalf("encoded = %s", encoded)
			}
			if strings.Contains(string(encoded), `"type"`) {
				t.Fatalf("encoded still has type: %s", encoded)
			}
		})
	}
}

func TestAcceptedObjectReadsObjectTypeAndEncodesIt(t *testing.T) {
	var object installationAcceptedObject
	if err := json.Unmarshal([]byte(`{"type":"WORKFLOW","id":"wf-1","name":"Joiner"}`), &object); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if object.Type != "WORKFLOW" || object.ID != "wf-1" || object.Name != "Joiner" {
		t.Fatalf("object = %+v", object)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"objectType":"WORKFLOW"`) || strings.Contains(string(encoded), `"type"`) {
		t.Fatalf("encoded = %s", encoded)
	}
}

func TestInstallationFindingSanitizationDoesNotMutateSource(t *testing.T) {
	finding := installationFinding{
		Module:   "ui-plugin\x1b[31m",
		Severity: "ERROR",
		Code:     "ALIAS\x1b[2J",
		Message:  "see https://signed.example?token=hidden",
		Path:     "assets/plugin\none",
	}
	original := finding

	if _, err := json.Marshal(finding); err != nil {
		t.Fatalf("marshal finding returned %v", err)
	}
	_ = installationFindingBreakdowns([]installationFinding{finding})
	if finding != original {
		t.Fatalf("finding source changed from %+v to %+v", original, finding)
	}
}
