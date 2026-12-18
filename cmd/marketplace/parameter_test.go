// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveParameterDefinitionCreatesAndReplacesByID(t *testing.T) {
	dir := initializedPackage(t)
	first := exportParameter{
		ID: "workflow.http.url", ObjectType: "WORKFLOW", ObjectID: "wf-1",
		Path: "$.definition.url", Label: "URL", InputType: "STRING", Required: true,
	}
	if err := saveParameterDefinition(dir, first); err != nil {
		t.Fatalf("save first parameter: %v", err)
	}

	replacement := first
	replacement.Label = "Events URL"
	replacement.Secret = true
	if err := saveParameterDefinition(dir, replacement); err != nil {
		t.Fatalf("replace parameter: %v", err)
	}

	definitions, err := loadParameterDefinitions(dir)
	if err != nil {
		t.Fatalf("load parameters: %v", err)
	}
	if len(definitions.Parameters) != 1 {
		t.Fatalf("parameters = %#v, want one", definitions.Parameters)
	}
	if definitions.Parameters[0].Label != "Events URL" || !definitions.Parameters[0].Secret {
		t.Fatalf("parameter was not replaced: %#v", definitions.Parameters[0])
	}
	if _, err := os.Stat(filepath.Join(dir, marketplaceConfigDir, marketplaceParametersJSON)); err != nil {
		t.Fatalf("expected local parameter file: %v", err)
	}
}

func TestRemoveParameterDefinition(t *testing.T) {
	dir := initializedPackage(t)
	parameter := exportParameter{
		ID: "workflow.http.url", ObjectType: "WORKFLOW", ObjectID: "wf-1",
		Path: "$.definition.url", Label: "URL", InputType: "STRING",
	}
	if err := saveParameterDefinition(dir, parameter); err != nil {
		t.Fatalf("save parameter: %v", err)
	}
	if err := removeParameterDefinition(dir, parameter.ID); err != nil {
		t.Fatalf("remove parameter: %v", err)
	}
	definitions, err := loadParameterDefinitions(dir)
	if err != nil {
		t.Fatalf("load parameters: %v", err)
	}
	if len(definitions.Parameters) != 0 {
		t.Fatalf("parameters = %#v, want none", definitions.Parameters)
	}
}

func TestSaveParameterDefinitionAllowsEmptyObjectID(t *testing.T) {
	dir := initializedPackage(t)
	parameter := exportParameter{
		ID: "workflow.http.url", ObjectType: "WORKFLOW",
		Path: "$.definition.url", Label: "URL", InputType: "STRING",
	}
	if err := saveParameterDefinition(dir, parameter); err != nil {
		t.Fatalf("save type-wide parameter: %v", err)
	}
	definitions, err := loadParameterDefinitions(dir)
	if err != nil {
		t.Fatalf("load parameters: %v", err)
	}
	if len(definitions.Parameters) != 1 || definitions.Parameters[0].ObjectID != "" {
		t.Fatalf("parameters = %#v, want type-wide declaration", definitions.Parameters)
	}
}

func TestWriteParameterListIncludesHeadersAndTypeWideMarker(t *testing.T) {
	var out bytes.Buffer
	writeParameterList(&out, []exportParameter{
		{
			ID: "workflow.http.url", ObjectType: "WORKFLOW",
			Path: "$.definition.url", Label: "URL", InputType: "STRING", Required: true,
		},
		{
			ID: "workflow.owner", ObjectType: "WORKFLOW", ObjectID: "wf-1",
			Path: "$.owner", Label: "Owner", InputType: "IDENTITY", Secret: true,
		},
	})
	got := out.String()
	for _, want := range []string{
		"ID", "OBJECT TYPE", "OBJECT ID", "INPUT TYPE",
		"workflow.http.url", "WORKFLOW", "*", "STRING",
		"workflow.owner", "wf-1", "IDENTITY",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("table missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"REQUIRED", "SECRET", "PATH", "LABEL", "$.definition.url", "$.owner", "URL", "Owner"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("table unexpectedly contains %q:\n%s", unwanted, got)
		}
	}
}

func TestRunParameterListJSONWritesStoredFields(t *testing.T) {
	dir := initializedPackage(t)
	parameter := exportParameter{
		ID: "workflow.http.url", ObjectType: "WORKFLOW",
		Path: "$.definition.url", Label: "URL", InputType: "STRING", Required: true,
	}
	if err := saveParameterDefinition(dir, parameter); err != nil {
		t.Fatalf("save parameter: %v", err)
	}
	var out bytes.Buffer
	if err := runParameterList(dir, true, &out); err != nil {
		t.Fatalf("runParameterList: %v", err)
	}
	got := out.String()
	for _, want := range []string{`"id": "workflow.http.url"`, `"objectType": "WORKFLOW"`, `"path": "$.definition.url"`} {
		if !strings.Contains(got, want) {
			t.Errorf("JSON missing %q:\n%s", want, got)
		}
	}
}
