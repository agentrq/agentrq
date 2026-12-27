// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	slackapi "github.com/slack-go/slack"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// closedFixture is a flow fixture whose workspace 42 is of a closed account,
// 100. Its CRUD and MCP fakes answer nothing, so a call of them fails.
func closedFixture(t *testing.T) *flowFixture {
	f := newFlowFixture(t)
	f.params.Closed = func(userID int64) *entity.AccountClosed {
		if userID != 100 {
			return nil
		}
		return &entity.AccountClosed{Message: "closed here"}
	}
	return f
}

// Nothing is taken from a closed account's channel: the person is told, and a
// card keeps its buttons for when the account is open.
func TestAClosedAccountTakesNothingFromSlack(t *testing.T) {
	ctx := context.Background()

	f := closedFixture(t)
	f.expectSlashWorkspace()
	msg, ephemeral, err := f.controller().HandleSlashCommand(ctx, SlackCommand{ChannelID: "C1", TeamID: "T1", Text: "do it"})
	if err != nil || !ephemeral || msg != "⚠️ closed here" {
		t.Errorf("a command: %q, %v, %v", msg, ephemeral, err)
	}

	f = closedFixture(t)
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(ctx, mention("carry on", "1.1")); err != nil {
		t.Errorf("a mention: %v", err)
	}
	if want := []string{"C1/1.1 ⚠️ closed here"}; !slices.Equal(f.slack.replies, want) {
		t.Errorf("a mention was answered %v", f.slack.replies)
	}

	ids := monoflake.ID(42).String() + ":" + monoflake.ID(9).String()
	for _, press := range []struct {
		name string
		id   string
		do   func(*controller, SlackBlockAction) error
	}{
		{"an approval", "task_respond:" + ids + ":allow", func(c *controller, a SlackBlockAction) error { return c.HandleTaskApproval(ctx, a) }},
		{"a permission", "task_permission:" + ids + ":req-1:allow", func(c *controller, a SlackBlockAction) error { return c.HandleMCPPermission(ctx, a) }},
	} {
		f = closedFixture(t)
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil)
		if err := press.do(f.controller(), SlackBlockAction{ActionID: press.id, Teams: []string{"T1"}, UserTeam: "T1", ResponseURL: "https://hooks.example/r", ThreadTS: "1.1"}); err != nil {
			t.Errorf("%s: %v", press.name, err)
		}
		if want := []string{"https://hooks.example/r 1.1 ⚠️ closed here"}; !slices.Equal(f.slack.responds, want) {
			t.Errorf("%s was answered %v", press.name, f.slack.responds)
		}
	}
}

// A press from a team the workspace is not linked to is told nothing, of a
// closed account either.
func TestAClosedAccountSaysNothingToAnotherTeam(t *testing.T) {
	ctx := context.Background()
	ids := monoflake.ID(42).String() + ":" + monoflake.ID(9).String()
	for name, press := range map[string]func(*controller) error{
		"an approval": func(c *controller) error {
			return c.HandleTaskApproval(ctx, SlackBlockAction{ActionID: "task_respond:" + ids + ":allow", Teams: []string{"T1"}, ResponseURL: "https://hooks.example/r"})
		},
		"a permission": func(c *controller) error {
			return c.HandleMCPPermission(ctx, SlackBlockAction{ActionID: "task_permission:" + ids + ":req-1:allow", Teams: []string{"T1"}, ResponseURL: "https://hooks.example/r"})
		},
	} {
		f := closedFixture(t)
		link := authorizedLink(t, 42)
		link.TeamID = "T2"
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil).MaxTimes(1)
		if err := press(f.controller()); !errors.Is(err, errOtherTeam) || len(f.slack.responds) != 0 {
			t.Errorf("%s: %v, answered %v", name, err, f.slack.responds)
		}
	}
}

// Nor is a mention from the other side of a shared channel told of it.
func TestAClosedAccountTellsAGuestNothing(t *testing.T) {
	f := closedFixture(t)
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	p := mention("carry on", "1.1")
	p.IsExtSharedChannel, p.Event.UserTeam = new(true), "T2"
	// The side check records the link's team.
	f.repo.EXPECT().SetSlackWorkspaceTeam(gomock.Any(), int64(42), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	if err := f.controller().HandleSlackEvent(context.Background(), p); err != nil {
		t.Error(err)
	}
	if len(f.slack.replies) != 0 {
		t.Errorf("the thread was told %v", f.slack.replies)
	}
}

func TestAClosedAccountsChannelIsSentNothing(t *testing.T) {
	ctx := context.Background()
	// No read is expected of it either.
	f := closedFixture(t)
	c := f.controller()
	task := entity.Task{ID: 9, WorkspaceID: 42, UserID: 100}
	msg := entity.Message{ID: 1, TaskID: 9, Text: "done"}
	for _, err := range []error{c.OnTaskCreated(ctx, task), c.OnMessageCreated(ctx, msg, task), c.OnMessageUpdated(ctx, msg, task)} {
		if err != nil {
			t.Error(err)
		}
	}
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	c.onAgentAsking(ctx, 42)
}

// What happens while an account is closed, such as a running turn asking for an
// approval, is posted once it is open, in the order it happened.
func TestWhatAClosedAccountMissedIsPostedOnceOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFlowFixture(t)
		var shut atomic.Bool
		shut.Store(true)
		var closeAfterFirst atomic.Bool
		f.params.Closed = func(int64) *entity.AccountClosed {
			if !shut.Load() {
				return nil
			}
			return &entity.AccountClosed{Message: "closed here"}
		}
		// Closing again in the middle of posting leaves the rest for later.
		f.params.SlackSvc = &postHook{f.slack, func() {
			if closeAfterFirst.Swap(false) {
				shut.Store(true)
			}
		}}
		events := make(chan any)
		f.pubsub.EXPECT().Subscribe(gomock.Any(), gomock.Any()).Return(&pubsub.SubscribeResponse{Events: events}, nil)

		var thread *model.SlackTaskThread
		f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9, WorkspaceID: 42, UserID: 100, Title: "held task"}, nil).AnyTimes()
		for id, text := range map[int64]string{5: "first note", 6: "second note", 7: "third note"} {
			f.repo.EXPECT().SystemGetMessage(gomock.Any(), id).Return(model.Message{ID: id, TaskID: 9, Sender: "agent", Text: text}, nil).AnyTimes()
		}
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil).AnyTimes()
		f.repo.EXPECT().UpsertSlackTaskThread(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, saved model.SlackTaskThread) error {
			thread = &saved
			return nil
		}).AnyTimes()
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).DoAndReturn(func(context.Context, int64) (model.SlackTaskThread, error) {
			if thread == nil {
				return model.SlackTaskThread{}, errNotFound
			}
			return *thread, nil
		}).AnyTimes()

		c := f.controller()
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		message := func(id int64) entity.CRUDEvent {
			return entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: id}
		}
		events <- entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 9}
		events <- message(5)
		events <- message(5) // told twice, posted once
		events <- message(6)
		events <- entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceType: entity.ResourceMessage, ResourceID: 5}
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(f.slack.posts)+len(f.slack.replies) != 0 {
			t.Fatalf("posted while closed: %v, %v", f.slack.posts, f.slack.replies)
		}

		closeAfterFirst.Store(true)
		shut.Store(false)
		time.Sleep(closedLook + postGap)
		synctest.Wait()
		// What was posted as it closed stays held: posted again rather than lost.
		if len(f.slack.posts) != 1 || strings.Contains(strings.Join(f.slack.replies, "\n"), "first note") {
			t.Fatalf("closed again after the task: %v, %v", f.slack.posts, f.slack.replies)
		}

		shut.Store(false)
		// One that arrives before the rest is posted goes behind it.
		events <- message(7)
		// One at a time, or Slack would turn a long wait's worth away.
		time.Sleep(closedLook + postGap/2)
		synctest.Wait()
		if got := strings.Join(f.slack.replies, "\n"); strings.Contains(got, "third note") {
			t.Fatalf("posted all at once: %q", got)
		}
		time.Sleep(10 * postGap)
		synctest.Wait()
		got := strings.Join(f.slack.replies, "\n")
		first, second, third := strings.Index(got, "first note"), strings.Index(got, "second note"), strings.Index(got, "third note")
		if first < 0 || second < first || third < second || strings.Count(got, "first note") != 1 {
			t.Errorf("replies = %q", got)
		}
		if len(f.slack.posts) != 2 {
			t.Errorf("posts = %q, want the task's again", f.slack.posts)
		}
		if len(c.held.of) != 0 {
			t.Errorf("still held: %v", c.held.of)
		}
	})
}

// What is held for one account is bounded.
func TestAClosedAccountHoldsSoMany(t *testing.T) {
	f := closedFixture(t)
	c := f.controller()
	for id := range int64(maxHeld + 10) {
		if !c.hold(100, entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceID: id}) {
			t.Fatal("an event of a closed account was not held")
		}
	}
	if got := len(c.held.of[100].events); got != maxHeld {
		t.Errorf("held %d, want %d", got, maxHeld)
	}
	if c.hold(7, entity.CRUDEvent{}) {
		t.Error("held an open account's event")
	}
}

// postHook runs after each message that starts a thread.
type postHook struct {
	*fakeSlack
	posted func()
}

func (s *postHook) PostMessage(ctx context.Context, token, channelID string, blocks []slackapi.Block) (string, error) {
	defer s.posted()
	return s.fakeSlack.PostMessage(ctx, token, channelID, blocks)
}

// A stop ends the posting of what was held, rather than waiting out the rest.
func TestAStopEndsThePostingOfWhatWasHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFlowFixture(t)
		var shut atomic.Bool
		shut.Store(true)
		f.params.Closed = func(int64) *entity.AccountClosed {
			if !shut.Load() {
				return nil
			}
			return &entity.AccountClosed{Message: "closed here"}
		}
		events := make(chan any)
		f.pubsub.EXPECT().Subscribe(gomock.Any(), gomock.Any()).Return(&pubsub.SubscribeResponse{Events: events}, nil)
		f.repo.EXPECT().SystemGetTask(gomock.Any(), gomock.Any()).Return(model.Task{ID: 9, WorkspaceID: 42, UserID: 100}, nil).AnyTimes()
		var cut atomic.Bool
		f.repo.EXPECT().SystemGetMessage(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, id int64) (model.Message, error) {
			if !shut.Load() {
				// What is on its way as the stop comes is finished, or a task
				// is posted and its thread never recorded.
				time.Sleep(postGap)
				if ctx.Err() != nil {
					cut.Store(true)
				}
			}
			return model.Message{ID: id, TaskID: 9, Sender: "agent", Text: "note"}, nil
		}).AnyTimes()
		f.repo.EXPECT().GetSlackTaskThreadByTask(gomock.Any(), int64(9)).Return(model.SlackTaskThread{}, errNotFound).AnyTimes()

		c := f.controller()
		// As the server starts it: with a context that never ends.
		if err := c.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		for id := int64(1); id <= 20; id++ {
			events <- entity.CRUDEvent{Action: entity.ActionMessageCreate, ResourceType: entity.ResourceMessage, ResourceID: id}
		}
		synctest.Wait()
		shut.Store(false)
		time.Sleep(closedLook + postGap/2)

		stopped := time.Now()
		close(events)
		synctest.Wait()
		c.telling.Wait()
		if took := time.Since(stopped); took >= 2*postGap {
			t.Errorf("the stop waited %s", took)
		}
		if cut.Load() {
			t.Error("the post under way was cancelled")
		}
	})
}
