// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/addonread"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"gorm.io/gorm"
)

// AddOnSkillRules are the skill rules an account's skill is held to, for an
// add-on: the skill package's own checks, read at each call so the limits
// are those skills.* set at start.
func AddOnSkillRules() addon.SkillRules {
	return addon.SkillRules{
		FileName:      skill.FileName,
		MaxNameLength: skill.MaxNameLength,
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

// AddOnSkillImporter is the part of the crud controller an add-on's import runs.
type AddOnSkillImporter interface {
	FetchSkillImport(ctx context.Context, uid int64, rawURL string, only []string, list bool) (*skillimport.Result, error)
}

// AddOnSkillImport is Host.ImportSkills over the importer imp gives when
// it runs: the controller is made after the hosts.
func AddOnSkillImport(imp func() AddOnSkillImporter) func(context.Context, int64, addon.SkillImportRequest) (addon.SkillImport, error) {
	return func(ctx context.Context, userID int64, r addon.SkillImportRequest) (addon.SkillImport, error) {
		res, err := imp().FetchSkillImport(ctx, userID, r.URL, r.Skills, r.List)
		if err != nil {
			return addon.SkillImport{}, AddOnSkillError(err)
		}
		return fromSkillImport(res), nil
	}
}

// skillRefusalStatus is the status the REST API answers a skill refusal
// with, as its skill routes do.
var skillRefusalStatus = map[SkillErrorKind]int{
	SkillInvalid:  http.StatusUnprocessableEntity,
	SkillConflict: http.StatusConflict,
	SkillUpstream: http.StatusBadGateway,
}

// AddOnSkillError is a skill refusal as an *addon.Refusal with the skill
// routes' status, and any other error as addOnError has it.
func AddOnSkillError(err error) error {
	var se *SkillError
	if errors.As(err, &se) {
		return &addon.Refusal{Status: skillRefusalStatus[se.Kind], Message: se.Message}
	}
	return addonread.Error(err)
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

// AddOnAccountSkiller is the part of the crud controller an add-on's account
// skills go through.
type AddOnAccountSkiller interface {
	AccountSkillStore
	PurgeSkillBlobs(storageIDs []string)
	OwnSkillsOn(ctx context.Context, uid, scope int64) (map[string]bool, error)
}

// writtenSkill is the server's own record of a skill an add-on's Write
// wrote, for Create.
type writtenSkill struct {
	skill model.Skill
	files []model.SkillFile
}

// AddOnAccountSkills is Host.AccountSkills: the reads and writes of the
// controller skills gives when one runs, which keeping team skills on
// leaving makes too, and the repository's writes inside the add-on's
// transaction. nextID gives a new row's id.
func AddOnAccountSkills(skills func() AddOnAccountSkiller, nextID func() int64) addon.AccountSkills {
	return addon.AccountSkills{
		On: func(ctx context.Context, userID, workspaceID int64) (map[string]bool, error) {
			return skills().OwnSkillsOn(ctx, userID, workspaceID)
		},
		Get: func(ctx context.Context, userID int64, name string) (addon.AccountSkill, error) {
			s, files, contents, err := skills().AccountSkillFiles(ctx, userID, name)
			var unread *SkillFileReadError
			if errors.As(err, &unread) {
				// A file of the skill, not the skill, is missing.
				return addon.AccountSkill{}, err
			}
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
		Write: func(ctx context.Context, userID int64, n addon.NewAccountSkill) (addon.WrittenSkill, error) {
			now := time.Now()
			s := model.Skill{ID: nextID(), CreatedAt: now, UpdatedAt: now, UserID: userID, Name: n.Name, Description: n.Description,
				SourceType: n.Source.Type, SourceRepo: n.Source.Repo, SourceRef: n.Source.Ref, SourceCommit: n.Source.Commit, SourcePath: n.Source.Path,
				LocallyModified: n.Source.LocallyModified}
			files := make([]SkillContent, len(n.Files))
			for i, f := range n.Files {
				files[i] = SkillContent{Path: f.Path, Content: f.Content}
			}
			s, rows, keys, err := skills().WriteAccountSkill(ctx, s, files)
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

// addOnSkillFiles is addon.Files over the server's skill storage.
type addOnSkillFiles struct{ st storage.Service }

// AddOnSkillFiles is the server's skill storage as addon.Files, where the Teams
// add-on keeps its team skills' files while they are rows of the server's
// skills: written as the server writes a skill's.
func AddOnSkillFiles(st storage.Service) addon.Files { return addOnSkillFiles{st: st} }

func (f addOnSkillFiles) Save(key string, data []byte) error {
	_, err := storage.SaveBlob(f.st, key, base64.StdEncoding.EncodeToString(data), skillContentType)
	return err
}

func (f addOnSkillFiles) Load(key string) ([]byte, error) { return f.st.LoadRaw(key) }

func (f addOnSkillFiles) Delete(key string) error { return f.st.Delete(key) }

// AddOnGitTarget is addon.Host.GitTarget: a sync target checked as a
// workspace's is, its refusal an *addon.Refusal.
func AddOnGitTarget(provider, repo, branch string) (string, string, error) {
	repo, branch, err := gitTarget(provider, repo, branch)
	if err != nil {
		return "", "", AddOnSkillError(err)
	}
	return repo, branch, nil
}

// AddOnGitRepositoryLister is the part of the controller
// AddOnGitRepositories reads.
type AddOnGitRepositoryLister interface {
	GitRepositories(ctx context.Context, userID int64) []entity.GitRepository
}

// AddOnGitRepositories is addon.Host.GitRepositories over the controller
// lister gives when one runs: it is made after the add-ons.
func AddOnGitRepositories(lister func() AddOnGitRepositoryLister) func(context.Context, int64) []addon.GitRepository {
	return func(ctx context.Context, userID int64) []addon.GitRepository {
		repos := lister().GitRepositories(ctx, userID)
		out := make([]addon.GitRepository, len(repos))
		for i, r := range repos {
			out[i] = addon.GitRepository(r)
		}
		return out
	}
}
