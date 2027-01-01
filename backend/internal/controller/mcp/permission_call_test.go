// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// cards is a workspace server over tasks 42 and 43 that keep their cards, and
// connections that take answers.
type cards struct {
	ps  *WorkspaceServer
	rec *approvalTelemetry

	mu      sync.Mutex
	msgs    map[int64][]entity.Message
	rows    []entity.ToolCall
	posting func() // called as a card is posted
	readErr error
	postErr error
}

func newCards(t *testing.T, allowed ...string) *cards {
	c := &cards{msgs: map[int64][]entity.Message{42: nil, 43: nil}}
	c.ps, c.rec = approvalServer(t, allowed)
	c.ps.routed = true // as in cluster mode; a server alone is tested apart
	c.ps.sessionTasks = map[string]int64{"one": 42, "two": 42}
	c.ps.idgen = &fakeIDs{}
	c.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.readErr != nil {
			return entity.Task{}, c.readErr
		}
		msgs, ok := c.msgs[id]
		if !ok {
			return entity.Task{}, entity.ErrNotFound
		}
		return entity.Task{ID: id, Status: "ongoing", Messages: slices.Clone(msgs), ToolCalls: slices.Clone(c.rows)}, nil
	}
	c.ps.recordToolCall = func(_ context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.rows = append(c.rows, tc)
		return tc, nil
	}
	c.ps.updateToolCallStatus = func(_ context.Context, id int64, status, _ string) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := range c.rows {
			if c.rows[i].ID == id {
				c.rows[i].Status = status
			}
		}
		return nil
	}
	c.ps.reply = func(_ context.Context, chatID, text string, _ []entity.Attachment, metadata any) (int64, error) {
		if c.posting != nil {
			c.posting()
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.postErr != nil {
			return 0, c.postErr
		}
		task := monoflake.IDFromBase62(chatID).Int64()
		id := int64(701 + len(c.msgs[42]) + len(c.msgs[43]))
		raw, _ := json.Marshal(metadata)
		c.msgs[task] = append(c.msgs[task], entity.Message{ID: id, Sender: "agent", Text: text, CreatedAt: time.Now(), MetadataJSON: raw})
		return id, nil
	}
	c.ps.updateMessageMetadata = func(_ context.Context, task, id int64, metadata any) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, m := range c.msgs[task] {
			if m.ID == id {
				md := map[string]any{}
				_ = json.Unmarshal(m.MetadataJSON, &md)
				if err := entity.CheckClosedCard(md, metadata.(map[string]any)); err != nil {
					return err
				}
				maps.Copy(md, metadata.(map[string]any))
				c.msgs[task][i].MetadataJSON, _ = json.Marshal(md)
			}
		}
		return nil
	}
	return c
}

// statuses is what the cards of a task say, oldest first.
func (c *cards) statuses(task int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var all []string
	for _, m := range c.msgs[task] {
		all = append(all, cardOf(m).Status)
	}
	return strings.Join(all, " ")
}

func (c *cards) want(t *testing.T, task int64, statuses string) {
	t.Helper()
	if got := c.statuses(task); got != statuses {
		t.Errorf("the cards of task %d say %q, want %q", task, got, statuses)
	}
}

func bash(id, command string) agentlink.PermissionRequest {
	return agentlink.PermissionRequest{RequestID: id, ToolName: "Bash", Description: "run", InputPreview: command}
}

func inTask(p agentlink.PermissionRequest, task int64) agentlink.PermissionRequest {
	p.TaskID = monoflake.ID(task).String()
	return p
}

func (c *cards) ask(session string, p agentlink.PermissionRequest) {
	c.ps.relayPermissionRequest(context.Background(), session, p, clientIdentity{})
}

func wantSent(t *testing.T, l *fakeLink, want ...string) {
	t.Helper()
	if _, _, got := l.recorded(); !slices.Equal(got, want) {
		t.Errorf("connection %s was sent %q, want %q", l.id, got, want)
	}
}

func wantExpired(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "(expired)") {
		t.Errorf("the answer returned %v, want it refused as expired", err)
	}
}

// An agent that uses a request id for another call cannot tell the two answers
// apart: the older card closes, and an answer to it reaches nobody.
func TestAnotherCallUnderAnIDInUse(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.ask("one", bash("r", "make"))
	c.want(t, 42, "cancelled pending")

	wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")))
	wantSent(t, one)
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 702, "deny")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=deny")
	c.want(t, 42, "cancelled deny")
}

// The other call may come while the first one's card is still being posted.
func TestAnotherCallWhileTheFirstCardIsPosted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t)
		attachLink(c.ps, "one")
		c.posting = func() {
			c.posting = nil
			go c.ask("one", bash("r", "make"))
			synctest.Wait()
		}
		c.ask("one", bash("r", "ls"))
		synctest.Wait()
		c.want(t, 42, "cancelled pending")
		if call := callNamed(c.ps, "r"); call == nil || call.p.InputPreview != "make" {
			t.Errorf("open: %+v, want the later call alone", call)
		}
	})
}

// Two connections may use one id at once, for two calls or for two tasks: each
// answer reaches the call of its card, and the id alone answers neither.
func TestOneIDForTwoCalls(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		second agentlink.PermissionRequest
		task   int64
		card   int64
	}{
		"another command": {bash("r", "make"), 42, 702},
		"another task":    {inTask(bash("r", "ls"), 43), 43, 702},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			one, two := attachLink(c.ps, "one"), attachLink(c.ps, "two")
			c.ask("one", bash("r", "ls"))
			c.ask("two", tc.second)
			err := c.ps.SendPermissionVerdict(ctx, byID(0, "r", "allow"))
			if !errors.Is(err, ErrAnswerOnCard) {
				t.Errorf("the id alone returned %v, want it refused", err)
			}
			wantSent(t, one)
			wantSent(t, two)
			if err := c.ps.SendPermissionVerdict(ctx, onCard(tc.task, tc.card, "allow")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, one)
			wantSent(t, two, "r=allow")
			if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "deny")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, one, "r=deny")
		})
	}
}

// A connection that takes over a call has only that one under its id.
func TestAskedAgainWhereTheIDIsInUse(t *testing.T) {
	c := newCards(t)
	attachLink(c.ps, "one")
	attachLink(c.ps, "two")
	c.ask("one", bash("r", "ls"))
	c.ask("two", bash("r", "make"))
	c.ask("two", bash("r", "ls"))
	c.want(t, 42, "pending cancelled")
	if got := c.ps.askedBy("r"); got != "two" {
		t.Errorf("the call waits on %q, want two", got)
	}
}

// A client that names only the request id is heard while its task has one card
// with it, answered ones counted: it may be answering one of those.
func TestAnAnswerByRequestIDAlone(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=allow")

	// Asked again after its answer: a new question, with a card of its own.
	c.ask("one", bash("r", "ls"))
	c.want(t, 42, "allow pending")
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); !errors.Is(err, ErrAnswerOnCard) {
		t.Errorf("the id alone returned %v, want it refused", err)
	}
	c.readErr = errNotTheRealThing
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); !errors.Is(err, errNotTheRealThing) {
		t.Errorf("with its task unreadable it returned %v, want the failure", err)
	}
	c.readErr = nil
	wantSent(t, one, "r=allow")
	c.want(t, 42, "allow pending")

	wantExpired(t, c.ps.SendPermissionVerdict(ctx, byID(43, "r", "allow"))) // not that task's
	wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(43, 702, "allow")))
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 702, "deny")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=allow", "r=deny")
}

// The cards are read once the one being posted is there: until then an old
// answer would seem to be for it.
func TestAnAnswerByRequestIDWhileACardIsPosted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newCards(t)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		var err error
		c.posting = func() {
			go func() { err = c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")) }()
			synctest.Wait()
		}
		c.ask("one", bash("r", "make"))
		synctest.Wait()
		if !errors.Is(err, ErrAnswerOnCard) {
			t.Errorf("the answer returned %v, want it refused", err)
		}
		wantSent(t, one)
		c.want(t, 42, "cancelled pending")
	})
}

// A task that is gone, or whose cards cannot be read.
func TestAnAnswerByRequestIDToATaskThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.ps.SetTaskRow(func(context.Context, int64) (entity.Task, error) { return entity.Task{ID: 42}, nil })
	c.readErr = errNotTheRealThing
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); !errors.Is(err, errNotTheRealThing) {
		t.Errorf("got %v, want the failure to read the cards", err)
	}
	wantSent(t, one)
	c.readErr = entity.ErrNotFound
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); !errors.Is(err, ErrTaskGone) {
		t.Errorf("got %v, want the agent of a deleted task refused", err)
	}
	wantSent(t, one, "r=deny")
}

// An extension answers as soon as it sees a card, which may be before the
// server knows the card's id.
func TestAnAnswerToACardJustPosted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t)
		one := attachLink(c.ps, "one")
		var err error
		c.posting = func() {
			go func() { err = c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "deny")) }()
			synctest.Wait()
		}
		c.ask("one", bash("r", "ls"))
		synctest.Wait()
		if err != nil {
			t.Fatal(err)
		}
		wantSent(t, one, "r=deny")
		c.want(t, 42, "deny")
	})
}

// A Stop waits for an answer on its way, and takes one kept for the agent with
// it: the next call under that id is asked about.
func TestStopLeavesNoAnswerBehind(t *testing.T) {
	ctx := context.Background()
	for name, stop := range map[string]func(*cards){
		"after the delivery failed": func(c *cards) {
			_ = c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow"))
			c.ps.SendCancelNotification(ctx, 42)
		},
		"as it fails": func(c *cards) {
			c.ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "one"}, during: func() bool {
				go c.ps.SendCancelNotification(ctx, 42)
				synctest.Wait()
				return false
			}})
			_ = c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newCards(t)
				c.ps.AttachAgentLink(&fakeLink{id: "stops", hasTask: map[int64]bool{42: true}})
				c.ask("one", bash("r", "ls"))
				stop(c)
				synctest.Wait()
				c.want(t, 42, "cancelled")
				two := attachLink(c.ps, "two")
				c.ask("two", bash("r", "ls"))
				wantSent(t, two)
				c.want(t, 42, "cancelled pending")
			})
		})
	}
}

// Nor does an automatic allow, given a moment after its request, come after the
// Stop.
func TestStopBeforeAnAutomaticAllow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t, "Bash")
		one := attachLink(c.ps, "one")
		one.hasTask = map[int64]bool{42: true}
		rows := &recordedToolCalls{}
		withToolCallRecording(c.ps, rows)
		statuses := &toolCallStatuses{}
		c.ps.updateToolCallStatus = statuses.update(nil)
		c.ask("one", bash("r", "ls"))
		c.ps.SendCancelNotification(context.Background(), 42)
		settleAll()
		wantSent(t, one)
		if len(statuses.rows) != 1 || !strings.HasSuffix(statuses.rows[0], "=cancelled") {
			t.Errorf("the call's row moved to %q, want cancelled", statuses.rows)
		}
	})
}

// A request asked again as it is being closed is a new question, not lost.
func TestAskedAgainWhileItCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newCards(t)
		attachLink(c.ps, "one").hasTask = map[int64]bool{42: true}
		two := attachLink(c.ps, "two")
		c.ask("one", bash("r", "ls"))
		mark := c.ps.updateMessageMetadata
		c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
			c.ps.updateMessageMetadata = mark
			go c.ask("two", bash("r", "ls"))
			synctest.Wait()
			return mark(ctx, task, id, metadata)
		}
		c.ps.SendCancelNotification(ctx, 42)
		synctest.Wait()
		c.want(t, 42, "cancelled pending")
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 702, "allow")); err != nil {
			t.Fatal(err)
		}
		wantSent(t, two, "r=allow")
	})
}

// The connection an agent came back on may have no stream yet as the one it left
// takes the answer: it gets it once its stream opens, and nobody is asked again.
func TestAnswerTakenByTheConnectionLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newCards(t)
		c.ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "one"}, during: func() bool {
			go c.ask("two", bash("r", "ls"))
			synctest.Wait()
			return true
		}})
		c.ask("one", bash("r", "ls"))
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		c.want(t, 42, "allow")
		two := attachLink(c.ps, "two")
		c.ps.streamOpened(ctx, "two")
		wantSent(t, two, "r=allow")
		c.want(t, 42, "allow")
		if callNamed(c.ps, "r") != nil {
			t.Error("the answered call is still open")
		}
	})
}

// An MCP agent that asks twice on one connection has the answer that connection
// took. A native one waits on each asking.
func TestAskedAgainOnTheConnectionThatTookTheAnswer(t *testing.T) {
	for id, want := range map[string][]string{"r": {"r=allow"}, "acp1:one:s:c": {"acp1:one:s:c=allow", "acp1:one:s:c=allow"}} {
		t.Run(id, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newCards(t)
				one := &fakeLink{id: "one"}
				again := true
				c.ps.AttachAgentLink(&raceLink{fakeLink: one, during: func() bool {
					if !again {
						return false // the later asking took the first answer
					}
					again = false
					go c.ask("one", bash(id, "ls"))
					synctest.Wait()
					return true
				}})
				c.ask("one", bash(id, "ls"))
				if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				wantSent(t, one, want...)
				c.want(t, 42, "allow")
				if callNamed(c.ps, id) != nil {
					t.Error("the answered call is still open")
				}
			})
		})
	}
}

// A server that knows nothing of a request finds its card in the task: asked
// again after a restart, it goes on there.
func TestAskedAgainAfterARestart(t *testing.T) {
	ctx := context.Background()
	before := newCards(t)
	before.ask("one", bash("r", "ls"))
	before.ask("two", bash("q", "ls"))

	c := newCards(t)
	c.msgs = before.msgs
	three := attachLink(c.ps, "three")
	c.ps.sessionTasks["three"] = 42
	c.ask("three", bash("r", "ls"))
	c.want(t, 42, "pending pending")
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, three, "r=allow")
	c.want(t, 42, "allow pending")

	// Another command than that card's, which nobody waits on.
	c.ask("three", bash("q", "make"))
	c.want(t, 42, "allow cancelled pending")
}

// leftCards are the cards of task 42 that a server which has just started finds:
// one for each request, asked of the server before it.
func leftCards(t *testing.T, asked ...agentlink.PermissionRequest) *cards {
	before, c := newCards(t), newCards(t)
	for _, p := range asked {
		before.ask("one", p)
	}
	c.msgs, c.rows = before.msgs, before.rows
	return c
}

// rowStatuses is what the tool call rows say, oldest first.
func (c *cards) rowStatuses() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var all []string
	for _, r := range c.rows {
		all = append(all, r.Status)
	}
	return strings.Join(all, " ")
}

// A card closed with no call takes its own tool call row with it, not the row
// of a like call asked since, and not one that says something else by now.
func TestAClosedLeftCardCancelsItsRow(t *testing.T) {
	ctx := context.Background()
	c := leftCards(t, bash("r", "ls"), bash("q", "ls"), bash("m", "make"))
	c.rows[2].Status = "denied"
	for _, card := range []int64{701, 703} {
		wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, card, "allow")))
	}
	c.ps.closeLeftRow(ctx, 42, 999, "pending", "cancelled") // no such card
	// The two "ls" rows are alike: the one recorded after card 701 is not its.
	if got, want := c.rowStatuses(), "cancelled pending denied"; got != want {
		t.Errorf("the rows say %q, want %q", got, want)
	}
}

// An answer that comes too late closes its card, and only that one: nobody waits
// on it. The agent then asks on a new one, which takes its answer, from a client
// that names only the request id too.
func TestAnExpiredAnswerClosesItsCard(t *testing.T) {
	ctx := context.Background()
	for name, answer := range map[string]func(card int64) entity.PermissionVerdict{
		"by card":       func(card int64) entity.PermissionVerdict { return onCard(42, card, "allow") },
		"by request id": func(int64) entity.PermissionVerdict { return byID(42, "r", "allow") },
	} {
		t.Run(name, func(t *testing.T) {
			c := leftCards(t, bash("r", "ls"), bash("q", "ls"))
			one := attachLink(c.ps, "one")
			wantExpired(t, c.ps.SendPermissionVerdict(ctx, answer(701)))
			c.want(t, 42, "cancelled pending")
			if !cardOf(c.msgs[42][0]).Expired {
				t.Error("the closed card does not say that it expired")
			}
			if n := len(c.ps.calls); n != 0 {
				t.Errorf("%d calls are still open", n)
			}
			c.ask("one", bash("r", "ls"))
			c.want(t, 42, "cancelled cancelled pending")
			if err := c.ps.SendPermissionVerdict(ctx, answer(703)); err != nil {
				t.Fatal(err)
			}
			wantSent(t, one, "r=allow")
			c.want(t, 42, "cancelled cancelled allow")
		})
	}
}

// By its request id alone, an answer may be for an expired card's command: it is
// not used for another one asked under that id since.
func TestAnAnswerByRequestIDIsNotForAnotherCommand(t *testing.T) {
	ctx := context.Background()
	c := leftCards(t, bash("r", "ls"))
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "make"))
	c.want(t, 42, "cancelled pending")
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "r", "allow")); !errors.Is(err, ErrAnswerOnCard) {
		t.Errorf("got %v, want %v", err, ErrAnswerOnCard)
	}
	wantSent(t, one)
}

// A new request closes the cards a restart left. One an agent waits on stays,
// and so does a native agent's, which closes with its turn.
func TestANewRequestClosesTheCardsNobodyWaitsOn(t *testing.T) {
	c := leftCards(t, bash("r", "ls"), bash("q", "ls"), bash("acp1:one:s:c", "ls"))
	c.ask("two", bash("q", "ls"))
	c.want(t, 42, "pending pending pending")
	c.ask("one", bash("n", "make"))
	c.want(t, 42, "cancelled pending pending pending")
	c.ask("one", bash("m", "make"))
	c.want(t, 42, "cancelled pending pending pending pending")
}

// A task moved while its request waits takes the card, and leaves the request
// with the server that was asked: nothing in the new workspace closes it. A card
// no server has the request of still closes.
func TestACardWaitedOnInAnotherWorkspaceStays(t *testing.T) {
	ctx := context.Background()
	from, to := leftCards(t, bash("q", "ls")), newCards(t)
	to.msgs = from.msgs
	servers := map[int64]*WorkspaceServer{1: from.ps, 2: to.ps}
	m := NewManager(func(id int64, _ string) *WorkspaceServer { return servers[id] })
	m.SetRouted()
	m.Get(1, "u")
	m.Get(2, "u")
	m.Get(3, "u") // one that could not be made
	wantExpired(t, to.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")))
	to.want(t, 42, "cancelled")

	one := attachLink(from.ps, "one")
	from.ask("one", bash("r", "ls"))
	wantExpired(t, to.ps.SendPermissionVerdict(ctx, onCard(42, 702, "allow")))
	to.want(t, 42, "cancelled pending")
	to.ask("two", bash("n", "make"))
	to.want(t, 42, "cancelled pending pending")

	// Moved back, the person still answers it.
	if err := from.ps.SendPermissionVerdict(ctx, onCard(42, 702, "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=allow")
}

// A native agent's card closes only when it is known that no turn is on its way
// to somebody who may wait on it.
func TestAnExpiredAnswerToANativeCard(t *testing.T) {
	for name, tc := range map[string]struct {
		sessions *fakeSessions
		want     string
	}{
		"no turn runs": {&fakeSessions{}, "cancelled"},
		"not readable": {&fakeSessions{fail: errors.New("db down")}, "pending"},
	} {
		t.Run(name, func(t *testing.T) {
			c := leftCards(t, bash("acp1:one:s:c", "ls"))
			c.ps.agentSessions = tc.sessions
			// Not told to have come too late by a database that did not say.
			if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")); tc.sessions.fail != nil {
				if !errors.Is(err, tc.sessions.fail) {
					t.Errorf("the answer: %v, want the failure", err)
				}
			} else {
				wantExpired(t, err)
			}
			c.want(t, 42, tc.want)
		})
	}
}

// An agent may ask again as its card closes: it waits on that card, or asks on a
// new one, and never on a closed one.
func TestAskedAgainAsItsCardExpires(t *testing.T) {
	ctx := context.Background()
	check := func(t *testing.T, c *cards, one *fakeLink, card int64, statuses string) {
		t.Helper()
		synctest.Wait()
		c.want(t, 42, statuses)
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, card, "allow")); err != nil {
			t.Fatal(err)
		}
		wantSent(t, one, "r=allow")
	}
	t.Run("as it is marked", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := leftCards(t, bash("r", "ls"))
			one, mark := attachLink(c.ps, "one"), c.ps.updateMessageMetadata
			c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
				c.ps.updateMessageMetadata = mark
				go c.ask("one", bash("r", "ls"))
				synctest.Wait()
				return mark(ctx, task, id, metadata)
			}
			wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")))
			check(t, c, one, 702, "cancelled pending")
		})
	})
	t.Run("just before", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := leftCards(t, bash("r", "ls"))
			one, read := attachLink(c.ps, "one"), c.ps.getTask
			goOn := make(chan struct{})
			held := false
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := read(ctx, id)
				if !held && callNamed(c.ps, "r") != nil {
					held = true
					<-goOn // the card is read, and not taken yet
				}
				return task, err
			}
			go c.ask("one", bash("r", "ls"))
			synctest.Wait()
			c.ps.closeLeftCard(ctx, 42, 701, nil)
			close(goOn)
			check(t, c, one, 701, "pending")
		})
	})
}

// A card that cannot be read stays as it is.
func TestAnExpiredAnswerWhoseTaskIsNotReadable(t *testing.T) {
	c := leftCards(t, bash("r", "ls"))
	c.readErr = errors.New("db down")
	wantExpired(t, c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")))
	c.want(t, 42, "pending")
}

// A request whose card could not be posted is asked about when it comes again.
func TestAskedAgainWithNoCard(t *testing.T) {
	c := newCards(t)
	attachLink(c.ps, "one")
	c.postErr = errNotTheRealThing
	c.ask("one", bash("r", "ls"))
	c.want(t, 42, "")
	c.postErr = nil
	c.ask("one", bash("r", "ls"))
	c.want(t, 42, "pending")
	c.ask("one", bash("r", "ls"))
	c.want(t, 42, "pending")
}

// Who answered in Slack is written with the answer, so an answer that is refused
// writes nobody's name on the card.
func TestTheCardNamesWhoAnsweredInSlack(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	click := func(user string) error {
		v := onCard(42, 701, "allow")
		v.SlackUserID, v.SlackUserName = user, "name of "+user
		return c.ps.SendPermissionVerdict(ctx, v)
	}
	if err := click("U1"); err != nil {
		t.Fatal(err)
	}
	wantExpired(t, click("U2"))
	card := map[string]any{}
	_ = json.Unmarshal(c.msgs[42][0].MetadataJSON, &card)
	if card["status"] != "allow" || card["slack_user_id"] != "U1" || card["slack_user_name"] != "name of U1" || card["decided_in_slack"] != true {
		t.Errorf("card %v, want it allowed by U1", card)
	}
}

// Of two people who answer at once, the first counts, however long it takes to
// reach the agent.
func TestTwoAnswersAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newCards(t)
		one := &fakeLink{id: "one"}
		var late error
		c.ps.AttachAgentLink(&raceLink{fakeLink: one, during: func() bool {
			go func() { late = c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "deny")) }()
			synctest.Wait()
			return true
		}})
		c.ask("one", bash("r", "ls"))
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		wantExpired(t, late)
		wantSent(t, one, "r=allow")
		c.want(t, 42, "allow")
	})
}

// Allow-all of no task answers a request nobody was asked about.
func TestAllowAllLeavesARequestWithNoTask(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	call := fileID(c.ps, "one", 0, 0, "r")
	c.ps.getTask = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{AllowAllCommands: true}, nil
	}
	c.ps.recheckAllowAll(context.Background(), call)
	wantSent(t, one)
}

// A Stop that comes while an answer is on its way changes nothing about the
// answer once it has arrived.
func TestStopAsAnAnswerArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newCards(t)
		one := &fakeLink{id: "one", hasTask: map[int64]bool{42: true}}
		c.ps.AttachAgentLink(&raceLink{fakeLink: one, during: func() bool {
			go c.ps.SendCancelNotification(ctx, 42)
			synctest.Wait()
			return true
		}})
		c.ask("one", bash("r", "ls"))
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		wantSent(t, one, "r=allow")
		c.want(t, 42, "allow")
	})
}

// A request of an agent with no task is on no card, so an answer that names only
// its id is never for it.
func TestAnAnswerByRequestIDIsForACard(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
	one, loose := attachLink(c.ps, "one"), attachLink(c.ps, "loose")
	raw, _ := json.Marshal(map[string]any{"type": messageTypePermission, "requestId": "1", "toolName": "Bash", "description": "run", "inputPreview": "ls", "status": "pending"})
	c.msgs[42] = []entity.Message{{ID: 701, MetadataJSON: raw}} // from before a restart
	c.ask("loose", bash("1", "make"))

	wantExpired(t, c.ps.SendPermissionVerdict(ctx, byID(42, "1", "allow")))
	wantSent(t, loose, "1=deny")
	c.ask("one", bash("1", "ls"))
	if err := c.ps.SendPermissionVerdict(ctx, byID(42, "1", "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, loose, "1=deny")
	wantSent(t, one, "1=allow")
	c.want(t, 42, "cancelled allow")
}

// A turn may be taken over, or closed, as its card is still being posted: the
// card has one call, which the new connection waits on, or it is closed.
func TestATurnMovesAsItsCardIsPosted(t *testing.T) {
	const id = "acp1:old:s1:c1"
	ctx, turn := context.Background(), agentlink.CutTurn{TaskID: 42}
	for _, stored := range []bool{false, true} { // when it moves
		during := func(t *testing.T, move func(*cards)) *cards {
			c := newCards(t)
			attachLink(c.ps, "acp1:old")
			moves := func() {
				go move(c)
				synctest.Wait()
			}
			post := c.ps.reply
			c.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
				if stored {
					defer moves()
				} else {
					moves()
				}
				return post(ctx, chatID, text, a, metadata)
			}
			c.ask("acp1:old", inTask(bash(id, "ls"), 42))
			synctest.Wait()
			return c
		}
		synctest.Test(t, func(t *testing.T) {
			var taken string
			c := during(t, func(c *cards) {
				taken, _ = c.ps.TakenRequest(ctx, "acp1:new", turn, "s1:c1", bash("", "ls"), noWait)
			})
			now := attachLink(c.ps, "acp1:new")
			if n := len(c.ps.calls); n != 1 || taken != id {
				t.Fatalf("stored %v: %d calls for one card, taken as %q", stored, n, taken)
			}
			if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, now, id+"=allow")
		})
		synctest.Test(t, func(t *testing.T) {
			c := during(t, func(c *cards) { c.ps.CloseCutTurn(ctx, turn, false) })
			c.want(t, 42, "cancelled")
		})
	}
}

// So it is for a card whose posting began as the turn's cards were being read.
func TestTakenRequestReadsACardJustPosted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t)
		const id = "acp1:old:s1:c1"
		attachLink(c.ps, "acp1:old")
		stored, posted, post, read := make(chan struct{}), make(chan struct{}), c.ps.reply, c.ps.getTask
		c.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
			card, err := post(ctx, chatID, text, a, metadata)
			close(stored)
			<-posted
			return card, err
		}
		c.ps.getTask = func(ctx context.Context, task int64) (entity.Task, error) {
			c.ps.getTask = read
			go c.ask("acp1:old", inTask(bash(id, "ls"), 42))
			<-stored
			return read(ctx, task)
		}
		var taken string
		go func() {
			taken, _ = c.ps.TakenRequest(context.Background(), "acp1:new", agentlink.CutTurn{TaskID: 42}, "s1:c1", bash("", "ls"), noWait)
		}()
		synctest.Wait()
		close(posted)
		synctest.Wait()
		if n := len(c.ps.calls); n != 1 || taken != id {
			t.Errorf("%d calls for one card, taken as %q", n, taken)
		}
	})
}

// A call filed only to look at an answered card is waited for, and the card then
// read again: taken for one that waits, its answer would never be handed over.
func TestTakenRequestAsItsAnsweredCardIsLookedAt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		m := newMoving(t)
		m.says(5, 1, "agent", strings.Replace(lsCard, `"pending"`, `"allow","heldForAgent":true`, 1))
		looked, _, _ := m.ps.cardCall(ctx, 42, 5)
		var got string
		go func() {
			_, got = m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) { t.Error("it waits on an answered card") })
		}()
		synctest.Wait()
		m.ps.endCall(looked, callClosed)
		looked.unlock()
		synctest.Wait()
		if got != "allow" {
			t.Errorf("took %q, want the allow kept on the card", got)
		}
	})
}

// A connection that asks again for a call the one it left has just replaced is
// asked anew; so is one that goes back to the call it replaced itself.
func TestAskedAgainAsItIsReplaced(t *testing.T) {
	for _, session := range []string{"two", "one"} {
		t.Run(session, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newCards(t)
				links := map[string]*fakeLink{"one": attachLink(c.ps, "one"), "two": attachLink(c.ps, "two")}
				c.ask("one", bash("r", "ls"))
				mark := c.ps.updateMessageMetadata
				c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
					c.ps.updateMessageMetadata = mark
					go c.ask(session, bash("r", "ls"))
					synctest.Wait()
					return mark(ctx, task, id, metadata)
				}
				c.ask("one", bash("r", "make"))
				synctest.Wait()
				waits := slices.IndexFunc(c.msgs[42], func(m entity.Message) bool {
					return cardOf(m).Status == "pending" && cardOf(m).InputPreview == "ls"
				})
				if waits < 0 {
					t.Fatalf("no card waits for the request asked last: %s", c.statuses(42))
				}
				if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, c.msgs[42][waits].ID, "allow")); err != nil {
					t.Fatal(err)
				}
				wantSent(t, links[session], "r=allow")
			})
		})
	}
}

// A connection that asks something else as it takes a call over waits for that
// one alone: the call it left is not asked anew.
func TestReplacedAfterItWasAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t)
		attachLink(c.ps, "one")
		attachLink(c.ps, "two")
		c.ask("two", bash("r", "ls"))
		c.ask("one", bash("r", "make"))
		mark := c.ps.updateMessageMetadata
		c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
			c.ps.updateMessageMetadata = mark
			go c.ask("one", bash("r", "test"))
			synctest.Wait()
			return mark(ctx, task, id, metadata)
		}
		c.ask("one", bash("r", "ls"))
		synctest.Wait()
		c.want(t, 42, "cancelled cancelled pending")
	})
}

// The card a native agent's request replaces is closed even as the agent's
// connection ends, and nothing new is posted for one that has ended.
func TestReplacedAsTheConnectionEnds(t *testing.T) {
	c := newCards(t)
	attachLink(c.ps, "one")
	mark, post := c.ps.updateMessageMetadata, c.ps.reply
	c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, metadata any) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return mark(ctx, task, id, metadata)
	}
	c.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return post(ctx, chatID, text, a, metadata)
	}
	ctx, cut := context.WithCancel(context.Background())
	c.ps.HandlePermissionRequest(ctx, "one", bash("r", "ls"))
	cut()
	c.ps.HandlePermissionRequest(ctx, "one", bash("r", "make"))
	c.want(t, 42, "cancelled")
}

// An agent that asked something else under the id would take the answer for that
// one's: it is refused from then on, even before the older card is closed.
func TestAnsweredAsItIsReplaced(t *testing.T) {
	t.Run("before it is answered", func(t *testing.T) {
		c := newCards(t)
		one := attachLink(c.ps, "one")
		c.ps.allowTool = func(_ context.Context, rule string) ([]string, error) {
			t.Errorf("the rule %q was saved by an answer that is refused", rule)
			return nil, nil
		}
		c.ask("one", agentlink.PermissionRequest{RequestID: "r", ToolName: "Read"})
		fileAsked(c.ps, "one", 42, 702, bash("r", "make"))
		wantExpired(t, c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow_always")))
		wantSent(t, one)
	})
	t.Run("as it is answered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c := newCards(t)
			one := attachLink(c.ps, "one")
			c.ask("one", bash("r", "ls"))
			c.ps.calls[0].row = 9
			c.ps.updateToolCallStatus = func(context.Context, int64, string, string) error {
				c.ps.updateToolCallStatus = nil
				go c.ask("one", bash("r", "make"))
				synctest.Wait()
				return nil
			}
			wantExpired(t, c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")))
			synctest.Wait()
			wantSent(t, one)
			c.want(t, 42, "cancelled pending")
		})
	})
}

// A call read from its card was never asked here. Asked, it is locked like any
// other, or unlocking it would wait for ever.
func TestACallReadFromItsCardIsLockedAsItIsAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCards(t)
		attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		c.ps.endCall(callNamed(c.ps, "r"), callClosed) // as a restart forgets it
		if call, _ := c.ps.pendingCall(context.Background(), 42, 701); call == nil {
			t.Fatal("the card was not read")
		}
		c.ask("one", bash("r", "ls"))
		c.want(t, 42, "pending")
	})
}

// Two servers over one store. An answer the first keeps for an agent that was
// away is out of date once the card was answered on the second: that answer
// stays, and the first neither sends nor writes its own.
func TestAKeptAnswerYieldsToTheCard(t *testing.T) {
	ctx := context.Background()
	for name, back := range map[string]func(*cards){
		"asked again":    func(c *cards) { c.ask("two", bash("r", "ls")) },
		"stream reopens": func(c *cards) { c.ps.streamOpened(ctx, "one") },
		"answered again": func(c *cards) { wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow"))) },
	} {
		t.Run(name, func(t *testing.T) {
			first, second := newCards(t), newCards(t)
			second.ps.getTask, second.ps.reply, second.ps.updateMessageMetadata = first.ps.getTask, first.ps.reply, first.ps.updateMessageMetadata

			away := true
			one := &fakeLink{id: "one"}
			first.ps.AttachAgentLink(&raceLink{fakeLink: one, during: func() bool { return !away }})
			first.ask("one", bash("r", "ls"))
			if err := first.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
				t.Fatalf("got %v, want the answer held", err)
			}

			moved := attachLink(second.ps, "two")
			second.ask("two", bash("r", "ls"))
			if err := second.ps.SendPermissionVerdict(ctx, onCard(42, 701, "deny")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, moved, "r=deny")

			away = false
			returned := attachLink(first.ps, "two")
			back(first)
			wantSent(t, one, "r=allow") // the try that failed
			wantSent(t, returned)
			if got, _, _ := strings.Cut(first.statuses(42), " "); got != "deny" {
				t.Errorf("the card says %q, want the answer given on the second server", got)
			}
		})
	}
}
