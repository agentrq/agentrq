// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

// addOnSkillRules are the skill rules an account's skill is held to, for an
// add-on: the skill package's own checks, read at each call so the limits
// are those skills.* set at start.
func addOnSkillRules() addon.SkillRules {
	return addon.SkillRules{
		FileName:      skill.FileName,
		MaxFiles:      func() int { return skill.MaxFiles },
		CanonicalName: skill.CanonicalName,
		CleanPath:     skill.CleanPath,
		CheckContent:  skill.CheckContent,
		Parse: func(content []byte, dirName string) (addon.SkillFrontmatter, error) {
			fm, err := skill.ParseSkillFile(content, dirName)
			return addon.SkillFrontmatter{Name: fm.Name, Description: fm.Description}, err
		},
		WithName: skill.WithName,
		URI:      skill.URI,
		ParseURI: skill.ParseURI,
	}
}

// skillImporter is the part of the crud controller an add-on's import runs.
type skillImporter interface {
	FetchSkillImport(ctx context.Context, uid int64, rawURL string, only []string, list bool) (*skillimport.Result, error)
}

// addOnSkillImport is Host.ImportSkills over the importer imp gives when
// it runs: the controller is made after the hosts.
func addOnSkillImport(imp func() skillImporter) func(context.Context, int64, addon.SkillImportRequest) (addon.SkillImport, error) {
	return func(ctx context.Context, userID int64, r addon.SkillImportRequest) (addon.SkillImport, error) {
		res, err := imp().FetchSkillImport(ctx, userID, r.URL, r.Skills, r.List)
		if err != nil {
			return addon.SkillImport{}, addOnSkillError(err)
		}
		return fromSkillImport(res), nil
	}
}

// skillRefusalStatus is the status the REST API answers a skill refusal
// with, as its skill routes do.
var skillRefusalStatus = map[crud.SkillErrorKind]int{
	crud.SkillInvalid:  http.StatusUnprocessableEntity,
	crud.SkillConflict: http.StatusConflict,
	crud.SkillUpstream: http.StatusBadGateway,
}

// addOnSkillError is a skill refusal as an *addon.Refusal with the skill
// routes' status, and any other error as addOnError has it.
func addOnSkillError(err error) error {
	var se *crud.SkillError
	if errors.As(err, &se) {
		return &addon.Refusal{Status: skillRefusalStatus[se.Kind], Message: se.Message}
	}
	return addOnError(err)
}

func fromSkillImport(res *skillimport.Result) addon.SkillImport {
	out := addon.SkillImport{Host: res.Host, Repo: res.Repo, Ref: res.Ref, Commit: res.Commit, TooLarge: res.TooLarge}
	for _, sk := range res.Skills {
		files := make([]addon.SkillFile, len(sk.Files))
		for i, f := range sk.Files {
			files[i] = addon.SkillFile{Path: f.Path, Content: f.Content}
		}
		out.Skills = append(out.Skills, addon.ImportedSkill{Name: sk.Name, Description: sk.Description, Dir: sk.Dir, Files: files})
	}
	for _, sk := range res.Skipped {
		out.Skipped = append(out.Skipped, addon.SkillImportSkip{Name: sk.Name, Path: sk.Path, Reason: sk.Reason})
	}
	for _, cd := range res.Candidates {
		out.Candidates = append(out.Candidates, addon.SkillImportCandidate{Name: cd.Name, Path: cd.Path, SkillBytes: cd.SkillBytes, Reason: cd.Reason})
	}
	return out
}
