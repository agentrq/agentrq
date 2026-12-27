// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// errOtherTeam refuses a button pressed in a Slack team its workspace is not
// linked to.
const errOtherTeam err = "slack: the workspace is linked to another slack team"

// SlackCommand is a slash command, as Slack signed it.
type SlackCommand struct {
	ChannelID string
	Text      string
	// TeamID is the Slack team it was typed in, and EnterpriseID that team's
	// organisation, if it has one: an organisation-wide install is linked by it.
	TeamID       string
	EnterpriseID string
}

// ofTeam reports whether what comes from teams counts for link. A link that
// has no team stored counts for any: only its own thread or button leads
// to it.
func ofTeam(link model.SlackWorkspaceLink, teams []string) bool {
	return link.TeamID == "" || slices.Contains(teams, link.TeamID)
}

// mentionLink is the link a mention in thread counts for: its workspace's, or
// else one that userID, the workspace's account, has on the thread's channel.
// A task that moved to a workspace linked elsewhere, or not at all, leaves its
// thread where it was.
func (c *controller) mentionLink(ctx context.Context, p SlackEventPayload, thread model.SlackTaskThread, userID int64) (model.SlackWorkspaceLink, bool, error) {
	link, err := c.repo.GetSlackWorkspaceLink(ctx, thread.WorkspaceID)
	if err == nil && p.countsFor(link) {
		return link, true, nil
	}
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		return link, false, err
	}
	links, err := c.repo.ListSlackWorkspaceLinksByChannel(ctx, thread.SlackChannelID)
	for _, l := range links {
		if l.UserID == userID && p.countsFor(l.SlackWorkspaceLink) {
			return l.SlackWorkspaceLink, true, nil
		}
	}
	return model.SlackWorkspaceLink{}, false, err
}

// messageLink is the link that can change a message posted in channelID for a
// task: its workspace's, or, as a moved task leaves its messages behind, another
// one its account has on the channel.
func (c *controller) messageLink(ctx context.Context, task entity.Task, channelID string) (model.SlackWorkspaceLink, error) {
	link, err := c.repo.GetSlackWorkspaceLink(ctx, task.WorkspaceID)
	if err != nil && !errors.Is(err, base.ErrNotFound) || err == nil && link.SlackChannelID == channelID {
		return link, err
	}
	links, listErr := c.repo.ListSlackWorkspaceLinksByChannel(ctx, channelID)
	for _, l := range links {
		if l.UserID == task.UserID && l.AccessToken != "" {
			return l.SlackWorkspaceLink, nil
		}
	}
	if err != nil {
		return link, cmp.Or(listErr, err)
	}
	return link, nil
}

// commandLink is the one of a channel's links cmd is for: one of its team. The
// account the channel was made for has it, also while that workspace is
// archived. Of several links, an archived workspace's goes last, then the one
// the channel was made for goes first, then the oldest workspace's. When two
// accounts have linked the channel and nothing tells which is right, it is
// neither's, and shared is true.
func commandLink(links []model.SlackChannelLink, cmd SlackCommand) (link model.SlackWorkspaceLink, found, shared bool) {
	own := slackLinksWhere(links, func(l model.SlackChannelLink) bool {
		return l.TeamID != "" && (l.TeamID == cmd.TeamID || l.TeamID == cmd.EnterpriseID)
	})
	active := func(l model.SlackChannelLink) bool { return l.ArchivedAt == nil }
	made := func(l model.SlackChannelLink) bool { return l.AutoCreated }
	if madeFor := slackLinksWhere(own, made); len(madeFor) > 0 {
		own = slackLinksWhere(own, func(l model.SlackChannelLink) bool {
			return slices.ContainsFunc(madeFor, func(m model.SlackChannelLink) bool { return m.UserID == l.UserID })
		})
	}
	for _, better := range []func(model.SlackChannelLink) bool{active, made} {
		if some := slackLinksWhere(own, better); len(some) > 0 {
			own = some
		}
	}
	switch {
	case len(own) == 0:
		return link, false, false
	case slices.ContainsFunc(own, func(l model.SlackChannelLink) bool { return l.UserID != own[0].UserID }):
		return link, false, true
	}
	return own[0].SlackWorkspaceLink, true, false
}

// noTeam is true of a link saved without its team: an organisation-wide
// install of an older release.
func noTeam(l model.SlackChannelLink) bool { return l.TeamID == "" }

// noOrganisation is true of a link saved before its organisation was kept.
func noOrganisation(l model.SlackChannelLink) bool { return l.EnterpriseID == nil }

// learnDeadline bounds asking Slack for teams: it waits 3 s for the answer to
// a command.
const learnDeadline = 1500 * time.Millisecond

// learnTeams gives the links that are unknown the team and organisation Slack
// says their own token is of, and keeps them; it reports whether it kept any.
func (c *controller) learnTeams(ctx context.Context, links []model.SlackChannelLink, unknown func(model.SlackChannelLink) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, learnDeadline)
	defer cancel()
	var asked sync.WaitGroup
	var kept atomic.Bool
	for i := range links {
		if !unknown(links[i]) {
			continue
		}
		asked.Go(func() {
			defer recovery.Log("[slack] learning a link's team")
			if err := c.learnTeam(ctx, &links[i].SlackWorkspaceLink); err != nil {
				zlog.Warn().Err(err).Int64("workspaceID", links[i].WorkspaceID).Msg("[slack] failed to learn the link's team")
				return
			}
			kept.Store(true)
		})
	}
	asked.Wait()
	return kept.Load()
}

func (c *controller) learnTeam(ctx context.Context, link *model.SlackWorkspaceLink) error {
	token, err := c.keys().Decrypt(link.AccessToken, link.TokenNonce)
	if err != nil {
		return err
	}
	team, organisation, err := c.slack.TeamOf(ctx, token)
	if err != nil {
		return err
	}
	if link.TeamID == "" {
		link.TeamID = team
	}
	link.EnterpriseID = &organisation
	return c.repo.SetSlackWorkspaceTeam(ctx, link.WorkspaceID, link.AccessToken, link.TeamID, organisation)
}

// claimChannel saves the channel for link's workspace, false when another
// account has it. A refusal can come from an organisation that is only not
// known: then it is learnt, and the channel claimed again.
func (c *controller) claimChannel(ctx context.Context, link model.SlackWorkspaceLink, req entity.SetWorkspaceSlackChannelRequest) (bool, error) {
	claim := func() (bool, error) {
		return c.repo.ClaimSlackWorkspaceChannel(ctx, req.WorkspaceID, req.ChannelID, req.ChannelName, req.AutoCreated)
	}
	saved, err := claim()
	if saved || err != nil {
		return saved, err
	}
	links, err := c.repo.ListSlackWorkspaceLinksByChannel(ctx, req.ChannelID)
	if err != nil {
		return false, err
	}
	if !c.learnTeams(ctx, append(links, model.SlackChannelLink{SlackWorkspaceLink: link}), noOrganisation) {
		return false, nil
	}
	return claim()
}

// Only people of the side that connected Slack approve and answer, and that
// takes proof of the person's own workspace: how a channel looks when asked
// about it proves nothing of who acted in it.

// otherSide is what somebody not proven to be of that side is told.
const otherSide = "AgentRQ cannot tell that you belong to the Slack workspace or organisation that connected it, so nothing was done."

// unchecked is what somebody is told when Slack did not answer which
// workspaces are of that side.
const unchecked = "Slack did not answer when AgentRQ asked which workspace you belong to, so nothing was done. Please try again."

// sideDeadline bounds asking Slack which side a person is of.
const sideDeadline = 5 * time.Second

// ownSide reports whether a person of the Slack workspace team may act for
// link: its own workspace, or one an organisation-wide install lists. shared
// is what the signed message from the person says of its channel being shared
// with another company, nil when it says nothing, as a press does. It counts
// only for a message that names no team, which Slack sends of an ordinary
// channel. An error means Slack could not be asked, and the answer is then
// false.
func (c *controller) ownSide(ctx context.Context, link model.SlackWorkspaceLink, token, team string, shared *bool) (bool, error) {
	if team == "" {
		return shared != nil && !*shared, nil
	}
	if team == link.TeamID {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, sideDeadline)
	defer cancel()
	// A link saved without its team or organisation: its own token says.
	var learnErr error
	if link.TeamID == "" || link.EnterpriseID == nil {
		learnErr = c.learnTeam(ctx, &link)
		if team == link.TeamID {
			return true, nil
		}
	}
	// An organisation-wide install is linked by the organisation's id, and its
	// people are of its workspaces.
	if link.EnterpriseID == nil || *link.EnterpriseID != link.TeamID {
		return false, learnErr
	}
	teams, err := c.slack.OrganisationTeams(ctx, token)
	return slices.Contains(teams, team), errors.Join(learnErr, err)
}

// sideRefusal is what a person who may not act is told, with where the task
// is, and "" for one who may.
func (c *controller) sideRefusal(ctx context.Context, link model.SlackWorkspaceLink, token, team string, shared *bool, taskURL string) string {
	may, err := c.ownSide(ctx, link, token, team, shared)
	why := otherSide
	switch {
	case may:
		return ""
	case err != nil:
		zlog.Warn().Err(err).Int64("workspaceID", link.WorkspaceID).Msg("[slack] could not tell which side a person is of")
		why = unchecked
	}
	return why + " <" + taskURL + "|Open the task in AgentRQ>"
}

// ownSidePressed reports whether whoever pressed a button may, and tells them
// alone when not: the message stays as it is.
func (c *controller) ownSidePressed(ctx context.Context, link model.SlackWorkspaceLink, token string, action SlackBlockAction, taskURL string) bool {
	why := c.sideRefusal(ctx, link, token, action.UserTeam, nil, taskURL)
	if why == "" {
		return true
	}
	if err := c.slack.Respond(ctx, action.ResponseURL, action.ThreadTS, why); err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", link.WorkspaceID).Msg("[slack] could not tell a person their press was refused")
	}
	return false
}

func slackLinksWhere(links []model.SlackChannelLink, keep func(model.SlackChannelLink) bool) []model.SlackChannelLink {
	var kept []model.SlackChannelLink
	for _, l := range links {
		if keep(l) {
			kept = append(kept, l)
		}
	}
	return kept
}

// teams are the teams and organisations the event names, and of those the
// organisations.
func (p SlackEventPayload) teams() (teams, orgs []string) {
	teams = []string{p.TeamID, p.ContextTeamID, p.ContextEnterpriseID}
	orgs = []string{p.ContextEnterpriseID}
	for _, a := range p.Authorizations {
		teams = append(teams, a.TeamID, a.EnterpriseID)
		orgs = append(orgs, a.EnterpriseID)
	}
	return teams, orgs
}

// countsFor reports whether the event counts for link: it names the link's
// team, or it comes from a channel that team shares with another and mentions
// the link's own bot. Slack sends such an event once, naming only one of the
// teams the app is installed in.
func (p SlackEventPayload) countsFor(link model.SlackWorkspaceLink) bool {
	teams, orgs := p.teams()
	if ofTeam(link, teams) {
		return true
	}
	// Shared with another organisation, or between teams of the link's own.
	shared := p.IsExtSharedChannel != nil && *p.IsExtSharedChannel || slices.ContainsFunc(orgs, func(org string) bool {
		return org != "" && (link.EnterpriseID == nil || *link.EnterpriseID == org)
	})
	return shared && link.BotUserID != "" && strings.Contains(p.Event.Text, "<@"+link.BotUserID+">")
}
