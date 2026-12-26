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

// commandLink is the one of a channel's links a command from teams is for. Of
// two of its team, the one the channel was made for goes first, then the
// oldest workspace's; when they are of two accounts and nothing tells which is
// right, it is neither's, and shared is true. A link with no team stored
// counts only while it is alone on the channel.
func commandLink(links []model.SlackChannelLink, teams []string) (link model.SlackWorkspaceLink, found, shared bool) {
	var own, made []model.SlackChannelLink
	for _, l := range links {
		if l.TeamID == "" && len(links) > 1 || !ofTeam(l.SlackWorkspaceLink, teams) {
			continue
		}
		own = append(own, l)
		if l.AutoCreated {
			made = append(made, l)
		}
	}
	if len(made) > 0 {
		own = made
	}
	if len(own) == 0 {
		return link, false, false
	}
	for _, l := range own {
		if l.UserID != own[0].UserID {
			return link, false, true
		}
	}
	return own[0].SlackWorkspaceLink, true, false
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
