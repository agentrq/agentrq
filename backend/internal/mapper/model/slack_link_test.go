// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestSlackLinkFromItsRows(t *testing.T) {
	row := model.SlackWorkspaceLink{WorkspaceID: 1, SlackChannelID: "C1", TeamID: "T1", EnterpriseID: new("E1"), AccessToken: "sealed", TokenNonce: "nonce"}
	want := entity.SlackLink{WorkspaceID: 1, ChannelID: "C1", TeamID: "T1", EnterpriseID: row.EnterpriseID, Token: "sealed", TokenNonce: "nonce"}
	if got := FromSlackWorkspaceLinkModelToSlackLinkEntity(row); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	want.UserID = 100
	if got := FromSlackChannelLinkModelToSlackLinkEntity(model.SlackChannelLink{SlackWorkspaceLink: row, UserID: 100}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}
