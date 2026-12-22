// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergePackageQuestionsReplacesAffectedTargets(t *testing.T) {
	dir := initializedPackage(t)
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{
		{
			ID: "shared", Label: "Old label", InputType: "STRING",
			AppliesTo: []questionTarget{
				{Type: "WORKFLOW", Name: "Onboarding"},
				{Type: "WORKFLOW", Name: "Offboarding"},
			},
		},
		{
			ID: "stale", Label: "Stale", InputType: "STRING",
			AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
		},
	}}); err != nil {
		t.Fatalf("seed questions: %v", err)
	}

	incoming := []parameterQuestion{{
		ID: "shared", Label: "New label", InputType: "STRING",
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
	}}
	assets := []ManifestAsset{{MarketplaceType: "WORKFLOW", Name: "Onboarding"}}
	if err := mergePackageQuestions(dir, incoming, assets); err != nil {
		t.Fatalf("merge questions: %v", err)
	}

	got, err := loadPackageQuestions(dir)
	if err != nil {
		t.Fatalf("load questions: %v", err)
	}
	if len(got.Questions) != 1 {
		t.Fatalf("questions = %#v", got.Questions)
	}
	if got.Questions[0].Label != "New label" {
		t.Errorf("label = %q, want New label", got.Questions[0].Label)
	}
	wantTargets := []questionTarget{
		{Type: "WORKFLOW", Name: "Offboarding"},
		{Type: "WORKFLOW", Name: "Onboarding"},
	}
	if !reflect.DeepEqual(got.Questions[0].AppliesTo, wantTargets) {
		t.Errorf("appliesTo = %#v, want %#v", got.Questions[0].AppliesTo, wantTargets)
	}
}

func TestMergePackageQuestionsKeepsFormQuestionsForPackagedForms(t *testing.T) {
	dir := initializedPackage(t)
	incoming := []parameterQuestion{{
		ID: "sailpoint.FORM.owner", Label: "Form owner", InputType: "IDENTITY", Required: true,
		AppliesTo: []questionTarget{{Type: "FORM", Name: "Joiner"}},
	}}
	assets := []ManifestAsset{{MarketplaceType: "FORM_DEFINITION", Name: "Joiner"}}
	if err := mergePackageQuestions(dir, incoming, assets); err != nil {
		t.Fatalf("merge questions: %v", err)
	}

	got, err := loadPackageQuestions(dir)
	if err != nil {
		t.Fatalf("load questions: %v", err)
	}
	if len(got.Questions) != 1 || got.Questions[0].ID != "sailpoint.FORM.owner" {
		t.Fatalf("questions = %#v", got.Questions)
	}
	want := []questionTarget{{Type: "FORM", Name: "Joiner"}}
	if !reflect.DeepEqual(got.Questions[0].AppliesTo, want) {
		t.Fatalf("appliesTo = %#v, want %#v", got.Questions[0].AppliesTo, want)
	}

	raw, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatalf("read questions: %v", err)
	}
	if !strings.Contains(string(raw), `"type": "FORM"`) || strings.Contains(string(raw), "FORM_DEFINITION") {
		t.Fatalf("questions.json changed the form spelling:\n%s", raw)
	}
}

func TestPruneQuestionsForAssetsRemovesFormQuestion(t *testing.T) {
	dir := initializedPackage(t)
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{{
		ID: "sailpoint.FORM.owner", Label: "Form owner", InputType: "IDENTITY",
		AppliesTo: []questionTarget{{Type: "FORM", Name: "Joiner"}},
	}}}); err != nil {
		t.Fatalf("seed questions: %v", err)
	}

	if err := pruneQuestionsForAssets(dir, []ManifestAsset{{
		MarketplaceType: "FORM_DEFINITION",
		Name:            "Joiner",
	}}); err != nil {
		t.Fatalf("prune questions: %v", err)
	}
	if _, err := os.Stat(questionsPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("expected questions file removed, stat err=%v", err)
	}
}

func TestSavePackageQuestionsWritesScanShape(t *testing.T) {
	dir := initializedPackage(t)
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{{
		ID: "owner", Label: "Owner", InputType: "IDENTITY", OutputFormat: "REFERENCE", Required: true,
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
	}}}); err != nil {
		t.Fatalf("save questions: %v", err)
	}

	raw, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatalf("read questions: %v", err)
	}
	for _, want := range []string{`"type": "WORKFLOW"`, `"name": "Onboarding"`, `"outputFormat": "REFERENCE"`, `"required": true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("questions.json missing %s:\n%s", want, raw)
		}
	}
	for _, refuse := range []string{"objectType", "objectName"} {
		if strings.Contains(string(raw), refuse) {
			t.Errorf("questions.json still uses %s:\n%s", refuse, raw)
		}
	}
}

func TestSavePackageQuestionsOmitsEmptyOutputFormat(t *testing.T) {
	dir := initializedPackage(t)
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{{
		ID: "url", Label: "URL", InputType: "STRING", Required: true,
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
	}}}); err != nil {
		t.Fatalf("save questions: %v", err)
	}
	raw, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatalf("read questions: %v", err)
	}
	if strings.Contains(string(raw), "outputFormat") {
		t.Fatalf("empty outputFormat was invented:\n%s", raw)
	}
}

func TestLoadPackageQuestionsAcceptsLegacyAppliesToKeys(t *testing.T) {
	dir := initializedPackage(t)
	if err := os.MkdirAll(filepath.Dir(questionsPath(dir)), 0o755); err != nil {
		t.Fatalf("mkdir install: %v", err)
	}
	legacy := `{"questions":[{"id":"url","label":"URL","inputType":"STRING","required":true,"secret":false,
		"appliesTo":[{"objectType":"WORKFLOW","objectName":"Onboarding"}]}]}`
	if err := os.WriteFile(questionsPath(dir), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy questions: %v", err)
	}

	got, err := loadPackageQuestions(dir)
	if err != nil {
		t.Fatalf("load questions: %v", err)
	}
	want := questionTarget{Type: "WORKFLOW", Name: "Onboarding"}
	if len(got.Questions) != 1 || !reflect.DeepEqual(got.Questions[0].AppliesTo, []questionTarget{want}) {
		t.Fatalf("questions = %#v", got.Questions)
	}

	if err := savePackageQuestions(dir, got); err != nil {
		t.Fatalf("rewrite questions: %v", err)
	}
	raw, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatalf("read rewritten questions: %v", err)
	}
	if strings.Contains(string(raw), "objectType") {
		t.Fatalf("rewrite kept objectType:\n%s", raw)
	}
}

func TestPruneQuestionsForAssetsRemovesEmptyFile(t *testing.T) {
	dir := initializedPackage(t)
	if err := savePackageQuestions(dir, packageQuestions{Questions: []parameterQuestion{{
		ID: "owner", Label: "Owner", InputType: "IDENTITY",
		AppliesTo: []questionTarget{{Type: "WORKFLOW", Name: "Onboarding"}},
	}}}); err != nil {
		t.Fatalf("seed questions: %v", err)
	}

	if err := pruneQuestionsForAssets(dir, []ManifestAsset{{
		MarketplaceType: "WORKFLOW",
		Name:            "Onboarding",
	}}); err != nil {
		t.Fatalf("prune questions: %v", err)
	}
	if _, err := os.Stat(questionsPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("expected questions file removed, stat err=%v", err)
	}
}
