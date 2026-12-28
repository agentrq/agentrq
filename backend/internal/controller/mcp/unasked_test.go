// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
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

func (l *fakeLink) handedTasks() []string {
	tasks, _, _ := l.recorded()
	return tasks
}

const nativeAsk = "acp1:a:s1:c1"

// outage is a bench whose database can be taken away, with a connection that
// asks.
func outage(t *testing.T, session string) (c *cards, link *fakeLink, away *atomic.Bool) {
	t.Helper()
	c = newCards(t)
	link = attachLink(c.ps, session)
	// Its tasks are an agent's: only one of those hears of a refusal.
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		task, err := get(ctx, id)
		task.Assignee = "agent"
		return task, err
	}
	return c, link, databaseOf(c)
}

func (c *cards) marked() (n int) {
	c.ps.checksMu.Lock()
	defer c.ps.checksMu.Unlock()
	return len(c.ps.checks)
}

// loggedSession is an MCP session of ps under id, and what it was sent.
func loggedSession(t *testing.T, ps *WorkspaceServer, id string) *syncBuffer {
	t.Helper()
	if ps.mcpServer == nil {
		ps.mcpServer = mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	}
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := ps.mcpServer.Connect(ctx, idTransport{Transport: serverT, id: id}, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	log := &syncBuffer{}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).
		Connect(ctx, &mcp.LoggingTransport{Transport: clientT, Writer: log}, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return log
}

func (b *syncBuffer) has(words string) bool { return strings.Contains(b.String(), words) }

// A request made while the database is away is refused at once, and its agent
// told to ask again once it is back: once, and nothing is allowed.
func TestARequestMadeWhileTheDatabaseIsAwayIsRefused(t *testing.T) {
	for _, a := range []struct {
		name, session string
		p             agentlink.PermissionRequest
	}{
		{"a native agent, which names its task", "acp1:a", inTask(bash(nativeAsk, "ls"), 42)},
		{"a session on its task", "one", bash("1", "ls")},
	} {
		t.Run(a.name, func(t *testing.T) {
			ctx := context.Background()
			c, link, away := outage(t, a.session)
			away.Store(true)
			c.ask(a.session, a.p)
			wantSent(t, link, a.p.RequestID+"=deny")
			c.ps.sendRefusalChecks(ctx)
			if got := link.handedTasks(); len(got) != 0 || c.marked() != 1 {
				t.Fatalf("while away: told %q, %d marks", got, c.marked())
			}

			away.Store(false)
			c.ps.sendRefusalChecks(ctx)
			c.ps.sendRefusalChecks(ctx)
			if got := link.handedTasks(); len(got) != 1 || !strings.Contains(got[0], refusalCheck) {
				t.Fatalf("told %q", got)
			}
			if c.asked(42) != 0 || c.marked() != 0 {
				t.Errorf("%d cards, %d marks", c.asked(42), c.marked())
			}
			wantSent(t, link, a.p.RequestID+"=deny")
		})
	}
}

// A card that fails every time would be refused and told of for ever.
func TestATaskIsToldOfARefusalOnceInAWhile(t *testing.T) {
	ctx := context.Background()
	c, link, _ := outage(t, "one")
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		if md != nil {
			return 0, errors.New("too long")
		}
		return post(ctx, chat, text, a, md)
	}
	for _, id := range []string{"1", "2"} {
		c.ask("one", bash(id, "ls"))
		c.ps.sendRefusalChecks(ctx)
	}
	if got := link.handedTasks(); len(got) != 1 {
		t.Errorf("told %q", got)
	}
	wantSent(t, link, "1=deny", "2=deny")
	if len(c.rows) != 2 || c.rows[0].Status != "cancelled" || c.rows[1].Status != "cancelled" {
		t.Errorf("rows %+v", c.rows)
	}
}

// Nothing is allowed by a read that failed: not by allow-all, and not by a rule.
func TestNothingIsAllowedByARequestTheDatabaseFailed(t *testing.T) {
	for name, tc := range map[string]struct {
		rules   []string
		session string
	}{
		"a task that allows all":           {nil, "one"},
		"a rule, on a task that is unread": {[]string{"Bash"}, "one"},
		"a rule, with no task to be found": {[]string{"Bash"}, "new"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t, tc.rules...)
			link := attachLink(c.ps, tc.session)
			databaseOf(c).Store(true)
			c.ask(tc.session, bash("1", "ls"))
			wantSent(t, link, "1=deny")
		})
	}
	t.Run("the thread unread though the row is", func(t *testing.T) {
		c, link, _ := outage(t, "one")
		row := c.ps.getTask
		c.ps.getTaskRow = row
		c.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, errNoDatabase }
		c.ask("one", bash("1", "ls"))
		wantSent(t, link, "1=deny")
	})
}

// A rule answers without the task's thread being read.
func TestARuleReadsNoThread(t *testing.T) {
	c := newCards(t, "Bash")
	attachLink(c.ps, "one")
	get := c.ps.getTask
	c.ps.getTaskRow = get
	var threads atomic.Int32
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		threads.Add(1)
		return get(ctx, id)
	}
	c.ask("one", bash("1", "ls"))
	if n := threads.Load(); n != 0 {
		t.Errorf("the thread was read %d times", n)
	}
}

// A request withdrawn, or moving to another connection, is its link's to end.
func TestAWithdrawnRequestIsNotRefused(t *testing.T) {
	c, link, away := outage(t, "one")
	away.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.ps.relayPermissionRequest(ctx, "one", bash("1", "ls"), clientIdentity{})
	if got := link.told(); len(got) != 0 || c.marked() != 0 {
		t.Errorf("told %q, %d marks", got, c.marked())
	}
}

// A request of an agent with no open task is on no card: it is refused in words.
func TestARequestWithNoTaskIsRefused(t *testing.T) {
	c := newCards(t)
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
	log := loggedSession(t, c.ps, "lost")
	t.Cleanup(streamFor(c.ps, "lost"))
	c.ask("lost", bash("1", "ls"))
	eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) && log.has("no open task") })
	if c.marked() != 0 {
		t.Error("marked")
	}
}

// The word is sent only to an agent's ongoing task, and waits for an agent.
func TestWhoHearsOfARefusal(t *testing.T) {
	change := func(edit func(*entity.Task)) func(c *cards) {
		return func(c *cards) {
			get := c.ps.getTask
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := get(ctx, id)
				edit(&task)
				return task, err
			}
		}
	}
	for name, meanwhile := range map[string]func(c *cards){
		"its task was stopped":   func(c *cards) { c.ps.StopTask(context.Background(), 42) },
		"its task is completed":  change(func(t *entity.Task) { t.Status = "completed" }),
		"its task is a person's": change(func(t *entity.Task) { t.Assignee = "human" }),
		"its task is gone": func(c *cards) {
			c.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
		},
		"stopped as it is read": func(c *cards) {
			get := c.ps.getTask
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				c.ps.dropCheck(id)
				return get(ctx, id)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, link, away := outage(t, "one")
			away.Store(true)
			c.ask("one", bash("1", "ls"))
			away.Store(false)
			meanwhile(c)
			c.ps.sendRefusalChecks(context.Background())
			if got := link.handedTasks(); len(got) != 0 || c.marked() != 0 {
				t.Errorf("told %q, %d marks", got, c.marked())
			}
		})
	}
	t.Run("no agent is connected", func(t *testing.T) {
		c := newCards(t)
		c.ps.checkSoon(42, check{word: refusalCheck})
		c.ps.sendRefusalChecks(context.Background())
		if c.marked() != 1 {
			t.Error("the mark was dropped")
		}
	})
}

// The poller is what sends it.
func TestThePollerTellsOfARefusal(t *testing.T) {
	c := newCards(t)
	link := attachLink(c.ps, "one")
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		task, err := get(ctx, id)
		task.Assignee = "agent"
		return task, err
	}
	c.ps.lastUpdateCheckAt = time.Now()
	c.ps.checkSoon(42, check{word: refusalCheck})
	c.ps.pollOnce(countsNothing{})
	if got := link.handedTasks(); len(got) != 1 || !strings.Contains(got[0], refusalCheck) {
		t.Errorf("told %q", got)
	}
}

type countsNothing struct{ TaskLister }

func (countsNothing) CountTasks(context.Context, ListTasksFilter) (int64, error) {
	return 0, errNoDatabase
}

func askMessage(t *testing.T, p agentlink.PermissionRequest) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": permissionRequestMethod, "params": p})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The request of a sender who cannot be checked is refused at once.
func TestAPermissionRequestOfAnUncheckedSender(t *testing.T) {
	ctx := context.Background()
	bench := func(t *testing.T) (*cards, *syncBuffer) {
		c := newCards(t)
		c.ps.sessionTasks["mcp"] = 42
		log := loggedSession(t, c.ps, "mcp")
		t.Cleanup(streamFor(c.ps, "mcp"))
		return c, log
	}
	open := func(c *cards) int { return len(c.ps.callsWhere(func(*permissionCall) bool { return true })) }

	t.Run("not one to take", func(t *testing.T) {
		c, _ := bench(t)
		for name, got := range map[string]bool{
			"not JSON":           c.ps.RefuseUnchecked(ctx, "mcp", []byte("{")),
			"another method":     c.ps.RefuseUnchecked(ctx, "mcp", []byte(`{"method":"ping"}`)),
			"of another session": c.ps.RefuseUnchecked(ctx, "nobody", askMessage(t, bash("1", "ls"))),
		} {
			if got {
				t.Errorf("%s: taken", name)
			}
		}
	})
	t.Run("refused", func(t *testing.T) {
		c, log := bench(t)
		if !c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls"))) {
			t.Fatal("not taken")
		}
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		if c.asked(42) != 0 || c.marked() != 1 || open(c) != 0 {
			t.Errorf("%d cards, %d marks, %d calls", c.asked(42), c.marked(), open(c))
		}
	})
	t.Run("one already on its card", func(t *testing.T) {
		c, log := bench(t)
		c.ask("mcp", bash("1", "ls"))
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")))
		time.Sleep(50 * time.Millisecond)
		if log.has(`"behavior":"deny"`) {
			t.Fatal("refused, though it waits on its card")
		}
		// Another command under the id: the old card must not answer it.
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "make")))
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		if open(c) != 0 {
			t.Error("the old card is still held")
		}
		c.want(t, 42, "cancelled")
	})
}

// A Stop while a request is being asked leaves no word to ask again.
func TestAStopWhileARequestIsAskedLeavesNoWord(t *testing.T) {
	c, _, _ := outage(t, "one")
	asking, release := make(chan struct{}), make(chan struct{})
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		if md != nil {
			close(asking)
			<-release
			return 0, errNoDatabase
		}
		return post(ctx, chat, text, a, md)
	}
	asked, stopped := make(chan struct{}), make(chan struct{})
	go func() { defer close(asked); c.ask("one", bash("1", "ls")) }()
	<-asking
	go func() { defer close(stopped); c.ps.StopTask(context.Background(), 42) }()
	time.Sleep(100 * time.Millisecond) // for the Stop to come to the call
	close(release)
	<-asked
	<-stopped
	if c.marked() != 0 {
		t.Error("marked after the Stop")
	}
}

// A request sent again is answered: it was not heard, or nobody asked it.
func TestAnUncheckedRequestSentAgainIsAnswered(t *testing.T) {
	ctx := context.Background()
	for name, first := range map[string]func(c *cards){
		"its refusal is held": func(c *cards) { c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls"))) },
		"it was never asked": func(c *cards) {
			call, _, _, _ := c.ps.fileCall("mcp", 42, bash("1", "ls"), false)
			call.unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			log := loggedSession(t, c.ps, "mcp")
			first(c)
			t.Cleanup(streamFor(c.ps, "mcp"))
			c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")))
			eventually(t, "not answered", func() bool { return log.has(`"behavior":"deny"`) })
		})
	}
}

// A sender who cannot be checked takes over no card of another session, or of
// its own session on another task: it is refused, and allows nothing.
func TestAnUncheckedRequestTakesNoOtherCard(t *testing.T) {
	ctx := context.Background()
	t.Run("of another session", func(t *testing.T) {
		c := newCards(t)
		one := attachLink(c.ps, "one")
		c.ps.sessionTasks["mcp"] = 42
		log := loggedSession(t, c.ps, "mcp")
		t.Cleanup(streamFor(c.ps, "mcp"))
		c.ask("one", bash("r", "ls"))
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("r", "ls")))
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
			t.Fatal(err)
		}
		wantSent(t, one, "r=allow")
		if log.has(`"behavior":"allow"`) {
			t.Error("the other sender was allowed")
		}
	})
	t.Run("of another task", func(t *testing.T) {
		c := newCards(t)
		c.ps.sessionTasks["mcp"] = 42
		log := loggedSession(t, c.ps, "mcp")
		t.Cleanup(streamFor(c.ps, "mcp"))
		c.ask("mcp", bash("r", "ls"))
		c.ps.sessionTasks["mcp"] = 43
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("r", "ls")))
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		c.want(t, 42, "cancelled")
	})
}

// The word waits for the agent of its task, and a Stop made while it is on its
// way wins.
func TestWhenTheWordOfARefusalIsQueued(t *testing.T) {
	ctx := context.Background()
	bench := func(t *testing.T) *cards {
		c := newCards(t)
		get := c.ps.getTask
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := get(ctx, id)
			task.Assignee = "agent"
			return task, err
		}
		c.ps.checkSoon(42, check{word: refusalCheck})
		return c
	}
	// stopAsItIsSent stops the task as the word for it is being sent.
	stopAsItIsSent := func(c *cards) {
		c.ps.SetAgentSessions(&fakeSessions{}) // with it, sending reads the task
		get, reads := c.ps.getTask, 0
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			if reads++; reads == 2 { // the read that routes the word
				c.ps.StopTask(ctx, id)
			}
			return get(ctx, id)
		}
		c.ps.sendRefusalChecks(ctx)
	}
	t.Run("stopped on its way to a native agent", func(t *testing.T) {
		c := bench(t)
		link := attachLink(c.ps, "one")
		stopAsItIsSent(c)
		if got := link.handedTasks(); len(got) != 0 {
			t.Errorf("told %q", got)
		}
	})
	t.Run("on its way to an MCP agent", func(t *testing.T) {
		for name, send := range map[string]func(c *cards){
			"stopped": stopAsItIsSent,
			"sent":    func(c *cards) { c.ps.sendRefusalChecks(ctx) },
		} {
			c := bench(t)
			_, log := withMCPSession(t, c.ps)
			send(c)
			if name == "sent" {
				eventually(t, "not told", func() bool { return log.has(refusalCheck) })
				continue
			}
			time.Sleep(50 * time.Millisecond)
			if log.has(refusalCheck) {
				t.Error("told after the Stop")
			}
		}
	})
	t.Run("no agent to take it", func(t *testing.T) {
		c := bench(t)
		t.Cleanup(streamFor(c.ps, "another")) // connected, but offered nothing
		c.ps.sendRefusalChecks(ctx)
		if c.marked() != 1 {
			t.Fatal("the mark was dropped")
		}
		link := attachLink(c.ps, "one")
		c.ps.sendRefusalChecks(ctx)
		c.ps.sendRefusalChecks(ctx)
		if got := link.handedTasks(); len(got) != 1 || c.marked() != 0 {
			t.Errorf("told %q, %d marks", got, c.marked())
		}
	})
}

// An archive ends the turn as a Stop does, and takes the word with it.
func TestAnArchiveDropsTheWordOfARefusal(t *testing.T) {
	c := newCards(t)
	c.ps.checkSoon(42, check{word: refusalCheck})
	c.ps.stopArchived(context.Background(), 42)
	if c.marked() != 0 {
		t.Error("still marked")
	}
}

// With its task unread, the word is for the task the session was last on.
func TestTheWordForARequestWhoseTaskIsUnread(t *testing.T) {
	c := newCards(t)
	log := loggedSession(t, c.ps, "mcp")
	t.Cleanup(streamFor(c.ps, "mcp"))
	c.ps.sessionGuesses = map[string]sessionGuess{"mcp": {taskID: 9}}
	c.ps.RefuseUnchecked(context.Background(), "mcp", askMessage(t, bash("1", "ls")))
	eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
	c.ps.checksMu.Lock()
	defer c.ps.checksMu.Unlock()
	if _, ok := c.ps.checks[9]; !ok {
		t.Errorf("marks %v", c.ps.checks)
	}
}

// The task a session was last known to be on is read from memory.
func TestTheTaskASessionWasLastOn(t *testing.T) {
	c := newCards(t)
	c.ps.sessionTaken = map[string][]takenTask{"taker": {{id: 7}, {id: 8}}}
	c.ps.sessionGuesses = map[string]sessionGuess{"guesser": {taskID: 9}}
	for session, want := range map[string]int64{"one": 42, "taker": 8, "guesser": 9, "nobody": 0} {
		if got := c.ps.lastTaskOf(session); got != want {
			t.Errorf("%s: task %d, want %d", session, got, want)
		}
	}
	c.ps.checkSoon(0, check{word: refusalCheck})
	if c.marked() != 0 {
		t.Error("marked no task")
	}
}

// Running finds only a server that is up, and builds none.
func TestRunningIsAServerThatIsUp(t *testing.T) {
	built := 0
	m := NewManager(func(int64, string) *WorkspaceServer {
		built++
		return &WorkspaceServer{done: make(chan struct{})}
	})
	if m.Running(1) != nil || built != 0 {
		t.Fatal("built one")
	}
	srv := m.Get(1, "u")
	if m.Running(1) != srv {
		t.Error("not the server that is up")
	}
	m.Remove(1)
	if m.Running(1) != nil {
		t.Error("still up")
	}
}
