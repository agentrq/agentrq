// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// errOtherTeam refuses a button pressed in a Slack team its workspace is not
// linked to.
const errOtherTeam err = "slack: the workspace is linked to another slack team"

// SlackCommand is a slash command, as Slack signed it.
type SlackCommand struct {
	ChannelID string
	Text      string
	// Teams are the ids the request names its Slack team by: the team, and
	// its organisation, whose id an organisation-wide install is linked by.
	Teams []string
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

// commandLink is the one of a channel's links a command from teams is for:
// one of its team, or else one that has no team stored. Of several, an
// archived workspace's goes last, then the one the channel was made for goes
// first, then the oldest workspace's. When two accounts have linked the
// channel and nothing tells which is right, it is neither's, and shared is
// true.
func commandLink(links []model.SlackChannelLink, teams []string) (link model.SlackWorkspaceLink, found, shared bool) {
	own := slackLinksWhere(links, func(l model.SlackChannelLink) bool { return l.TeamID != "" && slices.Contains(teams, l.TeamID) })
	rivals := own
	if len(own) == 0 {
		own = slackLinksWhere(links, func(l model.SlackChannelLink) bool { return l.TeamID == "" })
		rivals = links // whichever team the link is of, it may not be this one
	}
	if len(own) == 0 {
		return link, false, false
	}
	active := func(l model.SlackChannelLink) bool { return l.ArchivedAt == nil }
	made := func(l model.SlackChannelLink) bool { return l.AutoCreated }
	for _, better := range []func(model.SlackChannelLink) bool{active, made} {
		if some := slackLinksWhere(own, better); len(some) > 0 {
			own = some
			rivals = slackLinksWhere(rivals, better)
		}
	}
	if slices.ContainsFunc(rivals, func(l model.SlackChannelLink) bool { return l.UserID != own[0].UserID }) {
		return link, false, true
	}
	return own[0].SlackWorkspaceLink, true, false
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

// countsFor reports whether the event counts for link: it names the link's
// team, or it comes from a channel shared with another organisation and
// mentions the link's own bot. Slack sends such an event once, naming only
// one of the teams the app is installed in.
func (p SlackEventPayload) countsFor(link model.SlackWorkspaceLink) bool {
	teams := []string{p.TeamID, p.ContextTeamID, p.ContextEnterpriseID}
	for _, a := range p.Authorizations {
		teams = append(teams, a.TeamID, a.EnterpriseID)
	}
	return ofTeam(link, teams) ||
		p.IsExtSharedChannel && link.BotUserID != "" && strings.Contains(p.Event.Text, "<@"+link.BotUserID+">")
}
