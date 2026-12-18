// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSaveParameterDefinitionOutputFormat saves the API values in any case and rejects a format the input type cannot store.
func TestSaveParameterDefinitionOutputFormat(t *testing.T) {
	tests := []struct {
		name         string
		inputType    string
		outputFormat string
		want         string
		wantError    string
	}{
		{name: "lowercase and padded", inputType: "SOURCE", outputFormat: " id ", want: "ID"},
		{name: "omitted", inputType: "SOURCE", outputFormat: "", want: ""},
		{name: "secret stores value", inputType: "SECRET", outputFormat: "value", want: "VALUE"},
		{name: "unknown format", inputType: "SOURCE", outputFormat: "OBJECT", wantError: "VALUE/ID/NAME/REFERENCE"},
		{name: "picker cannot store a manually entered value", inputType: "SOURCE", outputFormat: "VALUE", wantError: "Use ID/NAME/REFERENCE"},
		{name: "secret cannot store an id", inputType: "SECRET", outputFormat: "ID", wantError: "Use VALUE"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// given
			dir := initializedPackage(t)

			// when
			err := saveParameterDefinition(dir, sourceParameter(test.inputType, test.outputFormat))

			// then
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("error = %v, want one containing %q", err, test.wantError)
				}
				if _, statErr := os.Stat(parameterDefinitionsPath(dir)); !os.IsNotExist(statErr) {
					t.Fatalf("a rejected parameter was saved, stat error = %v", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("save parameter: %v", err)
			}
			if got := storedParameter(t, dir).OutputFormat; got != test.want {
				t.Fatalf("outputFormat = %q, want %q", got, test.want)
			}
		})
	}
}

// TestLoadParameterDefinitionsNormalizesOutputFormat reads a lowercase format out of a manually edited file as the uppercase
// value the export API takes.
func TestLoadParameterDefinitionsNormalizesOutputFormat(t *testing.T) {
	// given
	dir := initializedPackage(t)
	if err := createDir(filepath.Dir(parameterDefinitionsPath(dir))); err != nil {
		t.Fatalf("create parameter directory: %v", err)
	}
	handEdited := `{"parameters":[{"id":"workflow.source","objectType":"WORKFLOW",
		"path":"$.attributes.sourceId","label":"Source","inputType":"SOURCE","outputFormat":"id"}]}`
	if err := os.WriteFile(parameterDefinitionsPath(dir), []byte(handEdited), 0o600); err != nil {
		t.Fatalf("write parameter definitions: %v", err)
	}

	// when
	definitions, err := loadParameterDefinitions(dir)

	// then
	if err != nil {
		t.Fatalf("load parameter definitions: %v", err)
	}
	if got := definitions.Parameters[0].OutputFormat; got != "ID" {
		t.Fatalf("outputFormat = %q, want ID", got)
	}
}

// TestRunAddPreservesOutputFormat keeps a saved ID format in the export request and in the install question written back.
func TestRunAddPreservesOutputFormat(t *testing.T) {
	// given
	dir := initializedPackage(t)
	parameter := sourceParameter("SOURCE", "ID")
	parameter.ObjectID = "wf-1"
	if err := saveParameterDefinition(dir, parameter); err != nil {
		t.Fatalf("save parameter: %v", err)
	}
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{
			"status":"COMPLETE",
			"results":[{"type":"WORKFLOW","objects":[{"data":{"id":"wf-1","name":"Onboarding"}}]}],
			"parameterQuestions":[{
				"id":"workflow.source","label":"Source","inputType":"SOURCE","outputFormat":"ID","required":true,
				"appliesTo":[{"type":"WORKFLOW","name":"Onboarding"}]
			}]
		}`), nil
	}}

	// when
	if _, err := runAdd(context.Background(), c, dir, []selection{{ot: otByFlag(t, "workflow"), value: "wf-1"}}, io.Discard, nil, true); err != nil {
		t.Fatalf("add marketplace object: %v", err)
	}

	// then
	var request exportRequest
	if err := json.Unmarshal(c.postBody, &request); err != nil {
		t.Fatalf("decode export request: %v", err)
	}
	if got := request.Parameters[0].OutputFormat; got != "ID" {
		t.Fatalf("request outputFormat = %q, want ID", got)
	}

	questions, err := loadPackageQuestions(dir)
	if err != nil {
		t.Fatalf("load questions: %v", err)
	}
	if got := questions.Questions[0].OutputFormat; got != "ID" {
		t.Fatalf("question outputFormat = %q, want ID", got)
	}
	raw, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatalf("read questions.json: %v", err)
	}
	if !strings.Contains(string(raw), `"outputFormat": "ID"`) {
		t.Fatalf("outputFormat was not passed through:\n%s", raw)
	}
}

// TestWriteParameterListDisplaysOutputFormat tells an explicit format apart from an omitted one in the table.
func TestWriteParameterListDisplaysOutputFormat(t *testing.T) {
	// given
	explicit := sourceParameter("SOURCE", "ID")
	omitted := sourceParameter("IDENTITY", "")
	omitted.ID = "workflow.owner"
	var out bytes.Buffer

	// when
	writeParameterList(&out, []exportParameter{explicit, omitted})

	// then, an omitted format reads as default rather than as a blank cell
	for _, expected := range []string{"OUTPUT FORMAT", "workflow.source", "ID", "workflow.owner", "default"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("table does not contain %q:\n%s", expected, out.String())
		}
	}
}

// sourceParameter is one Source parameter on a path ending in sourceId, where the format cannot be worked out from the suffix.
func sourceParameter(inputType, outputFormat string) exportParameter {
	return exportParameter{
		ID:           "workflow.source",
		ObjectType:   "WORKFLOW",
		Path:         "$.attributes.sourceId",
		Label:        "Source",
		InputType:    inputType,
		OutputFormat: outputFormat,
		Required:     true,
	}
}

// storedParameter reads the one parameter from the file on disk, without the normalizing loadParameterDefinitions applies on read.
func storedParameter(t *testing.T, dir string) exportParameter {
	t.Helper()
	data, err := os.ReadFile(parameterDefinitionsPath(dir))
	if err != nil {
		t.Fatalf("read parameter definitions: %v", err)
	}
	var definitions parameterDefinitions
	if err := json.Unmarshal(data, &definitions); err != nil {
		t.Fatalf("decode parameter definitions: %v", err)
	}
	if len(definitions.Parameters) != 1 {
		t.Fatalf("parameters = %#v, want one", definitions.Parameters)
	}
	return definitions.Parameters[0]
}
