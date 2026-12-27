// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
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

// After about an hour the request is refused, and asked again it is kept and
// tried again.
func TestARequestKeptTooLongIsRefused(t *testing.T) {
	was := sayAgain
	sayAgain = 50 * time.Microsecond
	t.Cleanup(func() { sayAgain = was })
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
	was := sayAgain
	sayAgain = 50 * time.Microsecond
	t.Cleanup(func() { sayAgain = was })
	ctx := context.Background()
	body := permissionNotification("r1", "Bash")
	for _, sender := range []string{"admitted", "not admitted", "never checked"} {
		c := newCards(t)
		namedSession(t, c.ps, "one")
		link := attachLink(c.ps, "one")
		var checks atomic.Int32
		admit := func(context.Context) (bool, error) {
			if checks.Add(1) < 3 || sender == "never checked" {
				return false, errNoDatabase
			}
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
				return len(callsNamed(c.ps, "r1")) == 0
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

// Only a permission request of a session connected here is kept, and one that
// takes another's id replaces it as when it is asked.
func TestKeepPermissionRequestOnlyFromHere(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	namedSession(t, c.ps, "one")
	never := func(context.Context) (bool, error) { return false, errNoDatabase }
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
	c.want(t, 42, "cancelled")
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

// A call dropped for its sender leaves nothing that says it waits for a person,
// the row its agent's engine recorded included.
func TestADroppedRequestsRowIsNotLeftPending(t *testing.T) {
	c := newCards(t)
	namedSession(t, c.ps, "one")
	c.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{ID: 42, Status: "ongoing"}, nil }
	var row atomic.Value
	c.ps.updateToolCallStatus = func(_ context.Context, id int64, status, _ string) error {
		row.Store(fmt.Sprintf("%d %s", id, status))
		return nil
	}
	p := bash("r1", "ls")
	p.ToolCallRowID = 7
	c.ps.relayFrom(context.Background(), "one", p, clientIdentity{}, func(context.Context) (bool, error) { return false, nil })
	if row.Load() != "7 cancelled" || len(callsNamed(c.ps, "r1")) != 0 || c.asked(42) != 0 {
		t.Errorf("row %v, %d calls, %d cards", row.Load(), len(callsNamed(c.ps, "r1")), c.asked(42))
	}
}

// A panic ends the retries: the request is refused, not left to wait for ever.
func TestAKeptRequestWhoseRetryPanicsIsRefused(t *testing.T) {
	retrySoon(t)
	c := newCards(t)
	link := attachLink(c.ps, "one")
	var back, panicked atomic.Bool
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if !back.Load() {
			return entity.Task{}, errNoDatabase
		}
		if panicked.CompareAndSwap(false, true) {
			panic("a retry")
		}
		return get(ctx, id)
	}
	c.ask("one", bash("1", "ls"))
	back.Store(true)
	eventually(t, "the request is left", func() bool { return slices.Equal(verdictsOf(link), []string{"1=deny"}) })
}
