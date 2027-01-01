// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromSlackWorkspaceLinkModelToSlackLinkEntity is a link with no account: the
// row does not name one.
func FromSlackWorkspaceLinkModelToSlackLinkEntity(m model.SlackWorkspaceLink) entity.SlackLink {
	return entity.SlackLink{
		WorkspaceID:  m.WorkspaceID,
		ChannelID:    m.SlackChannelID,
		TeamID:       m.TeamID,
		EnterpriseID: m.EnterpriseID,
		Token:        m.AccessToken,
		TokenNonce:   m.TokenNonce,
	}
}

// FromSlackChannelLinkModelToSlackLinkEntity is a link with its workspace's
// account.
func FromSlackChannelLinkModelToSlackLinkEntity(m model.SlackChannelLink) entity.SlackLink {
	e := FromSlackWorkspaceLinkModelToSlackLinkEntity(m.SlackWorkspaceLink)
	e.UserID = m.UserID
	return e
}
