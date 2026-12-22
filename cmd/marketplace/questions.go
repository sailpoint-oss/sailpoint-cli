// Copyright (c) 2026, SailPoint Technologies, Inc. All rights reserved.
package marketplace

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

const (
	installDirName    = "install"
	questionsJSONName = "questions.json"
)

// parameterQuestion is one Config Hub install question.
type parameterQuestion struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	HelpText  string `json:"helpText,omitempty"`
	InputType string `json:"inputType"`
	// OutputFormat is copied from Config Hub when present. It stays absent when the export did
	// not specify VALUE or REFERENCE.
	OutputFormat string           `json:"outputFormat,omitempty"`
	Required     bool             `json:"required"`
	Secret       bool             `json:"secret"`
	AppliesTo    []questionTarget `json:"appliesTo"`
}

// questionTarget is one package object a question applies to.
//
// The scan payload built from this file requires type/name. objectType/objectName are
// accepted on read so an older questions.json or export body is rewritten on the next save
// rather than dropped.
type questionTarget struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

func (t *questionTarget) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		ObjectType string `json:"objectType"`
		ObjectName string `json:"objectName"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	t.Type = firstNonEmpty(wire.Type, wire.ObjectType)
	t.Name = firstNonEmpty(wire.Name, wire.ObjectName)
	return nil
}

type packageQuestions struct {
	Questions []parameterQuestion `json:"questions"`
}

func questionsPath(packageDir string) string {
	return filepath.Join(packageDir, installDirName, questionsJSONName)
}

func loadPackageQuestions(packageDir string) (packageQuestions, error) {
	path := questionsPath(packageDir)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return packageQuestions{Questions: []parameterQuestion{}}, nil
	}
	if err != nil {
		return packageQuestions{}, fmt.Errorf("read %s: %w", path, err)
	}

	var questions packageQuestions
	if err := json.Unmarshal(data, &questions); err != nil {
		return packageQuestions{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if questions.Questions == nil {
		questions.Questions = []parameterQuestion{}
	}
	return questions, nil
}

// mergePackageQuestions replaces question targets for the assets in one export
// while retaining targets belonging to other packaged objects.
func mergePackageQuestions(packageDir string, incoming []parameterQuestion, assets []ManifestAsset) error {
	if len(assets) == 0 {
		return nil
	}

	current, err := loadPackageQuestions(packageDir)
	if err != nil {
		return err
	}
	affected := questionTargetsForAssets(assets)

	byID := make(map[string]parameterQuestion, len(current.Questions)+len(incoming))
	for _, question := range current.Questions {
		question.AppliesTo = filterQuestionTargets(question.AppliesTo, func(target questionTarget) bool {
			return !affected[questionTargetKey(target)]
		})
		if len(question.AppliesTo) > 0 {
			byID[question.ID] = question
		}
	}

	for _, question := range incoming {
		question.AppliesTo = filterQuestionTargets(question.AppliesTo, func(target questionTarget) bool {
			return affected[questionTargetKey(target)]
		})
		if len(question.AppliesTo) == 0 {
			continue
		}
		if existing, ok := byID[question.ID]; ok {
			question.AppliesTo = mergeQuestionTargets(existing.AppliesTo, question.AppliesTo)
		}
		byID[question.ID] = question
	}

	merged := make([]parameterQuestion, 0, len(byID))
	for _, question := range byID {
		sortQuestionTargets(question.AppliesTo)
		merged = append(merged, question)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].ID < merged[j].ID })
	return savePackageQuestions(packageDir, packageQuestions{Questions: merged})
}

func questionsForAssets(questions []parameterQuestion, assets []ManifestAsset) []parameterQuestion {
	affected := questionTargetsForAssets(assets)
	var matching []parameterQuestion
	for _, question := range questions {
		question.AppliesTo = filterQuestionTargets(question.AppliesTo, func(target questionTarget) bool {
			return affected[questionTargetKey(target)]
		})
		if len(question.AppliesTo) > 0 {
			matching = append(matching, question)
		}
	}
	return matching
}

func printParameterQuestions(out io.Writer, questions []parameterQuestion) {
	if len(questions) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "Install questions from this export: %d\n", len(questions))
	for _, question := range questions {
		_, _ = fmt.Fprintf(out, "  %s: %s (%d object(s))\n", question.ID, question.Label, len(question.AppliesTo))
	}
}

func pruneQuestionsForAssets(packageDir string, assets []ManifestAsset) error {
	current, err := loadPackageQuestions(packageDir)
	if err != nil {
		return err
	}
	removed := questionTargetsForAssets(assets)

	var kept []parameterQuestion
	for _, question := range current.Questions {
		question.AppliesTo = filterQuestionTargets(question.AppliesTo, func(target questionTarget) bool {
			return !removed[questionTargetKey(target)]
		})
		if len(question.AppliesTo) > 0 {
			kept = append(kept, question)
		}
	}
	return savePackageQuestions(packageDir, packageQuestions{Questions: kept})
}

func savePackageQuestions(packageDir string, questions packageQuestions) error {
	path := questionsPath(packageDir)
	if len(questions.Questions) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
	if err := createDir(filepath.Dir(path)); err != nil {
		return err
	}
	return writeJSON(path, questions)
}

func questionTargetsForAssets(assets []ManifestAsset) map[string]bool {
	targets := make(map[string]bool, len(assets))
	for _, asset := range assets {
		targets[questionTargetKey(questionTarget{
			Type: asset.MarketplaceType,
			Name: asset.Name,
		})] = true
	}
	return targets
}

func questionTargetKey(target questionTarget) string {
	return questionMatchType(target.Type) + "\x00" + target.Name
}

// questionMatchType folds the two form spellings onto the packaged asset type.
// Export questions arrive as FORM, while add records the written form as FORM_DEFINITION.
// The stored appliesTo type stays FORM, which is what the installer reads back.
func questionMatchType(objectType string) string {
	switch objectType {
	case "FORM", "FORM_DEFINITION":
		return "FORM_DEFINITION"
	default:
		return objectType
	}
}

func filterQuestionTargets(targets []questionTarget, keep func(questionTarget) bool) []questionTarget {
	filtered := make([]questionTarget, 0, len(targets))
	for _, target := range targets {
		if keep(target) {
			filtered = append(filtered, target)
		}
	}
	return filtered
}

func mergeQuestionTargets(left, right []questionTarget) []questionTarget {
	seen := make(map[string]bool, len(left)+len(right))
	merged := make([]questionTarget, 0, len(left)+len(right))
	for _, targets := range [][]questionTarget{left, right} {
		for _, target := range targets {
			key := questionTargetKey(target)
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, target)
		}
	}
	return merged
}

func sortQuestionTargets(targets []questionTarget) {
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].Type != targets[j].Type {
			return targets[i].Type < targets[j].Type
		}
		return targets[i].Name < targets[j].Name
	})
}
