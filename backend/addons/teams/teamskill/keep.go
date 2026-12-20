// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// keepPlan is the copies one change keeps, as they are planned.
type keepPlan struct {
	c       *controller
	ctx     context.Context
	out     teamrepo.SkillCopies
	written []string
	// files is each team skill's files; became the account skill each
	// owner's copy of a team skill is.
	files  map[int64][]teamrepo.SkillFile
	became map[[2]int64]int64
	// planned is the names of the new copies; owned the ids of the account
	// skills read into out.Names.
	planned map[teamrepo.OwnSkillName]bool
	owned   map[teamrepo.OwnSkillName]int64
}

// KeepTeamSkills plans, for each team skill a workspace of the ending shares
// is opted into, what its owner keeps, on in that workspace: their own skill
// of its name when its files are the same, or else a copy, named
// <name>-<team workspace> when the account has that name already, with its
// SKILL.md changed to match. It gives the step that stores the plan.
func (c *controller) KeepTeamSkills(ctx context.Context, sel teamrepo.SkillsLeaving) (func(tx *gorm.DB, at time.Time) error, []string, error) {
	plan, written, err := c.PlanKeep(ctx, sel)
	if err != nil {
		return nil, nil, err
	}
	return teamrepo.KeepStep(sel, plan, c.accounts), written, nil
}

// PlanKeep plans what KeepTeamSkills keeps, writing the copies' files.
func (c *controller) PlanKeep(ctx context.Context, sel teamrepo.SkillsLeaving) (teamrepo.SkillCopies, []string, error) {
	rows, err := c.store.ListSkillsToKeep(ctx, sel)
	if err != nil {
		return teamrepo.SkillCopies{}, nil, err
	}
	p := &keepPlan{
		c: c, ctx: ctx,
		out:   teamrepo.SkillCopies{Kept: map[teamrepo.KeptSkill]string{}, Names: map[teamrepo.OwnSkillName]string{}},
		files: map[int64][]teamrepo.SkillFile{}, became: map[[2]int64]int64{}, planned: map[teamrepo.OwnSkillName]bool{}, owned: map[teamrepo.OwnSkillName]int64{},
	}
	for _, r := range rows {
		if err := p.keep(r); err != nil {
			c.PurgeSkillBlobs(p.written)
			return teamrepo.SkillCopies{}, nil, err
		}
	}
	return p.out, p.written, nil
}

// PurgeSkillBlobs deletes the account copies' files a change did not keep,
// from the server's skill store.
func (c *controller) PurgeSkillBlobs(keys []string) {
	if c.accounts.Purge != nil {
		c.accounts.Purge(keys)
	}
}

// PurgeTeamSkillBlobs deletes team skill files from the team skills' own
// store.
func (c *controller) PurgeTeamSkillBlobs(keys []string) { c.purge(keys) }

func (c *controller) GitFiles(ctx context.Context, skillID int64) ([]addon.SkillFile, error) {
	files, err := c.store.SkillFiles(ctx, skillID)
	if err != nil {
		return nil, err
	}
	out := make([]addon.SkillFile, 0, len(files))
	for _, f := range files {
		if _, err := c.rules.CleanPath(f.Path); err != nil {
			continue
		}
		content, err := c.files.Load(f.StorageID)
		if err != nil {
			return nil, fmt.Errorf("load %s of team skill %d: %w", f.Path, skillID, err)
		}
		out = append(out, addon.SkillFile{Path: f.Path, Content: content})
	}
	return out, nil
}

// keep plans one workspace's team skill.
func (p *keepPlan) keep(r teamrepo.SkillToKeep) error {
	files, ok := p.files[r.ID]
	if !ok {
		var err error
		if files, err = p.c.store.SkillFiles(p.ctx, r.ID); err != nil {
			return err
		}
		p.files[r.ID] = files
	}
	p.out.Kept[teamrepo.KeptSkill{WorkspaceID: r.KeepWorkspaceID, SkillID: r.ID}] = teamrepo.SkillFileSums(files)
	key := [2]int64{r.KeepUserID, r.ID}
	id, ok := p.became[key]
	if !ok {
		var err error
		if id, err = p.become(r, files); err != nil {
			return err
		}
		p.became[key] = id
	}
	p.out.On = append(p.out.On, teamrepo.KeepOn{UserID: r.KeepUserID, SkillID: id, WorkspaceID: r.KeepWorkspaceID})
	return nil
}

// own is the sums of the owner's skill of that name, as
// SkillCopies.Names holds them, and its id; read once.
func (p *keepPlan) own(userID int64, name string) (string, int64, error) {
	key := teamrepo.OwnSkillName{UserID: userID, Name: name}
	if sums, ok := p.out.Names[key]; ok {
		return sums, p.owned[key], nil
	}
	id, sums, err := p.c.store.OwnSkill(p.ctx, userID, name, p.c.accounts.Sums)
	if err != nil {
		return "", 0, err
	}
	p.out.Names[key], p.owned[key] = sums, id
	return sums, id, nil
}

// free says whether the owner has no skill of that name, and none is
// planned.
func (p *keepPlan) free(userID int64, name string) (bool, error) {
	if p.planned[teamrepo.OwnSkillName{UserID: userID, Name: name}] {
		return false, nil
	}
	sums, _, err := p.own(userID, name)
	return sums == "", err
}

// become is the account skill the owner keeps for team skill r: their own
// of its name and files, or a new copy.
func (p *keepPlan) become(r teamrepo.SkillToKeep, files []teamrepo.SkillFile) (int64, error) {
	sums, id, err := p.own(r.KeepUserID, r.Name)
	if err != nil {
		return 0, err
	}
	if sums == "+"+teamrepo.SkillFileSums(files) {
		return id, nil
	}
	name := r.Name
	if free, err := p.free(r.KeepUserID, name); err != nil || !free {
		if name, err = freeName(r.Name, r.TeamWorkspaceName, p.c.rules.MaxNameLength, func(n string) (bool, error) { return p.free(r.KeepUserID, n) }); err != nil {
			return 0, err
		}
	}
	p.planned[teamrepo.OwnSkillName{UserID: r.KeepUserID, Name: name}] = true

	contents := make([]addon.SkillFile, len(files))
	for i, f := range files {
		content, err := p.c.files.Load(f.StorageID)
		if err != nil {
			return 0, fmt.Errorf("read %s: %w", f.Path, err)
		}
		if name != r.Name && f.Path == p.c.rules.FileName {
			if content, err = p.c.rules.WithName(content, name); err != nil {
				return 0, err
			}
		}
		contents[i] = addon.SkillFile{Path: f.Path, Content: content}
	}
	w, err := p.c.accounts.Write(p.ctx, r.KeepUserID, addon.NewAccountSkill{
		Name: name, Description: r.Description, Files: contents,
		Source: addon.SkillSource{Type: r.SourceType, Repo: r.SourceRepo, Ref: r.SourceRef, Commit: r.SourceCommit, Path: r.SourcePath, LocallyModified: r.LocallyModified},
	})
	if err != nil {
		return 0, err
	}
	p.written = append(p.written, w.Keys...)
	p.out.Skills = append(p.out.Skills, w)
	return w.ID, nil
}

// maxSlugLength is the most of a team workspace's name a renamed copy
// carries.
const maxSlugLength = 24

// freeName is name with place's slug, then a number, after it, as the
// first that free says is free, cut to maxName.
func freeName(name, place string, maxName int, free func(string) (bool, error)) (string, error) {
	slug := nameSlug(place)
	slug = strings.TrimRight(slug[:min(len(slug), maxSlugLength)], "-")
	for n := 1; ; n++ {
		suffix := ""
		switch {
		case slug == "":
			suffix = fmt.Sprintf("-%d", n+1)
		case n == 1:
			suffix = "-" + slug
		default:
			suffix = fmt.Sprintf("-%s-%d", slug, n)
		}
		cut := name[:min(len(name), maxName-len(suffix))]
		candidate := strings.TrimRight(cut, "-") + suffix
		ok, err := free(candidate)
		if err != nil || ok {
			return candidate, err
		}
	}
}

// nameSlug folds a name into the letters, digits and single hyphens a
// skill name allows.
func nameSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
