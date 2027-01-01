// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestAudit_SlackChannel(t *testing.T) {
	l := auditCapture(t)
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "u")
	ws := map[string]any{"workspace_id": monoflake.ID(42).String(), "channel": nil}

	f := newFlowFixture(t)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(true, nil)
	if err := f.controller().SetWorkspaceChannel(ctx, entity.SetWorkspaceSlackChannelRequest{WorkspaceID: 42, ChannelID: "C9", ChannelName: "ops", UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspaceSlackChannelUpdate, auditBy(audit.ActorUser, audit.RequestSourceAPI, "u", ws))

	f = newFlowFixture(t)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
	f.repo.EXPECT().DeleteSlackWorkspaceLink(gomock.Any(), int64(42)).Return(nil)
	if err := f.controller().RemoveWorkspaceChannel(ctx, entity.RemoveWorkspaceSlackChannelRequest{WorkspaceID: 42, UserID: "u"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspaceSlackDisconnect, auditBy(audit.ActorUser, audit.RequestSourceAPI, "u", ws))
}

func TestAudit_SlackConnect(t *testing.T) {
	l := auditCapture(t)
	f := newFlowFixture(t)
	f.spends()
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 7, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
	f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), gomock.Any()).Return(true, nil)
	if err := f.controller().ConnectWorkspace(auditCtx(audit.ActorUser, audit.RequestSourceAPI, "u7"), connect42); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspaceSlackConnect, auditBy(audit.ActorUser, audit.RequestSourceAPI, "u7",
		map[string]any{"workspace_id": monoflake.ID(42).String(), "slack_team_id": "T1", "access_token": nil}))
}

// A channel not saved is answered with the error, and not audited.
func TestAudit_SlackChannelNotSaved(t *testing.T) {
	l := auditCapture(t)
	f := newFlowFixture(t)
	failed := errors.New("database unavailable")
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "", false).Return(false, failed)
	if err := f.controller().SetWorkspaceChannel(context.Background(), entity.SetWorkspaceSlackChannelRequest{WorkspaceID: 42, ChannelID: "C9", UserID: "u"}); !errors.Is(err, failed) {
		t.Fatalf("err = %v, want the repository's", err)
	}
	l.none(t)
}
