// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"
)

// question asks on a task in the background, and returns where the answer
// arrives.
func (c *closing) question(t *testing.T, task int64) <-chan elicitationResponse {
	t.Helper()
	answer := make(chan elicitationResponse, 1)
	go func() {
		r, err := c.ps.askHuman(context.Background(), task, "Which?",
			map[string]any{"type": messageTypeElicitation, "mode": "form", "status": "pending"}, time.Minute)
		if err != nil {
			t.Error(err)
		}
		answer <- r
	}()
	return answer
}

// waited returns the request id of the question waiting on a card.
func (c *closing) waited(t *testing.T, card int64) string {
	t.Helper()
	for range 400 {
		if ids := c.ps.questionsWhere(func(q askedQuestion) bool { return q.cardID == card }); len(ids) == 1 {
			return ids[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no question waits on card %d", card)
	return ""
}

func got(t *testing.T, answer <-chan elicitationResponse, action string) {
	t.Helper()
	select {
	case r := <-answer:
		if r.Action != action {
			t.Errorf("the agent heard %q, want %q", r.Action, action)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("the agent heard nothing, want %q", action)
	}
}

func TestAClosedTaskCancelsItsWaitingQuestion(t *testing.T) {
	ctx := context.Background()
	for _, status := range []string{"rejected", "completed"} {
		t.Run(status, func(t *testing.T) {
			c := newClosing(t)
			m := serversOf(c.ps)
			answer := c.question(t, 42)
			c.waited(t, 701)
			if !m.HoldsCard(701) || m.HoldsCard(702) {
				t.Fatal("the card waited on is not the one held")
			}
			meta := c.close(42, status)
			m.RefuseCardRequest(ctx, 702, meta) // another card
			m.RefuseCardRequest(ctx, 701, []byte(`{"type":"elicitation_request","status":"cancel"}`))
			select {
			case r := <-answer:
				t.Fatalf("answered %v before its task closed it", r)
			default:
			}
			m.RefuseCardRequest(ctx, 701, meta)
			got(t, answer, "cancel")
			c.want(t, 42, "cancel")
			if m.HoldsCard(701) {
				t.Error("the question is still held")
			}

			// Reopened, the task is asked on again; the old card stays closed.
			delete(c.closed, 42)
			again := c.question(t, 42)
			if err := c.ps.RespondToElicitation(context.Background(), c.waited(t, 702), "accept", nil); err != nil {
				t.Fatal(err)
			}
			got(t, again, "accept")
			c.want(t, 42, "cancel accept")
		})
	}
}

func TestADeletedTaskCancelsItsWaitingQuestion(t *testing.T) {
	c := newClosing(t)
	m := serversOf(c.ps)
	answer := c.question(t, 42)
	c.waited(t, 701)
	other := c.question(t, 43)
	c.waited(t, 702)
	m.RefuseTaskRequests(context.Background(), 42)
	got(t, answer, "cancel")
	select {
	case r := <-other:
		t.Errorf("another task's question was answered %v", r)
	default:
	}
	m.RefuseTaskRequests(context.Background(), 43)
	got(t, other, "cancel")
}

// The server may hear of the close after the person answered, or not at all
// before the task is reopened, when another server closed it. The answer is
// refused, and the agent hears why.
func TestAnAnswerAfterItsTaskClosedIsNotUsed(t *testing.T) {
	for name, reopened := range map[string]bool{"still closed": false, "reopened": true} {
		t.Run(name, func(t *testing.T) {
			c := newClosing(t)
			answer := c.question(t, 42)
			id := c.waited(t, 701)
			c.close(42, "rejected")
			if reopened {
				c.mu.Lock()
				delete(c.closed, 42)
				c.mu.Unlock()
			}
			var closed *entity.TaskClosedError
			if err := c.ps.RespondToElicitation(context.Background(), id, "accept", map[string]any{"a": "b"}); !errors.As(err, &closed) || closed.Status != "rejected" {
				t.Errorf("the person is told %v", err)
			}
			if r := <-answer; r.Action != "cancel" || !strings.Contains(r.Reason, "was rejected") {
				t.Errorf("answered %+v", r)
			}
			c.want(t, 42, "cancel")
		})
	}
}

// The close comes between the person's answer and its write. Whatever can or
// cannot be read then, an answer that may be too late is not used.
func TestAnAnswerWrittenAsItsTaskClosesIsNotUsed(t *testing.T) {
	for name, tc := range map[string]struct {
		closes             bool
		write, read        error
		want, reason, card string
	}{
		"closed":                   {closes: true, want: "cancel", reason: "was rejected", card: "cancel"},
		"closed and not readable":  {closes: true, read: errNoDatabase, want: "cancel", reason: "was rejected", card: "cancel"},
		"not written, closed":      {closes: true, write: errNoDatabase, want: "cancel", reason: "was rejected", card: "cancel"},
		"not written, open":        {write: errNoDatabase, want: "accept", card: "pending"},
		"not written nor readable": {write: errNoDatabase, read: errNoDatabase, want: "cancel", reason: "was closed", card: "pending"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClosing(t)
			answer := c.question(t, 42)
			id := c.waited(t, 701)
			write := c.ps.updateMessageMetadata
			c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
				if tc.closes {
					c.close(42, "rejected")
				}
				c.mu.Lock()
				c.readErr = tc.read
				c.mu.Unlock()
				if tc.write != nil {
					return tc.write
				}
				return write(ctx, task, id, metadata)
			}
			if err := c.ps.RespondToElicitation(context.Background(), id, "accept", nil); err != nil {
				t.Fatal(err)
			}
			if r := <-answer; r.Action != tc.want || !strings.Contains(r.Reason, tc.reason) || (tc.reason == "") != (r.Reason == "") {
				t.Errorf("answered %+v", r)
			}
			c.want(t, 42, tc.card)
		})
	}
}

// moved has task's card closed as a move closes it, and its old workspace find
// the task no longer.
func (c *closing) moved(task int64) []byte {
	meta := c.close(task, taskMovedAway)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readErr = entity.ErrNotFound
	return meta
}

func gotMoved(t *testing.T, answer <-chan elicitationResponse) {
	t.Helper()
	select {
	case r := <-answer:
		if r.Action != "cancel" || !strings.Contains(r.Reason, "was moved") {
			t.Errorf("the agent heard %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the agent heard nothing")
	}
}

// A move cancels the question in its write: the agent hears it at once.
func TestAMovedTaskCancelsItsWaitingQuestion(t *testing.T) {
	c := newClosing(t)
	m := serversOf(c.ps)
	answer := c.question(t, 42)
	id := c.waited(t, 701)
	m.RefuseCardRequest(context.Background(), 701, c.moved(42))
	gotMoved(t, answer)
	c.want(t, 42, "cancel")
	if m.HoldsCard(701) {
		t.Error("the question is still held")
	}
	c.ps.endQuestion(id, taskMovedAway) // gone already
}

// Its old workspace finds neither a moved task nor a deleted one. A move made
// on another server is heard of only when the person answers: not used.
func TestAnAnswerWhoseTaskLeftTheWorkspace(t *testing.T) {
	for name, write := range map[string]error{"moved": nil, "deleted": entity.ErrNotFound} {
		t.Run(name, func(t *testing.T) {
			c := newClosing(t)
			answer := c.question(t, 42)
			id := c.waited(t, 701)
			c.moved(42)
			merge := c.ps.updateMessageMetadata
			c.ps.updateMessageMetadata = func(ctx context.Context, task, card int64, metadata any) error {
				if write != nil {
					return write
				}
				return merge(ctx, task, card, metadata)
			}
			err := c.ps.RespondToElicitation(context.Background(), id, "accept", nil)
			var closed *entity.TaskClosedError
			if name == "moved" && !errors.Is(err, ErrTaskGone) || name == "deleted" && (!errors.As(err, &closed) || closed.Status != "deleted") {
				t.Errorf("the person is told %v", err)
			}
			got(t, answer, "cancel")
		})
	}
}

// The move comes between the card's post and the wait for it, unseen by the
// move itself.
func TestATaskMovedAsItsQuestionIsPosted(t *testing.T) {
	c := newClosing(t)
	c.mu.Lock()
	c.readErr = entity.ErrNotFound
	c.mu.Unlock()
	gotMoved(t, c.question(t, 42))
	c.want(t, 42, "cancel")
}

func TestADeletedWorkspaceAnswersWhatWaits(t *testing.T) {
	c := newClosing(t)
	c.ps.done, c.ps.streamsEnded = make(chan struct{}), make(chan struct{})
	m := serversOf(c.ps)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	answer := c.question(t, 43)
	c.waited(t, 702)

	m.Delete(3) // another one, with no server here
	select {
	case r := <-answer:
		t.Fatalf("answered %v by another workspace's end", r)
	default:
	}
	m.Delete(100)
	m.Delete(100)
	got(t, answer, "cancel")
	for range 400 {
		if !m.HoldsCard(701) && len(c.ps.callsWhere(func(*permissionCall) bool { return true })) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	wantSent(t, one, "r=deny")
	if _, kept := m.servers[100]; kept {
		t.Error("the server is kept")
	}
}

// The first to ask for a workspace's server after a move may come before the
// word of it: no request of the new account's runs on the old one's server.
func TestManager_AMovedWorkspaceGetsAServerOfItsAccount(t *testing.T) {
	c := newClosing(t)
	m := serversOf(c.ps)
	m.newFn = func(_ int64, userID string) *WorkspaceServer { return &WorkspaceServer{userID: userID} }
	if m.Get(100, c.ps.userID) != c.ps || m.Get(7, "other") != nil {
		t.Fatal("a server of the account's own is replaced")
	}
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	answer := c.question(t, 43)
	c.waited(t, 702)
	now := m.Get(100, "other")
	if now == c.ps || now.userID != "other" || m.Get(100, "other") != now {
		t.Error("the new account does not have a server of its own")
	}
	got(t, answer, "cancel")
	for range 400 {
		if len(c.ps.callsWhere(func(*permissionCall) bool { return true })) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	wantSent(t, one, "r=deny")
}

// The close found the card, but no question waiting on it yet.
func TestAQuestionWhoseTaskGoesAsItIsAskedIsCancelled(t *testing.T) {
	for name, goes := range map[string]func(*closing){
		"closed":  func(c *closing) { c.close(42, "completed") },
		"deleted": func(c *closing) { c.mu.Lock(); defer c.mu.Unlock(); delete(c.msgs, 42) },
	} {
		t.Run(name, func(t *testing.T) {
			c := newClosing(t)
			if name == "deleted" {
				c.readErr = entity.ErrNotFound
				c.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { return entity.ErrNotFound }
			}
			post := c.ps.reply
			c.ps.reply = func(ctx context.Context, chatID, text string, atts []entity.Attachment, metadata any) (int64, error) {
				id, err := post(ctx, chatID, text, atts, metadata)
				goes(c)
				return id, err
			}
			got(t, c.question(t, 42), "cancel")
		})
	}
}

// As with a permission request, one asked after the task closed is the person's
// to answer.
func TestAQuestionAskedOnAClosedTaskIsAsked(t *testing.T) {
	c := newClosing(t)
	c.closed[42] = "completed"
	answer := c.question(t, 42)
	if err := c.ps.RespondToElicitation(context.Background(), c.waited(t, 701), "accept", nil); err != nil {
		t.Fatal(err)
	}
	got(t, answer, "accept")
	c.want(t, 42, "accept")
}

// The tool calls of a deleted task went with it, which is no error.
func TestMarkingADeletedRowIsQuiet(t *testing.T) {
	var out bytes.Buffer
	was := zlog.Logger
	zlog.Logger = was.Output(&out)
	t.Cleanup(func() { zlog.Logger = was })
	c := newCards(t)
	c.ps.updateToolCallStatus = func(context.Context, int64, string, string) error { return entity.ErrNotFound }
	c.ps.markRow(context.Background(), 1, "denied")
	if out.Len() != 0 {
		t.Errorf("logged %s", out.String())
	}
	c.ps.updateToolCallStatus = func(context.Context, int64, string, string) error { return errNoDatabase }
	c.ps.markRow(context.Background(), 1, "denied")
	if out.Len() == 0 {
		t.Error("another failure was not logged")
	}
}
