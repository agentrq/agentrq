// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// teamLink is authorizedLink in a Slack team.
func teamLink(t *testing.T, workspaceID int64, team string) model.SlackWorkspaceLink {
	t.Helper()
	link := authorizedLink(t, workspaceID)
	link.TeamID = team
	return link
}

// channelLink is workspace id of account's, linked in team.
func channelLink(id, account int64, team string, auto bool) model.SlackChannelLink {
	return model.SlackChannelLink{UserID: account, SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: id, TeamID: team, AutoCreated: auto}}
}

// A command goes to the link of its own team, whoever else is linked to the
// channel, and to nobody's when two accounts may own it.
func TestCommandLink(t *testing.T) {
	link := channelLink
	archived := func(l model.SlackChannelLink) model.SlackChannelLink { l.ArchivedAt = new(time.Time); return l }
	const shared = -1
	for _, tc := range []struct {
		name  string
		links []model.SlackChannelLink
		teams []string
		want  int64 // 0 for none
	}{
		{"no link", nil, []string{"T1", ""}, 0},
		{"its team's", []model.SlackChannelLink{link(1, 7, "T1", false)}, []string{"T1", ""}, 1},
		{"another team's", []model.SlackChannelLink{link(1, 7, "T2", false)}, []string{"T1", ""}, 0},
		{"two teams share the channel", []model.SlackChannelLink{link(1, 7, "T2", true), link(2, 8, "T1", false)}, []string{"T1", ""}, 2},
		{"another team of the organisation", []model.SlackChannelLink{link(1, 7, "T2", false)}, []string{"T1", "E1"}, 0},
		{"an organisation-wide install", []model.SlackChannelLink{link(1, 7, "E1", false)}, []string{"T1", "E1"}, 1},
		{"an organisation-wide install and another account's team", []model.SlackChannelLink{link(1, 7, "E1", false), link(2, 8, "T1", false)}, []string{"T1", "E1"}, shared},
		{"one team, the channel made for the younger", []model.SlackChannelLink{link(1, 7, "T1", false), link(2, 8, "T1", true)}, []string{"T1", ""}, 2},
		{"one team, two accounts, both by hand", []model.SlackChannelLink{link(1, 7, "T1", false), link(2, 8, "T1", false)}, []string{"T1", ""}, shared},
		{"one team, one account, both by hand", []model.SlackChannelLink{link(1, 7, "T1", false), link(2, 7, "T1", false)}, []string{"T1", ""}, 1},
		{"no team stored, beside its team's", []model.SlackChannelLink{link(1, 7, "", false), link(2, 8, "T2", false)}, []string{"T2", ""}, 2},
		{"a request that names no team", []model.SlackChannelLink{link(1, 7, "T2", false)}, []string{"", ""}, 0},
		{"another account's archived workspace", []model.SlackChannelLink{archived(link(1, 7, "T1", false)), link(2, 8, "T1", false)}, []string{"T1", ""}, 2},
		{"the channel made for another account's archived workspace", []model.SlackChannelLink{archived(link(1, 7, "T1", true)), link(2, 8, "T1", false)}, []string{"T1", ""}, 1},
		{"the channel made for an archived workspace of the account", []model.SlackChannelLink{archived(link(1, 7, "T1", true)), link(2, 7, "T1", false)}, []string{"T1", ""}, 2},
		{"made for two accounts, one archived", []model.SlackChannelLink{archived(link(1, 7, "T1", true)), link(2, 8, "T1", true)}, []string{"T1", ""}, 2},
		{"no team stored", []model.SlackChannelLink{link(1, 7, "", true)}, []string{"T1", "E1"}, 0},
		{"a request that names no team, and no team stored", []model.SlackChannelLink{link(1, 7, "", true)}, []string{"", ""}, 0},
		{"only an archived workspace", []model.SlackChannelLink{archived(link(1, 7, "T1", false))}, []string{"T1", ""}, 1},
	} {
		got, found, both := commandLink(tc.links, SlackCommand{TeamID: tc.teams[0], EnterpriseID: tc.teams[1]})
		if found != (tc.want > 0) || both != (tc.want == shared) || found && got.WorkspaceID != tc.want {
			t.Errorf("%s: %d, found %v, shared %v; want %d", tc.name, got.WorkspaceID, found, both, tc.want)
		}
	}
}

func TestHandleSlashCommandInAChannelOfTwoAccounts(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.createTaskFunc = func(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
		t.Error("a task was made")
		return nil, nil
	}
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{channelLink(1, 7, "T1", false), channelLink(2, 8, "T1", false)}, nil)
	msg, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship", TeamID: "T1"})
	if err != nil || !ephemeral || !strings.Contains(msg, "no task was created") {
		t.Errorf("answered %q, %v, %v", msg, ephemeral, err)
	}
}

// A link saved without its team gets the one Slack says its token is of, and
// then counts for that team alone; one whose team is not learnt makes no task
// and says what to do.
func TestHandleSlashCommandLearnsTheTeam(t *testing.T) {
	down := errors.New("unavailable")
	for _, tc := range []struct {
		name            string
		team            string // Slack's answer
		teamErr, setErr error
		noToken         bool
		wantTask        bool
		says            string
	}{
		{"its own", "E1", nil, nil, false, true, "created"},
		{"another", "E2", nil, nil, false, false, "not connected"},
		{"Slack does not say", "", down, nil, false, false, "connect Slack again"},
		{"it cannot be kept", "E1", nil, down, false, true, "created"},
		{"no token", "E1", nil, nil, true, false, "connect Slack again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.team, f.slack.teamErr = tc.team, tc.teamErr
			made := false
			f.crud.createTaskFunc = func(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
				made = true
				return nil, nil
			}
			link := teamLink(t, 42, "")
			if tc.noToken {
				link.AccessToken = ""
			}
			f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{UserID: 100, SlackWorkspaceLink: link}}, nil)
			f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), tc.team, tc.team).Return(tc.setErr).MaxTimes(1)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil).MaxTimes(1)
			msg, _, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship", TeamID: "T1", EnterpriseID: "E1"})
			if err != nil || made != tc.wantTask || !strings.Contains(msg, tc.says) {
				t.Errorf("made %v, answered %q, %v", made, msg, err)
			}
		})
	}
}

func TestHandleSlashCommandOfAnotherTeamMakesNoTask(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.createTaskFunc = func(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
		t.Error("a task was made")
		return nil, nil
	}
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 42, TeamID: "T1"}}}, nil)
	_, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship", TeamID: "T2"})
	if err != nil || !ephemeral {
		t.Errorf("answered ephemeral %v, %v", ephemeral, err)
	}

	down := errors.New("database unavailable")
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return(nil, down)
	if _, _, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship"}); !errors.Is(err, down) {
		t.Errorf("a failed read: %v", err)
	}
}

// A mention counts for the task's workspace when the event Slack signed
// names its team, in any of the places Slack names one.
func TestHandleSlackEventCountsForItsOwnTeam(t *testing.T) {
	for _, tc := range []struct {
		name, envelope, team string
		want                 bool
	}{
		{"the team", `{"team_id":"T1"}`, "T1", true},
		{"another team", `{"team_id":"T2","context_team_id":"T2","authorizations":[{"team_id":"T2","enterprise_id":null}]}`, "T1", false},
		{"no team at all", `{}`, "T1", false},
		{"the install", `{"team_id":"T2","authorizations":[{"team_id":"T1"}]}`, "T1", true},
		{"the context", `{"team_id":"T2","context_team_id":"T1"}`, "T1", true},
		{"the organisation", `{"team_id":"T2","context_enterprise_id":"E1"}`, "E1", true},
		{"the install's organisation", `{"team_id":"T2","authorizations":[{"team_id":null,"enterprise_id":"E1"}]}`, "E1", true},
		{"a shared channel, its own bot", `{"team_id":"T2","is_ext_shared_channel":true,"event":{"text":"<@B1> hi","user_team":"T1"}}`, "T1", true},
		{"a shared channel, the other side, its own bot", `{"team_id":"T2","is_ext_shared_channel":true,"event":{"text":"<@B1> hi","user_team":"T2"}}`, "T1", false},
		{"a shared channel, another bot", `{"team_id":"T2","is_ext_shared_channel":true,"event":{"text":"<@B2> hi"}}`, "T1", false},
		{"shared inside the organisation, its own bot", `{"team_id":"T2","context_enterprise_id":"E1","event":{"text":"<@B1> hi"}}`, "T1", true},
		{"shared inside the organisation, another bot", `{"team_id":"T2","context_enterprise_id":"E1","event":{"text":"<@B2> hi"}}`, "T1", false},
		{"another organisation, its own bot", `{"team_id":"T2","authorizations":[{"team_id":"T2","enterprise_id":"E2"}],"event":{"text":"<@B1> hi"}}`, "T1", false},
		{"its own bot, not a shared channel", `{"team_id":"T2","event":{"text":"<@B1> hi"}}`, "T1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlowFixture(t)
			replied := false
			f.crud.replyToTaskFunc = func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
				replied = true
				return &entity.ReplyToTaskResponse{}, nil
			}
			p := mention("hi", "1.1")
			p.TeamID = "" // the envelope alone names the teams
			if err := json.Unmarshal([]byte(tc.envelope), &p); err != nil {
				t.Fatal(err)
			}
			link := teamLink(t, 42, tc.team)
			link.BotUserID, link.EnterpriseID = "B1", new("E1")
			f.expectMentionThread(link, nil)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
			f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{UserID: 100, SlackWorkspaceLink: link}}, nil).MaxTimes(1)
			if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil || replied != tc.want {
				t.Errorf("replied %v, %v; want %v", replied, err, tc.want)
			}
		})
	}
}

// The thread of a task that moved is answered through a link its account still
// has on the thread's channel, with that link's bot. Without one, as after a
// disconnect, nothing in the thread counts.
func TestHandleSlackEventInAThreadOfAnotherLink(t *testing.T) {
	down := errors.New("database unavailable")
	at := func(account int64, team, bot string) model.SlackChannelLink {
		l := channelLink(7, account, team, true)
		l.SlackChannelID, l.BotUserID = "C1", bot
		return l
	}
	for _, tc := range []struct {
		name    string
		own     string // the team of the workspace's link, or none
		linkErr error
		links   []model.SlackChannelLink
		listErr error
		want    error
		replied bool
	}{
		{"the account's link", "T2", nil, []model.SlackChannelLink{at(100, "T1", "B1")}, nil, nil, true},
		{"the account's link, the workspace has none", "", base.ErrNotFound, []model.SlackChannelLink{at(100, "T1", "B1")}, nil, nil, true},
		{"another account's link", "", base.ErrNotFound, []model.SlackChannelLink{at(8, "T1", "B1")}, nil, nil, false},
		{"the account's link of another team", "", base.ErrNotFound, []model.SlackChannelLink{at(100, "T3", "B1")}, nil, nil, false},
		{"disconnected", "", base.ErrNotFound, nil, nil, nil, false},
		{"the links cannot be read", "", base.ErrNotFound, nil, down, down, false},
		{"the link cannot be read", "", down, nil, nil, down, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlowFixture(t)
			text := ""
			f.crud.replyToTaskFunc = func(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
				text = req.Text
				return &entity.ReplyToTaskResponse{}, nil
			}
			f.expectMentionThread(model.SlackWorkspaceLink{WorkspaceID: 42, TeamID: tc.own, BotUserID: "B2"}, tc.linkErr)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
			f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return(tc.links, tc.listErr).MaxTimes(1)
			p := mention("<@B1> go on", "1.1")
			p.TeamID = "T1"
			err := f.controller().HandleSlackEvent(context.Background(), p)
			if !errors.Is(err, tc.want) || (text != "") != tc.replied || tc.replied && strings.TrimSpace(text) != "go on" {
				t.Errorf("replied %q, %v", text, err)
			}
		})
	}
}

// A button pressed in another team changes nothing, in AgentRQ or in Slack.
func TestAButtonCountsForItsOwnTeam(t *testing.T) {
	ws, task := monoflake.ID(42).String(), monoflake.ID(9).String()
	for name, press := range map[string]func(*controller, SlackBlockAction) error{
		"task_respond:" + ws + ":" + task + ":allow": func(c *controller, a SlackBlockAction) error {
			return c.HandleTaskApproval(context.Background(), a)
		},
		"task_permission:" + ws + ":" + task + ":R1:allow": func(c *controller, a SlackBlockAction) error {
			return c.HandleMCPPermission(context.Background(), a)
		},
	} {
		f := newFlowFixture(t)
		f.crud.respondToTaskFunc = func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
			t.Errorf("%s: applied", name)
			return nil, nil
		}
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
		err := press(f.controller(), SlackBlockAction{ActionID: name, ChannelID: "C1", Teams: []string{"T2", ""}, ResponseURL: "https://hooks.slack.com/actions/x"})
		if !errors.Is(err, errOtherTeam) || err.Error() != string(errOtherTeam) || len(f.slack.updates) != 0 || len(f.slack.responds) != 0 {
			t.Errorf("%s: %v, updates %v, responds %v", name, err, f.slack.updates, f.slack.responds)
		}
	}
}

// The channel another account has in this Slack team is refused; the one the
// workspace has already is saved, whoever else has it.
func TestSetWorkspaceChannelAnotherAccountHas(t *testing.T) {
	req := entity.SetWorkspaceSlackChannelRequest{WorkspaceID: 42, ChannelID: "C9", ChannelName: "ops", UserID: "u"}
	down := errors.New("database unavailable")
	for _, tc := range []struct {
		claimed   bool
		err, want error
	}{{false, nil, entity.ErrSlackChannelTaken}, {false, down, down}} {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
		f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(tc.claimed, tc.err)
		known := channelLink(7, 8, "T1", false)
		known.EnterpriseID = new("")
		f.slack.teamErr = down
		f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C9").Return([]model.SlackChannelLink{known}, nil).MaxTimes(1)
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, tc.want) {
			t.Errorf("err = %v, want %v", err, tc.want)
		}
	}

	f := newFlowFixture(t)
	link := teamLink(t, 42, "T1")
	link.AutoCreated = true
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	// A new name; still the channel made for it.
	f.repo.EXPECT().SetSlackWorkspaceChannel(gomock.Any(), int64(42), "C1", "ops", true).Return(nil)
	req.ChannelID = "C1"
	if err := f.controller().SetWorkspaceChannel(context.Background(), req); err != nil {
		t.Errorf("the channel it has: %v", err)
	}
}

// A refusal because an organisation is not known is asked again once Slack has
// said which it is, of the links there and of the workspace's own.
func TestSetWorkspaceChannelLearnsTheOrganisation(t *testing.T) {
	req := entity.SetWorkspaceSlackChannelRequest{WorkspaceID: 42, ChannelID: "C9", ChannelName: "ops", UserID: "u"}
	f := newFlowFixture(t)
	f.slack.team = "E1"
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
	gomock.InOrder(
		f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(false, nil),
		f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C9").Return([]model.SlackChannelLink{{UserID: 8, SlackWorkspaceLink: teamLink(t, 7, "T2")}}, nil),
		f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(true, nil),
	)
	f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), "T1", "E1").Return(nil)
	f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(7), gomock.Any(), "T2", "E1").Return(nil)
	if err := f.controller().SetWorkspaceChannel(context.Background(), req); err != nil {
		t.Errorf("err = %v", err)
	}

	f = newFlowFixture(t)
	down := errors.New("database unavailable")
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T1"), nil)
	f.repo.EXPECT().ClaimSlackWorkspaceChannel(gomock.Any(), int64(42), "C9", "ops", false).Return(false, nil)
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C9").Return(nil, down)
	if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, down) {
		t.Errorf("a failed read: %v", err)
	}
}

// A link that moves to another Slack team keeps its channel, unless another
// account has it there: then a channel is made for it. One left from an
// earlier install, which another account has linked since, is not taken back.
func TestConnectWorkspaceNeverTakesAnotherAccountsChannel(t *testing.T) {
	for _, tc := range []struct {
		name    string
		link    model.SlackWorkspaceLink
		claims  []bool // each claim's answer
		creates int
		want    string
	}{
		{"moved, its channel free", teamLink(t, 42, "T0"), []bool{true}, 0, "C1"},
		{"moved, its channel taken", teamLink(t, 42, "T0"), []bool{false, true}, 1, "C_NEW"},
		{"new, the channel of its name taken", model.SlackWorkspaceLink{WorkspaceID: 42}, []bool{false, true}, 2, "C_NEW"},
	} {
		f := newFlowFixture(t)
		f.spends()
		f.slack.createID = "C_NEW"
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: strings.Repeat("long ", 20)}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(tc.link, nil)
		var claims []model.SlackWorkspaceLink
		claim := func(l model.SlackWorkspaceLink) (bool, error) {
			claims = append(claims, l)
			return tc.claims[len(claims)-1], nil
		}
		if tc.link.AccessToken == "" {
			f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Times(len(tc.claims)).
				DoAndReturn(func(_ context.Context, l model.SlackWorkspaceLink) (bool, error) { return claim(l) })
		} else {
			f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), tc.link).Times(len(tc.claims)).
				DoAndReturn(func(_ context.Context, l, _ model.SlackWorkspaceLink) (bool, error) { return claim(l) })
		}
		if tc.link.AccessToken != "" { // the token it moved from
			f.repo.EXPECT().ListSlackWorkspaceLinks(gomock.Any()).Return(nil, nil)
		}
		if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		saved := claims[len(claims)-1]
		if saved.TeamID != "T1" || saved.SlackChannelID != tc.want || saved.AutoCreated != (tc.creates > 0) || len(f.slack.creates) != tc.creates {
			t.Errorf("%s: saved %+v, creates %v", tc.name, saved, f.slack.creates)
		}
		if tc.creates == 2 && (f.slack.creates[0] == f.slack.creates[1] || len(saved.SlackChannelName) > 80) {
			t.Errorf("%s: asked for %v", tc.name, f.slack.creates)
		}
		if invited := len(f.slack.invites); invited != min(tc.creates, 1) {
			t.Errorf("%s: %d invites", tc.name, invited)
		}
	}
}

// The cluster's lookup finds the command's account by the rule the
// controller runs it by.
func TestAccountsCommandIsOfItsOwnTeam(t *testing.T) {
	f := newFlowFixture(t)
	links := []model.SlackChannelLink{channelLink(1, 7, "T2", false), channelLink(42, 100, "T1", false)}
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return(links, nil).Times(2)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	a := Accounts{Repository: f.repo}
	if got, err := a.Command(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T1"}); got != 100 || err != nil {
		t.Errorf("its own team's: %d, %v", got, err)
	}
	if got, err := a.Command(context.Background(), SlackCommand{ChannelID: "C1", TeamID: "T3"}); got != 0 || err != nil {
		t.Errorf("another team's: %d, %v", got, err)
	}

	// A link whose team is not known: its account's instance learns it.
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C2").Return([]model.SlackChannelLink{channelLink(42, 100, "", false)}, nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if got, err := a.Command(context.Background(), SlackCommand{ChannelID: "C2", TeamID: "T1"}); got != 100 || err != nil {
		t.Errorf("a team not known: %d, %v", got, err)
	}
}
