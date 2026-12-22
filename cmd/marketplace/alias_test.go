// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestRunCreateAliasSendsInstallCount verifies an install budget is sent in the catalogue request.
func TestRunCreateAliasSendsInstallCount(t *testing.T) {
	// given
	installCount := 5
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusCreated, `{"id":"alias-1","packageId":"pkg-1","constraints":[{"type":"INSTALL_COUNT","original":5,"remaining":5}]}`), nil
	}}
	var out bytes.Buffer

	// when
	err := runCreateAlias(context.Background(), c, "pkg-1",
		[]aliasConstraintInput{{Type: constraintTypeInstallCount, InstallCount: &installCount}}, false, &out)

	// then
	if err != nil {
		t.Fatalf("runCreateAlias returned error: %v", err)
	}
	var request createAliasRequest
	if err := json.Unmarshal(c.postBody, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if len(request.Constraints) != 1 || request.Constraints[0].InstallCount == nil || *request.Constraints[0].InstallCount != installCount {
		t.Fatalf("unexpected constraints: %#v", request.Constraints)
	}
	if !strings.Contains(out.String(), "Created alias alias-1") {
		t.Fatalf("output does not include created alias: %q", out.String())
	}
}

// TestRunListAliasesPrintsConstraintState verifies list output includes the alias id and remaining budget.
func TestRunListAliasesPrintsConstraintState(t *testing.T) {
	// given
	c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `[{"id":"alias-1","packageId":"pkg-1","created":"2026-09-18T16:59:48Z","constraints":[{"type":"INSTALL_COUNT","original":5,"remaining":3}]}]`), nil
	}}
	var out bytes.Buffer

	// when
	err := runListAliases(context.Background(), c, "pkg-1", false, &out)

	// then
	if err != nil {
		t.Fatalf("runListAliases returned error: %v", err)
	}
	if !strings.Contains(out.String(), "alias-1") || !strings.Contains(out.String(), "3 of 5 installs left") {
		t.Fatalf("output does not include alias constraint state: %q", out.String())
	}
}

// TestRunDeleteAliasUsesPackageAndAliasIDs verifies delete addresses the alias under its package.
func TestRunDeleteAliasUsesPackageAndAliasIDs(t *testing.T) {
	// given
	c := &fakeClient{deleteFn: func(context.Context, string, map[string]string, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusNoContent, ""), nil
	}}
	var out bytes.Buffer

	// when
	err := runDeleteAlias(context.Background(), c, "pkg 1", "alias/1", &out)

	// then
	if err != nil {
		t.Fatalf("runDeleteAlias returned error: %v", err)
	}
	if c.lastURL != "/marketplace/v1/packages/pkg%201/aliases/alias%2F1" {
		t.Fatalf("delete URL = %q", c.lastURL)
	}
	if out.String() != "Deleted alias alias/1\n" {
		t.Fatalf("delete output = %q", out.String())
	}
}

func TestRunCreateAliasSendsConstraintType(t *testing.T) {
	installCount := 5
	c := &fakeClient{postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
		return jsonResponse(http.StatusCreated, `{"id":"alias-1","packageId":"pkg-1","constraints":[{"constraintType":"INSTALL_COUNT","original":5,"remaining":5}]}`), nil
	}}
	var out bytes.Buffer
	err := runCreateAlias(context.Background(), c, "pkg-1",
		[]aliasConstraintInput{{Type: constraintTypeInstallCount, InstallCount: &installCount}}, true, &out)
	if err != nil {
		t.Fatalf("runCreateAlias: %v", err)
	}
	var request map[string]any
	if err := json.Unmarshal(c.postBody, &request); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	constraints, _ := request["constraints"].([]any)
	if len(constraints) != 1 {
		t.Fatalf("constraints = %#v", request["constraints"])
	}
	constraint, _ := constraints[0].(map[string]any)
	if constraint["constraintType"] != constraintTypeInstallCount {
		t.Fatalf("constraint = %#v", constraint)
	}
	if _, ok := constraint["type"]; ok {
		t.Fatalf("constraint still has type: %#v", constraint)
	}
	var printed map[string]any
	if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
		t.Fatalf("decode json output: %v\n%s", err, out.String())
	}
	printedConstraints, _ := printed["constraints"].([]any)
	printedConstraint, _ := printedConstraints[0].(map[string]any)
	if printedConstraint["constraintType"] != constraintTypeInstallCount {
		t.Fatalf("json output = %s", out.String())
	}
	if _, ok := printedConstraint["type"]; ok {
		t.Fatalf("json output still has type: %s", out.String())
	}
}

func TestAliasConstraintReadsTypeOrConstraintType(t *testing.T) {
	for _, body := range []string{
		`[{"id":"alias-1","packageId":"pkg-1","created":"2026-09-18T16:59:48Z","constraints":[{"type":"INSTALL_COUNT","original":5,"remaining":3}]}]`,
		`[{"id":"alias-1","packageId":"pkg-1","created":"2026-09-18T16:59:48Z","constraints":[{"constraintType":"INSTALL_COUNT","original":5,"remaining":3}]}]`,
	} {
		c := &fakeClient{getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, body), nil
		}}
		var out bytes.Buffer
		if err := runListAliases(context.Background(), c, "pkg-1", false, &out); err != nil {
			t.Fatalf("runListAliases: %v", err)
		}
		if !strings.Contains(out.String(), "3 of 5 installs left") {
			t.Fatalf("output = %q for %s", out.String(), body)
		}
	}
}
