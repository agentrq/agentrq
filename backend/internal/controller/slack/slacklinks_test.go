// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

var (
	errTokenRevoked    = errors.New("slack: auth test: token_revoked")
	errAccountInactive = errors.New("slack: post message to C1: account_inactive")
)

// linksOf are the stored links of account 100, as the sweep and the events
// list them.
func linksOf(links ...model.SlackWorkspaceLink) []model.SlackChannelLink {
	out := make([]model.SlackChannelLink, len(links))
	for i, l := range links {
		out[i] = model.SlackChannelLink{SlackWorkspaceLink: l, UserID: 100}
	}
	return out
}

func appEvent(t *testing.T, kind string) SlackEventPayload {
	t.Helper()
	var p SlackEventPayload
	if err := json.Unmarshal([]byte(`{"type":"event_callback","team_id":"T1","event":{"type":"`+kind+`"}}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAnUninstallEventDropsTheDeadLinksOfItsTeam(t *testing.T) {
	for _, kind := range []string{"app_uninstalled", "tokens_revoked"} {
		t.Run(kind, func(t *testing.T) {
			log := auditCapture(t)
			f := newFlowFixture(t)
			f.slack.teamErr = errTokenRevoked
			dead := teamLink(t, 42, "T1")
			other := teamLink(t, 7, "T2")
			unreadable := undecryptableLink(8)
			f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(dead, other, unreadable), nil)
			f.repo.EXPECT().DeleteSlackWorkspaceLinkWithToken(gomock.Any(), int64(42), dead.AccessToken).Return(true, nil)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
			if err := f.controller().HandleSlackEvent(context.Background(), appEvent(t, kind)); err != nil {
				t.Fatal(err)
			}
			log.only(t, audit.WorkspaceSlackDisconnect, map[string]any{
				"workspace_id": monoflake.ID(42).String(), "user_id": monoflake.ID(100).String(), "reason": "token_revoked"})
		})
	}
}

// Slack delivers events late and more than once: the app may be installed
// again by the time one arrives.
func TestAnUninstallEventKeepsALinkWhoseTokenWorks(t *testing.T) {
	for _, answer := range []error{nil, errors.New("slack: auth test: invalid_auth"), context.DeadlineExceeded} {
		f := newFlowFixture(t)
		f.slack.teamErr = answer
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(teamLink(t, 42, "T1")), nil)
		if err := f.controller().HandleSlackEvent(context.Background(), appEvent(t, "app_uninstalled")); err != nil {
			t.Errorf("%v: %v", answer, err)
		}
	}
}

func TestAnUninstallEventThatCannotBeActedOn(t *testing.T) {
	down := errors.New("database unavailable")

	f := newFlowFixture(t)
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, down)
	if err := f.controller().HandleSlackEvent(context.Background(), appEvent(t, "app_uninstalled")); !errors.Is(err, down) {
		t.Errorf("err = %v", err)
	}

	for _, deleted := range []error{down, nil} { // or another instance was first
		log := auditCapture(t)
		f := newFlowFixture(t)
		f.slack.teamErr = errTokenRevoked
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(teamLink(t, 42, "T1")), nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLinkWithToken(gomock.Any(), int64(42), gomock.Any()).Return(false, deleted)
		if err := f.controller().HandleSlackEvent(context.Background(), appEvent(t, "app_uninstalled")); err != nil {
			t.Fatal(err)
		}
		if got := log.buf.String(); got != "" && deleted == nil {
			t.Errorf("audited %s", got)
		}
	}
}

func TestAPostWithADeadTokenDropsTheLink(t *testing.T) {
	for _, answer := range []error{errTokenRevoked, errAccountInactive} {
		f := newFlowFixture(t)
		f.slack.postErr, f.slack.teamErr = answer, answer
		link := authorizedLink(t, 42)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil).Times(2)
		f.repo.EXPECT().DeleteSlackWorkspaceLinkWithToken(gomock.Any(), int64(42), link.AccessToken).Return(true, nil)
		// The line goes without its owner when it cannot be read.
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{}, errNotFound)
		if err := f.controller().OnTaskCreated(context.Background(), entity.Task{ID: 1, WorkspaceID: 42}); !errors.Is(err, answer) {
			t.Errorf("err = %v", err)
		}
	}

	// Gone already: nothing left to drop.
	f := newFlowFixture(t)
	f.slack.postErr = errTokenRevoked
	first := f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound).After(first)
	if err := f.controller().OnTaskCreated(context.Background(), entity.Task{ID: 1, WorkspaceID: 42}); err == nil {
		t.Error("the post's error is kept")
	}
}

func TestDisconnectEndsTheToken(t *testing.T) {
	f := newFlowFixture(t)
	link := authorizedLink(t, 42)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	first := f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(link), nil)
	f.repo.EXPECT().DeleteSlackWorkspaceLink(gomock.Any(), int64(42)).Return(nil).After(first)
	if err := f.controller().RemoveWorkspaceChannel(context.Background(), entity.RemoveWorkspaceSlackChannelRequest{WorkspaceID: 42, UserID: "u7"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.slack.ended, []string{"xoxb-bot"}) {
		t.Errorf("ended %v", f.slack.ended)
	}
}

func TestConnectingToAnotherTeamEndsTheOldToken(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	old := teamLink(t, 42, "T0")
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(old, nil).Times(2)
	f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Return(true, nil)
	saved := teamLink(t, 42, "T1")
	f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(saved), nil)
	if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.slack.ended, []string{"xoxb-bot"}) {
		t.Errorf("ended %v", f.slack.ended)
	}
}

func TestAGoneChannelEndsTheTokenOnlyOfTheLinkThatHadIt(t *testing.T) {
	for channel, want := range map[string]int{"C1": 1, "C_ELSEWHERE": 0} {
		f := newFlowFixture(t)
		f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(linksOf(authorizedLink(t, 42)), nil)
		f.repo.EXPECT().DeleteSlackWorkspaceLinkTo(gomock.Any(), int64(42), channel).Return(nil)
		f.controller().handleSlackError(context.Background(), 42, channel, errChannelNotFound)
		if len(f.slack.ended) != want {
			t.Errorf("%s: ended %v", channel, f.slack.ended)
		}
	}
}
