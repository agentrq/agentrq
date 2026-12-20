// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	"gorm.io/gorm"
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

// accountSkiller is the part of the crud controller an add-on's account
// skills go through.
type accountSkiller interface {
	crud.AccountSkillStore
	PurgeSkillBlobs(storageIDs []string)
}

// writtenSkill is the server's own record of a skill an add-on's Write
// wrote, for Create.
type writtenSkill struct {
	skill model.Skill
	files []model.SkillFile
}

// addOnAccountSkills is Host.AccountSkills: the reads and writes of the
// controller skills gives when one runs, which keeping team skills on
// leaving makes too, and the repository's writes inside the add-on's
// transaction. nextID gives a new row's id.
func addOnAccountSkills(skills func() accountSkiller, nextID func() int64) addon.AccountSkills {
	return addon.AccountSkills{
		Get: func(ctx context.Context, userID int64, name string) (addon.AccountSkill, error) {
			s, files, contents, err := skills().AccountSkillFiles(ctx, userID, name)
			if errors.Is(err, base.ErrNotFound) {
				return addon.AccountSkill{}, addon.ErrNotFound
			}
			if err != nil {
				return addon.AccountSkill{}, err
			}
			out := addon.AccountSkill{ID: s.ID, Name: s.Name, Description: s.Description, Linked: s.LinkedSkillID != 0, Sums: base.OwnSkillSums(s, files),
				Source: addon.SkillSource{Type: s.SourceType, Repo: s.SourceRepo, Ref: s.SourceRef, Commit: s.SourceCommit, Path: s.SourcePath, LocallyModified: s.LocallyModified}}
			for i, f := range files {
				out.Files = append(out.Files, addon.SkillFile{Path: f.Path, Content: contents[i]})
			}
			return out, nil
		},
		Write: func(_ context.Context, userID int64, n addon.NewAccountSkill) (addon.WrittenSkill, error) {
			now := time.Now()
			s := model.Skill{ID: nextID(), CreatedAt: now, UpdatedAt: now, UserID: userID, Name: n.Name, Description: n.Description,
				SourceType: n.Source.Type, SourceRepo: n.Source.Repo, SourceRef: n.Source.Ref, SourceCommit: n.Source.Commit, SourcePath: n.Source.Path,
				LocallyModified: n.Source.LocallyModified}
			files := make([]crud.SkillContent, len(n.Files))
			for i, f := range n.Files {
				files[i] = crud.SkillContent{Path: f.Path, Content: f.Content}
			}
			s, rows, keys, err := skills().WriteAccountSkill(s, files)
			if err != nil {
				return addon.WrittenSkill{}, err
			}
			return addon.WrittenSkill{ID: s.ID, Keys: keys, Rows: writtenSkill{skill: s, files: rows}}, nil
		},
		Sums: func(tx *gorm.DB, userID int64, name string) (string, error) {
			return base.AccountSkillSums(tx, userID, name)
		},
		FileSums: func(files []addon.SkillFile) string {
			rows := make([]model.SkillFile, len(files))
			for i, f := range files {
				sum := sha256.Sum256(f.Content)
				rows[i] = model.SkillFile{Path: f.Path, SHA256: hex.EncodeToString(sum[:])}
			}
			return base.OwnSkillSums(model.Skill{}, rows)
		},
		Create: func(tx *gorm.DB, w addon.WrittenSkill) error {
			rows, ok := w.Rows.(writtenSkill)
			if !ok || rows.skill.ID != w.ID {
				return fmt.Errorf("skill %d was not written by AccountSkills.Write", w.ID)
			}
			err := base.CreateAccountSkills(tx, []model.Skill{rows.skill}, rows.files)
			if errors.Is(err, base.ErrSkillNameTaken) {
				return addon.ErrSkillNameTaken
			}
			return err
		},
		TurnOn: func(tx *gorm.DB, userID, skillID, workspaceID int64) error {
			return base.TurnOnAccountSkills(tx, []model.WorkspaceSkill{{ID: nextID(), CreatedAt: time.Now(), UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}})
		},
		Delete: func(tx *gorm.DB, userID, skillID int64) ([]string, error) {
			keys, err := base.DeleteAccountSkill(tx, userID, skillID)
			if errors.Is(err, base.ErrNotFound) {
				return nil, addon.ErrNotFound
			}
			return keys, err
		},
		Purge: func(keys []string) { skills().PurgeSkillBlobs(keys) },
	}
}
