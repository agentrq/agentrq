// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teams is the Teams add-on: teams of accounts, their invitations
// and activity, the workspaces and Pano docs their members share with them,
// team workspaces with their skills and Git Sync, and team mode, which reads
// a teammate's shared tasks and memory. It is built from the add-on API
// alone; a server built with it imports it for its init.
package teams

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/addons/teams/teamlive"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/addons/teams/teamview"
)

// AddOn is the add-on as it registers. Its team skills' files are kept like
// the server's skills: the migration that handed them over from the
// server's own tables moved their content into this very store.
var AddOn = addon.AddOn{
	Name:      "teams",
	Block:     Block,
	Defaults:  []byte(Defaults),
	Models:    teammodel.Models(),
	Hooks:     teamrepo.Hooks(),
	Check:     check,
	Build:     build,
	Telemetry: telemetry(),
	FilesLike: "skills",
}

func init() { addon.Register(AddOn) }

// build makes the team code on the host: the team rows' store, the
// controllers over it, their routes, and the parts the server reads.
func build(h addon.Host) (addon.Parts, error) {
	cfg, err := load(h.Config)
	if err != nil {
		return addon.Parts{}, err
	}
	store := teamrepo.New(func(ctx context.Context) *gorm.DB { return h.DB(ctx).WithContext(ctx) }, teamrepo.Deps{
		LockUser:          h.LockUser,
		TeamDeleting:      h.Hooks.TeamDeleting,
		MemberLeaving:     h.Hooks.MemberLeaving,
		WorkspaceUnshared: h.Hooks.WorkspaceUnshared,
		PanoDocUnshared:   h.Hooks.PanoDocUnshared,
	})
	live := teamlive.Live{Live: h.Live, Listening: h.Listening, AnyListening: h.AnyListening, LiveTask: h.LiveTask}
	reads := hostReads{h}
	skills := teamskill.New(teamskill.Params{
		Store:          store,
		NextID:         h.NextID,
		Rules:          h.Skills,
		Files:          h.Files,
		ImportSkills:   h.ImportSkills,
		Accounts:       h.AccountSkills,
		GitSyncChanged: h.GitSyncChanged,
		Owner:          skillOwner(h),
		OwnOn:          h.AccountSkills.On,
		Changed:        skillChanged(h, store, live),
		MaxSkills:      cfg.maxSkills,
	})
	git := teamgit.New(teamgit.Params{
		Store:           store,
		NextID:          h.NextID,
		GitTarget:       h.GitTarget,
		GitRepositories: h.GitRepositories,
		GitSyncChanged:  h.GitSyncChanged,
		Count:           h.Count,
	})
	teams := team.New(team.Params{
		Repository:              store,
		IDGen:                   nextID(h.NextID),
		Count:                   h.Count,
		Emit:                    h.Emit,
		Skills:                  skills,
		Accounts:                reads,
		Mail:                    invitationMail(h, cfg),
		BaseURL:                 h.Origin,
		MaxInvitesPerDay:        cfg.MaxInvitesPerDay,
		MaxInvitesPerUserPerDay: cfg.MaxInvitesPerUserPerDay,
		MaxTeamsPerUser:         cfg.MaxTeamsPerUser,
	})
	view := teamview.New(teamview.Params{Teams: teams, Tasks: reads, Reads: reads, Repository: store, Count: h.Count})

	parts := teamparts.Parts(store)
	parts.WorkspaceSkills = teamparts.WorkspaceSkills(func() teamparts.TeamSkills { return skills })
	parts.GitSync = teamparts.GitSync(store, skills.GitFiles, gitSyncPushed(h))
	parts.Routes = teamapi.Routes(teamapi.Params{
		Teams: teams, View: view, Skills: skills, Git: git,
		UserID:       h.UserID,
		Request:      h.Request,
		Audit:        h.Audit,
		AuditRefused: h.AuditRefused,
		SendFile:     h.SendFile,
	})
	w := &worker{h: h, store: store, teams: teams, live: live, sweep: invitationSweep, now: time.Now}
	parts.Start = w.start
	parts.Stop = w.stop
	return parts, nil
}

// invitationMail sends invitations through the host's mail; nil when
// invitations go by link, or the server sends no email, and the inviter is
// then given the link to send.
func invitationMail(h addon.Host, cfg Config) func(ctx context.Context, to, subject, body string) error {
	if !cfg.EmailInvites || h.MailOn == nil || !h.MailOn() {
		return nil
	}
	return h.Mail
}

// telemetry are the team actions Teams counts, under the names the server's
// own team actions had: a team workspace's push under its outcome.
func telemetry() []addon.TelemetryAction {
	out := make([]addon.TelemetryAction, len(teamentity.Telemetry))
	for i, name := range teamentity.Telemetry {
		out[i] = addon.TelemetryAction{Name: name}
		if name == teamentity.CountTeamGitSyncPush {
			out[i].Outcomes = []string{addon.GitPushSuccess, addon.GitPushFailed}
		}
	}
	return out
}
