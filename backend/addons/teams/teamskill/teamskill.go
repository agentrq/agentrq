// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamskill is a team workspace's skills: read and written by the
// agents of the workspaces shared into it that are opted in, opted into or
// out of by those workspaces' owners, and managed by the team's members from
// the team's page; and the copies people keep of them when their shares
// end. Every check is the store's, made in the same transaction as the read
// or write, at every call. It reaches the server's own skills only through
// the add-on API's: its rules, imports and accounts' own skills.
package teamskill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// Controller is the team skills' reads and writes, and the keeping of them
// when shares end.
type Controller interface {
	ListWorkspaceTeamSkills(ctx context.Context, req entity.WorkspaceTeamSkillsRequest) (*entity.WorkspaceTeamSkillsResponse, error)
	GetWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error)
	GetWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkillFileResponse, error)
	SaveWorkspaceTeamSkillFile(ctx context.Context, req entity.SaveWorkspaceTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error)
	DeleteWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.OptOutTeamSkillResponse, error)
	DeleteWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error)
	SetWorkspaceTeamSkill(ctx context.Context, req entity.SetWorkspaceTeamSkillRequest) (*entity.TeamSkill, error)
	GiveSkillToTeam(ctx context.Context, req entity.GiveSkillToTeamRequest) (*entity.TeamSkill, error)

	ListTeamSkills(ctx context.Context, req entity.TeamSkillsRequest) ([]entity.TeamSkill, error)
	GetTeamSkill(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkill, error)
	GetTeamSkillFile(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkillFileResponse, error)
	SaveTeamSkillFile(ctx context.Context, req entity.SaveTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error)
	DeleteTeamSkillFile(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkill, error)
	DeleteTeamSkill(ctx context.Context, req entity.TeamSkillsRequest) error
	ImportTeamSkills(ctx context.Context, req entity.ImportTeamSkillsRequest) (*entity.ImportTeamSkillsResponse, error)

	// KeepTeamSkills writes the copies the owners of the shares sel names
	// keep of the team skills they lose, and gives the step of the change
	// that stores them, with the files it wrote, to purge if the change
	// does not commit.
	KeepTeamSkills(ctx context.Context, sel teamrepo.SkillsLeaving) (keep func(tx *gorm.DB, at time.Time) error, written []string, err error)
	// PlanKeep is KeepTeamSkills' plan, before it is a step:
	// teamrepo.KeepStep stores it.
	PlanKeep(ctx context.Context, sel teamrepo.SkillsLeaving) (plan teamrepo.SkillCopies, written []string, err error)
	// PurgeSkillBlobs deletes account skill files nothing points at any
	// more, as the copies KeepTeamSkills wrote for a change that did not
	// commit.
	PurgeSkillBlobs(keys []string)
	// PurgeTeamSkillBlobs deletes team skill files nothing points at any
	// more, as those of the skills a deleted team held.
	PurgeTeamSkillBlobs(keys []string)
	// GitFiles are a team skill's files as a Git Sync push writes them:
	// those whose paths a skill may hold, with their content.
	GitFiles(ctx context.Context, skillID int64) ([]addon.SkillFile, error)
}

// DefaultSkillsPerWorkspace is teams.maxSkillsPerWorkspace when it is not
// set.
const DefaultSkillsPerWorkspace = 100

// maxImportSelected is the most skills one import may name, as the
// server's own import allows.
const maxImportSelected = 256

// sourceManual is the source of a skill written by hand.
const sourceManual = "manual"

// Params is what the team skills need of the server: the add-on API's
// skill parts, as addon.Host gives them, and the requests' workspaces.
type Params struct {
	// Store is the team rows' store.
	Store *teamrepo.Repo
	// NextID gives a new row's id.
	NextID func() int64
	// Rules are the server's rules for a skill.
	Rules addon.SkillRules
	// Files is where the team skills' files are kept.
	Files addon.Files
	// ImportSkills reads the skills a GitHub or GitLab link names; nil
	// when the server imports none.
	ImportSkills func(ctx context.Context, userID int64, r addon.SkillImportRequest) (addon.SkillImport, error)
	// Accounts are accounts' own skills: given to a team, and kept.
	Accounts addon.AccountSkills
	// GitSyncChanged marks an account's Git Sync as having changes to push.
	GitSyncChanged func(ctx context.Context, userID int64)
	// Owner is a workspace request's account and the workspace whose skills
	// it uses, the parent for a fork; addon.ErrNotFound for a workspace the
	// caller does not own.
	Owner func(ctx context.Context, workspaceID int64, userID string) (uid, contentWorkspaceID int64, err error)
	// OwnOn is the names of the account's own skills its agent sees in the
	// workspace: on there, and on for the account.
	OwnOn func(ctx context.Context, userID, workspaceID int64) (map[string]bool, error)
	// Changed tells of a change to a team skill: action is one of
	// teamentity's team skill counts.
	Changed func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64)
	// MaxSkills is the most skills one team workspace may hold, 0 or less
	// none; nil is DefaultSkillsPerWorkspace.
	MaxSkills func() int
}

type controller struct {
	store          *teamrepo.Repo
	nextID         func() int64
	rules          addon.SkillRules
	files          addon.Files
	importSkills   func(ctx context.Context, userID int64, r addon.SkillImportRequest) (addon.SkillImport, error)
	accounts       addon.AccountSkills
	gitSyncChanged func(ctx context.Context, userID int64)
	owner          func(ctx context.Context, workspaceID int64, userID string) (int64, int64, error)
	ownOnNames     func(ctx context.Context, userID, workspaceID int64) (map[string]bool, error)
	emit           func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64)
	maxSkillsOf    func() int
}

// New is the team skills over p.
func New(p Params) Controller {
	return &controller{
		store: p.Store, nextID: p.NextID, rules: p.Rules, files: p.Files, importSkills: p.ImportSkills,
		accounts: p.Accounts, gitSyncChanged: p.GitSyncChanged, owner: p.Owner, ownOnNames: p.OwnOn,
		emit: p.Changed, maxSkillsOf: p.MaxSkills,
	}
}

// maxSkills is the most skills one team workspace may hold.
func (c *controller) maxSkills() int {
	if c.maxSkillsOf == nil {
		return DefaultSkillsPerWorkspace
	}
	return c.maxSkillsOf()
}

// changed tells of a change to a team skill.
func (c *controller) changed(ctx context.Context, action string, uid, workspaceID, teamID, skillID int64) {
	if c.emit != nil {
		c.emit(ctx, action, uid, workspaceID, teamID, skillID)
	}
}

// ownOn is the names of the account's own skills its agent sees in the
// workspace scope, which win over a team skill of the same name.
func (c *controller) ownOn(ctx context.Context, uid, scope int64) (map[string]bool, error) {
	return c.ownOnNames(ctx, uid, scope)
}

// refuse is a refusal whose message is written for the caller, a person on
// a page or an agent over MCP, answered with status.
func refuse(status int, format string, args ...any) error {
	return &addon.Refusal{Status: status, Message: fmt.Sprintf(format, args...)}
}

// invalid is input that breaks a rule; the message says which.
func invalid(format string, args ...any) error {
	return refuse(http.StatusUnprocessableEntity, format, args...)
}

// conflict is a name taken, or a version no longer the file's.
func conflict(format string, args ...any) error {
	return refuse(http.StatusConflict, format, args...)
}

// upstream is GitHub or GitLab failing to serve an import.
func upstream(format string, args ...any) error {
	return refuse(http.StatusBadGateway, format, args...)
}

// skillName is name as a skill's, or the refusal of it.
func (c *controller) skillName(name string) (string, error) {
	canonical, err := c.rules.CanonicalName(name)
	if err != nil {
		return "", invalid("%v", err)
	}
	return canonical, nil
}

// cmpPath is the file a request names, the skill's SKILL.md when it names
// none.
func (c *controller) cmpPath(p string) string {
	if p == "" {
		return c.rules.FileName
	}
	return p
}

// imported reports whether a skill's source is a repository it was imported
// from, so that a change to it is a local one.
func imported(sourceType string) bool {
	return sourceType == "github" || sourceType == "gitlab"
}

// importSource is the source type of what an import read.
func importSource(res *addon.SkillImport) string {
	if res.Host == "gitlab" {
		return "gitlab"
	}
	return "github"
}

// storageKey is where a team skill's file is kept: t-<team workspace>/…,
// which the server's public route for skills never serves.
func storageKey(s teamrepo.Skill, blobID int64) string {
	return "t-" + monoflake.ID(s.TeamWorkspaceID).String() + "/skill-" + monoflake.ID(s.ID).String() + "/" + monoflake.ID(blobID).String()
}

// storeSkillFile writes content and returns the row describing it. The
// file goes first so a row never points at nothing; a caller whose row
// then fails to save deletes the file.
func (c *controller) storeSkillFile(s teamrepo.Skill, path string, content []byte, now time.Time) (teamrepo.SkillFile, error) {
	f := teamrepo.SkillFile{ID: c.nextID(), CreatedAt: now, UpdatedAt: now, Path: path, Version: 1}
	if err := c.storeSkillBlob(s, &f, content); err != nil {
		return teamrepo.SkillFile{}, err
	}
	return f, nil
}

// storeSkillBlob writes content to a fresh file of skill s and points f at
// it.
func (c *controller) storeSkillBlob(s teamrepo.Skill, f *teamrepo.SkillFile, content []byte) error {
	sum := sha256.Sum256(content)
	f.SizeBytes, f.SHA256 = len(content), hex.EncodeToString(sum[:])
	f.StorageID = storageKey(s, c.nextID())
	if err := c.files.Save(f.StorageID, content); err != nil {
		return fmt.Errorf("store skill file: %w", err)
	}
	return nil
}

// purge deletes files whose rows are gone. Best effort: a file left behind
// costs disk, while failing the call would report a delete that did happen
// as one that did not.
func (c *controller) purge(keys []string) {
	for _, k := range keys {
		if k != "" {
			_ = c.files.Delete(k)
		}
	}
}

// skillVersionConflict is the refusal of a write made on a version of a
// file that is no longer its version: read is the one the writer named, if
// any; a team skill needs one. It names the version there is now, to read
// and merge before writing again.
func (c *controller) skillVersionConflict(ctx context.Context, skillID int64, name, path string, read *int64, shared bool) error {
	uri := c.rules.URI(name, path)
	cur, err := c.store.SkillFile(ctx, skillID, path)
	switch {
	case errors.Is(err, addon.ErrNotFound):
		return conflict("%s was deleted after you read it; save it with no version to create it again", uri)
	case err != nil:
		return err
	case read != nil:
		return conflict("%s was saved by someone else after version %d; it is now version %d: read it again, merge your change, and save with that version", uri, *read, cur.Version)
	case shared:
		return conflict("skill %q is shared with your team, so replacing %s needs the version you read; it is now version %d: read it, merge your change, and save with that version", name, uri, cur.Version)
	default:
		return conflict("%s was saved by someone else at the same time; it is now version %d: read it again and save once more", uri, cur.Version)
	}
}

// importCount tells an import's progress, when it has one, how many of the
// files it saves are stored.
type importCount struct {
	progress    entity.ImportProgress
	done, total int
}

// newImportCount counts the files of the skills an import saves: those not
// skipped for a name already taken. It tells progress the total at once.
func newImportCount(progress entity.ImportProgress, skills []addon.ImportedSkill, skipped func(name string) bool) *importCount {
	n := &importCount{progress: progress}
	for _, sk := range skills {
		if !skipped(sk.Name) {
			n.total += len(sk.Files)
		}
	}
	n.tell()
	return n
}

// stored counts one more file stored.
func (n *importCount) stored() {
	n.done++
	n.tell()
}

func (n *importCount) tell() {
	if n.progress != nil {
		n.progress(n.done, n.total)
	}
}
