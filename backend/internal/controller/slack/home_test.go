// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

const (
	homeAccount   int64 = 482467435371298817
	homeWorkspace int64 = 482467435371298900
)

// innerSlack records the calls that reach the wrapped controller.
type innerSlack struct {
	Controller
	calls []string
	err   error
}

func (i *innerSlack) HandleSlackEvent(_ context.Context, p SlackEventPayload) error {
	i.calls = append(i.calls, "event:"+p.Event.Text)
	return i.err
}

func (i *innerSlack) HandleSlashCommand(_ context.Context, channelID, text string) (string, bool, error) {
	i.calls = append(i.calls, "command:"+channelID+":"+text)
	return "local " + text, true, i.err
}

func (i *innerSlack) HandleTaskApproval(_ context.Context, a SlackBlockAction) error {
	i.calls = append(i.calls, "approval:"+a.ActionID)
	return i.err
}

func (i *innerSlack) HandleMCPPermission(_ context.Context, a SlackBlockAction) error {
	i.calls = append(i.calls, "permission:"+a.ActionID)
	return i.err
}

// fakeProxy records what is re-sent and answers as told.
type fakeProxy struct {
	reqs     []clusterclient.Request
	deadline time.Duration
	answer   []byte
	err      error
}

// Get is never called from Slack's calls.
func (p *fakeProxy) Get(context.Context, string) (*clusterclient.Response, error) {
	panic("Slack's calls are routed, never a Get")
}

func (p *fakeProxy) Route(ctx context.Context, req clusterclient.Request) (*clusterclient.Response, error) {
	p.reqs = append(p.reqs, req)
	if d, ok := ctx.Deadline(); ok {
		p.deadline = time.Until(d)
	}
	if p.err != nil {
		return nil, p.err
	}
	return &clusterclient.Response{Status: 200, Body: p.answer}, nil
}

type homeRig struct {
	repo     *mock_repo.MockRepository
	inner    *innerSlack
	proxy    *fakeProxy
	owned    bool
	observed []string
	ctrl     Controller
}

func newHomeRig(t *testing.T) *homeRig {
	r := &homeRig{repo: mock_repo.NewMockRepository(gomock.NewController(t)), inner: &innerSlack{}, proxy: &fakeProxy{}}
	r.ctrl = Home(r.inner, HomeParams{
		Repository: r.repo,
		Owns: func(account int64) bool {
			if account != homeAccount {
				t.Errorf("Owns(%d), want the workspace owner", account)
			}
			return r.owned
		},
		Proxy:   r.proxy,
		Observe: func(path, where string) { r.observed = append(r.observed, path+" "+where) },
	})
	return r
}

func (r *homeRig) workspaceOwned() {
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil)
}

func homeMention(text string) SlackEventPayload {
	var p SlackEventPayload
	p.Type = "event_callback"
	p.Event.Type = "app_mention"
	p.Event.Channel = "C1"
	p.Event.ThreadTS = "1.2"
	p.Event.Text = text
	return p
}

func ws62() string { return monoflake.ID(homeWorkspace).String() }

// A thread reply for an account owned elsewhere is re-sent once, as Slack's
// own payload, and nothing runs here.
func TestHomeResendsAnEventForAnAccountOwnedElsewhere(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: homeWorkspace}, nil)
	r.workspaceOwned()
	if err := r.ctrl.HandleSlackEvent(context.Background(), homeMention("hi")); err != nil {
		t.Fatal(err)
	}
	if len(r.inner.calls) != 0 {
		t.Errorf("ran here: %v", r.inner.calls)
	}
	if len(r.proxy.reqs) != 1 {
		t.Fatalf("re-sent %d times", len(r.proxy.reqs))
	}
	req := r.proxy.reqs[0]
	var got SlackEventPayload
	_ = json.Unmarshal(req.Body, &got)
	if req.Account != "482467435371298817" || req.Path != HomeEvents || got.Event.Text != "hi" || got.Event.ThreadTS != "1.2" || got.Event.Channel != "C1" {
		t.Errorf("re-sent %+v", req)
	}
	if strings.Join(r.observed, ",") != HomeEvents+" forwarded" {
		t.Errorf("observed %v", r.observed)
	}
}

// The owner, and a call naming no account, run here as always.
func TestHomeRunsAnEventHere(t *testing.T) {
	r := newHomeRig(t)
	r.owned = true
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: homeWorkspace}, nil)
	r.workspaceOwned()
	_ = r.ctrl.HandleSlackEvent(context.Background(), homeMention("owned"))

	// An unknown thread, a missing workspace, a top-level mention and another
	// event name no account.
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{}, errors.New("not found"))
	_ = r.ctrl.HandleSlackEvent(context.Background(), homeMention("unknown thread"))
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: homeWorkspace}, nil)
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{}, errors.New("gone"))
	_ = r.ctrl.HandleSlackEvent(context.Background(), homeMention("no workspace"))
	top := homeMention("top")
	top.Event.ThreadTS = ""
	_ = r.ctrl.HandleSlackEvent(context.Background(), top)
	other := homeMention("message")
	other.Event.Type = "message"
	_ = r.ctrl.HandleSlackEvent(context.Background(), other)

	if got := strings.Join(r.inner.calls, ","); got != "event:owned,event:unknown thread,event:no workspace,event:top,event:message" {
		t.Errorf("ran here: %s", got)
	}
	if len(r.proxy.reqs) != 0 {
		t.Errorf("re-sent %v", r.proxy.reqs)
	}
}

// A slash command re-sent answers with the owner's reply, within Slack's
// deadline.
func TestHomeResendsASlashCommand(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil).Times(3)
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil).Times(3)

	r.proxy.answer = []byte(`{"text":"🚀 created","ephemeral":false}`)
	msg, ephemeral, err := r.ctrl.HandleSlashCommand(context.Background(), "C1", "do it")
	if err != nil || msg != "🚀 created" || ephemeral {
		t.Errorf("answer = %q %v %v", msg, ephemeral, err)
	}
	var cmd SlashCommand
	_ = json.Unmarshal(r.proxy.reqs[0].Body, &cmd)
	if r.proxy.reqs[0].Path != HomeCommands || cmd != (SlashCommand{ChannelID: "C1", Text: "do it"}) {
		t.Errorf("re-sent %+v", r.proxy.reqs[0])
	}
	if r.proxy.deadline <= 0 || r.proxy.deadline > HomeCommandDeadline {
		t.Errorf("re-sent with %v left, want under %v", r.proxy.deadline, HomeCommandDeadline)
	}

	// The owner's failure comes back with its reply.
	r.proxy.answer = []byte(`{"text":"⚠️ Failed","ephemeral":true,"error":"boom"}`)
	msg, ephemeral, err = r.ctrl.HandleSlashCommand(context.Background(), "C1", "x")
	if err == nil || err.Error() != "boom" || msg != "⚠️ Failed" || !ephemeral {
		t.Errorf("answer = %q %v %v", msg, ephemeral, err)
	}

	// No answer: the person is told, privately.
	r.proxy.err = errors.New("timeout")
	msg, ephemeral, err = r.ctrl.HandleSlashCommand(context.Background(), "C1", "x")
	if err == nil || msg != homeUnreachable || !ephemeral {
		t.Errorf("answer = %q %v %v", msg, ephemeral, err)
	}
	if len(r.inner.calls) != 0 {
		t.Errorf("ran here: %v", r.inner.calls)
	}
}

// An answer that is not the owner's reply is no answer.
func TestHomeSlashCommandWithAnUnreadableAnswer(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil)
	r.workspaceOwned()
	r.proxy.answer = []byte(`<html>`)
	if msg, _, err := r.ctrl.HandleSlashCommand(context.Background(), "C1", "x"); err == nil || msg != homeUnreachable {
		t.Errorf("answer = %q %v", msg, err)
	}
}

func TestHomeRunsASlashCommandHere(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C9").Return(model.SlackWorkspaceLink{}, errors.New("not linked"))
	msg, _, _ := r.ctrl.HandleSlashCommand(context.Background(), "C9", "x")
	r.owned = true
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil)
	r.workspaceOwned()
	_, _, _ = r.ctrl.HandleSlashCommand(context.Background(), "C1", "y")
	if msg != "local x" || strings.Join(r.inner.calls, ",") != "command:C9:x,command:C1:y" || len(r.proxy.reqs) != 0 {
		t.Errorf("msg %q, ran %v, re-sent %v", msg, r.inner.calls, r.proxy.reqs)
	}
}

// Both buttons are re-sent to the owner, which holds the pending request.
func TestHomeResendsTheButtons(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil).Times(2)
	permission := SlackBlockAction{ActionID: "task_permission:" + ws62() + ":t:req:allow", ChannelID: "C1", MessageTS: "3.4", UserID: "U1", UserName: "ann"}
	approval := SlackBlockAction{ActionID: "task_respond:" + ws62() + ":t:allow", ChannelID: "C1"}
	if err := r.ctrl.HandleMCPPermission(context.Background(), permission); err != nil {
		t.Fatal(err)
	}
	if err := r.ctrl.HandleTaskApproval(context.Background(), approval); err != nil {
		t.Fatal(err)
	}
	var got SlackBlockAction
	_ = json.Unmarshal(r.proxy.reqs[0].Body, &got)
	if r.proxy.reqs[0].Path != HomePermissions || got != permission {
		t.Errorf("re-sent %+v", r.proxy.reqs[0])
	}
	if r.proxy.reqs[1].Path != HomeApprovals {
		t.Errorf("re-sent %+v", r.proxy.reqs[1])
	}
	if len(r.inner.calls) != 0 {
		t.Errorf("ran here: %v", r.inner.calls)
	}

	// A failed re-send is the handler's error to log.
	r.proxy.err = errors.New("refused")
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil).Times(2)
	if err := r.ctrl.HandleMCPPermission(context.Background(), permission); err == nil || !strings.Contains(err.Error(), HomePermissions) {
		t.Errorf("err = %v", err)
	}
	if err := r.ctrl.HandleSlackEvent(context.Background(), SlackEventPayload{}); err != nil {
		t.Errorf("a local event failed: %v", err)
	}
	if err := r.ctrl.HandleTaskApproval(context.Background(), approval); err == nil {
		t.Error("a failed re-send succeeded")
	}
}

func TestHomeRunsTheButtonsHere(t *testing.T) {
	r := newHomeRig(t)
	r.owned = true
	r.workspaceOwned()
	r.workspaceOwned()
	_ = r.ctrl.HandleMCPPermission(context.Background(), SlackBlockAction{ActionID: "task_permission:" + ws62() + ":t:req:deny"})
	_ = r.ctrl.HandleTaskApproval(context.Background(), SlackBlockAction{ActionID: "task_respond:" + ws62() + ":t:reject"})
	// Action ids naming no workspace are the wrapped controller's to refuse.
	_ = r.ctrl.HandleTaskApproval(context.Background(), SlackBlockAction{ActionID: "task_respond"})
	_ = r.ctrl.HandleTaskApproval(context.Background(), SlackBlockAction{ActionID: "task_respond::t:allow"})
	if len(r.inner.calls) != 4 || len(r.proxy.reqs) != 0 {
		t.Errorf("ran %v, re-sent %v", r.inner.calls, r.proxy.reqs)
	}
}

// With no Observe, nothing is counted and nothing breaks; what is not a
// Slack call passes through.
func TestHomeWithoutObserve(t *testing.T) {
	inner := &innerSlack{}
	c := Home(inner, HomeParams{Owns: func(int64) bool { return true }})
	_ = c.HandleSlackEvent(context.Background(), SlackEventPayload{})
	if len(inner.calls) != 1 {
		t.Errorf("ran %v", inner.calls)
	}
	if c.(*home).Controller != Controller(inner) {
		t.Error("the other methods are not the wrapped controller's")
	}
}

// On a non-owner, the real controller under Home never reaches the MCP
// manager, which would make a WorkspaceServer here, nor the CRUD calls that
// spend the person's caps.
func TestHomeTouchesNothingOnANonOwner(t *testing.T) {
	gm := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(gm)
	mcp := &mockMCP{}
	var crudCalls []string
	crud := &mockCRUD{
		createTaskFunc: func(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			crudCalls = append(crudCalls, "create")
			return nil, nil
		},
		replyToTaskFunc: func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
			crudCalls = append(crudCalls, "reply")
			return nil, nil
		},
		respondToTaskFunc: func(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
			crudCalls = append(crudCalls, "respond")
			return nil, nil
		},
	}
	inner := New(Params{Repository: repo, SlackSvc: &stubSlackService{}, Crud: crud, MCPManager: mcp})
	proxy := &fakeProxy{answer: []byte(`{"text":"ok"}`)}
	c := Home(inner, HomeParams{Repository: repo, Owns: func(int64) bool { return false }, Proxy: proxy})

	repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: homeWorkspace, TaskID: 5}, nil)
	repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil).Times(4)

	_ = c.HandleSlackEvent(context.Background(), homeMention("reply"))
	_, _, _ = c.HandleSlashCommand(context.Background(), "C1", "new task")
	_ = c.HandleMCPPermission(context.Background(), SlackBlockAction{ActionID: "task_permission:" + ws62() + ":t:req:allow"})
	_ = c.HandleTaskApproval(context.Background(), SlackBlockAction{ActionID: "task_respond:" + ws62() + ":t:allow"})

	if mcp.pushed != "" || mcp.capturedVerdict != nil || mcp.handedOver != [2]int64{} {
		t.Errorf("the MCP manager was reached: %+v", mcp)
	}
	if len(crudCalls) != 0 {
		t.Errorf("CRUD was called: %v", crudCalls)
	}
	if len(proxy.reqs) != 4 {
		t.Errorf("re-sent %d calls, want 4", len(proxy.reqs))
	}
}

// A re-sent command that outlives its deadline may still run on the owner:
// the person is not told to try again, which would create the task twice.
func TestHomeSlashCommandPastItsDeadline(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil)
	r.workspaceOwned()
	r.proxy.err = fmt.Errorf("clusterclient: %w", context.DeadlineExceeded)
	msg, ephemeral, err := r.ctrl.HandleSlashCommand(context.Background(), "C1", "x")
	if !errors.Is(err, context.DeadlineExceeded) || msg != homeLate || !ephemeral {
		t.Errorf("answer = %q %v %v", msg, ephemeral, err)
	}
}

// The deadline covers finding the account: a lookup that outlives it ends
// the command, which ran nowhere, rather than running it here.
func TestHomeSlashCommandLookupPastItsDeadline(t *testing.T) {
	r := newHomeRig(t)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").DoAndReturn(func(ctx context.Context, _ string) (model.SlackWorkspaceLink, error) {
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > HomeCommandDeadline {
			t.Errorf("looked up with no deadline")
		}
		<-ctx.Done()
		return model.SlackWorkspaceLink{}, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	msg, ephemeral, err := r.ctrl.HandleSlashCommand(ctx, "C1", "x")
	if !errors.Is(err, context.Canceled) || msg != homeUnreachable || !ephemeral {
		t.Errorf("answer = %q %v %v", msg, ephemeral, err)
	}
	if len(r.inner.calls) != 0 || len(r.proxy.reqs) != 0 || len(r.observed) != 0 {
		t.Errorf("ran %v, re-sent %v, observed %v", r.inner.calls, r.proxy.reqs, r.observed)
	}
}

// Accounts finds what the Slack controller acts for, and 0 for a call that
// names nothing it can find.
func TestAccounts(t *testing.T) {
	r := newHomeRig(t)
	a := Accounts{Repository: r.repo}
	ctx := context.Background()
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: homeWorkspace}, nil)
	r.repo.EXPECT().GetSlackWorkspaceLinkByChannel(gomock.Any(), "C1").Return(model.SlackWorkspaceLink{WorkspaceID: homeWorkspace}, nil)
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), homeWorkspace).Return(model.Workspace{UserID: homeAccount}, nil).Times(3)
	if got := a.Event(ctx, homeMention("x")); got != homeAccount {
		t.Errorf("Event = %d", got)
	}
	if got := a.Command(ctx, "C1"); got != homeAccount {
		t.Errorf("Command = %d", got)
	}
	if got := a.Action(ctx, "task_respond:"+ws62()+":t:allow"); got != homeAccount {
		t.Errorf("Action = %d", got)
	}

	notThread := homeMention("x")
	notThread.Event.ThreadTS = ""
	if a.Event(ctx, notThread) != 0 || a.Event(ctx, SlackEventPayload{}) != 0 || a.Action(ctx, "task_respond") != 0 {
		t.Error("a call naming nothing has an account")
	}
	r.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C9", "1.2").Return(model.SlackTaskThread{}, errors.New("not found"))
	other := homeMention("x")
	other.Event.Channel = "C9"
	r.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{}, errors.New("not found"))
	if a.Event(ctx, other) != 0 || a.workspaceOwner(ctx, 5) != 0 {
		t.Error("a call naming what is not found has an account")
	}
}
