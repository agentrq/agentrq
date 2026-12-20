// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// ErrTeamSkillsChanged is a copy of the team skills a person is losing that
// no longer matches them, or their own skills' names: plan it again.
const ErrTeamSkillsChanged = teamrepo.ErrSkillsChanged

// TeamSkillsLeaving names the shares about to end: every one of a team's,
// with UserID one member's, with WorkspaceID one workspace's.
type TeamSkillsLeaving = teamrepo.SkillsLeaving

type (
	// KeptTeamSkill is one workspace's use of one team skill.
	KeptTeamSkill = teamrepo.KeptSkill
	// OwnSkillName is one of an account's skill names.
	OwnSkillName = teamrepo.OwnSkillName
)

// TeamSkillToKeep is a team skill a workspace whose share is ending is opted
// into: its owner keeps a copy, on in that workspace.
type TeamSkillToKeep struct {
	model.Skill       `gorm:"embedded"`
	TeamWorkspaceName string
	KeepWorkspaceID   int64
	KeepUserID        int64
}

// TeamSkillCopies is what the people losing team skills keep, and what it
// was planned from, which the change checks again under the team's lock,
// in the server's own rows. The Teams add-on plans and keeps its own,
// teamrepo.SkillCopies, through the server's account skills; KeepStep keeps
// these the same way. The zero value keeps nothing, and fits only when
// nothing is to be kept.
type TeamSkillCopies struct {
	// Kept is every team skill kept, by workspace, with its SkillFileSums.
	Kept map[KeptTeamSkill]string
	// Names is every account skill name the plan relied on, with its
	// skill's OwnSkillSums, or "" for a name the account did not have.
	Names map[OwnSkillName]string
	// Skills and Files are the new account skills, their blobs written.
	Skills []model.Skill
	Files  []model.SkillFile
	// On turns each kept skill, new or the account's own, on in its workspace.
	On []model.WorkspaceSkill
}

// KeepStep is the step of a change that ends the shares sel names which
// keeps copies, run in the change's transaction at the change's time:
// teamrepo.KeepStep, over the server's account skill rows.
func KeepStep(sel TeamSkillsLeaving, copies TeamSkillCopies) func(tx *gorm.DB, at time.Time) error {
	c := teamrepo.SkillCopies{Kept: copies.Kept, Names: copies.Names}
	files := map[int64][]model.SkillFile{}
	for _, f := range copies.Files {
		files[f.SkillID] = append(files[f.SkillID], f)
	}
	for _, s := range copies.Skills {
		c.Skills = append(c.Skills, addon.WrittenSkill{ID: s.ID, Rows: keptCopy{skill: s, files: files[s.ID]}})
	}
	ids := map[teamrepo.KeepOn]int64{}
	for _, on := range copies.On {
		k := teamrepo.KeepOn{UserID: on.UserID, SkillID: on.SkillID, WorkspaceID: on.WorkspaceID}
		c.On, ids[k] = append(c.On, k), on.ID
	}
	return teamrepo.KeepStep(sel, c, addon.AccountSkills{
		Sums: AccountSkillSums,
		Create: func(tx *gorm.DB, w addon.WrittenSkill) error {
			rows := w.Rows.(keptCopy)
			err := CreateAccountSkills(tx, []model.Skill{rows.skill}, rows.files)
			if errors.Is(err, ErrSkillNameTaken) {
				return addon.ErrSkillNameTaken
			}
			return err
		},
		TurnOn: func(tx *gorm.DB, userID, skillID, workspaceID int64) error {
			k := teamrepo.KeepOn{UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}
			return TurnOnAccountSkills(tx, []model.WorkspaceSkill{{ID: ids[k], UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}})
		},
	})
}

// keptCopy is a new account skill of a TeamSkillCopies, with its files.
type keptCopy struct {
	skill model.Skill
	files []model.SkillFile
}

// SkillFileSums is a skill's files by path and content, in one string: two
// skills are the same when theirs are equal. teamrepo.SkillFileSums is the
// same for its rows.
func SkillFileSums(files []model.SkillFile) string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = f.Path + "\x00" + f.SHA256
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// OwnSkillSums is an account skill's SkillFileSums, told apart from a name
// the account does not have; a link to a teammate's skill has no files, and
// so is never the same as a team skill.
func OwnSkillSums(s model.Skill, files []model.SkillFile) string {
	if s.LinkedSkillID != 0 {
		return "link"
	}
	return "+" + SkillFileSums(files)
}

// ListTeamSkillsToKeep forwards to teamrepo.
func (r *repository) ListTeamSkillsToKeep(ctx context.Context, sel TeamSkillsLeaving) ([]TeamSkillToKeep, error) {
	rows, err := r.teams.ListSkillsToKeep(ctx, sel)
	if err != nil {
		return nil, err
	}
	out := make([]TeamSkillToKeep, len(rows))
	for i, row := range rows {
		out[i] = TeamSkillToKeep{Skill: model.Skill(row.Skill), TeamWorkspaceName: row.TeamWorkspaceName, KeepWorkspaceID: row.KeepWorkspaceID, KeepUserID: row.KeepUserID}
	}
	return out, nil
}
