// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// offerRig is a workspace with a task that was done and is to be started again
// for message 3.
func offerRig(t *testing.T) *waitingRig {
	t.Helper()
	r := newWaitingRig(t)
	r.ps.agentSessions = &fakeSessions{}
	r.ps.pollTasks = r.offersItsConversation(entity.Message{ID: 3, TaskID: waitedTask, Sender: "human", Text: "text-3.", WaitsForAgent: true})
	r.rows.tasks[0].Status = "notstarted"
	r.ps.offerAgain = time.Hour
	return r
}

// stores adds a message as one to a task not started yet: it does not wait.
func (r *waitingRig) stores(id int64) {
	r.rows.set(func() {
		r.rows.messages = append(r.rows.messages, entity.Message{ID: id, TaskID: waitedTask, Sender: "human", Text: fmt.Sprintf("text-%d.", id)})
	})
}

// writes stores a message in the task, and pushes it as a handler does.
func (r *waitingRig) writes(id int64) {
	r.stores(id)
	r.push(id)
}

// becomes gives the task another status, for its reads and the queue alike.
func (r *waitingRig) becomes(status string) {
	r.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, WorkspaceID: 1, Assignee: "agent", Status: status, Messages: r.rows.all(id)}, nil
	}
}

// wantPushes waits for these pushes and no more, each by the texts it holds;
// one that starts with "whole" holds the task too.
func wantPushes(t *testing.T, got func() []string, want ...[]string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); len(got()) < len(want) && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	var have [][]string
	for _, push := range got() {
		var holds []string
		if strings.Contains(push, "Details: ") {
			holds = append(holds, "whole")
		}
		for _, text := range []string{"text-3.", "text-4.", "text-5."} {
			if strings.Contains(push, text) {
				holds = append(holds, text)
			}
		}
		have = append(have, holds)
	}
	if !slices.EqualFunc(have, want, slices.Equal) {
		t.Fatalf("pushed %q, want %q", have, want)
	}
}

// Pushed alone, a message would be all the agent knows of the task, and the
// ones before it would come in the middle of its work.
func TestAMessageBeforeTheFirstHandOverBringsTheWholeTask(t *testing.T) {
	r := offerRig(t)
	c, stop := r.connect(t, true)
	defer stop()
	r.writes(4)
	r.writes(5)
	wantPushes(t, c.got, []string{"whole", "text-3.", "text-4.", "text-5."})
	r.ps.OfferNextTask(context.Background()) // as the fork's first offer comes due
	wantPushes(t, c.got, []string{"whole", "text-3.", "text-4.", "text-5."})
	r.rows.waitsFor(t)
}

// Between the offer and the agent taking the task up, a message follows it,
// once; one the offer held already does not.
func TestAMessageAfterTheOfferFollowsIt(t *testing.T) {
	r := offerRig(t)
	c, stop := r.connect(t, true)
	defer stop()
	time.Sleep(50 * time.Millisecond)
	r.ps.OfferNextTask(context.Background())
	r.push(3)
	r.writes(4)
	r.writes(5)
	wantPushes(t, c.got, []string{"whole", "text-3."}, []string{"text-4."}, []string{"text-5."})
}

// A handler's push of a whole task holds what the poller's offer does, files
// and all, and counts as one: its messages come neither after it nor again.
func TestAHandlersPushHoldsWhatAnOfferDoes(t *testing.T) {
	r := offerRig(t)
	r.rows.set(func() {
		r.rows.messages = append(r.rows.messages, entity.Message{ID: 4, TaskID: waitedTask, Sender: "human", Text: "text-4.",
			Attachments: storedAttachments(`[{"id":"a1","filename":"trace.log","mimeType":"text/plain"}]`)})
	})
	c, stop := r.connect(t, true)
	defer stop()
	time.Sleep(50 * time.Millisecond)
	ctx, block, files := r.ps.Brief(context.Background(), entity.Task{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: "notstarted"})
	if len(files) != 1 || files[0].ID != "a1" || !slices.Equal(agentlink.MessagesOf(ctx), []int64{3}) {
		t.Fatalf("files %v, messages %v", files, agentlink.MessagesOf(ctx))
	}
	r.ps.SendChannelNotification(ctx, waitedTask, "[Task]"+block+"\nDetails: The first request.", files...)
	r.push(3)
	r.push(4)
	r.ps.OfferNextTask(context.Background())
	wantPushes(t, c.got, []string{"whole", "text-3.", "text-4."})
	r.rows.waitsFor(t)
}

// Taken up before the message's turn came, the task is not offered again.
func TestAMessageToATaskJustTakenUp(t *testing.T) {
	r := offerRig(t)
	c, stop := r.connect(t, true)
	defer stop()
	r.ps.OfferNextTask(context.Background())
	r.becomes("ongoing")
	r.ps.offerOver(waitedTask)
	r.stores(4)
	r.ps.look(func() int64 {
		r.ps.giveEarly([]early{
			{ctx: context.Background(), taskID: waitedTask, id: 3, content: "text-3."},
			{ctx: context.Background(), taskID: waitedTask, id: 4, content: "text-4."},
		})
		return 0
	})
	wantPushes(t, c.got, []string{"whole", "text-3."}, []string{"text-4."})
}

// An offer that is over, or went out on a stream since gone, stands for
// nothing: the task is offered whole again.
func TestAnOfferNobodyHasIsMadeAgain(t *testing.T) {
	again := []string{"whole", "text-3.", "text-4."}
	for name, lose := range map[string]func(*waitingRig){
		"taken up, and put back": func(r *waitingRig) { r.ps.offerOver(waitedTask) },
		"on its way to a fork":   func(r *waitingRig) { r.ps.HoldTask(waitedTask)() },
		"long ago": func(r *waitingRig) {
			r.ps.noteOffer(context.Background(), waitedTask, r.session, r.ps.pushStreamOf(r.session))
			o := r.ps.offers[waitedTask]
			o.at = o.at.Add(-offerStands)
			r.ps.offers[waitedTask] = o
		},
		"on an older stream": func(r *waitingRig) { r.ps.noteOffer(context.Background(), waitedTask, r.session, 99) },
		"to a session gone":  func(r *waitingRig) { r.ps.noteOffer(context.Background(), waitedTask, "gone", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			r := offerRig(t)
			c, stop := r.connect(t, true)
			defer stop()
			r.ps.OfferNextTask(context.Background())
			lose(r)
			r.writes(4)
			wantPushes(t, c.got, []string{"whole", "text-3."}, again)
		})
	}
}

// A native agent's turn has the task from the moment it is queued.
func TestAMessageFollowsANativeOffer(t *testing.T) {
	r := offerRig(t)
	l := attachLink(r.ps, "acp1:a")
	l.queues = true
	time.Sleep(60 * time.Millisecond)
	r.writes(4)
	wantPushes(t, l.got, []string{"whole", "text-3.", "text-4."})
	r.writes(5)
	wantPushes(t, l.got, []string{"whole", "text-3.", "text-4."}, []string{"text-5."})
	if !slices.Equal(l.messages[1], []int64{5}) {
		t.Errorf("the second push holds %v", l.messages[1])
	}
}

// Not offered now, the message comes with the offer that is made later, and
// keeps no later one from being told.
func TestAMessageToATaskThatCannotBeOffered(t *testing.T) {
	t.Run("no agent is here", func(t *testing.T) {
		r := offerRig(t)
		r.writes(4)
		time.Sleep(50 * time.Millisecond)
		c, stop := r.connect(t, true)
		defer stop()
		time.Sleep(50 * time.Millisecond)
		r.ps.OfferNextTask(context.Background())
		wantPushes(t, c.got, []string{"whole", "text-3.", "text-4."})
	})
	t.Run("nothing is offered for now", func(t *testing.T) {
		r := offerRig(t)
		c, stop := r.connect(t, true)
		defer stop()
		r.ps.looks = &looks{}
		r.ps.looks.stopped.Store(true)
		r.writes(4)
		time.Sleep(50 * time.Millisecond)
		r.ps.looks.stopped.Store(false)
		r.writes(5)
		wantPushes(t, c.got, []string{"whole", "text-3.", "text-4.", "text-5."})
	})
	t.Run("the task is not read", func(t *testing.T) {
		r := offerRig(t)
		c, stop := r.connect(t, true)
		defer stop()
		r.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, errNotTheRealThing }
		r.ps.giveEarly([]early{{ctx: context.Background(), taskID: waitedTask, id: 4, content: "text-4."}})
		wantPushes(t, c.got)
	})
}

// The task written to is offered, not the one whose turn it is.
func TestOnlyTheTaskWrittenToIsOffered(t *testing.T) {
	r := offerRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	read := r.ps.getTask
	older := entity.Task{ID: 7, WorkspaceID: 1, Assignee: "agent", Status: "notstarted", Body: "older", SortOrder: 1}
	r.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if id == older.ID {
			return older, nil
		}
		return read(ctx, id)
	}
	mine, _ := read(context.Background(), waitedTask)
	mine.Messages = nil
	r.ps.pollTasks = pendingTaskRepo(older, mine)
	r.writes(4)
	wantPushes(t, l.got, []string{"whole", "text-3.", "text-4."})
}

// The agent that asked for its next task has it too.
func TestAMessageFollowsTheNextTaskAskedFor(t *testing.T) {
	r := offerRig(t)
	_, stop := r.connect(t, true)
	defer stop()
	r.ps.noteOffer(offering(context.Background(), []entity.Message{{ID: 3}}), waitedTask, r.session, r.ps.pushStreamOf(r.session))
	if !r.ps.handed(waitedTask) || r.ps.offeredTo(waitedTask) != r.session {
		t.Error("the task is not in its hands")
	}
	r.ps.offerAgain = 0
	if got := r.ps.offeredTo(waitedTask); got != "" {
		t.Errorf("offeredTo = %q, want it offered again at the next tick", got)
	}
}

// What no longer stands is forgotten.
func TestOldOffersAreForgotten(t *testing.T) {
	ps := pushServer(t)
	ps.noteOffer(context.Background(), 1, "a", 1)
	o := ps.offers[1]
	o.at = o.at.Add(-offerStands)
	ps.offers[1] = o
	ps.noteOffer(context.Background(), 2, "a", 1)
	if _, kept := ps.offers[1]; kept || len(ps.offers) != 1 {
		t.Errorf("kept %v", ps.offers)
	}
	if got := ps.pushStreamOf("a"); got != 0 {
		t.Errorf("a stream with no server: %d", got)
	}
}

// Claude Code drops what is pushed just as its stream opens. A native agent's
// stream, for its tools, holds nothing up.
func TestAnOfferWaitsForAStreamToSettle(t *testing.T) {
	took := func(ps *WorkspaceServer) time.Duration {
		from := time.Now()
		ps.settled()
		return time.Since(from)
	}
	ps := pushServer(t)
	ps.done = make(chan struct{})
	ps.streamSettle = 60 * time.Millisecond
	ps.AttachAgentLink(tokenLink{&fakeLink{id: "acp1:a"}})
	ps.setStreamToken("its tools", "its token")
	if d := took(ps); d > 30*time.Millisecond {
		t.Errorf("held up for %v by a native agent's stream", d)
	}
	ps.setStreamToken("s", "")
	if d := took(ps); d < 50*time.Millisecond {
		t.Errorf("waited %v only", d)
	}
	ps.streamSettle = time.Hour
	close(ps.done)
	if d := took(ps); d > time.Second {
		t.Errorf("waited %v after the server closed", d)
	}
}

// tokenLink is a link whose agent streams for its tools with its own token.
type tokenLink struct{ *fakeLink }

func (tokenLink) Token() string { return "its token" }

func TestMessageOf(t *testing.T) {
	ctx := context.Background()
	for want, ctx := range map[int64]context.Context{
		0: agentlink.WithMessages(offering(ctx, nil), 3), // an offer
		3: agentlink.WithMessages(ctx, 3),
	} {
		if got := messageOf(ctx); got != want {
			t.Errorf("messageOf = %d, want %d", got, want)
		}
	}
}
