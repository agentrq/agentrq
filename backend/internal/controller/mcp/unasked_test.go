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

func (l *fakeLink) delivered() []string {
	tasks, _, _ := l.recorded()
	return tasks
}

// aWhile is long enough for several tries.
const aWhile = 60 * time.Millisecond

const nativeAsk = "acp1:a:s1:c1"

// quickly has the tries of a request, and of telling of its refusal, follow at
// once.
func quickly(t *testing.T) {
	t.Helper()
	retrySoon(t)
	waits, within := askWaits, tellWithin
	askWaits = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { askWaits, tellWithin = waits, within })
}

// outage is a bench whose database can be taken away, with a connection that
// asks.
func outage(t *testing.T, session string) (c *cards, link *fakeLink, away *atomic.Bool) {
	t.Helper()
	quickly(t)
	c = newCards(t)
	link = attachLink(c.ps, session)
	away = databaseOf(c)
	t.Cleanup(func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) })
	return c, link, away
}

func (c *cards) refusals() int {
	c.ps.callsMu.Lock()
	defer c.ps.callsMu.Unlock()
	return len(c.ps.refusals)
}

const toldToAskAgain = "Nobody said no. Ask again if you still need it."

// A request made while the database is away is refused, and its agent told to
// ask again once it is back: once, and nothing is allowed.
func TestARequestMadeWhileTheDatabaseIsAwayIsRefusedAndToldOf(t *testing.T) {
	for _, a := range []struct {
		name, session string
		p             agentlink.PermissionRequest
	}{
		{"a native agent, which names its task", "acp1:a", inTask(bash(nativeAsk, "ls"), 42)},
		{"a session on its task", "one", bash("1", "ls")},
		{"a session on no known task", "new", bash("1", "ls")},
	} {
		t.Run(a.name, func(t *testing.T) {
			c, link, away := outage(t, a.session)
			away.Store(true)
			c.ask(a.session, a.p)
			wantSent(t, link, a.p.RequestID+"=deny")
			time.Sleep(aWhile)
			if got := link.delivered(); len(got) != 0 {
				t.Fatalf("told while away: %q", got)
			}

			away.Store(false)
			eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
			time.Sleep(aWhile)
			if got := link.delivered(); len(got) != 1 || !strings.Contains(got[0], "Bash") || !strings.Contains(got[0], toldToAskAgain) {
				t.Fatalf("told %q", got)
			}
			if !strings.Contains(c.said(42), toldToAskAgain) {
				t.Errorf("the task says %q", c.said(42))
			}
			if c.asked(42) != 0 || c.refusals() != 0 {
				t.Errorf("%d cards, %d refusals", c.asked(42), c.refusals())
			}
			wantSent(t, link, a.p.RequestID+"=deny")
		})
	}
}

// A database that is back within the tries is asked as ever.
func TestARequestIsAskedWhenTheDatabaseIsBackWithinItsTries(t *testing.T) {
	c, link, away := outage(t, "one")
	askWaits = []time.Duration{50 * time.Millisecond, 50 * time.Millisecond}
	away.Store(true)
	time.AfterFunc(20*time.Millisecond, func() { away.Store(false) })
	c.ask("one", bash("1", "ls"))
	if c.asked(42) != 1 || len(link.told()) != 0 || c.refusals() != 0 {
		t.Fatalf("%d cards, told %q", c.asked(42), link.told())
	}
}

// Nothing is allowed by a read that failed: not by allow-all, and not by a rule
// when the task itself could not be looked up.
func TestNothingIsAllowedByARequestTheDatabaseFailed(t *testing.T) {
	t.Run("a task that allows all", func(t *testing.T) {
		c, link, away := outage(t, "one")
		get := c.ps.getTask
		c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := get(ctx, id)
			task.AllowAllCommands = true
			return task, err
		}
		away.Store(true)
		c.ask("one", bash("1", "ls"))
		wantSent(t, link, "1=deny")
	})
	t.Run("a rule, on a task that cannot be read", func(t *testing.T) {
		quickly(t)
		c := newCards(t, "Bash")
		link := attachLink(c.ps, "one")
		away := databaseOf(c)
		away.Store(true)
		t.Cleanup(func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) })
		c.ask("one", bash("1", "ls"))
		wantSent(t, link, "1=deny")
		away.Store(false)
		eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
	})
	t.Run("a rule, with no task to be found", func(t *testing.T) {
		quickly(t)
		c := newCards(t, "Bash")
		link := attachLink(c.ps, "new")
		databaseOf(c).Store(true)
		t.Cleanup(func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) })
		c.ask("new", bash("1", "ls"))
		wantSent(t, link, "1=deny")
	})
}

// A request that fails for more than an outage is told of once: asked again it
// is only refused, or agent and server would go round for ever.
func TestARequestThatGoesOnFailingIsToldOfOnce(t *testing.T) {
	c, link, _ := outage(t, "one")
	posts := 0
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		if md != nil {
			posts++
			return 0, errors.New("too long")
		}
		return post(ctx, chat, text, a, md)
	}
	c.ask("one", bash("1", "ls"))
	wantSent(t, link, "1=deny")
	eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
	c.ask("one", bash("2", "ls"))
	wantSent(t, link, "1=deny", "2=deny")
	time.Sleep(aWhile)
	if posts != 6 || len(link.delivered()) != 1 || c.refusals() != 0 {
		t.Errorf("%d tries, told %q, %d refusals", posts, link.delivered(), c.refusals())
	}
	was := toldFor
	toldFor = 0
	defer func() { toldFor = was }()
	c.ask("one", bash("3", "ls"))
	eventually(t, "not told of it later", func() bool { return len(link.delivered()) == 2 })
}

// While the database takes no write, asking again cannot work: nobody is told to.
func TestNobodyIsToldToAskAgainUntilTheTaskCanBeWrittenOn(t *testing.T) {
	c, link, _ := outage(t, "one")
	c.fails(errors.New("read only"))
	c.ask("one", bash("1", "ls"))
	wantSent(t, link, "1=deny")
	time.Sleep(aWhile)
	if got := link.delivered(); len(got) != 0 || c.refusals() != 1 {
		t.Fatalf("told %q, %d refusals", got, c.refusals())
	}
	c.fails(nil)
	eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
}

func (c *cards) fails(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.postErr = err
}

// What did reach the database of a refused request waits on nobody.
func TestWhatARefusedRequestLeftIsClosed(t *testing.T) {
	c, link, away := outage(t, "one")
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chat, text string, a []entity.Attachment, md any) (int64, error) {
		id, err := post(ctx, chat, text, a, md)
		if err == nil && md != nil {
			away.Store(true) // stored, and the answer lost
			return 0, errNoDatabase
		}
		return id, err
	}
	c.ask("one", bash("1", "ls"))
	wantSent(t, link, "1=deny")
	away.Store(false)
	eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
	c.want(t, 42, "cancelled ")
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rows) != 1 || c.rows[0].Status != "cancelled" {
		t.Errorf("rows %+v", c.rows)
	}
}

// Two commands of one task refused are told of in one message.
func TestRefusalsOfATaskAreToldOfOnce(t *testing.T) {
	c, link, away := outage(t, "one")
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	c.ask("one", agentlink.PermissionRequest{RequestID: "2", ToolName: "Write"})
	c.ask("one", bash("3", "pwd"))
	away.Store(false)
	eventually(t, "the agent is not told", func() bool { return len(link.delivered()) > 0 })
	time.Sleep(aWhile)
	if got := link.delivered(); len(got) != 1 || !strings.Contains(got[0], "about Bash, Write:") {
		t.Fatalf("told %q", got)
	}
}

// What is remembered is dropped when there is no longer anybody to tell, or
// anything to ask again for.
func TestARefusalNobodyIsToldOf(t *testing.T) {
	for name, meanwhile := range map[string]func(t *testing.T, c *cards){
		"its task was stopped": func(t *testing.T, c *cards) { c.ps.StopTask(context.Background(), 42) },
		"its task is completed": func(t *testing.T, c *cards) {
			get := c.ps.getTask
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := get(ctx, id)
				task.Status = "completed"
				return task, err
			}
		},
		"its task was closed and opened again": func(t *testing.T, c *cards) {
			c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) { return 1, nil })
		},
		"its task is gone": func(t *testing.T, c *cards) {
			c.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
		},
		"the workspace was archived": func(t *testing.T, c *cards) {
			c.ps.SetArchivedCheck(func(context.Context) (bool, time.Time, error) { return true, time.Time{}, nil })
		},
		"it is too old": func(*testing.T, *cards) {},
	} {
		t.Run(name, func(t *testing.T) {
			c, link, away := outage(t, "one")
			if name == "it is too old" {
				tellWithin = 0
			}
			sayAgain = 30 * time.Millisecond
			away.Store(true)
			c.ask("one", bash("1", "ls"))
			if name != "it is too old" {
				meanwhile(t, c)
				away.Store(false)
			}
			eventually(t, "still remembered", func() bool { return c.refusals() == 0 })
			if got := link.delivered(); len(got) != 0 {
				t.Errorf("told %q", got)
			}
		})
	}
}

// A read that fails as the agent is told is tried again.
func TestAReadThatFailsAsARefusalIsToldIsTriedAgain(t *testing.T) {
	var broken atomic.Int32
	for name, breaks := range map[string]func(c *cards){
		"of the closings": func(c *cards) {
			c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
				if broken.Add(1) < 3 {
					return 0, errNoDatabase
				}
				return 0, nil
			})
		},
		"of the archive": func(c *cards) {
			c.ps.SetArchivedCheck(func(context.Context) (bool, time.Time, error) {
				if broken.Add(1) < 3 {
					return false, time.Time{}, errNoDatabase
				}
				return false, time.Time{}, nil
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			broken.Store(0)
			c, link, away := outage(t, "one")
			away.Store(true)
			c.ask("one", bash("1", "ls"))
			breaks(c)
			away.Store(false)
			eventually(t, "the agent is not told", func() bool { return len(link.delivered()) == 1 })
		})
	}
}

// A native agent that left is not told: its next connection is another one.
func TestANativeAgentThatLeftIsNotTold(t *testing.T) {
	c, link, away := outage(t, "acp1:a")
	sayAgain = 30 * time.Millisecond
	away.Store(true)
	c.ask("acp1:a", inTask(bash(nativeAsk, "ls"), 42))
	c.ps.DetachAgentLink(context.Background(), "acp1:a")
	away.Store(false)
	eventually(t, "still remembered", func() bool { return c.refusals() == 0 })
	if got := link.delivered(); len(got) != 0 {
		t.Errorf("told %q", got)
	}
}

// An agent that has asked again since is not told to.
func TestAnAgentThatAskedAgainIsNotTold(t *testing.T) {
	c, link, away := outage(t, "one")
	sayAgain = 30 * time.Millisecond
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	c.ask("one", bash("2", "make"))
	away.Store(false)
	c.ask("one", bash("3", "ls"))
	if c.refusals() != 1 || c.asked(42) != 1 {
		t.Fatalf("%d refusals, %d cards: one command is still to be told of", c.refusals(), c.asked(42))
	}
	c.ask("one", bash("4", "make"))
	if c.refusals() != 0 {
		t.Fatalf("%d refusals", c.refusals())
	}
	time.Sleep(aWhile)
	if got := link.delivered(); len(got) != 0 {
		t.Errorf("told %q", got)
	}
}

// The call is not locked between the tries: a Stop, or the agent, goes through
// at once, and the request is then left alone.
func TestARequestSettledBetweenItsTriesIsLeftAlone(t *testing.T) {
	for name, meanwhile := range map[string]func(c *cards, cancel context.CancelFunc){
		"stopped":   func(c *cards, _ context.CancelFunc) { c.ps.StopTask(context.Background(), 42) },
		"withdrawn": func(_ *cards, cancel context.CancelFunc) { cancel() },
		"asked again": func(c *cards, _ context.CancelFunc) {
			c.ps.callsMu.Lock()
			c.ps.calls[0].asks++
			c.ps.callsMu.Unlock()
		},
		"the server closed": func(c *cards, _ context.CancelFunc) { c.ps.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			c, link, away := outage(t, "one")
			askWaits = []time.Duration{100 * time.Millisecond}
			c.ps.done = make(chan struct{})
			away.Store(true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			asked := make(chan struct{})
			go func() {
				defer close(asked)
				c.ps.relayPermissionRequest(ctx, "one", bash("1", "ls"), clientIdentity{})
			}()
			time.Sleep(30 * time.Millisecond)
			meanwhile(c, cancel)
			<-asked
			want := 0
			if name == "stopped" {
				want = 1 // nothing could stop the agent, so Stop refused it
			}
			if got := link.told(); len(got) != want || c.asked(42) != 0 || c.refusals() != 0 {
				t.Errorf("told %q, %d cards, %d refusals", got, c.asked(42), c.refusals())
			}
		})
	}
}

// A request of an agent with no open task is on no card: it is refused in words.
func TestARequestWithNoTaskIsRefused(t *testing.T) {
	quickly(t)
	c := newCards(t)
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
	log := loggedSession(t, c.ps, "lost")
	c.ask("lost", bash("1", "ls"))
	eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) && log.has("no open task") })
	if c.refusals() != 0 {
		t.Error("remembered")
	}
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

// An MCP agent is told on its session, and not while it is gone.
func TestAnMCPAgentIsToldOnItsSession(t *testing.T) {
	quickly(t)
	c := newCards(t)
	c.ps.sessionTasks["mcp"] = 42
	log := loggedSession(t, c.ps, "mcp")
	away := databaseOf(c)
	away.Store(true)
	c.ask("mcp", bash("1", "ls"))
	eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
	away.Store(false)
	eventually(t, "not told", func() bool { return log.has(toldToAskAgain) })

	c.ps.sessionTasks["gone"] = 42
	away.Store(true)
	c.ask("gone", bash("2", "ls"))
	away.Store(false)
	time.Sleep(aWhile)
	if c.refusals() != 1 {
		t.Errorf("%d refusals: a session that may come back is not given up on", c.refusals())
	}
	c.ps.forgetRefusals(func(*refusal) bool { return true })
}

func askMessage(t *testing.T, p agentlink.PermissionRequest) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": permissionRequestMethod, "params": p})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The request of a sender who cannot be checked is asked if the check can be
// made within the tries, and refused otherwise.
func TestAPermissionRequestOfAnUncheckedSender(t *testing.T) {
	bench := func(t *testing.T) (*cards, *syncBuffer) {
		quickly(t)
		c := newCards(t)
		c.ps.sessionTasks["mcp"] = 42
		t.Cleanup(func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) })
		return c, loggedSession(t, c.ps, "mcp")
	}
	says := func(ok bool, err error) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) { return ok, err }
	}
	ctx := context.Background()

	t.Run("not one to take", func(t *testing.T) {
		c, _ := bench(t)
		for name, got := range map[string]bool{
			"not JSON":           c.ps.RefuseUnchecked(ctx, "mcp", []byte("{"), says(true, nil)),
			"another method":     c.ps.RefuseUnchecked(ctx, "mcp", []byte(`{"method":"ping"}`), says(true, nil)),
			"of another session": c.ps.RefuseUnchecked(ctx, "nobody", askMessage(t, bash("1", "ls")), says(true, nil)),
			"of no access":       c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), says(false, nil)),
		} {
			if got {
				t.Errorf("%s: taken", name)
			}
		}
		if c.asked(42) != 0 {
			t.Error("asked")
		}
	})
	t.Run("checked within the tries", func(t *testing.T) {
		c, _ := bench(t)
		if !c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), says(true, nil)) || c.asked(42) != 1 {
			t.Errorf("%d cards", c.asked(42))
		}
	})
	t.Run("never checked", func(t *testing.T) {
		c, log := bench(t)
		var back atomic.Bool
		admit := func(context.Context) (bool, error) {
			if !back.Load() {
				return false, errNoDatabase
			}
			return true, nil
		}
		if !c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), admit) {
			t.Fatal("not taken")
		}
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		time.Sleep(aWhile)
		if c.asked(42) != 0 || log.has(toldToAskAgain) {
			t.Fatal("told or asked while unchecked")
		}
		back.Store(true)
		eventually(t, "not told", func() bool { return log.has(toldToAskAgain) })
		if c.asked(42) != 0 {
			t.Error("asked")
		}
	})
	t.Run("found to have no access", func(t *testing.T) {
		c, log := bench(t)
		var checks atomic.Int32
		admit := func(context.Context) (bool, error) {
			if checks.Add(1) <= int32(len(askWaits)) {
				return false, errNoDatabase
			}
			return false, nil
		}
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), admit)
		eventually(t, "still remembered", func() bool { return c.refusals() == 0 })
		if log.has(toldToAskAgain) {
			t.Error("told")
		}
	})
	t.Run("one already on its card", func(t *testing.T) {
		c, log := bench(t)
		c.ask("mcp", bash("1", "ls"))
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), says(false, errNoDatabase))
		time.Sleep(aWhile)
		if log.has(`"behavior":"deny"`) {
			t.Fatal("refused, though it waits on its card")
		}
		// Another command under the id: the old card must not answer it.
		c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "make")), says(false, errNoDatabase))
		eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
		c.ps.callsMu.Lock()
		defer c.ps.callsMu.Unlock()
		if len(c.ps.calls) != 1 || c.ps.calls[0].replacedAt != c.ps.calls[0].asks {
			t.Errorf("the old card is not replaced")
		}
	})
	t.Run("the server closed", func(t *testing.T) {
		c, log := bench(t)
		c.ps.done = make(chan struct{})
		c.ps.Close()
		askWaits = []time.Duration{time.Hour}
		if !c.ps.RefuseUnchecked(ctx, "mcp", askMessage(t, bash("1", "ls")), says(true, nil)) || c.asked(42) != 0 || log.has(`"behavior"`) {
			t.Error("acted after the server closed")
		}
	})
}

// An agent on no task is told on its session alone.
func TestAnAgentOnNoTaskIsToldOnItsSession(t *testing.T) {
	quickly(t)
	c := newCards(t)
	var none atomic.Bool
	list := c.ps.listTasks
	c.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
		if none.Load() {
			return nil, nil
		}
		return list(ctx, f)
	}
	log := loggedSession(t, c.ps, "new")
	away := databaseOf(c)
	sayAgain = 30 * time.Millisecond
	away.Store(true)
	c.ask("new", bash("1", "ls"))
	none.Store(true)
	away.Store(false)
	eventually(t, "not told", func() bool { return log.has(toldToAskAgain) })
	if c.said(42) != "" || c.refusals() != 0 {
		t.Errorf("the task says %q, %d refusals", c.said(42), c.refusals())
	}
}

// A Stop as the agent is being told: nobody is told.
func TestARefusalDroppedAsItIsToldIsNotSaid(t *testing.T) {
	for _, when := range []string{"as its task is read", "as the word is written"} {
		t.Run(when, func(t *testing.T) {
			c, link, away := outage(t, "one")
			drop := func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) }
			away.Store(true)
			c.ask("one", bash("1", "ls"))
			if when == "as its task is read" {
				c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) { drop(); return 0, nil })
			} else {
				c.mu.Lock()
				c.posting = drop
				c.mu.Unlock()
			}
			away.Store(false)
			time.Sleep(aWhile)
			if got := link.delivered(); len(got) != 0 {
				t.Errorf("told %q", got)
			}
		})
	}
}

// A request of an unchecked sender is filed under the task its session was last
// known to be on, read from memory.
func TestTheTaskASessionWasLastOn(t *testing.T) {
	c := newCards(t)
	c.ps.sessionTaken = map[string][]takenTask{"taker": {{id: 7}, {id: 8}}}
	c.ps.sessionGuesses = map[string]sessionGuess{"guesser": {taskID: 9}}
	for session, want := range map[string]int64{"one": 42, "taker": 8, "guesser": 9, "nobody": 0} {
		if got := c.ps.lastTaskOf(session); got != want {
			t.Errorf("%s: task %d, want %d", session, got, want)
		}
	}
}

// Another session's request with the same id is not this one's.
func TestAnotherSessionsCallIsLeftAlone(t *testing.T) {
	quickly(t)
	c := newCards(t)
	t.Cleanup(func() { c.ps.forgetRefusals(func(*refusal) bool { return true }) })
	c.ask("one", bash("1", "ls"))
	log := loggedSession(t, c.ps, "mcp")
	c.ps.RefuseUnchecked(context.Background(), "mcp", askMessage(t, bash("1", "make")),
		func(context.Context) (bool, error) { return false, errNoDatabase })
	eventually(t, "not refused", func() bool { return log.has(`"behavior":"deny"`) })
	c.ps.callsMu.Lock()
	defer c.ps.callsMu.Unlock()
	if len(c.ps.calls) != 1 || c.ps.calls[0].replacedAt == c.ps.calls[0].asks {
		t.Error("another session's card was replaced")
	}
}

// A server shutting down waits no longer.
func TestAPauseEndsAsTheServerStops(t *testing.T) {
	c := newCards(t)
	stopping := make(chan struct{})
	close(stopping)
	c.ps.stopping = stopping
	if c.ps.pause(time.Hour) {
		t.Error("waited")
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

// A workspace given to another server as its agent is being told says nothing.
func TestAClosedServerTellsNobody(t *testing.T) {
	c, link, away := outage(t, "one")
	c.ps.done = make(chan struct{})
	c.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
		c.ps.Close()
		return 0, nil
	})
	away.Store(true)
	c.ask("one", bash("1", "ls"))
	away.Store(false)
	time.Sleep(aWhile)
	if got := link.delivered(); len(got) != 0 {
		t.Errorf("told %q", got)
	}
}
