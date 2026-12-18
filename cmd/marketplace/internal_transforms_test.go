// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const twoInternalTransforms = `[{"id":"int-lower","name":"ToLower"},{"id":"int-upper","name":"ToUpper"}]`

func TestSkippedInternalTransformsExportAllReportsEveryAbsentBuiltIn(t *testing.T) {
	internal := []internalTransform{{ID: "int-lower", Name: "ToLower"}, {ID: "int-upper", Name: "ToUpper"}}
	exported := map[string]bool{"custom-1": true}

	skipped := skippedInternalTransforms(internal, nil, true, exported)

	if len(skipped) != 2 {
		t.Fatalf("expected both built-ins reported, got %+v", skipped)
	}
	if skipped[0].Name != "ToLower" || skipped[1].Name != "ToUpper" {
		t.Errorf("expected names sorted, got %+v", skipped)
	}
}

func TestSkippedInternalTransformsIgnoresBuiltInThatWasExported(t *testing.T) {
	internal := []internalTransform{{ID: "int-lower", Name: "ToLower"}}

	// If the export ever starts shipping built-ins, the notice has to go quiet
	// rather than claim a skip that did not happen.
	if skipped := skippedInternalTransforms(internal, nil, true, map[string]bool{"int-lower": true}); len(skipped) != 0 {
		t.Errorf("expected an exported built-in to be unreported, got %+v", skipped)
	}
}

func TestSkippedInternalTransformsMatchesNamedRefByIDOrName(t *testing.T) {
	internal := []internalTransform{{ID: "int-lower", Name: "ToLower"}, {ID: "int-upper", Name: "ToUpper"}}

	cases := map[string]string{
		"by id":              "int-lower",
		"by name":            "ToLower",
		"by name mixed case": "tolower",
	}
	for name, ref := range cases {
		t.Run(name, func(t *testing.T) {
			skipped := skippedInternalTransforms(internal, []string{ref}, false, nil)
			if len(skipped) != 1 || skipped[0].Name != "ToLower" {
				t.Fatalf("expected only ToLower for ref %q, got %+v", ref, skipped)
			}
		})
	}
}

func TestSkippedInternalTransformsIgnoresBuiltInsNobodyAskedFor(t *testing.T) {
	internal := []internalTransform{{ID: "int-lower", Name: "ToLower"}, {ID: "int-upper", Name: "ToUpper"}}

	skipped := skippedInternalTransforms(internal, []string{"custom-1"}, false, nil)

	if len(skipped) != 0 {
		t.Errorf("expected nothing reported for an unrelated ref, got %+v", skipped)
	}
}

func TestTransformsNeedExplaining(t *testing.T) {
	cases := []struct {
		name        string
		refs        []string
		exportedAll bool
		exported    map[string]bool
		want        bool
	}{
		{name: "export-all always checks", exportedAll: true, want: true},
		{name: "named refs fully returned", refs: []string{"a"}, exported: map[string]bool{"a": true}, want: false},
		{name: "named ref missing", refs: []string{"a", "b"}, exported: map[string]bool{"a": true}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := transformsNeedExplaining(tc.refs, tc.exportedAll, tc.exported); got != tc.want {
				t.Errorf("transformsNeedExplaining = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInternalTransformNotice(t *testing.T) {
	if got := internalTransformNotice(nil); got != "" {
		t.Errorf("expected no notice for no skips, got %q", got)
	}

	single := internalTransformNotice([]internalTransform{{Name: "ToLower"}})
	if !strings.Contains(single, "ToLower is a built-in SailPoint transform") {
		t.Errorf("expected the built-in named, got %q", single)
	}

	many := internalTransformNotice([]internalTransform{{Name: "ToLower"}, {Name: "ToUpper"}})
	if !strings.Contains(many, "2 built-in SailPoint transforms were not added (ToLower, ToUpper)") {
		t.Errorf("expected a counted list, got %q", many)
	}
}

func TestExportedTransformIDsSkipsOtherTypes(t *testing.T) {
	resp := &exportResponse{Results: []exportResult{
		{ObjectType: "TRANSFORM", Objects: []exportObjectItem{{Data: []byte(`{"id":"t1"}`)}}},
		{ObjectType: "WORKFLOW", Objects: []exportObjectItem{{Data: []byte(`{"id":"w1"}`)}}},
	}}

	seen := map[string]bool{}
	exportedTransformIDs(resp, seen)

	if !seen["t1"] {
		t.Error("expected the transform id collected")
	}
	if seen["w1"] {
		t.Error("expected the workflow id ignored")
	}
}

// The bug this whole file exists for: "*" exported the custom transforms and
// silently dropped the built-ins.
func TestRunAddExportAllExplainsSkippedBuiltInTransforms(t *testing.T) {
	output := initializedPackage(t)
	exportResp := `{"status":"COMPLETE","results":[{"type":"TRANSFORM","objects":[{"data":{"id":"custom-1","name":"ConcatODSTitle"}}]}]}`
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, exportResp), nil
		},
		getFn: func(_ context.Context, url string, _ map[string]string) (*http.Response, error) {
			if !strings.Contains(url, "internal+eq+true") {
				t.Errorf("expected the built-ins filtered server-side, got %q", url)
			}
			return jsonResponse(http.StatusOK, twoInternalTransforms), nil
		},
	}

	var out bytes.Buffer
	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "transform"), value: "*"}}, &out, nil, true)
	if err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if count != 1 {
		t.Errorf("expected the custom transform added, got count %d", count)
	}
	if !strings.Contains(out.String(), "2 built-in SailPoint transforms were not added (ToLower, ToUpper)") {
		t.Errorf("expected the skip explained, got %q", out.String())
	}
}

// The originally reported repro: a built-in requested by id came back as
// "not found", which read as though the transform did not exist.
func TestRunAddNamedBuiltInTransformIsExplained(t *testing.T) {
	output := initializedPackage(t)
	exportResp := `{"status":"COMPLETE","warning":"WARNING: The following ids or names were requested but not found [int-lower]","results":[]}`
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, exportResp), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, twoInternalTransforms), nil
		},
	}

	var out bytes.Buffer
	if _, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "transform"), value: "int-lower"}}, &out, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}

	printed := out.String()
	if !strings.Contains(printed, "ToLower is a built-in SailPoint transform") {
		t.Errorf("expected the built-in explained, got %q", printed)
	}
	// The export's own warning still prints: this adds the reason rather than
	// replacing what the server said.
	if !strings.Contains(printed, "requested but not found") {
		t.Errorf("expected the export warning preserved, got %q", printed)
	}
}

func TestRunAddSatisfiedTransformRequestSkipsTheLookup(t *testing.T) {
	output := initializedPackage(t)
	exportResp := `{"status":"COMPLETE","results":[{"type":"TRANSFORM","objects":[{"data":{"id":"custom-1","name":"ConcatODSTitle"}}]}]}`
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, exportResp), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			t.Error("expected no built-ins lookup when every named transform came back")
			return jsonResponse(http.StatusOK, `[]`), nil
		},
	}

	var out bytes.Buffer
	if _, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "transform"), value: "custom-1"}}, &out, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
	if strings.Contains(out.String(), "built-in") {
		t.Errorf("expected no notice, got %q", out.String())
	}
}

func TestRunAddSurvivesBuiltInLookupFailure(t *testing.T) {
	output := initializedPackage(t)
	exportResp := `{"status":"COMPLETE","results":[{"type":"TRANSFORM","objects":[{"data":{"id":"custom-1"}}]}]}`
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, exportResp), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			return nil, errors.New("transforms unreachable")
		},
	}

	var out bytes.Buffer
	count, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "transform"), value: "*"}}, &out, nil, true)
	if err != nil {
		t.Fatalf("a failed explanation must not fail the add: %v", err)
	}
	if count != 1 {
		t.Errorf("expected the exported transform still written, got count %d", count)
	}
}

func TestRunAddWorkflowsNeverTriggerTheTransformLookup(t *testing.T) {
	output := initializedPackage(t)
	exportResp := `{"status":"COMPLETE","results":[{"type":"WORKFLOW","objects":[{"data":{"id":"w1"}}]}]}`
	c := &fakeClient{
		postFn: func(context.Context, string, string, io.Reader, map[string]string) (*http.Response, error) {
			return jsonResponse(http.StatusOK, exportResp), nil
		},
		getFn: func(context.Context, string, map[string]string) (*http.Response, error) {
			t.Error("workflows have no internal flag; nothing should look one up")
			return jsonResponse(http.StatusOK, `[]`), nil
		},
	}

	if _, err := runAdd(context.Background(), c, output, []selection{{ot: otByFlag(t, "workflow"), value: "*"}}, io.Discard, nil, true); err != nil {
		t.Fatalf("runAdd: %v", err)
	}
}
