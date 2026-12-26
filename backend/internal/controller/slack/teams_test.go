// Copyright 2026 Contextual, Inc. https://agentrq.com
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
		{"no team stored, alone", []model.SlackChannelLink{link(1, 7, "", false)}, []string{"T1", ""}, 1},
		{"no team stored, one account's", []model.SlackChannelLink{link(1, 7, "", false), link(2, 7, "", false)}, []string{"T1", ""}, 1},
		{"no team stored, two accounts'", []model.SlackChannelLink{link(1, 7, "", false), link(2, 8, "", false)}, []string{"T1", ""}, shared},
		{"no team stored, beside another team's", []model.SlackChannelLink{link(1, 7, "", false), link(2, 8, "T2", false)}, []string{"T1", ""}, 1},
		{"no team stored, beside its team's", []model.SlackChannelLink{link(1, 7, "", false), link(2, 8, "T2", false)}, []string{"T2", ""}, 2},
		{"a request that names no team", []model.SlackChannelLink{link(1, 7, "T2", false)}, []string{"", ""}, 0},
		{"another account's archived workspace", []model.SlackChannelLink{archived(link(1, 7, "T1", true)), link(2, 8, "T1", false)}, []string{"T1", ""}, 2},
		{"only an archived workspace", []model.SlackChannelLink{archived(link(1, 7, "T1", false))}, []string{"T1", ""}, 1},
	} {
		got, found, both := commandLink(tc.links, tc.teams)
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
	msg, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship", Teams: []string{"T1", ""}})
	if err != nil || !ephemeral || !strings.Contains(msg, "no task was created") {
		t.Errorf("answered %q, %v, %v", msg, ephemeral, err)
	}
}

func TestHandleSlashCommandOfAnotherTeamMakesNoTask(t *testing.T) {
	f := newFlowFixture(t)
	f.crud.createTaskFunc = func(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
		t.Error("a task was made")
		return nil, nil
	}
	f.repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: 42, TeamID: "T1"}}}, nil)
	_, ephemeral, err := f.controller().HandleSlashCommand(context.Background(), SlackCommand{ChannelID: "C1", Text: "ship", Teams: []string{"T2", ""}})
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
		{"a shared channel, its own bot", `{"team_id":"T2","is_ext_shared_channel":true,"event":{"text":"<@B1> hi"}}`, "T1", true},
		{"a shared channel, another bot", `{"team_id":"T2","is_ext_shared_channel":true,"event":{"text":"<@B2> hi"}}`, "T1", false},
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
			if err := json.Unmarshal([]byte(tc.envelope), &p); err != nil {
				t.Fatal(err)
			}
			link := teamLink(t, 42, tc.team)
			link.BotUserID = "B1"
			f.expectMentionThread(link, nil)
			if tc.want {
				f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
			}
			if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil || replied != tc.want {
				t.Errorf("replied %v, %v; want %v", replied, err, tc.want)
			}
		})
	}
}

// A reply in a thread whose workspace has no link still reaches its task, from
// the thread's own team only. A link that cannot be read is an error, never a
// reply.
func TestHandleSlackEventWithoutALink(t *testing.T) {
	down := errors.New("database unavailable")
	for _, tc := range []struct {
		name, team string
		linkErr    error
		want       error
		replied    bool
	}{
		{"its own team", "T1", base.ErrNotFound, nil, true},
		{"another team", "T2", base.ErrNotFound, nil, false},
		{"the link cannot be read", "T1", down, down, false},
	} {
		f := newFlowFixture(t)
		replied := false
		f.crud.replyToTaskFunc = func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
			replied = true
			return &entity.ReplyToTaskResponse{}, nil
		}
		f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").Return(model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1", TeamID: "T1"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, tc.linkErr)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil).AnyTimes()
		p := mention("hi", "1.1")
		p.TeamID = tc.team
		if err := f.controller().HandleSlackEvent(context.Background(), p); !errors.Is(err, tc.want) || replied != tc.replied {
			t.Errorf("%s: replied %v, %v", tc.name, replied, err)
		}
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
		err := press(f.controller(), SlackBlockAction{ActionID: name, ChannelID: "C1", Teams: []string{"T2", ""}})
		if !errors.Is(err, errOtherTeam) || err.Error() != string(errOtherTeam) || len(f.slack.updates) != 0 {
			t.Errorf("%s: %v, updates %v", name, err, f.slack.updates)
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
		f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Return(tc.claimed, tc.err)
		if err := f.controller().SetWorkspaceChannel(context.Background(), req); !errors.Is(err, tc.want) {
			t.Errorf("err = %v, want %v", err, tc.want)
		}
	}

	f := newFlowFixture(t)
	link := teamLink(t, 42, "T1")
	link.AutoCreated = true
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	link.SlackChannelName = "ops" // a new name; still the channel made for it
	f.repo.EXPECT().UpsertSlackWorkspaceLink(gomock.Any(), link).Return(nil)
	req.ChannelID = "C1"
	if err := f.controller().SetWorkspaceChannel(context.Background(), req); err != nil {
		t.Errorf("the channel it has: %v", err)
	}
}

// A link that moves to another Slack team keeps its channel, unless another
// account has it there: then a channel is made for it. One left from an
// earlier install, which another account has linked since, is not taken back.
func TestHandleOAuthCallbackNeverTakesAnotherAccountsChannel(t *testing.T) {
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
		f.slack.createID = "C_NEW"
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(tc.link, nil)
		var claims []model.SlackWorkspaceLink
		f.repo.EXPECT().ClaimSlackWorkspaceLink(gomock.Any(), gomock.Any()).Times(len(tc.claims)).
			DoAndReturn(func(_ context.Context, l model.SlackWorkspaceLink) (bool, error) {
				claims = append(claims, l)
				return tc.claims[len(claims)-1], nil
			})
		if err := f.controller().HandleOAuthCallback(context.Background(), monoflake.ID(42).String(), "code", "https://app/cb"); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		saved := claims[len(claims)-1]
		if saved.TeamID != "T1" || saved.SlackChannelID != tc.want || saved.AutoCreated != (tc.creates > 0) || len(f.slack.creates) != tc.creates {
			t.Errorf("%s: saved %+v, creates %v", tc.name, saved, f.slack.creates)
		}
		if tc.creates == 2 && f.slack.creates[0] == f.slack.creates[1] {
			t.Errorf("%s: asked for one name twice: %v", tc.name, f.slack.creates)
		}
		if invited := len(f.slack.invites); invited != min(tc.creates, 1) {
			t.Errorf("%s: %d invites", tc.name, invited)
		}
	}
}

// A thread keeps the team it was posted in when its task moves to another
// workspace of the account.
func TestThreadTeam(t *testing.T) {
	link := model.SlackWorkspaceLink{TeamID: "T2", SlackChannelID: "C2"}
	for _, tc := range []struct {
		name   string
		thread model.SlackTaskThread
		link   model.SlackWorkspaceLink
		want   string
	}{
		{"moved to a workspace linked elsewhere", model.SlackTaskThread{TeamID: "T1", SlackChannelID: "C1"}, link, "T1"},
		{"moved to a workspace with no link", model.SlackTaskThread{TeamID: "T1", SlackChannelID: "C1"}, model.SlackWorkspaceLink{}, "T1"},
		{"no team stored, its workspace's channel", model.SlackTaskThread{SlackChannelID: "C2"}, link, "T2"},
		{"no team stored, another channel", model.SlackTaskThread{SlackChannelID: "C1"}, link, ""},
	} {
		if got := threadTeam(tc.thread, tc.link); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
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
	if got, err := a.Command(context.Background(), SlackCommand{ChannelID: "C1", Teams: []string{"T1", ""}}); got != 100 || err != nil {
		t.Errorf("its own team's: %d, %v", got, err)
	}
	if got, err := a.Command(context.Background(), SlackCommand{ChannelID: "C1", Teams: []string{"T3", ""}}); got != 0 || err != nil {
		t.Errorf("another team's: %d, %v", got, err)
	}
}
