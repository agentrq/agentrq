// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// databaseOf has every read and write of a bench fail while the returned flag
// is set.
func databaseOf(c *cards) (away *atomic.Bool) {
	away = &atomic.Bool{}
	ps := c.ps
	get, list, post, record, patch := ps.getTask, ps.listTasks, ps.reply, ps.recordToolCall, ps.updateMessageMetadata
	ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if away.Load() {
			return entity.Task{}, errNoDatabase
		}
		return get(ctx, id)
	}
	ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
		if away.Load() {
			return nil, errNoDatabase
		}
		return list(ctx, f)
	}
	ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		if away.Load() {
			return 0, errNoDatabase
		}
		return post(ctx, chat, text, a, md)
	}
	ps.recordToolCall = func(ctx context.Context, tc entity.ToolCall) (entity.ToolCall, error) {
		if away.Load() {
			return tc, errNoDatabase
		}
		return record(ctx, tc)
	}
	ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		if away.Load() {
			return errNoDatabase
		}
		return patch(ctx, task, id, md)
	}
	return away
}

// asked is how many permission cards a task has.
func (c *cards) asked(task int64) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range c.msgs[task] {
		if cardOf(m).Type == messageTypePermission {
			n++
		}
	}
	return n
}

// said is what a task's thread says besides its cards.
func (c *cards) said(task int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var all []string
	for _, m := range c.msgs[task] {
		if cardOf(m).Type == "" {
			all = append(all, m.Text)
		}
	}
	return strings.Join(all, "\n")
}

// a while is long enough for several tries.
const aWhile = 100 * time.Millisecond

func verdictsOf(l *fakeLink) []string {
	_, _, verdicts := l.recorded()
	return verdicts
}

const nativeAsk = "acp1:a:s1:c1"

// asking is a way an agent asks, with the connection that hears the answer.
var asking = []struct {
	name, session string
	p             agentlink.PermissionRequest
}{
	{"a native agent, which names its task", "acp1:a", inTask(bash(nativeAsk, "ls"), 42)},
	{"a session on its task", "one", bash("1", "ls")},
	{"a session on no task", "new", bash("1", "ls")},
}

// A failed read is not "no task": the request is kept, and asked once when the
// database is back.
func TestARequestMadeWhileTheDatabaseIsAwayIsAskedOnceItIsBack(t *testing.T) {
	retrySoon(t)
	for _, a := range asking {
		t.Run(a.name, func(t *testing.T) {
			c := newCards(t)
			link := attachLink(c.ps, a.session)
			away := databaseOf(c)
			away.Store(true)
			c.ask(a.session, a.p)
			time.Sleep(aWhile)
			if n := c.asked(42); n != 0 || len(verdictsOf(link)) != 0 {
				t.Fatalf("while away: %d cards, told %q", n, verdictsOf(link))
			}

			away.Store(false)
			eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
			time.Sleep(aWhile)
			if n := c.asked(42); n != 1 || len(verdictsOf(link)) != 0 {
				t.Fatalf("back: %d cards, told %q", n, verdictsOf(link))
			}
			if err := c.ps.SendPermissionVerdict(context.Background(), byID(42, a.p.RequestID, "allow")); err != nil {
				t.Fatal(err)
			}
			wantSent(t, link, a.p.RequestID+"=allow")
		})
	}
}

// The database may go between the lookup and the card: nobody was asked, so it
// is posted later, and one stored although its write failed is the card.
func TestACardThatCouldNotBePostedIsPostedOnce(t *testing.T) {
	retrySoon(t)
	for _, stored := range []bool{false, true} {
		c := newCards(t)
		link := attachLink(c.ps, "one")
		post := c.ps.reply
		var failed atomic.Bool
		c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
			if failed.Swap(true) {
				return post(ctx, chat, text, a, md)
			}
			if stored {
				if _, err := post(ctx, chat, text, a, md); err != nil {
					return 0, err
				}
			}
			return 0, errNoDatabase
		}
		c.ask("one", bash("1", "ls"))
		eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
		time.Sleep(aWhile)
		if n := c.asked(42); n != 1 {
			t.Fatalf("stored %v: %d cards, want one", stored, n)
		}
		c.want(t, 42, "pending")
		if err := c.ps.SendPermissionVerdict(context.Background(), byID(42, "1", "deny")); err != nil {
			t.Fatal(err)
		}
		wantSent(t, link, "1=deny")
		// One tool call, however often it was tried.
		if rows := c.rowStatuses(); rows != "denied" {
			t.Errorf("stored %v: the tool calls say %q", stored, rows)
		}
	}
}

// Neither a rule nor allow-all allows what is asked while the database is away;
// both do once it is back.
func TestNothingIsAllowedWhileTheDatabaseIsAway(t *testing.T) {
	retrySoon(t)
	for _, by := range []string{"a rule", "allow-all"} {
		for _, a := range asking {
			t.Run(by+", "+a.name, func(t *testing.T) {
				var c *cards
				if by == "a rule" {
					c = newCards(t, "Bash")
				} else {
					c = newCards(t)
					get := c.ps.getTask
					c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
						task, err := get(ctx, id)
						task.AllowAllCommands = true
						return task, err
					}
				}
				link := attachLink(c.ps, a.session)
				if by == "allow-all" && a.p.TaskID == "" {
					// Allow-all is for a task the session set ongoing.
					c.ps.sessionTaken = map[string][]takenTask{a.session: {{id: 42, n: 1}}}
				}
				away := databaseOf(c)
				away.Store(true)
				c.ask(a.session, a.p)
				time.Sleep(autoAllowDelay + aWhile)
				if got := verdictsOf(link); len(got) != 0 {
					t.Fatalf("while away it was told %q", got)
				}

				away.Store(false)
				eventually(t, "it is not allowed", func() bool {
					return slices.Equal(verdictsOf(link), []string{a.p.RequestID + "=allow"})
				})
				if n := c.asked(42); n != 0 {
					t.Errorf("%d cards, want none", n)
				}
			})
		}
	}
}

// With no task open there is nobody to ask: the request is refused, not left.
func TestARequestWithNoTaskIsRefusedNotLeft(t *testing.T) {
	retrySoon(t)
	for _, afterAnOutage := range []bool{false, true} {
		c := newCards(t)
		c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
		link := attachLink(c.ps, "new")
		away := databaseOf(c)
		away.Store(afterAnOutage)
		c.ask("new", bash("1", "ls"))
		if afterAnOutage {
			time.Sleep(aWhile)
			wantSent(t, link)
			away.Store(false)
		}
		eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{"1=deny"}) })
		if calls := callsNamed(c.ps, "1"); len(calls) != 0 || c.asked(42) != 0 {
			t.Errorf("%d calls and %d cards left", len(calls), c.asked(42))
		}
	}
}

// A task closed, moved or deleted before anybody could be asked has its request
// refused, and says so where it is still there.
func TestAKeptRequestOfATaskGoneMeanwhileIsRefused(t *testing.T) {
	retrySoon(t)
	for _, gone := range []string{"closed", "moved"} {
		c := newCards(t)
		link := attachLink(c.ps, "one")
		away := databaseOf(c)
		var closed atomic.Bool
		c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
			if closed.Load() {
				return 1, nil
			}
			return 0, nil
		})
		away.Store(true)
		c.ask("one", bash("1", "ls"))
		if gone == "closed" {
			closed.Store(true)
		} else {
			c.mu.Lock()
			delete(c.msgs, 42)
			c.mu.Unlock()
		}
		away.Store(false)
		eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{"1=deny"}) })
		if n := c.asked(42); n != 0 {
			t.Errorf("%s: %d cards, want none", gone, n)
		}
		if said := c.said(42); (gone == "closed") != strings.Contains(said, "completed or rejected") {
			t.Errorf("%s: the task says %q", gone, said)
		}
	}
}

// What ends a request while it is kept ends it for good: its agent gone, the
// request withdrawn, or a Stop.
func TestAKeptRequestThatEndedIsNotAsked(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		session string
		end     func(c *cards, l *fakeLink)
		told    []string
	}{
		"its agent is gone": {session: "acp1:a", end: func(c *cards, l *fakeLink) { c.ps.DetachAgentLink(ctx, l.ID()) }},
		"it is withdrawn":   {session: "acp1:a", end: func(c *cards, _ *fakeLink) { c.ps.ClosePermissionRequest(ctx, nativeAsk) }},
		"a Stop":            {session: "acp1:a", end: func(c *cards, _ *fakeLink) { c.ps.StopTask(ctx, 42) }, told: []string{nativeAsk + "=deny"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			link := attachLink(c.ps, tc.session)
			away := databaseOf(c)
			away.Store(true)
			c.ask(tc.session, inTask(bash(nativeAsk, "ls"), 42))
			tc.end(c, link)
			away.Store(false)
			time.Sleep(aWhile)
			if n := c.asked(42); n != 0 || !slices.Equal(verdictsOf(link), tc.told) {
				t.Errorf("%d cards, told %q, want none and %q", n, verdictsOf(link), tc.told)
			}
			if calls := callsNamed(c.ps, nativeAsk); len(calls) != 0 {
				t.Errorf("%d calls left", len(calls))
			}
		})
	}
}

// A request asked again while it is kept is one request, answered where it was
// asked last.
func TestAKeptRequestAskedAgainIsOneRequest(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	first, second := attachLink(c.ps, "one"), attachLink(c.ps, "two")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	c.ask("two", bash("1", "ls"))
	away.Store(false)
	eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
	time.Sleep(aWhile)
	if err := c.ps.SendPermissionVerdict(context.Background(), byID(42, "1", "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, first)
	wantSent(t, second, "1=allow")
	if n := c.asked(42); n != 1 {
		t.Errorf("%d cards, want one", n)
	}
}

// keptOnly has a request kept for d before it is refused.
func keptOnly(t *testing.T, d time.Duration) {
	was := keptFor
	keptFor = d
	t.Cleanup(func() { keptFor = was })
}

// retryNever has nothing tried again during the test, so that only the agent
// asking again moves a kept request, and ends it with the test.
func retryNever(t *testing.T, ps *WorkspaceServer) {
	was := sayAgain
	sayAgain = time.Hour
	ps.done = make(chan struct{})
	t.Cleanup(func() { ps.Close(); sayAgain = was })
}

// After about an hour the request is refused, and asked again it is kept and
// tried again.
func TestARequestKeptTooLongIsRefused(t *testing.T) {
	retrySoon(t)
	keptOnly(t, 100*time.Millisecond)
	c := newCards(t)
	link := attachLink(c.ps, "one")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{"1=deny"}) })
	eventually(t, "the call is left", func() bool { return len(callsNamed(c.ps, "1")) == 0 })

	c.ask("one", bash("1", "ls"))
	away.Store(false)
	eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
}

// A request kept at the door is asked once its sender is admitted, dropped if
// it is not, and refused after about an hour of no answer.
func TestKeepPermissionRequest(t *testing.T) {
	retrySoon(t)
	keptOnly(t, 1500*time.Millisecond)
	ctx := context.Background()
	body := permissionNotification("r1", "Bash")
	for _, sender := range []string{"admitted", "not admitted", "never checked"} {
		c := newCards(t)
		namedSession(t, c.ps, "one")
		link := attachLink(c.ps, "one")
		var checks, admitted atomic.Int32
		admit := func(context.Context) (bool, error) {
			if checks.Add(1) < 3 || sender == "never checked" {
				return false, errNoDatabase
			}
			admitted.Add(1)
			return sender == "admitted", nil
		}
		if !c.ps.KeepPermissionRequest(ctx, "one", body, admit) || !c.ps.KeepPermissionRequest(ctx, "one", body, admit) {
			t.Fatal("not kept")
		}
		eventually(t, sender+": the request is not settled", func() bool {
			switch sender {
			case "admitted":
				return c.asked(42) == 1
			case "not admitted":
				return admitted.Load() > 0
			}
			return slices.Equal(verdictsOf(link), []string{"r1=deny"})
		})
		time.Sleep(aWhile)
		if n := c.asked(42); (sender == "admitted") != (n == 1) || n > 1 {
			t.Errorf("%s: %d cards", sender, n)
		}
		if sender != "never checked" && len(verdictsOf(link)) != 0 {
			t.Errorf("%s: told %q", sender, verdictsOf(link))
		}
	}
}

// Only a permission request of a session connected here is kept. One that takes
// another's id has the old card answer nobody at once, and closes it once its
// sender is admitted.
func TestKeepPermissionRequestOnlyFromHere(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	c := newCards(t)
	namedSession(t, c.ps, "one")
	link := attachLink(c.ps, "one")
	var back atomic.Bool
	never := func(context.Context) (bool, error) {
		if !back.Load() {
			return false, errNoDatabase
		}
		return true, nil
	}
	for name, tc := range map[string]struct {
		session string
		body    []byte
	}{
		"another session":     {"nobody", permissionNotification("r1", "Bash")},
		"another method":      {"one", []byte(`{"method":"notifications/initialized"}`)},
		"no message to parse": {"one", []byte(`{`)},
	} {
		if c.ps.KeepPermissionRequest(ctx, tc.session, tc.body, never) {
			t.Errorf("%s: kept", name)
		}
	}
	c.ask("one", bash("r1", "ls"))
	c.want(t, 42, "pending")
	if !c.ps.KeepPermissionRequest(ctx, "one", permissionNotification("r1", "Write"), never) {
		t.Fatal("not kept")
	}
	wantExpired(t, c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")))
	wantSent(t, link)
	back.Store(true)
	eventually(t, "the new one is not asked", func() bool { return c.statuses(42) == "cancelled pending" })
}

// The thread may fail to be read where the task's row is: without it nobody
// knows of a card already there, or of allow-all, so nothing is posted yet.
func TestARequestWhoseThreadCannotBeReadIsKept(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	attachLink(c.ps, "one")
	get := c.ps.getTask
	c.ps.SetTaskRow(get)
	var away atomic.Bool
	away.Store(true)
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if away.Load() {
			return entity.Task{}, errNoDatabase
		}
		return get(ctx, id)
	}
	c.ask("one", bash("1", "ls"))
	time.Sleep(aWhile)
	if n := c.asked(42); n != 0 {
		t.Fatalf("%d cards with no thread read", n)
	}
	away.Store(false)
	eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
}

// An agent uses an id again: the allow it had and has not confirmed is for the
// last request, and must not be given to the kept one.
func TestAKeptRequestIsNotGivenTheLastOnesAnswer(t *testing.T) {
	c := newCards(t)
	namedSession(t, c.ps, "one")
	c.ps.unheard = []*unheardVerdict{{sessID: "one", requestID: "r1"}, {sessID: "two", requestID: "r1"}}
	never := func(context.Context) (bool, error) { return false, errNoDatabase }
	if !c.ps.KeepPermissionRequest(context.Background(), "one", permissionNotification("r1", "Bash"), never) {
		t.Fatal("not kept")
	}
	c.ps.confirmingMu.Lock()
	defer c.ps.confirmingMu.Unlock()
	if len(c.ps.unheard) != 1 || c.ps.unheard[0].sessID != "two" {
		t.Errorf("answers still to be said: %+v", c.ps.unheard)
	}
}

// Allow-all turned on while a request is kept does not answer it: its sender is
// still to be checked, and its task read.
func TestAllowAllTurnedOnDoesNotAnswerARequestNobodyWasAskedAbout(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	namedSession(t, c.ps, "one")
	link := attachLink(c.ps, "one")
	var allowed, checked atomic.Bool
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		task, err := get(ctx, id)
		task.AllowAllCommands = allowed.Load()
		return task, err
	}
	admit := func(context.Context) (bool, error) {
		if !checked.Load() {
			return false, errNoDatabase
		}
		return true, nil
	}
	body := []byte(`{"method":"notifications/claude/channel/permission_request","params":{"request_id":"r1","tool_name":"Bash","task_id":"` + monoflake.ID(42).String() + `"}}`)
	if !c.ps.KeepPermissionRequest(context.Background(), "one", body, admit) {
		t.Fatal("not kept")
	}
	allowed.Store(true)
	if n := c.ps.AllowOutstandingRequests(context.Background(), 42); n != 0 || len(verdictsOf(link)) != 0 {
		t.Fatalf("allowed %d, told %q, its sender not checked", n, verdictsOf(link))
	}
	checked.Store(true)
	eventually(t, "allow-all does not allow it once it can be asked", func() bool {
		return slices.Equal(verdictsOf(link), []string{"r1=allow"})
	})
}

// What the workspace's rules allow is allowed on a closed task when it is asked
// at once, and so it is after an outage.
func TestAKeptRequestTheRulesAllowIsAllowedThoughItsTaskClosed(t *testing.T) {
	retrySoon(t)
	c := newCards(t, "Read")
	link := attachLink(c.ps, "one")
	away := databaseOf(c)
	var closed atomic.Bool
	c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
		if closed.Load() {
			return 1, nil
		}
		return 0, nil
	})
	away.Store(true)
	// Named by nothing, the rules would allow it before its task was looked up.
	c.ask("one", agentlink.PermissionRequest{RequestID: "1", ToolName: "Read"})
	closed.Store(true)
	away.Store(false)
	eventually(t, "it is not allowed", func() bool { return slices.Equal(verdictsOf(link), []string{"1=allow"}) })
}

// held puts a request with the kept ones, with no try of its own to come.
func held(ps *WorkspaceServer, k *keptRequest) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.keepLocked(k)
}

// rowWrites records what is written to tool call rows.
func rowWrites(c *cards) func() string {
	var mu sync.Mutex
	var all []string
	c.ps.updateToolCallStatus = func(_ context.Context, id int64, status, _ string) error {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, fmt.Sprintf("%d %s", id, status))
		return nil
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(all, ", ")
	}
}

func recorded(p agentlink.PermissionRequest, row int64) agentlink.PermissionRequest {
	p.ToolCallRowID = row
	return p
}

// The row an agent's engine recorded for a request is its request's: nothing of
// a dropped, withdrawn or replaced one goes on saying that it waits for a
// person, and one whose agent is gone is left to whatever takes its turn over.
func TestTheRecordedRowOfAKeptRequest(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	p := recorded(inTask(bash(nativeAsk, "ls"), 42), 7)
	for name, tc := range map[string]struct {
		end  func(c *cards)
		want string
	}{
		"its sender may not": {want: "7 cancelled", end: func(c *cards) {
			k := c.ps.arrived("acp1:a", p, clientIdentity{})
			k.admit = func(context.Context) (bool, error) { return false, nil }
			held(c.ps, k)
			c.ps.tryKept(ctx, k)
		}},
		"it is withdrawn": {want: "7 cancelled", end: func(c *cards) {
			c.ask("acp1:a", p)
			c.ps.ClosePermissionRequest(ctx, nativeAsk)
		}},
		"another takes its id": {want: "7 cancelled", end: func(c *cards) {
			c.ask("acp1:a", p)
			c.ask("acp1:a", recorded(inTask(bash(nativeAsk, "make"), 42), 8))
		}},
		"its agent is gone": {want: "", end: func(c *cards) {
			c.ask("acp1:a", p)
			c.ps.DetachAgentLink(ctx, "acp1:a")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			attachLink(c.ps, "acp1:a")
			writes := rowWrites(c)
			databaseOf(c).Store(true)
			tc.end(c)
			time.Sleep(aWhile)
			if got := writes(); got != tc.want {
				t.Errorf("the rows were written %q, want %q", got, tc.want)
			}
		})
	}
}

// A panic ends nothing silently: before there is a call the request is tried
// again, and after it is refused.
func TestAKeptRequestWhoseRetryPanics(t *testing.T) {
	retrySoon(t)
	for _, when := range []string{"before it is filed", "as it is asked"} {
		c := newCards(t)
		link := attachLink(c.ps, "one")
		var back, panicked atomic.Bool
		get, post := c.ps.getTask, c.ps.reply
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			if !back.Load() {
				return entity.Task{}, errNoDatabase
			}
			if when == "before it is filed" && panicked.CompareAndSwap(false, true) {
				panic("a retry")
			}
			return get(ctx, id)
		}
		c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
			if when == "as it is asked" && panicked.CompareAndSwap(false, true) {
				panic("a retry")
			}
			return post(ctx, chat, text, a, md)
		}
		c.ask("one", bash("1", "ls"))
		back.Store(true)
		eventually(t, when+": the request is left", func() bool {
			if when == "before it is filed" {
				return c.asked(42) == 1
			}
			return slices.Equal(verdictsOf(link), []string{"1=deny"})
		})
	}
}

// Asked again while nobody can check who asks, a request whose card waits, its
// answer not yet delivered, gives that sender nothing.
func TestASenderNotAdmittedGetsNoKeptAnswer(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	namedSession(t, c.ps, "two")
	other := attachLink(c.ps, "two")
	c.ask("one", bash("1", "ls"))
	if err := c.ps.SendPermissionVerdict(context.Background(), byID(42, "1", "allow")); !errors.Is(err, ErrVerdictHeld) {
		t.Fatalf("the answer returned %v", err)
	}
	var checked atomic.Int32
	body := []byte(`{"method":"notifications/claude/channel/permission_request","params":{"request_id":"1","tool_name":"Bash","description":"run","input_preview":"ls"}}`)
	if !c.ps.KeepPermissionRequest(context.Background(), "two", body, func(context.Context) (bool, error) {
		checked.Add(1)
		return false, nil
	}) {
		t.Fatal("not kept")
	}
	eventually(t, "the sender is not checked", func() bool { return checked.Load() > 0 })
	time.Sleep(aWhile)
	wantSent(t, other)
	if got := c.ps.askedBy("1"); got != "one" {
		t.Errorf("the request waits on %q", got)
	}
}

// Another server may change the rules while a request is kept: the ones stored
// when it is asked decide.
func TestAKeptRequestIsAskedUnderTheStoredRules(t *testing.T) {
	retrySoon(t)
	for _, stored := range []string{"", "Bash"} {
		had := []string{"Bash"}
		if stored != "" {
			had = nil
		}
		c := newCards(t, had...)
		link := attachLink(c.ps, "one")
		var unread atomic.Bool
		unread.Store(true)
		c.ps.SetRules(func(context.Context) ([]string, error) {
			if unread.Swap(false) {
				return nil, errNoDatabase
			}
			return strings.Fields(stored), nil
		})
		away := databaseOf(c)
		away.Store(true)
		c.ask("one", bash("1", "ls"))
		away.Store(false)
		if stored == "" {
			eventually(t, "nobody is asked", func() bool { return c.asked(42) == 1 })
			time.Sleep(autoAllowDelay + aWhile)
			wantSent(t, link)
		} else {
			eventually(t, "it is not allowed", func() bool { return slices.Equal(verdictsOf(link), []string{"1=allow"}) })
		}
	}
}

// A server removed, or given to another instance, leaves what it kept alone.
func TestARemovedServerAsksNothingItKept(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	c.ps.done = make(chan struct{})
	link := attachLink(c.ps, "one")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	c.ps.Close()
	away.Store(false)
	time.Sleep(aWhile)
	if c.asked(42) != 0 || c.said(42) != "" || c.rowStatuses() != "" {
		t.Errorf("%d cards, %q said, rows %q", c.asked(42), c.said(42), c.rowStatuses())
	}
	wantSent(t, link)
}

// An agent that asks again before the next try goes through the same door: the
// closings since it first asked count.
func TestARequestRepeatedBeforeTheNextTryIsChecked(t *testing.T) {
	c := newCards(t)
	retryNever(t, c.ps)
	link := attachLink(c.ps, "one")
	var closed atomic.Bool
	c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
		if closed.Load() {
			return 1, nil
		}
		return 0, nil
	})
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	away.Store(false)
	closed.Store(true)
	c.ask("one", bash("1", "ls"))
	wantSent(t, link, "1=deny")
	if c.asked(42) != 0 {
		t.Errorf("%d cards", c.asked(42))
	}
}

// The card it then posts waits for anybody who may answer it.
func TestARequestRepeatedBeforeTheNextTryTakesAnyAnswer(t *testing.T) {
	c := newCards(t)
	retryNever(t, c.ps)
	link := attachLink(c.ps, "one")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	away.Store(false)
	c.ask("one", bash("1", "ls"))
	if err := c.ps.SendPermissionVerdict(context.Background(), byExtension(42, "1", "allow", "guard")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, link, "1=allow")
}

// A task completed while the card was being written, before the write failed,
// was completed after the request was asked.
func TestAClosingDuringTheFailedWriteCounts(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	link := attachLink(c.ps, "one")
	var closedAt atomic.Value
	closedAt.Store(time.Time{})
	c.ps.SetClosings(func(_ context.Context, _ int64, since time.Time) (int, error) {
		if closedAt.Load().(time.Time).After(since) {
			return 1, nil
		}
		return 0, nil
	})
	post := c.ps.reply
	var failed atomic.Bool
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		if failed.Swap(true) {
			return post(ctx, chat, text, a, md)
		}
		time.Sleep(time.Millisecond)
		closedAt.Store(time.Now())
		time.Sleep(time.Millisecond)
		return 0, errNoDatabase
	}
	c.ask("one", bash("1", "ls"))
	eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{"1=deny"}) })
	if c.asked(42) != 0 {
		t.Errorf("%d cards", c.asked(42))
	}
}

// Allowed by a rule or by allow-all before the next try, a request whose card
// failed leaves one tool call and no card that waits.
func TestAllowedAfterACardThatFailed(t *testing.T) {
	retrySoon(t)
	for _, by := range []string{"a rule", "allow-all"} {
		for _, stored := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, card stored %v", by, stored), func(t *testing.T) {
				c := newCards(t)
				link := attachLink(c.ps, "one")
				if by == "allow-all" {
					// Allow-all is for a task the session set ongoing.
					c.ps.sessionTaken = map[string][]takenTask{"one": {{id: 42, n: 1}}}
				}
				var failed atomic.Bool
				c.ps.SetRules(func(context.Context) ([]string, error) {
					if by == "a rule" {
						return []string{"Bash"}, nil
					}
					return nil, nil
				})
				get, post := c.ps.getTask, c.ps.reply
				c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
					task, err := get(ctx, id)
					task.AllowAllCommands = by == "allow-all" && failed.Load()
					return task, err
				}
				c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
					if failed.Swap(true) {
						return post(ctx, chat, text, a, md)
					}
					if stored {
						if _, err := post(ctx, chat, text, a, md); err != nil {
							return 0, err
						}
					}
					return 0, errNoDatabase
				}
				c.ask("one", bash("1", "ls"))
				eventually(t, "it is not allowed", func() bool { return slices.Equal(verdictsOf(link), []string{"1=allow"}) })
				eventually(t, "a card still waits", func() bool { return !strings.Contains(c.statuses(42), "pending") })
				if rows := c.rowStatuses(); rows != "auto_allowed" {
					t.Errorf("the tool calls say %q", rows)
				}
			})
		}
	}
}

// Given up on in an archived workspace, a request gets its no and its task
// nothing new.
func TestARequestGivenUpOnInAnArchivedWorkspaceSaysNothing(t *testing.T) {
	retrySoon(t)
	keptOnly(t, time.Nanosecond)
	c := newCards(t)
	link := attachLink(c.ps, "one")
	c.ps.SetWritableCheck(func(context.Context, bool) error { return entity.ErrWorkspaceArchived })
	k := c.ps.arrived("one", bash("1", "ls"), clientIdentity{})
	k.about = 42
	held(c.ps, k)
	time.Sleep(time.Millisecond)
	c.ps.tryKept(context.Background(), k)
	wantSent(t, link, "1=deny")
	if said := c.said(42); said != "" {
		t.Errorf("the task says %q", said)
	}
}

// Deleting the workspace, or a Stop its agent is told of, ends a kept request
// as it ends one on a card.
func TestWhatEndsOpenRequestsEndsKeptOnes(t *testing.T) {
	ctx := context.Background()
	for _, by := range []string{"delete", "a Stop its agent takes"} {
		c := newCards(t)
		m := NewManager(func(int64, string) *WorkspaceServer { return c.ps })
		retryNever(t, c.ps)
		done := c.ps.done
		m.Get(1, "u")
		c.ps.done = done
		link := attachLink(c.ps, "acp1:a")
		link.hasTask = map[int64]bool{42: true}
		databaseOf(c).Store(true)
		c.ask("acp1:a", inTask(bash(nativeAsk, "ls"), 42))
		if by == "delete" {
			m.Delete(1)
			eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{nativeAsk + "=deny"}) })
		} else {
			c.ps.StopTask(ctx, 42)
		}
		c.ps.callsMu.Lock()
		left := len(c.ps.kept)
		c.ps.callsMu.Unlock()
		if left != 0 {
			t.Errorf("%s: %d still kept", by, left)
		}
	}
}

// Finding a running server waits for nothing, another being built from a
// database that hangs included.
func TestRunningWaitsForNoServerBeingBuilt(t *testing.T) {
	building, built := make(chan struct{}), make(chan struct{})
	first := newCards(t).ps
	m := NewManager(func(id int64, _ string) *WorkspaceServer {
		if id == 2 {
			close(building)
			<-built
			return nil
		}
		return first
	})
	m.Get(1, "u")
	go m.Get(2, "u")
	<-building
	defer close(built)
	got := make(chan *WorkspaceServer)
	go func() { got <- m.Running(1) }()
	select {
	case srv := <-got:
		if srv != first {
			t.Error("not the running server")
		}
	case <-time.After(time.Second):
		t.Fatal("Running waits for another server being built")
	}
	if m.Running(3) != nil {
		t.Error("a server that was never built")
	}
}

func keptOf(ps *WorkspaceServer) (all []string) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	for _, k := range ps.kept {
		all = append(all, k.session+" "+k.p.RequestID+" "+k.p.InputPreview)
	}
	return all
}

// Only a request that says the same stands for another: under another id, or
// under its id from another session saying something else, both are kept. A
// Stop of one task takes its own alone.
func TestKeptRequestsThatAreNotOneAnother(t *testing.T) {
	c := newCards(t)
	retryNever(t, c.ps)
	attachLink(c.ps, "acp1:a")
	attachLink(c.ps, "acp1:b")
	databaseOf(c).Store(true)
	c.ask("acp1:a", inTask(bash(nativeAsk, "ls"), 42))
	c.ask("acp1:a", inTask(bash("acp1:a:s1:c2", "ls"), 43))
	c.ask("acp1:b", inTask(bash(nativeAsk, "make"), 42))
	if got := keptOf(c.ps); len(got) != 3 {
		t.Fatalf("kept %q", got)
	}
	c.ps.unkeepAsCalls(context.Background(), func(k *keptRequest) bool { return k.about == 43 })
	if got := keptOf(c.ps); len(got) != 2 {
		t.Errorf("kept %q", got)
	}
}

// A server that shuts down tries nothing again.
func TestAServerShuttingDownAsksNothingItKept(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	stopping := make(chan struct{})
	c.ps.stopping = stopping
	attachLink(c.ps, "one")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	close(stopping)
	time.Sleep(aWhile)
	away.Store(false)
	time.Sleep(aWhile)
	if n := c.asked(42); n != 0 {
		t.Errorf("%d cards", n)
	}
}

// Given up on, a request closes what its session asked before under the id, and
// does nothing where a call for it is open already.
func TestGivingUpOnARequest(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	link := attachLink(c.ps, "one")
	c.ask("one", bash("1", "ls"))
	c.ps.giveUp(ctx, c.ps.arrived("one", bash("1", "ls"), clientIdentity{}))
	c.want(t, 42, "pending")
	wantSent(t, link)

	c.ps.giveUp(ctx, c.ps.arrived("one", bash("1", "make"), clientIdentity{}))
	c.want(t, 42, "cancelled")
	wantSent(t, link, "1=deny")
}

// What a kept request is checked against may itself fail to be read, or be gone
// by then.
func TestAKeptRequestChecksThatFailOrFindNothing(t *testing.T) {
	retrySoon(t)
	for _, what := range []string{"closings unread", "thread unread", "task gone"} {
		c := newCards(t)
		link := attachLink(c.ps, "one")
		var back, failed atomic.Bool
		get := c.ps.getTask
		c.ps.SetTaskRow(func(_ context.Context, id int64) (entity.Task, error) {
			if !back.Load() {
				return entity.Task{}, errNoDatabase
			}
			return entity.Task{ID: id, Status: "ongoing"}, nil
		})
		c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
			if what == "closings unread" && !failed.Swap(true) {
				return 0, errNoDatabase
			}
			return 0, nil
		})
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			if what == "thread unread" && !failed.Swap(true) {
				return entity.Task{}, errNoDatabase
			}
			if what == "task gone" {
				return entity.Task{}, entity.ErrNotFound
			}
			return get(ctx, id)
		}
		c.ask("one", bash("1", "ls"))
		back.Store(true)
		eventually(t, what+": nobody is asked", func() bool { return c.asked(42) == 1 })
		wantSent(t, link)
	}
}

// A request whose id its agent used for another command while it was being
// asked, and that then could not be asked, is dropped: asked again it would take
// the newer one's place, and its answer the newer one's command.
func TestAReplacedRequestIsNotKept(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	link := attachLink(c.ps, "one")
	post := c.ps.reply
	posting, fail := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		first := false
		once.Do(func() { first = true })
		if !first {
			return post(ctx, chat, text, a, md)
		}
		close(posting)
		<-fail
		return 0, errNoDatabase
	}
	var done sync.WaitGroup
	done.Add(2)
	go func() { defer done.Done(); c.ask("one", bash("r", "ls")) }()
	<-posting
	go func() { defer done.Done(); c.ask("one", bash("r", "make")) }()
	eventually(t, "the second is not filed", func() bool { return len(callsNamed(c.ps, "r")) == 2 })
	close(fail)
	done.Wait()
	time.Sleep(aWhile)
	c.want(t, 42, "pending")
	if got := keptOf(c.ps); len(got) != 0 {
		t.Errorf("kept %q", got)
	}
	if rows := c.rowStatuses(); rows != "cancelled pending" {
		t.Errorf("the tool calls say %q", rows)
	}
	wantSent(t, link)
}

// A Stop or a withdrawal reaches a request whose next try is under way.
func TestWhatEndsARequestReachesOneBeingTried(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	for _, by := range []string{"a Stop", "a withdrawal"} {
		c := newCards(t)
		namedSession(t, c.ps, "one")
		link := attachLink(c.ps, "one")
		trying, checked := make(chan struct{}), make(chan struct{})
		var once sync.Once
		if !c.ps.KeepPermissionRequest(ctx, "one", permissionNotification("r1", "Bash"), func(context.Context) (bool, error) {
			once.Do(func() { close(trying) })
			<-checked
			return true, nil
		}) {
			t.Fatal("not kept")
		}
		<-trying
		if by == "a Stop" {
			c.ps.StopTask(ctx, 42)
		} else {
			c.ps.ClosePermissionRequest(ctx, "r1")
		}
		close(checked)
		time.Sleep(aWhile)
		if n := c.asked(42); n != 0 {
			t.Errorf("%s: %d cards", by, n)
		}
		if got := verdictsOf(link); slices.Contains(got, "r1=allow") {
			t.Errorf("%s: told %q", by, got)
		}
	}
}

// A sender still to be checked takes no other session's kept request with it.
func TestASenderNotAdmittedDropsNoOtherSessionsRequest(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	namedSession(t, c.ps, "two")
	away := databaseOf(c)
	away.Store(true)
	c.ask("one", bash("r1", "ls"))
	body := []byte(`{"method":"notifications/claude/channel/permission_request","params":{"request_id":"r1","tool_name":"Bash","description":"run","input_preview":"ls"}}`)
	if !c.ps.KeepPermissionRequest(context.Background(), "two", body, func(context.Context) (bool, error) { return false, nil }) {
		t.Fatal("not kept")
	}
	away.Store(false)
	eventually(t, "the first one's is lost", func() bool { return c.asked(42) == 1 })
}

// Allow-all answers a kept request only for the task it was asked for: one
// whose task was never known, or that its session has left, asks a person.
func TestAllowAllAnswersAKeptRequestOnlyForItsOwnTask(t *testing.T) {
	retrySoon(t)
	for name, taken := range map[string][]takenTask{
		"its task was never known":   nil,
		"its session was on another": {{id: 43, n: 1}},
	} {
		c := newCards(t)
		c.ps.sessionTasks = nil
		get := c.ps.getTask
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := get(ctx, id)
			task.AllowAllCommands = true
			return task, err
		}
		if taken != nil {
			c.ps.sessionTaken = map[string][]takenTask{"new": taken}
		}
		link := attachLink(c.ps, "new")
		away := databaseOf(c)
		away.Store(true)
		c.ask("new", bash("1", "ls"))
		// Its session took up task 42 since.
		c.ps.sessionTasksMu.Lock()
		c.ps.sessionTaken = map[string][]takenTask{"new": {{id: 42, n: 2}}}
		c.ps.sessionTasksMu.Unlock()
		away.Store(false)
		eventually(t, name+": nobody is asked", func() bool { return c.asked(42) == 1 })
		time.Sleep(aWhile)
		if got := verdictsOf(link); len(got) != 0 {
			t.Errorf("%s: told %q", name, got)
		}
	}
}

// The task a session is on is remembered for when nothing can be read.
func TestLastTaskOf(t *testing.T) {
	c := newCards(t)
	c.ps.sessionTaken = map[string][]takenTask{"took": {{id: 7}, {id: 8}}}
	c.ps.sessionGuesses = map[string]sessionGuess{"guessed": {taskID: 9}}
	for session, want := range map[string]int64{"one": 42, "took": 8, "guessed": 9, "unknown": 0} {
		if got := c.ps.lastTaskOf(session); got != want {
			t.Errorf("%s: %d, want %d", session, got, want)
		}
	}
}

// A rule removed while the stored ones are being read is not put back.
func TestReadingTheRulesPutsNoneBack(t *testing.T) {
	c := newCards(t, "Bash")
	reading, read := make(chan struct{}), make(chan struct{})
	c.ps.SetRules(func(context.Context) ([]string, error) {
		close(reading)
		<-read
		return []string{"Bash"}, nil
	})
	var done sync.WaitGroup
	done.Add(2)
	go func() { defer done.Done(); _ = c.ps.reloadRules(context.Background()) }()
	<-reading
	go func() { defer done.Done(); c.ps.UpdateAutoAllowedTools(nil) }()
	time.Sleep(aWhile)
	close(read)
	done.Wait()
	if c.ps.autoAllows("Bash", "ls") {
		t.Error("the removed rule is back")
	}
}

// A card stored although its write failed does not stay waiting when the
// request is stopped before the next try.
func TestAStopClosesACardStoredByAFailedWrite(t *testing.T) {
	c := newCards(t)
	retryNever(t, c.ps)
	link := attachLink(c.ps, "one")
	post := c.ps.reply
	var failed atomic.Bool
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		id, err := post(ctx, chat, text, a, md)
		if !failed.Swap(true) {
			return 0, errNoDatabase
		}
		return id, err
	}
	c.ask("one", bash("1", "ls"))
	c.ps.StopTask(context.Background(), 42)
	if got := c.statuses(42); strings.Contains(got, "pending") {
		t.Errorf("the cards say %q", got)
	}
	wantSent(t, link, "1=deny")
}

// Given up on with its sender never checked, a request gets the no and nothing
// is written on a task.
func TestAnUncheckedSenderGivenUpOnGetsOnlyTheNo(t *testing.T) {
	retrySoon(t)
	keptOnly(t, time.Nanosecond)
	c := newCards(t)
	namedSession(t, c.ps, "one")
	link := attachLink(c.ps, "one")
	if !c.ps.KeepPermissionRequest(context.Background(), "one", permissionNotification("r1", "Bash"), func(context.Context) (bool, error) {
		return false, errNoDatabase
	}) {
		t.Fatal("not kept")
	}
	eventually(t, "it is not refused", func() bool { return slices.Equal(verdictsOf(link), []string{"r1=deny"}) })
	if said := c.said(42); said != "" || c.asked(42) != 0 {
		t.Errorf("the task says %q, %d cards", said, c.asked(42))
	}
}

// A sender still to be checked gets no hold on a call that is open already: not
// when it is given up on, and not when the task is stopped.
func TestAnUncheckedRepeatTakesNoOpenCall(t *testing.T) {
	ctx := context.Background()
	body := []byte(`{"method":"notifications/claude/channel/permission_request","params":{"request_id":"1","tool_name":"Bash","description":"run","input_preview":"ls"}}`)
	for _, by := range []string{"given up", "a Stop"} {
		c := newCards(t)
		retryNever(t, c.ps)
		namedSession(t, c.ps, "two")
		one, two := attachLink(c.ps, "one"), attachLink(c.ps, "two")
		c.ask("one", bash("1", "ls"))
		if !c.ps.KeepPermissionRequest(ctx, "two", body, func(context.Context) (bool, error) { return false, errNoDatabase }) {
			t.Fatal("not kept")
		}
		if by == "a Stop" {
			c.ps.StopTask(ctx, 42)
			wantSent(t, one, "1=deny")
		} else {
			c.ps.callsMu.Lock()
			k := c.ps.kept[0]
			c.ps.callsMu.Unlock()
			k.until = time.Time{}
			c.ps.tryKept(ctx, k)
			if got := c.ps.askedBy("1"); got != "one" {
				t.Errorf("%s: the request waits on %q", by, got)
			}
			c.want(t, 42, "pending")
		}
		wantSent(t, two)
	}
}
