// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// teamInstall is a link of the workspace T1, orgInstall one of the
// organisation E1.
func teamInstall(t *testing.T) model.SlackWorkspaceLink {
	l := teamLink(t, 42, "T1")
	l.EnterpriseID = new("")
	return l
}

func orgInstall(t *testing.T) model.SlackWorkspaceLink {
	l := teamLink(t, 42, "E1")
	l.EnterpriseID = new("E1")
	return l
}

// gridInstall is a link of the workspace T1, one of the organisation E1's.
func gridInstall(t *testing.T) model.SlackWorkspaceLink {
	l := teamLink(t, 42, "T1")
	l.EnterpriseID = new("E1")
	return l
}

var (
	errAsk          = errors.New("slack unavailable")
	errMissingScope = errors.New("slack: conversation info of C1: missing_scope")
)

// sideCases are the people who may press and answer, and those who may not.
// shared is whether the channel is shared with another organisation.
var sideCases = []struct {
	name    string
	link    func(t *testing.T) model.SlackWorkspaceLink
	team    string // the person's
	shared  bool
	orgTeam []string
	// orgShared is whether workspaces of the organisation share the channel.
	orgShared bool
	askErr    error
	want      bool
}{
	{name: "own workspace, shared channel", link: teamInstall, team: "T1", shared: true, want: true},
	{name: "own workspace, its own channel", link: teamInstall, team: "T1", want: true},
	{name: "the other company", link: teamInstall, team: "T2", shared: true},
	{name: "another workspace of the company, a channel not shared outside", link: gridInstall, team: "T2", orgShared: true, want: true},
	{name: "no workspace named, shared channel", link: teamInstall, team: "", shared: true},
	{name: "no workspace named, a channel not shared", link: teamInstall, team: "", want: true},
	{name: "organisation-wide, a workspace of it", link: orgInstall, team: "T7", shared: true, orgTeam: []string{"T6", "T7"}, want: true},
	{name: "organisation-wide, the other company", link: orgInstall, team: "T2", shared: true, orgTeam: []string{"T6", "T7"}},
	{name: "organisation-wide, its workspaces cannot be read", link: orgInstall, team: "T7", shared: true, askErr: errAsk},
	{name: "organisation-wide, its workspaces cannot be read, a channel not shared", link: orgInstall, team: "T7", orgShared: true, askErr: errAsk, want: true},
	{name: "organisation-wide, no workspace named", link: orgInstall, team: "", shared: true, orgTeam: []string{"T7"}},
}

// told is what a refused person reads: another sentence when Slack could not
// be asked.
func told(askErr error) string {
	if askErr != nil {
		return unchecked
	}
	return otherSide
}

// The two buttons of a task: an approval and a permission.
func TestWhoMayPressAButton(t *testing.T) {
	approve := "task_respond:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":allow"
	permit := "task_permission:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":1:deny"
	for _, tc := range sideCases {
		for kind, id := range []string{approve, permit} {
			t.Run(tc.name+", "+[]string{"task approval", "permission"}[kind], func(t *testing.T) {
				f := newFlowFixture(t)
				f.slack.sharedOutside, f.slack.orgShared, f.slack.orgTeams = tc.shared, tc.orgShared, tc.orgTeam
				f.slack.orgTeamsErr = tc.askErr
				acted := false
				f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
					acted = true
					return &entity.RespondToTaskResponse{}, nil
				}
				f.mcp.verdictFunc = func() { acted = true }
				link := tc.link(t)
				f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
				f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
				f.repo.EXPECT().ListMessages(gomock.Any(), int64(9)).Return(nil, nil).AnyTimes()
				action := SlackBlockAction{ActionID: id, ChannelID: "C1", MessageTS: "2.2", ThreadTS: "1.1", UserID: "U9",
					UserTeam: tc.team, Teams: []string{link.TeamID}, ResponseURL: "https://hooks.slack.com/x"}
				handle := f.controller().HandleTaskApproval
				if id == permit {
					handle = f.controller().HandleMCPPermission
				}
				if err := handle(context.Background(), action); err != nil {
					t.Fatal(err)
				}
				if acted != tc.want {
					t.Errorf("acted %v, want %v", acted, tc.want)
				}
				if tc.want {
					if len(f.slack.responds) != 0 {
						t.Errorf("told %v", f.slack.responds)
					}
					return
				}
				// Told alone, and the message is left as it is.
				if !slices.Equal(f.slack.responds, []string{"https://hooks.slack.com/x 1.1 " + told(tc.askErr)}) || len(f.slack.updates)+len(f.slack.replies)+len(f.slack.posts) != 0 {
					t.Errorf("told %v, changed %v %v %v", f.slack.responds, f.slack.updates, f.slack.replies, f.slack.posts)
				}
			})
		}
	}
}

func TestWhoMayAnswerInAThread(t *testing.T) {
	for _, tc := range sideCases {
		t.Run(tc.name, func(t *testing.T) {
			for server := range 2 {
				f := newFlowFixture(t)
				f.slack.orgTeams, f.slack.orgTeamsErr = tc.orgTeam, tc.askErr
				var replied, pushed bool
				f.crud.replyToTaskFunc = func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
					replied = true
					return &entity.ReplyToTaskResponse{}, nil
				}
				link := tc.link(t)
				p := mention("hi", "1.1")
				p.TeamID, p.ContextEnterpriseID = link.TeamID, *link.EnterpriseID
				p.IsExtSharedChannel, p.Event.UserTeam, p.Event.User = &tc.shared, tc.team, "U9"
				f.expectMentionThread(link, nil)
				f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
				if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil {
					t.Fatal(err)
				}
				pushed = f.mcp.pushed != ""
				if replied != tc.want || pushed != tc.want {
					t.Errorf("server %d: replied %v, told the agent %v; want %v", server, replied, pushed, tc.want)
				}
				want := []string{"C1 U9 1.1 " + told(tc.askErr)}
				if tc.want {
					want = nil
				}
				if !slices.Equal(f.slack.ephemerals, want) || len(f.slack.replies)+len(f.slack.posts) != 0 {
					t.Errorf("told %v, posted %v %v", f.slack.ephemerals, f.slack.replies, f.slack.posts)
				}
				// The event says whether the channel is shared: nothing asks.
				if slices.Contains(f.slack.sideAsked, "info C1") {
					t.Errorf("asked %v", f.slack.sideAsked)
				}
			}
		})
	}
}

// A request that does not say whether the channel is shared is checked with
// Slack, and refused when Slack cannot tell.
func TestOwnSideAsksWhetherTheChannelIsShared(t *testing.T) {
	for _, tc := range []struct {
		name        string
		shared, org bool
		err         error
		want        string
	}{
		{"shared by the organisation's workspaces", false, true, nil, ""},
		{"shared with nobody", false, false, nil, otherSide},
		{"shared", true, false, nil, otherSide},
		{"shared by both", true, true, nil, otherSide},
		{"Slack cannot say", false, false, errAsk, unchecked},
		{"a channel it may not read", false, false, errMissingScope, unreadable},
	} {
		f := newFlowFixture(t)
		f.slack.sharedOutside, f.slack.orgShared, f.slack.sharedOutsideErr = tc.shared, tc.org, tc.err
		if got := f.controller().sideRefusal(context.Background(), teamInstall(t), "xoxb", "C1", "T2", nil); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
		if !slices.Equal(f.slack.sideAsked, []string{"info C1"}) {
			t.Errorf("%s: asked %v", tc.name, f.slack.sideAsked)
		}
	}
}

// A link saved without its team or organisation asks its own token which it
// is before anybody of another workspace is judged by it.
func TestOwnSideLearnsTheLinksTeam(t *testing.T) {
	unknown := func(t *testing.T, team string) model.SlackWorkspaceLink {
		l := teamLink(t, 42, team)
		l.EnterpriseID = nil
		return l
	}
	for _, tc := range []struct {
		name     string
		link     string
		slackSay string // the token's organisation-wide team
		err      error
		want     string
	}{
		{name: "an organisation-wide install", link: "", slackSay: "E1"},
		{name: "the person's own workspace", link: "", slackSay: "T7"},
		{name: "Slack cannot say", link: "", err: errAsk, want: unchecked},
	} {
		f := newFlowFixture(t)
		f.slack.team, f.slack.teamErr, f.slack.orgTeams = tc.slackSay, tc.err, []string{"T7"}
		if tc.err == nil {
			f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), tc.slackSay, tc.slackSay).Return(nil)
		}
		if got := f.controller().sideRefusal(context.Background(), unknown(t, tc.link), "xoxb", "C1", "T7", new(true)); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

// A public channel linked by hand cannot be read: a link that does not know
// its team yet learns it first, or its own people would be refused for good.
func TestOwnSideLearnsTheTeamBeforeReadingTheChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.team, f.slack.sharedOutsideErr = "T7", errMissingScope
	f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), "T7", "T7").Return(nil)
	l := teamLink(t, 42, "")
	l.EnterpriseID = nil
	if got := f.controller().sideRefusal(context.Background(), l, "xoxb", "C1", "T7", nil); got != "" {
		t.Errorf("refused: %q", got)
	}
	if slices.Contains(f.slack.sideAsked, "info C1") {
		t.Errorf("asked %v", f.slack.sideAsked)
	}
}

// An organisation-wide install's own people act without the channel being
// read, which a public channel would refuse.
func TestAnOrganisationsPeopleNeedNoReadOfTheChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.sharedOutsideErr, f.slack.orgTeams = errAsk, []string{"T7"}
	if got := f.controller().sideRefusal(context.Background(), orgInstall(t), "xoxb", "C1", "T7", nil); got != "" {
		t.Errorf("refused: %q", got)
	}
	if slices.Contains(f.slack.sideAsked, "info C1") {
		t.Errorf("asked %v", f.slack.sideAsked)
	}
}

// A press that cannot be answered is still refused.
func TestARefusalThatCannotBeSentChangesNothing(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.sharedOutside, f.slack.respondErr, f.slack.ephemeralErr = true, errAsk, errAsk
	if f.controller().ownSidePressed(context.Background(), teamInstall(t), "xoxb", SlackBlockAction{ChannelID: "C1", UserTeam: "T2"}) {
		t.Error("allowed")
	}
	p := mention("hi", "1.1")
	p.TeamID, p.IsExtSharedChannel, p.Event.UserTeam = "T1", new(true), "T2"
	f.expectMentionThread(teamInstall(t), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil || len(f.slack.ephemerals) != 1 {
		t.Errorf("%v, told %v", err, f.slack.ephemerals)
	}
}

// A channel disconnected between the press and the question reads as shared
// with nobody: the workspace the press names is what is left to go by.
func TestAPressByAnotherCompanyJustAfterADisconnectDoesNotCount(t *testing.T) {
	f := newFlowFixture(t)
	if got := f.controller().sideRefusal(context.Background(), teamInstall(t), "xoxb", "C1", "T2", nil); got != otherSide {
		t.Errorf("told %q", got)
	}
}
