// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

var errAsk = errors.New("slack unavailable")

// sideCases are the people who may answer and press, and those who may not.
var sideCases = []struct {
	name string
	link func(t *testing.T) model.SlackWorkspaceLink
	team string // the person's, as Slack names it
	// shared is what a message says of its channel being shared with another
	// company; a press says nothing of it.
	shared  *bool
	orgTeam []string
	askErr  error
	answer  bool // may answer
	press   bool // may press
}{
	{name: "own workspace, shared channel", link: teamInstall, team: "T1", shared: new(true), answer: true, press: true},
	{name: "own workspace, its own channel", link: teamInstall, team: "T1", shared: new(false), answer: true, press: true},
	{name: "the other company", link: teamInstall, team: "T2", shared: new(true)},
	{name: "the other company, its channel not shared any more", link: teamInstall, team: "T2", shared: new(false)},
	{name: "another workspace of the company, inside Grid", link: gridInstall, team: "T2", shared: new(false)},
	{name: "no workspace named, shared channel", link: teamInstall, team: "", shared: new(true)},
	{name: "no workspace named, a channel not shared", link: teamInstall, team: "", shared: new(false), answer: true},
	{name: "no workspace named, nothing said of the channel", link: teamInstall, team: ""},
	{name: "organisation-wide, a workspace of it", link: orgInstall, team: "T7", shared: new(true), orgTeam: []string{"T6", "T7"}, answer: true, press: true},
	{name: "organisation-wide, the other company", link: orgInstall, team: "T2", shared: new(true), orgTeam: []string{"T6", "T7"}},
	{name: "organisation-wide, its workspaces cannot be read", link: orgInstall, team: "T7", shared: new(false), askErr: errAsk},
	{name: "organisation-wide, no workspace named, a channel not shared", link: orgInstall, team: "", shared: new(false), answer: true},
}

// told is what a refused person reads: why, and where the task is. Another
// sentence says Slack could not be asked.
func told(askErr error) string {
	why := otherSide
	if askErr != nil {
		why = unchecked
	}
	return why + " <" + (&controller{baseURL: "https://app.agentrq.com"}).taskURL(42, 9) + "|Open the task in AgentRQ>"
}

func TestWhoMayPressAButton(t *testing.T) {
	approve := "task_respond:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":allow"
	permit := "task_permission:" + monoflake.ID(42).String() + ":" + monoflake.ID(9).String() + ":1:deny"
	for _, tc := range sideCases {
		for kind, id := range []string{approve, permit} {
			t.Run(tc.name+", "+[]string{"task approval", "permission"}[kind], func(t *testing.T) {
				f := newFlowFixture(t)
				f.slack.orgTeams = tc.orgTeam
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
				if acted != tc.press {
					t.Errorf("acted %v, want %v", acted, tc.press)
				}
				if tc.press {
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
				p.IsExtSharedChannel, p.Event.UserTeam, p.Event.User = tc.shared, tc.team, "U9"
				f.expectMentionThread(link, nil)
				f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
				if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil {
					t.Fatal(err)
				}
				pushed = f.mcp.pushed != ""
				if replied != tc.answer || pushed != tc.answer {
					t.Errorf("server %d: replied %v, told the agent %v; want %v", server, replied, pushed, tc.answer)
				}
				want := []string{"C1 U9 1.1 " + told(tc.askErr)}
				if tc.answer {
					want = nil
				}
				if !slices.Equal(f.slack.ephemerals, want) || len(f.slack.replies)+len(f.slack.posts) != 0 {
					t.Errorf("told %v, posted %v %v", f.slack.ephemerals, f.slack.replies, f.slack.posts)
				}
			}
		})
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
		{name: "Slack cannot say", link: "", err: errAsk, want: unchecked + " <u|Open the task in AgentRQ>"},
	} {
		f := newFlowFixture(t)
		f.slack.team, f.slack.teamErr, f.slack.orgTeams = tc.slackSay, tc.err, []string{"T7"}
		if tc.err == nil {
			f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), tc.slackSay, tc.slackSay).Return(nil)
		}
		if got := f.controller().sideRefusal(context.Background(), unknown(t, tc.link), "xoxb", "T7", nil, "u"); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

// A press that cannot be answered is still refused.
func TestARefusalThatCannotBeSentChangesNothing(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.respondErr, f.slack.ephemeralErr = errAsk, errAsk
	if f.controller().ownSidePressed(context.Background(), teamInstall(t), "xoxb", SlackBlockAction{ChannelID: "C1", UserTeam: "T2"}, "u") {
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

// The two shapes Slack documents, as they are documented: an app_mention of an
// ordinary channel names no team at all, and a shared channel's message names
// the sender's in user_team.
// https://docs.slack.dev/reference/events/app_mention/
// https://docs.slack.dev/enterprise/developing-for-enterprise-orgs/
func TestTheDocumentedMessageShapes(t *testing.T) {
	const mentioned = `{"token":"XXYYZZ","team_id":"T123ABC456","api_app_id":"A123ABC456",
		"event":{"type":"app_mention","user":"U061F7AUR","text":"<@U0LAN0Z89> is it everything a river should be?",
		"ts":"1515449522.000016","channel":"C123ABC456","event_ts":"1515449522000016"},
		"type":"event_callback","event_id":"Ev123ABC456","event_time":123456789%s}`
	const sent = `{"token":"XXYYZZ","team_id":"T123ABC456","type":"event_callback","is_ext_shared_channel":true,
		"event":{"type":"app_mention","user":"W123ABC456","text":"<@U0LAN0Z89> go","team":"T111AAA111","source_team":"T111AAA111",
		"user_team":"%s","channel":"C123ABC456","ts":"1.2"}}`
	for _, tc := range []struct {
		name, body string
		may        bool
	}{
		// The envelope's flag is Slack's Events API's; the example leaves it out.
		{"an ordinary channel", fmt.Sprintf(mentioned, `,"is_ext_shared_channel":false,"context_team_id":"T123ABC456","context_enterprise_id":null`), true},
		{"a channel shared with another company, no team", fmt.Sprintf(mentioned, `,"is_ext_shared_channel":true`), false},
		{"nothing said of the channel, no team", fmt.Sprintf(mentioned, ""), false},
		{"the sender's team is the connected one", fmt.Sprintf(sent, "T123ABC456"), true},
		{"the sender's team is another, whatever team says", fmt.Sprintf(sent, "T111AAA111"), false},
	} {
		var p SlackEventPayload
		if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		f := newFlowFixture(t)
		link := teamLink(t, 42, "T123ABC456")
		link.EnterpriseID = new("")
		got := f.controller().sideRefusal(context.Background(), link, "xoxb", p.Event.UserTeam, p.IsExtSharedChannel, "u")
		if (got == "") != tc.may {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}
