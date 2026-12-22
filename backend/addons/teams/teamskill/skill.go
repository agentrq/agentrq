// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
)

// teamSkillErr turns a team skill refusal into one written for the caller;
// any other error is left as it is.
func (c *controller) teamSkillErr(err error, name string) error {
	switch {
	case errors.Is(err, teamrepo.ErrSkillCap):
		return invalid("the team workspace already holds %d skills, its limit: improve an existing skill instead of adding %q, or ask the human to make room", c.maxSkills(), name)
	case errors.Is(err, teamrepo.ErrSkillOff):
		return invalid("skill %q is the team's, and this workspace is opted out of it, so this agent cannot use or change it; ask the human to opt this workspace in from its Skills tab", name)
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return conflict("the team workspace already has a skill named %q", name)
	}
	return err
}

func fromTeamSkillRow(r teamrepo.SkillRow, clash bool) entity.TeamSkill {
	return entity.TeamSkill{
		Skill:  teamSkillInfo(r.Skill),
		TeamID: r.TeamID, TeamWorkspaceID: r.Skill.TeamWorkspaceID, TeamWorkspaceName: r.TeamWorkspaceName,
		On: r.On, Clash: clash,
	}
}

// teamSkillInfo is s as a team skill shows it: on, in no workspace of an
// account.
func teamSkillInfo(s teamrepo.Skill) entity.Skill {
	return entity.Skill{
		ID:              s.ID,
		CreatedAt:       s.CreatedAt,
		UpdatedAt:       s.UpdatedAt,
		Name:            s.Name,
		Description:     s.Description,
		SourceType:      s.SourceType,
		SourceRepo:      s.SourceRepo,
		SourceRef:       s.SourceRef,
		SourceCommit:    s.SourceCommit,
		SourcePath:      s.SourcePath,
		LocallyModified: s.LocallyModified,
		FileCount:       s.FileCount,
		TotalBytes:      s.TotalBytes,
		Enabled:         true,
	}
}

// withFiles is t with its files listed, without content.
func (c *controller) withFiles(ctx context.Context, t entity.TeamSkill) (entity.TeamSkill, error) {
	files, err := c.store.SkillFiles(ctx, t.ID)
	if err != nil {
		return entity.TeamSkill{}, err
	}
	t.Files = make([]entity.SkillFile, len(files))
	for i, f := range files {
		t.Files[i] = entity.SkillFile{Path: f.Path, SizeBytes: f.SizeBytes, UpdatedAt: f.UpdatedAt, Version: f.Version}
	}
	return t, nil
}

// teamSkillFile is one file of team skill t, with its content.
func (c *controller) teamSkillFile(ctx context.Context, t entity.TeamSkill, path string) (*entity.TeamSkillFileResponse, error) {
	path, err := c.rules.CleanPath(path)
	if err != nil {
		return nil, invalid("%v", err)
	}
	f, err := c.store.SkillFile(ctx, t.ID, path)
	if err != nil {
		return nil, err
	}
	content, err := c.files.Load(f.StorageID)
	if err != nil {
		return nil, fmt.Errorf("load skill file content: %w", err)
	}
	if t, err = c.withFiles(ctx, t); err != nil {
		return nil, err
	}
	return &entity.TeamSkillFileResponse{Skill: t, File: entity.SkillFile{
		Path: f.Path, SizeBytes: f.SizeBytes, UpdatedAt: f.UpdatedAt, Content: string(content), Version: f.Version,
	}}, nil
}

// workspaceAccess resolves a workspace request: the account, the content
// workspace (the parent, for a fork) and its access to team skills.
func (c *controller) workspaceAccess(ctx context.Context, workspaceID int64, userID string) (int64, teamrepo.SkillAccess, error) {
	uid, scope, err := c.owner(ctx, workspaceID, userID)
	if err != nil {
		return 0, teamrepo.SkillAccess{}, err
	}
	return uid, teamrepo.SkillAccess{WorkspaceID: scope, NewID: c.nextID, At: time.Now()}, nil
}

func (c *controller) memberAccess(req entity.TeamSkillsRequest) teamrepo.SkillAccess {
	return teamrepo.SkillAccess{UserID: req.UserID, TeamID: req.TeamID, NewID: c.nextID, At: time.Now()}
}

func (c *controller) ListWorkspaceTeamSkills(ctx context.Context, req entity.WorkspaceTeamSkillsRequest) (*entity.WorkspaceTeamSkillsResponse, error) {
	uid, a, err := c.workspaceAccess(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	rows, err := c.store.ListWorkspaceTeamSkills(ctx, a.WorkspaceID, req.Query, req.OnlyOn)
	if err != nil {
		return nil, err
	}
	own, err := c.ownOn(ctx, uid, a.WorkspaceID)
	if err != nil {
		return nil, err
	}
	tws, err := c.store.ListWorkspaceTeamWorkspaces(ctx, a.WorkspaceID)
	if err != nil {
		return nil, err
	}
	out := &entity.WorkspaceTeamSkillsResponse{Skills: make([]entity.TeamSkill, len(rows)), TeamWorkspaces: make([]entity.TeamWorkspaceRef, len(tws))}
	for i, r := range rows {
		out.Skills[i] = fromTeamSkillRow(r, own[r.Name])
	}
	for i, t := range tws {
		out.TeamWorkspaces[i] = entity.TeamWorkspaceRef{ID: t.ID, Name: t.Name, TeamID: t.TeamID, TeamName: t.TeamName}
	}
	return out, nil
}

// workspaceTeamSkill is the team skill of that name the workspace reaches,
// opted in or not.
func (c *controller) workspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (int64, teamrepo.SkillAccess, entity.TeamSkill, error) {
	uid, a, err := c.workspaceAccess(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return 0, a, entity.TeamSkill{}, err
	}
	name, err := c.skillName(req.Name)
	if err != nil {
		return 0, a, entity.TeamSkill{}, err
	}
	r, err := c.store.GetWorkspaceTeamSkill(ctx, a.WorkspaceID, name)
	if err != nil {
		return 0, a, entity.TeamSkill{}, err
	}
	return uid, a, fromTeamSkillRow(r, false), nil
}

// GetWorkspaceTeamSkill is the team skill of that name the workspace
// reaches, with its files listed; On says whether it is opted in.
func (c *controller) GetWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error) {
	_, _, t, err := c.workspaceTeamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	if t, err = c.withFiles(ctx, t); err != nil {
		return nil, err
	}
	return &t, nil
}

// GetWorkspaceTeamSkillFile reads a file of a team skill the workspace
// reaches; On says whether it is opted in, which the agent's tools need.
func (c *controller) GetWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkillFileResponse, error) {
	_, _, t, err := c.workspaceTeamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	return c.teamSkillFile(ctx, t, c.cmpPath(req.Path))
}

// SaveWorkspaceTeamSkillFile writes a file of the team skill of that name
// the workspace is opted into, or with no such skill and a SKILL.md, creates
// one in req.TeamWorkspaceID.
func (c *controller) SaveWorkspaceTeamSkillFile(ctx context.Context, req entity.SaveWorkspaceTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error) {
	uid, a, err := c.workspaceAccess(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	name, err := c.skillName(req.Name)
	if err != nil {
		return nil, err
	}
	t := entity.TeamSkill{TeamWorkspaceID: req.TeamWorkspaceID}
	r, err := c.store.GetWorkspaceTeamSkill(ctx, a.WorkspaceID, name)
	switch {
	case err == nil:
		t = fromTeamSkillRow(r, false)
	case !errors.Is(err, addon.ErrNotFound):
		return nil, err
	}
	rs, teamID, created, err := c.writeTeamSkillFile(ctx, a, t, req.Name, c.cmpPath(req.Path), []byte(req.Content), req.Version)
	if err != nil {
		return nil, err
	}
	if created {
		c.changed(ctx, entity.CountTeamSkillCreate, uid, a.WorkspaceID, teamID, rs.Skill.ID)
	}
	auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillFileSave, a.WorkspaceID, teamID, rs.Skill).Str("path", rs.File.Path).
		Bool("created", created).Msg("team skill file saved")
	c.gitSyncChanged(ctx, uid)
	return rs, nil
}

// writeTeamSkillFile writes one file of team skill t, or creates it from a
// SKILL.md when t.ID is 0, in t.TeamWorkspaceID. name is canonical: every
// caller has it from skillName, a SKILL.md or the skill. It returns the
// file, the team and whether the skill was created.
func (c *controller) writeTeamSkillFile(ctx context.Context, a teamrepo.SkillAccess, t entity.TeamSkill, name, path string, content []byte, version *int64) (*entity.TeamSkillFileResponse, int64, bool, error) {
	path, err := c.rules.CleanPath(path)
	if err != nil {
		return nil, 0, false, invalid("%v", err)
	}
	now := time.Now()
	s := teamrepo.Skill{ID: t.ID, CreatedAt: t.CreatedAt, UpdatedAt: now, Name: name, Description: t.Description,
		SourceType: t.SourceType, SourceRepo: t.SourceRepo, SourceRef: t.SourceRef, SourceCommit: t.SourceCommit,
		SourcePath: t.SourcePath, LocallyModified: t.LocallyModified, TeamWorkspaceID: t.TeamWorkspaceID}
	if path == c.rules.FileName {
		fm, err := c.rules.Parse(content, name)
		if err != nil {
			return nil, 0, false, invalid("%v", err)
		}
		if fm.Name != name {
			return nil, 0, false, invalid("%s names the skill %q, but it is being saved as %q; make the two match", c.rules.FileName, fm.Name, name)
		}
		s.Description = fm.Description
	} else {
		if err := c.rules.CheckContent(path, content); err != nil {
			return nil, 0, false, invalid("%v", err)
		}
		if t.ID == 0 {
			return nil, 0, false, invalid("skill %q does not exist yet; save its %s first", name, c.rules.FileName)
		}
		if _, err := c.store.SkillFile(ctx, t.ID, path); errors.Is(err, addon.ErrNotFound) {
			if t.FileCount >= c.rules.MaxFiles() {
				return nil, 0, false, invalid("skill %q already has %d files, the limit; delete one first", name, t.FileCount)
			}
		} else if err != nil {
			return nil, 0, false, err
		}
	}
	if imported(s.SourceType) {
		s.LocallyModified = true
	}
	if t.ID == 0 {
		s.ID, s.CreatedAt, s.SourceType = c.nextID(), now, sourceManual
		f, err := c.storeSkillFile(s, path, content, now)
		if err != nil {
			return nil, 0, false, err
		}
		saved, teamID, err := c.store.CreateTeamSkill(ctx, a, s, []teamrepo.SkillFile{f}, c.maxSkills())
		if err != nil {
			_ = c.files.Delete(f.StorageID)
			return nil, 0, false, c.teamSkillErr(err, name)
		}
		t = entity.TeamSkill{Skill: teamSkillInfo(saved), TeamID: teamID, TeamWorkspaceID: saved.TeamWorkspaceID, TeamWorkspaceName: t.TeamWorkspaceName, On: true}
		return &entity.TeamSkillFileResponse{Skill: t, File: entity.SkillFile{Path: path, SizeBytes: len(content), UpdatedAt: now, Version: 1}}, teamID, true, nil
	}
	expect := version
	if expect == nil {
		// Without the version it read, a writer may only add a file.
		expect = new(int64)
	}
	f, err := c.storeSkillFile(s, path, content, now)
	if err != nil {
		return nil, 0, false, err
	}
	saved, stored, replaced, err := c.store.UpsertTeamSkillFile(ctx, a, s, f, expect)
	if err != nil {
		_ = c.files.Delete(f.StorageID)
		if errors.Is(err, addon.ErrVersionConflict) {
			return nil, 0, false, c.skillVersionConflict(ctx, t.ID, name, path, version)
		}
		return nil, 0, false, c.teamSkillErr(err, name)
	}
	c.purge([]string{replaced})
	t.Skill = teamSkillInfo(saved)
	return &entity.TeamSkillFileResponse{Skill: t, File: entity.SkillFile{Path: path, SizeBytes: len(content), UpdatedAt: now, Version: stored.Version}}, t.TeamID, false, nil
}

// DeleteWorkspaceTeamSkill is an agent deleting a team skill: its workspace
// is opted out, and the skill is deleted when no workspace is opted in.
func (c *controller) DeleteWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.OptOutTeamSkillResponse, error) {
	uid, a, t, err := c.workspaceTeamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	teamID, gone, storageIDs, err := c.store.OptOutTeamSkill(ctx, a, teammodel.TeamSkillChoice{ID: c.nextID(), CreatedAt: a.At, SkillID: t.ID, UserID: uid})
	if err != nil {
		return nil, c.teamSkillErr(err, t.Name)
	}
	c.purge(storageIDs)
	c.changed(ctx, entity.CountTeamSkillOptOut, uid, a.WorkspaceID, teamID, t.ID)
	if gone {
		c.changed(ctx, entity.CountTeamSkillDelete, uid, a.WorkspaceID, teamID, t.ID)
	}
	auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillDelete, a.WorkspaceID, teamID, t).Bool("whole", gone).Msg("team skill deleted for a workspace")
	c.gitSyncChanged(ctx, uid)
	return &entity.OptOutTeamSkillResponse{Deleted: gone}, nil
}

func (c *controller) DeleteWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error) {
	uid, a, t, err := c.workspaceTeamSkill(ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: req.WorkspaceID, UserID: req.UserID, Name: req.Name})
	if err != nil {
		return nil, err
	}
	out, err := c.deleteTeamSkillFile(ctx, a, t, req.Path)
	if err == nil {
		c.gitSyncChanged(ctx, uid)
	}
	return out, err
}

func (c *controller) deleteTeamSkillFile(ctx context.Context, a teamrepo.SkillAccess, t entity.TeamSkill, path string) (*entity.TeamSkill, error) {
	path, err := c.rules.CleanPath(path)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if path == c.rules.FileName {
		return nil, invalid("a skill cannot lose its %s; delete the whole skill instead", c.rules.FileName)
	}
	s := teamrepo.Skill{ID: t.ID, CreatedAt: t.CreatedAt, UpdatedAt: time.Now(), Name: t.Name, Description: t.Description,
		SourceType: t.SourceType, SourceRepo: t.SourceRepo, SourceRef: t.SourceRef, SourceCommit: t.SourceCommit,
		SourcePath: t.SourcePath, LocallyModified: t.LocallyModified || imported(t.SourceType)}
	saved, storageID, err := c.store.DeleteTeamSkillFile(ctx, a, s, path)
	if err != nil {
		return nil, c.teamSkillErr(err, t.Name)
	}
	c.purge([]string{storageID})
	auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillFileDelete, a.WorkspaceID, t.TeamID, t).Str("path", path).Msg("team skill file deleted")
	t.Skill = teamSkillInfo(saved)
	return &t, nil
}

// SetWorkspaceTeamSkill opts the workspace into, or out of, a team skill,
// as its owner chose.
func (c *controller) SetWorkspaceTeamSkill(ctx context.Context, req entity.SetWorkspaceTeamSkillRequest) (*entity.TeamSkill, error) {
	uid, a, err := c.workspaceAccess(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	teamID, err := c.store.SetTeamSkillChoice(ctx, a, teammodel.TeamSkillChoice{ID: c.nextID(), CreatedAt: a.At, SkillID: req.SkillID, UserID: uid, Off: !req.On})
	if err != nil {
		return nil, err
	}
	action := entity.CountTeamSkillOptIn
	if !req.On {
		action = entity.CountTeamSkillOptOut
	}
	c.changed(ctx, action, uid, a.WorkspaceID, teamID, req.SkillID)
	audit.SuccessFromContext(ctx, teamentity.AuditWorkspaceTeamSkillUpdate).Str("team_id", monoflake.ID(teamID).String()).
		Str("skill_id", monoflake.ID(req.SkillID).String()).Str("workspace_id", monoflake.ID(a.WorkspaceID).String()).
		Bool("on", req.On).Msg("team skill turned on or off for a workspace")
	c.gitSyncChanged(ctx, uid)
	rows, err := c.store.ListWorkspaceTeamSkills(ctx, a.WorkspaceID, "", false)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.ID == req.SkillID {
			own, err := c.ownOn(ctx, uid, a.WorkspaceID)
			if err != nil {
				return nil, err
			}
			t := fromTeamSkillRow(r, own[r.Name])
			return &t, nil
		}
	}
	return nil, addon.ErrNotFound
}

// GiveSkillToTeam moves the account's own skill into a team workspace the
// workspace is shared into, keeping its id: its files are copied to the team
// workspace's keys first, and the account's copies purged after the commit,
// so the public links to them stop working.
func (c *controller) GiveSkillToTeam(ctx context.Context, req entity.GiveSkillToTeamRequest) (*entity.TeamSkill, error) {
	uid, a, err := c.workspaceAccess(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	name, err := c.skillName(req.Name)
	if err != nil {
		return nil, err
	}
	own, err := c.accounts.Get(ctx, uid, name)
	if errors.Is(err, addon.ErrNotFound) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("copy skill file: %w", err)
	}
	if own.Linked {
		return nil, invalid("skill %q is a teammate's, linked into your account; only a skill of your own can be given to a team", name)
	}
	s := teamrepo.Skill{ID: own.ID, Name: own.Name, TeamWorkspaceID: req.TeamWorkspaceID}
	files := make([]teamrepo.SkillFile, len(own.Files))
	var written []string
	for i, f := range own.Files {
		files[i].Path = f.Path
		if err := c.storeSkillBlob(s, &files[i], f.Content); err != nil {
			c.purge(written)
			return nil, fmt.Errorf("copy skill file %s: %w", f.Path, err)
		}
		written = append(written, files[i].StorageID)
	}
	teamID, replaced, err := c.store.GiveSkillToTeam(ctx, a, c.accounts.Delete, uid, s.ID, req.TeamWorkspaceID, files, c.maxSkills())
	if err != nil {
		c.purge(written)
		return nil, c.teamSkillErr(err, name)
	}
	c.PurgeSkillBlobs(replaced)
	c.changed(ctx, entity.CountTeamSkillGive, uid, a.WorkspaceID, teamID, s.ID)
	audit.SuccessFromContext(ctx, teamentity.AuditTeamWorkspaceSkillGive).Str("skill_id", monoflake.ID(s.ID).String()).Str("skill_name", s.Name).
		Str("team_id", monoflake.ID(teamID).String()).Str("team_workspace_id", monoflake.ID(req.TeamWorkspaceID).String()).
		Str("workspace_id", monoflake.ID(a.WorkspaceID).String()).Msg("skill given to a team")
	c.gitSyncChanged(ctx, uid)
	r, err := c.store.GetWorkspaceTeamSkill(ctx, a.WorkspaceID, name)
	if err != nil {
		return nil, err
	}
	t := fromTeamSkillRow(r, false)
	return &t, nil
}

func (c *controller) ListTeamSkills(ctx context.Context, req entity.TeamSkillsRequest) ([]entity.TeamSkill, error) {
	rows, err := c.store.ListTeamWorkspaceSkills(ctx, req.UserID, req.TeamID, req.TeamWorkspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.TeamSkill, len(rows))
	for i, r := range rows {
		out[i] = fromTeamSkillRow(r, false)
	}
	return out, nil
}

// teamSkill is one of the team's skills, for a member.
func (c *controller) teamSkill(ctx context.Context, req entity.TeamSkillsRequest) (entity.TeamSkill, error) {
	r, err := c.store.GetTeamSkill(ctx, req.UserID, req.TeamID, req.SkillID)
	if err != nil {
		return entity.TeamSkill{}, err
	}
	if r.Skill.TeamWorkspaceID != req.TeamWorkspaceID {
		// Another team workspace's: the path names a skill not in it.
		return entity.TeamSkill{}, addon.ErrNotFound
	}
	return fromTeamSkillRow(r, false), nil
}

func (c *controller) GetTeamSkill(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkill, error) {
	t, err := c.teamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	if t, err = c.withFiles(ctx, t); err != nil {
		return nil, err
	}
	return &t, nil
}

func (c *controller) GetTeamSkillFile(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkillFileResponse, error) {
	t, err := c.teamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	return c.teamSkillFile(ctx, t, c.cmpPath(req.Path))
}

// SaveTeamSkillFile writes a file of one of the team's skills, or with no
// SkillID creates one in req.TeamWorkspaceID from its SKILL.md, named by it.
func (c *controller) SaveTeamSkillFile(ctx context.Context, req entity.SaveTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error) {
	a := c.memberAccess(req.TeamSkillsRequest)
	t := entity.TeamSkill{TeamWorkspaceID: req.TeamWorkspaceID}
	name := ""
	if req.SkillID != 0 {
		var err error
		if t, err = c.teamSkill(ctx, req.TeamSkillsRequest); err != nil {
			return nil, err
		}
		name = t.Name
	} else {
		if c.cmpPath(req.Path) != c.rules.FileName {
			return nil, invalid("a new skill starts with its %s", c.rules.FileName)
		}
		fm, err := c.rules.Parse([]byte(req.Content), "")
		if err != nil {
			return nil, invalid("%v", err)
		}
		name = fm.Name
	}
	rs, teamID, created, err := c.writeTeamSkillFile(ctx, a, t, name, c.cmpPath(req.Path), []byte(req.Content), req.Version)
	if err != nil {
		return nil, err
	}
	if created {
		c.changed(ctx, entity.CountTeamSkillCreate, req.UserID, 0, teamID, rs.Skill.ID)
	}
	auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillFileSave, 0, teamID, rs.Skill).Str("path", rs.File.Path).
		Bool("created", created).Msg("team skill file saved")
	c.gitSyncChanged(ctx, req.UserID)
	return rs, nil
}

func (c *controller) DeleteTeamSkillFile(ctx context.Context, req entity.TeamSkillsRequest) (*entity.TeamSkill, error) {
	t, err := c.teamSkill(ctx, req)
	if err != nil {
		return nil, err
	}
	out, err := c.deleteTeamSkillFile(ctx, c.memberAccess(req), t, req.Path)
	if err == nil {
		c.gitSyncChanged(ctx, req.UserID)
	}
	return out, err
}

// DeleteTeamSkill deletes one of the team's skills for every workspace.
func (c *controller) DeleteTeamSkill(ctx context.Context, req entity.TeamSkillsRequest) error {
	t, err := c.teamSkill(ctx, req)
	if err != nil {
		return err
	}
	teamID, storageIDs, err := c.store.DeleteTeamSkill(ctx, c.memberAccess(req), req.SkillID)
	if err != nil {
		return err
	}
	c.purge(storageIDs)
	c.changed(ctx, entity.CountTeamSkillDelete, req.UserID, 0, teamID, req.SkillID)
	auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillDelete, 0, teamID, t).Bool("whole", true).Msg("team skill deleted")
	c.gitSyncChanged(ctx, req.UserID)
	return nil
}

// ImportTeamSkills imports skills from GitHub or GitLab into one of the team's team
// workspaces, as ImportSkills does into an account: a name the team
// workspace has already is skipped unless Overwrite replaces it.
func (c *controller) ImportTeamSkills(ctx context.Context, req entity.ImportTeamSkillsRequest) (*entity.ImportTeamSkillsResponse, error) {
	if c.importSkills == nil {
		return nil, upstream("importing skills is not available on this server")
	}
	if len(req.Skills) > maxImportSelected {
		return nil, invalid("choose at most %d skills in one import", maxImportSelected)
	}
	rows, err := c.store.ListTeamWorkspaceSkills(ctx, req.UserID, req.TeamID, req.TeamWorkspaceID)
	if err != nil {
		return nil, err
	}
	res, err := c.importSkills(ctx, req.UserID, addon.SkillImportRequest{URL: req.URL, Skills: req.Skills, List: req.List})
	if err != nil {
		return nil, err
	}
	owned := make(map[string]teamrepo.SkillRow, len(rows))
	for _, r := range rows {
		owned[r.Name] = r
	}
	out := &entity.ImportTeamSkillsResponse{
		Imported: []entity.TeamSkill{}, Skipped: []entity.SkillImportSkip{},
		SourceRepo: res.Repo, SourceRef: res.Ref, SourceCommit: res.Commit, TooLarge: res.TooLarge,
	}
	for _, sk := range res.Skipped {
		out.Skipped = append(out.Skipped, entity.SkillImportSkip{Name: sk.Name, Path: sk.Path, Reason: sk.Reason})
	}
	for _, cd := range res.Candidates {
		out.Candidates = append(out.Candidates, entity.SkillImportCandidate{Name: cd.Name, Path: cd.Path, SkillBytes: cd.SkillBytes, Reason: cd.Reason})
	}
	a := c.memberAccess(req.TeamSkillsRequest)
	count := newImportCount(req.Progress, res.Skills, func(name string) bool {
		_, taken := owned[name]
		return taken && !req.Overwrite
	})
	for _, sk := range res.Skills {
		existing, taken := owned[sk.Name]
		if taken && !req.Overwrite {
			out.Skipped = append(out.Skipped, entity.SkillImportSkip{Name: sk.Name, Path: sk.Dir, Reason: "the team workspace already has a skill with this name; import again with overwrite to replace it"})
			continue
		}
		saved, err := c.importTeamSkill(ctx, a, req.TeamWorkspaceID, existing, taken, sk, &res, count.stored)
		if err != nil {
			out.Skipped = append(out.Skipped, entity.SkillImportSkip{Name: sk.Name, Path: sk.Dir, Reason: "could not be saved; try the import again: " + c.teamSkillErr(err, sk.Name).Error()})
			continue
		}
		out.Imported = append(out.Imported, saved)
		auditTeamSkill(ctx, teamentity.AuditTeamWorkspaceSkillImport, 0, saved.TeamID, saved).Str("source_repo", res.Repo).
			Bool("replaced", taken).Msg("team skill imported")
	}
	if len(out.Imported) > 0 {
		c.gitSyncChanged(ctx, req.UserID)
	}
	return out, nil
}

func (c *controller) importTeamSkill(ctx context.Context, a teamrepo.SkillAccess, teamWorkspaceID int64, existing teamrepo.SkillRow, taken bool, sk addon.ImportedSkill, res *addon.SkillImport, stored func()) (entity.TeamSkill, error) {
	now := time.Now()
	s := teamrepo.Skill{ID: c.nextID(), CreatedAt: now, UpdatedAt: now, TeamWorkspaceID: teamWorkspaceID, Name: sk.Name, Description: sk.Description,
		SourceType: importSource(res), SourceRepo: res.Repo, SourceRef: res.Ref, SourceCommit: res.Commit, SourcePath: sk.Dir}
	if taken {
		s.ID = existing.ID
	}
	files := make([]teamrepo.SkillFile, 0, len(sk.Files))
	var written []string
	for _, f := range sk.Files {
		row, err := c.storeSkillFile(s, f.Path, f.Content, now)
		if err != nil {
			c.purge(written)
			return entity.TeamSkill{}, err
		}
		written = append(written, row.StorageID)
		files = append(files, row)
		stored()
	}
	var teamID int64
	var dropped []string
	var err error
	if taken {
		s, dropped, err = c.store.ReplaceTeamSkill(ctx, a, s, files)
		teamID = existing.TeamID
	} else {
		s, teamID, err = c.store.CreateTeamSkill(ctx, a, s, files, c.maxSkills())
	}
	if err != nil {
		c.purge(written)
		return entity.TeamSkill{}, err
	}
	c.purge(dropped)
	if !taken {
		c.changed(ctx, entity.CountTeamSkillCreate, a.UserID, 0, teamID, s.ID)
	}
	return entity.TeamSkill{Skill: teamSkillInfo(s), TeamID: teamID, TeamWorkspaceID: teamWorkspaceID, TeamWorkspaceName: existing.TeamWorkspaceName, On: true}, nil
}

// auditTeamSkill starts the audit line of a write to team skill t: its id
// and name, its team and team workspace, and the workspace whose agent or
// owner wrote it, 0 from the team's page. A file's content never goes in
// the trail.
func auditTeamSkill(ctx context.Context, action audit.Action, workspaceID, teamID int64, t entity.TeamSkill) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, action).Str("skill_id", monoflake.ID(t.ID).String()).Str("skill_name", t.Name).
		Str("team_id", monoflake.ID(teamID).String()).Str("team_workspace_id", monoflake.ID(t.TeamWorkspaceID).String())
	if workspaceID != 0 {
		e = e.Str("workspace_id", monoflake.ID(workspaceID).String())
	}
	return e
}
