// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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

// threadTeam is the Slack team a task's thread was posted in, which stays its
// own when the task moves to a workspace linked elsewhere, or not at all. For
// a thread saved without one it is the team of the workspace's link, if that
// is to the thread's channel, and else not known.
func threadTeam(thread model.SlackTaskThread, link model.SlackWorkspaceLink) string {
	if thread.TeamID == "" && link.SlackChannelID == thread.SlackChannelID {
		return link.TeamID
	}
	return thread.TeamID
}

// commandLink is the one of a channel's links a command from teams is for:
// one of its team, or else one that has no team stored. Of several, an
// archived workspace's goes last, then the one the channel was made for goes
// first, then the oldest workspace's. When they are of two accounts and
// nothing tells which is right, it is neither's, and shared is true.
func commandLink(links []model.SlackChannelLink, teams []string) (link model.SlackWorkspaceLink, found, shared bool) {
	own := slackLinksWhere(links, func(l model.SlackChannelLink) bool { return l.TeamID != "" && slices.Contains(teams, l.TeamID) })
	if len(own) == 0 {
		own = slackLinksWhere(links, func(l model.SlackChannelLink) bool { return l.TeamID == "" })
	}
	for _, better := range []func(model.SlackChannelLink) bool{
		func(l model.SlackChannelLink) bool { return l.ArchivedAt == nil },
		func(l model.SlackChannelLink) bool { return l.AutoCreated },
	} {
		if some := slackLinksWhere(own, better); len(some) > 0 {
			own = some
		}
	}
	if len(own) == 0 {
		return link, false, false
	}
	if len(slackLinksWhere(own, func(l model.SlackChannelLink) bool { return l.UserID != own[0].UserID })) > 0 {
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
