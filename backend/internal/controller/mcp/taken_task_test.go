// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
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
)

// takes has task 42 taken from its agent, or what readErr says.
func takes(ps *WorkspaceServer, status string, readErr error) {
	ps.SetTaken(func(_ context.Context, taskID int64) (int64, string, error) {
		if taskID != 42 || status == "" {
			return 0, "", readErr
		}
		return 9, status, readErr
	})
}

func stopsOf(l *fakeLink) []int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.stops)
}

func wantStops(t *testing.T, l *fakeLink, want ...int64) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); len(stopsOf(l)) < len(want) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if got := stopsOf(l); !slices.Equal(got, want) {
		t.Errorf("stopped %v, want %v", got, want)
	}
}

func TestARequestOfATakenTaskIsRefused(t *testing.T) {
	t.Run("no card, no rule, and the turn ends", func(t *testing.T) {
		c := newCards(t, "Bash")
		takes(c.ps, "rejected", nil)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		c.want(t, 42, "")
		if got := c.rowStatuses(); got != "" {
			t.Errorf("rows say %q", got)
		}
		wantStops(t, one, 42)
	})
	t.Run("a turn started after the rejection goes on", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "completed", nil)
		one := attachLink(c.ps, "one")
		c.ps.EndTakenTurn(context.Background(), 42)
		wantStops(t, one, 42)
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		time.Sleep(20 * time.Millisecond)
		wantStops(t, one, 42)
	})
	t.Run("this server's own tools are as before", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", nil)
		c.ps.sessionTasks["mine"] = 42
		p := bash("r", `{"action":"updateStatus"}`)
		p.ToolName = "mcp__agentrq-workspace__task"
		c.ask("mine", p)
		c.want(t, 42, "pending")
	})
	t.Run("a task that cannot be read is asked for, past a rule", func(t *testing.T) {
		c := newCards(t, "Bash")
		takes(c.ps, "rejected", errors.New("away"))
		attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		c.want(t, 42, "pending")
	})
	t.Run("a question is cancelled unasked", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", nil)
		got, err := c.ps.askHuman(context.Background(), 42, "which?", map[string]any{}, time.Minute)
		if err != nil || got.Action != "cancel" || !strings.Contains(got.Reason, "rejected") {
			t.Errorf("answered %+v, %v", got, err)
		}
		c.want(t, 42, "")
	})
}

// Claude Code cannot be cut off: it is told why it was refused.
func TestAnMCPAgentIsToldWhyItsRequestWasRefused(t *testing.T) {
	c := newCards(t)
	takes(c.ps, "rejected", nil)
	session, log := withMCPSession(t, c.ps)
	c.ps.sessionTasks[session] = 42
	c.ask(session, bash("r", "ls"))
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), `"behavior":"deny"`) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	for _, want := range []string{`"behavior":"deny"`, "was rejected by the user", "Stop working on that task"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the agent did not read %q", want)
		}
	}
	c.want(t, 42, "")
}

func TestEndingTurns(t *testing.T) {
	ctx := context.Background()
	t.Run("a task not taken is left alone", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "", nil)
		one := attachLink(c.ps, "one")
		serversOf(c.ps).EndTurn(ctx, 100, c.ps.userID, 42)
		c.ps.taken = nil
		c.ps.EndTakenTurn(ctx, 42)
		wantStops(t, one)
	})
	t.Run("a card the close refused keeps saying so", func(t *testing.T) {
		c := newClosing(t)
		takes(c.ps, "rejected", nil)
		one := attachLink(c.ps, "one")
		one.hasTask = map[int64]bool{42: true}
		takes(c.ps, "", nil)
		c.ask("one", bash("r", "ls"))
		takes(c.ps, "rejected", nil)
		c.close(42, "rejected")
		serversOf(c.ps).EndTurn(ctx, 100, c.ps.userID, 42)
		wantSent(t, one, "r=deny")
		wantStops(t, one, 42)
		c.want(t, 42, "deny")
		if got := c.rowStatuses(); got != "denied" {
			t.Errorf("rows say %q", got)
		}
	})
	t.Run("an archived workspace's: held, on record and waited on", func(t *testing.T) {
		for _, readErr := range []error{nil, errors.New("away")} {
			c := newCards(t)
			c.ask("gone", inTask(bash("g", "ls"), 43))
			c.ps.agentSessions = &fakeSessions{fail: readErr, marked: []agentlink.MarkedTurn{{Turn: agentlink.CutTurn{TaskID: 60}}}}
			one := attachLink(c.ps, "one")
			one.queued = []int64{50, 60}
			serversOf(c.ps).EndWorkspaceTurns(ctx, 100, c.ps.userID)
			wantStops(t, one, 43, 50, 60)
		}
	})
	t.Run("a message saved as the turn is ended is delivered after it", func(t *testing.T) {
		c := newCards(t)
		reading, release := make(chan struct{}), make(chan struct{})
		c.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
			close(reading)
			<-release
			return 9, "rejected", nil
		})
		one := attachLink(c.ps, "one")
		go c.ps.EndTakenTurn(ctx, 42)
		<-reading
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			c.ps.SendChannelNotification(ctx, 42, "do this instead")
		}()
		select {
		case <-sent:
			t.Error("the message did not wait")
		case <-time.After(50 * time.Millisecond):
		}
		if tasks, _, _ := one.recorded(); len(tasks) != 0 {
			t.Errorf("delivered %v before the stop", tasks)
		}
		close(release)
		<-sent
		if tasks, stops, _ := one.recorded(); len(tasks) != 1 || !slices.Equal(stops, []int64{42}) {
			t.Errorf("delivered %v, stopped %v", tasks, stops)
		}
	})
	t.Run("a question in a workspace archived elsewhere ends the turn", func(t *testing.T) {
		c := newCards(t)
		c.ps.SetWritableCheck(func(context.Context, bool) error { return entity.ErrWorkspaceArchived })
		one := attachLink(c.ps, "one")
		_, err := c.ps.AskHuman(ctx, 42, agentlink.Question{Message: "which?", Mode: "url", URL: "https://example.com", LinkID: "one"})
		if !errors.Is(err, ErrWorkspaceArchived) {
			t.Errorf("err = %v", err)
		}
		wantStops(t, one, 42)
	})
	t.Run("asked for at once, stopped once", func(t *testing.T) {
		c := newCards(t)
		takes(c.ps, "rejected", nil)
		one := attachLink(c.ps, "one")
		var all sync.WaitGroup
		for range 8 {
			all.Go(func() { c.ps.EndTakenTurn(ctx, 42) })
		}
		all.Wait()
		if got := stopsOf(one); !slices.Equal(got, []int64{42}) {
			t.Errorf("stopped %v", got)
		}
	})
	t.Run("an archived workspace withdraws what an MCP agent waits on", func(t *testing.T) {
		c := newCards(t)
		session, log := withMCPSession(t, c.ps)
		c.ps.sessionTasks[session] = 42
		c.ask(session, bash("r", "ls"))
		c.want(t, 42, "pending")
		calls := c.ps.outstandingCalls(42)
		serversOf(c.ps).EndWorkspaceTurns(ctx, 100, c.ps.userID)
		for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), "no person denied it") && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if !strings.Contains(log.String(), "no person denied it") {
			t.Error("the agent was not told why")
		}
		c.want(t, 42, "cancelled")
		if got := c.rowStatuses(); got != "cancelled" {
			t.Errorf("rows say %q", got)
		}
		c.ps.withdrawArchived(ctx, calls[0]) // already closed
	})
	t.Run("a workspace with no server to make", func(t *testing.T) {
		m := serversOf(newCards(t).ps)
		m.EndTurn(ctx, 7, "", 42)
		m.EndWorkspaceTurns(ctx, 7, "")
	})
}

// closedAfter has the task taken from the read after the first n.
func closedAfter(ps *WorkspaceServer, n int32, readErr error) {
	var reads atomic.Int32
	ps.SetTaken(func(context.Context, int64) (int64, string, error) {
		switch {
		case reads.Add(1) <= n:
			return 0, "", nil
		case readErr != nil:
			return 0, "", readErr
		}
		return 9, "rejected", nil
	})
}

// A close made on another server finds no card that is not posted yet.
func TestACloseThatComesAsARequestIsAskedWins(t *testing.T) {
	t.Run("before a rule's allow", func(t *testing.T) {
		c := newCards(t, "Bash")
		closedAfter(c.ps, 1, nil)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		if got := c.rowStatuses(); got != "cancelled" {
			t.Errorf("rows say %q", got)
		}
		wantStops(t, one, 42)
	})
	t.Run("a rule's allow whose second read fails", func(t *testing.T) {
		c := newCards(t, "Bash")
		closedAfter(c.ps, 1, errors.New("away"))
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		for end := time.Now().Add(5 * time.Second); len(sentTo(one)) == 0 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		wantSent(t, one, "r=deny")
	})
	t.Run("before the card", func(t *testing.T) {
		c := newCards(t)
		closedAfter(c.ps, 1, nil)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		wantSent(t, one, "r=deny")
		c.want(t, 42, "cancelled")
		wantStops(t, one, 42)
	})
	t.Run("before a question's card", func(t *testing.T) {
		c := newCards(t)
		closedAfter(c.ps, 1, nil)
		got, err := c.ps.askHuman(context.Background(), 42, "which?", map[string]any{}, time.Minute)
		if err != nil || got.Action != "cancel" || !strings.Contains(got.Reason, "rejected") {
			t.Errorf("answered %+v, %v", got, err)
		}
		c.want(t, 42, "cancel")
	})
	t.Run("allow all answers nothing of a task taken or unread", func(t *testing.T) {
		for _, readErr := range []error{nil, errors.New("away")} {
			c := newCards(t)
			closedAfter(c.ps, 2, readErr)
			getTask := c.ps.getTask
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := getTask(ctx, id)
				task.AllowAllCommands = len(task.Messages) > 0 // switched on after the card
				return task, err
			}
			one := attachLink(c.ps, "one")
			c.ask("one", inTask(bash("r", "ls"), 42))
			wantSent(t, one)
			c.want(t, 42, "pending")
		}
	})
}

func sentTo(l *fakeLink) []string {
	_, _, verdicts := l.recorded()
	return verdicts
}

// A server's name alone says nothing: the tool must be one offered here, and
// a native agent's own never get as far as being asked.
func TestOnlyThisServersToolsAreAskedAboutOnATakenTask(t *testing.T) {
	for name, tc := range map[string]struct {
		session, tool string
		asked         bool
	}{
		"an MCP agent's reply":                    {"mine", "mcp__agentrq-workspace__task", true},
		"by the name the plugins use":             {"mine", "mcp__agentrq__task", true},
		"a tool not offered here, by that name":   {"mine", "mcp__agentrq__external", false},
		"another server's, from a native agent":   {"one", "mcp__agentrq__task", false},
		"the workspace's name, from a native one": {"one", "mcp__agentrq-workspace__shell", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t, tc.tool)
			takes(c.ps, "rejected", nil)
			attachLink(c.ps, "one")
			c.ps.sessionTasks["mine"] = 42
			p := bash("r", "x")
			p.ToolName = tc.tool
			c.ask(tc.session, p)
			if got := c.rowStatuses(); (got == "auto_allowed") != tc.asked {
				t.Errorf("rows say %q, asked want %v", got, tc.asked)
			}
		})
	}
}

// failsOnceThen has the reads answer: open, one failure, then rejected.
func failsOnceThen(ps *WorkspaceServer) {
	var reads atomic.Int32
	ps.SetTaken(func(context.Context, int64) (int64, string, error) {
		switch reads.Add(1) {
		case 1:
			return 0, "", nil
		case 2:
			return 0, "", errors.New("away")
		}
		return 9, "rejected", nil
	})
}

// A close on another server marked no card, and the read after posting it
// failed: the answer is checked again as it is given.
func TestAnAllowIsNotGivenForATaskTakenUnseen(t *testing.T) {
	ctx := context.Background()
	t.Run("an approval", func(t *testing.T) {
		c := newCards(t)
		failsOnceThen(c.ps)
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		c.want(t, 42, "pending")
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err == nil {
			t.Error("the approval was taken")
		}
		wantSent(t, one, "r=deny")
	})
	t.Run("an approval while the task cannot be read", func(t *testing.T) {
		c := newCards(t)
		var down atomic.Bool
		c.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
			if down.Load() {
				return 0, "", errors.New("away")
			}
			return 0, "", nil
		})
		one := attachLink(c.ps, "one")
		c.ask("one", bash("r", "ls"))
		down.Store(true)
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err == nil {
			t.Error("the approval was taken")
		}
		wantSent(t, one)
		down.Store(false)
		if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); err != nil {
			t.Error(err)
		}
		wantSent(t, one, "r=allow")
	})
	for name, down := range map[string]bool{"a question": false, "a question while the task cannot be read": true} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			var unread atomic.Bool
			if down {
				c.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
					if unread.Load() {
						return 0, "", errors.New("away")
					}
					return 0, "", nil
				})
			} else {
				failsOnceThen(c.ps)
			}
			got := make(chan elicitationResponse, 1)
			go func() {
				resp, _ := c.ps.askHuman(ctx, 42, "run it?", map[string]any{}, 5*time.Second)
				got <- resp
			}()
			var id string
			for end := time.Now().Add(5 * time.Second); id == "" && time.Now().Before(end); time.Sleep(time.Millisecond) {
				c.ps.elicitationsMu.Lock()
				for requestID := range c.ps.questions {
					id = requestID
				}
				c.ps.elicitationsMu.Unlock()
			}
			unread.Store(down)
			if err := c.ps.RespondToElicitation(context.Background(), id, "accept", nil); err == nil {
				t.Error("the answer was taken")
			}
			if down {
				unread.Store(false)
				if err := c.ps.RespondToElicitation(context.Background(), id, "decline", nil); err != nil {
					t.Fatal(err)
				}
			}
			if resp := <-got; resp.Action == "accept" {
				t.Errorf("answered %+v", resp)
			}
		})
	}
}

// A message written as the turn is being ended is not the ended turn's.
func TestEndingATakenTurnDropsNoMessage(t *testing.T) {
	c := newCards(t)
	takes(c.ps, "rejected", nil)
	waits := &droppedWaiting{}
	c.ps.SetWaitingMessages(waits)
	one := attachLink(c.ps, "one")
	one.hasTask = map[int64]bool{42: true}
	c.ps.EndTakenTurn(context.Background(), 42)
	wantStops(t, one, 42)
	if waits.drops != 0 {
		t.Errorf("dropped %d times", waits.drops)
	}
}

type droppedWaiting struct {
	WaitingMessages
	drops int
}

func (d *droppedWaiting) Hold(context.Context, int64) error { d.drops++; return nil }

// A refusal an archive made waits for a client that lost its stream.
func TestAnArchivesRefusalOutlastsADroppedStream(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	c.ps.sessionTasks["gone"] = 42
	c.ask("gone", bash("r", "ls"))
	c.want(t, 42, "pending")
	c.ps.EndWorkspaceTurns(ctx)
	if n := len(c.ps.outstandingCalls(42)); n != 1 {
		t.Fatalf("%d calls held for the agent, want 1", n)
	}
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	wantSent(t, one, "r=deny")
}

// Archived, then out of the archive before the cleanup ran: what runs now was
// started since.
func TestAnArchiveUndoneStopsNothing(t *testing.T) {
	c := newCards(t)
	c.ps.SetArchivedCheck(func(context.Context) (bool, time.Time, error) { return false, time.Now(), nil })
	one := attachLink(c.ps, "one")
	one.queued = []int64{42}
	c.ps.EndWorkspaceTurns(context.Background())
	wantStops(t, one)
}

// A task closed between being listed and being offered is not offered.
func TestATaskClosedSinceItWasListedIsNotOffered(t *testing.T) {
	ps := pushServer(t)
	ps.lastUpdateCheckAt = time.Now()
	link := attachLink(ps, "acp1:a")
	link.free = 1
	listed := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}
	ps.getTaskRow = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{ID: 7, Status: "rejected"}, nil
	}
	if got := ps.pollOnce(pendingTaskRepo(listed)); got != 0 {
		t.Errorf("offered %d", got)
	}
	if tasks, _, _ := link.recorded(); len(tasks) != 0 {
		t.Errorf("delivered %v", tasks)
	}
}

// The server a person rejects on may not be the one the turn runs on: what the
// close refused is recorded as refused there too, however old its row.
func TestClosingACutTurnKeepsWhatTheCloseRefused(t *testing.T) {
	c := newCards(t)
	p := bash("r", "ls")
	c.ask("one", p)
	for i, m := range c.msgs[42] {
		md := map[string]any{}
		_ = json.Unmarshal(m.MetadataJSON, &md)
		md["status"], md["taskClosed"] = "deny", "rejected"
		c.msgs[42][i].MetadataJSON, _ = json.Marshal(md)
	}
	// As a server that holds nothing of the turn, with a task too long for the
	// row to be among those read with it.
	row := c.rows[0].ID
	c.ps.calls, c.rows = nil, nil
	c.ps.agentSessions = &fakeSessions{calls: map[string][]agentlink.TakenCall{"c": {
		{Row: row, Status: "pending", ToolName: p.ToolName, Description: p.Description, InputPreview: p.InputPreview},
		{Row: row + 1, Status: "pending", ToolName: "Read"},
	}}}
	var got []string
	c.ps.updateToolCallStatus = func(_ context.Context, id int64, status, _ string) error {
		got = append(got, fmt.Sprintf("%d=%s", id-row, status))
		return nil
	}
	c.ps.CloseCutTurn(context.Background(), agentlink.CutTurn{TaskID: 42}, true)
	if !slices.Equal(got, []string{"0=denied", "1=cancelled"}) {
		t.Errorf("rows moved %v", got)
	}
}

// A named task that cannot be read is still the request's task.
func TestANamedTaskThatCannotBeReadIsStillChecked(t *testing.T) {
	c := newCards(t, "Bash")
	takes(c.ps, "rejected", nil)
	c.ps.getTaskRow = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, errors.New("away") }
	// A session on no task of its own: the one named is all there is to check.
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
	link := attachLink(c.ps, "three")
	c.ask("three", inTask(bash("r", "ls"), 42))
	time.Sleep(autoAllowDelay + 500*time.Millisecond) // for an allow by rule to be out
	wantSent(t, link, "r=deny")
}

// Another server may reopen the task and start a turn between the read of the
// close and the ending.
func TestADelayedEndingLeavesANewerTurnAlone(t *testing.T) {
	old := agentlink.CutTurn{TaskID: 42, StartedAt: time.Unix(1, 0)}
	for name, newer := range map[string]bool{"the closed turn": false, "a newer one": true} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			running := old
			sessions := &fakeSessions{running: &running}
			c.ps.agentSessions = sessions
			c.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
				if newer {
					sessions.running = &agentlink.CutTurn{TaskID: 42, StartedAt: time.Unix(2, 0)}
				}
				return 9, "rejected", nil
			})
			c.ps.EndTakenTurn(context.Background(), 42)
			if (sessions.running != nil) != newer {
				t.Errorf("marked %+v", sessions.running)
			}
		})
	}
}

// Unarchived while the cleanup goes through the tasks: the rest is left.
func TestAnArchiveUndoneMidCleanupStopsNothingMore(t *testing.T) {
	c := newCards(t)
	var reads int
	c.ps.SetArchivedCheck(func(context.Context) (bool, time.Time, error) {
		reads++
		return reads <= 2, time.Now(), nil
	})
	one := attachLink(c.ps, "one")
	one.queued = []int64{41, 42}
	one.hasTask = map[int64]bool{41: true, 42: true}
	waits := &droppedWaiting{}
	c.ps.SetWaitingMessages(waits)
	c.ps.EndWorkspaceTurns(context.Background())
	wantStops(t, one, 41)
	// And, as at Stop, what waited for the stopped turn is dropped.
	if waits.drops != 1 {
		t.Errorf("dropped %d times", waits.drops)
	}
}

// A close whose ending was over before the offer was out stops it all the same.
func TestATaskClosedAsItWasOfferedIsStopped(t *testing.T) {
	ps := pushServer(t)
	ps.lastUpdateCheckAt = time.Now()
	link := attachLink(ps, "acp1:a")
	link.free = 1
	link.hasTask = map[int64]bool{7: true}
	listed := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}
	ps.getTaskRow = func(context.Context, int64) (entity.Task, error) { return listed, nil }
	ps.SetTaken(func(context.Context, int64) (int64, string, error) { return 9, "rejected", nil })
	ps.pollOnce(pendingTaskRepo(listed))
	wantStops(t, link, 7)
}

// An answer given before its question was placed is checked as it is taken.
func TestAnEarlyAnswerIsCheckedLikeALateOne(t *testing.T) {
	for name, after := range map[string]error{"taken": nil, "cannot be read": errors.New("away")} {
		t.Run(name, func(t *testing.T) {
			c := newCards(t)
			var reads atomic.Int32
			c.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
				switch reads.Add(1) {
				case 1:
					return 0, "", nil
				case 2:
					return 0, "", errors.New("away")
				}
				return 9, "rejected", after
			})
			c.posting = func() {
				c.ps.elicitationsMu.Lock()
				var id string
				for requestID := range c.ps.elicitations {
					id = requestID
				}
				c.ps.elicitationsMu.Unlock()
				if err := c.ps.RespondToElicitation(context.Background(), id, "accept", nil); err != nil {
					t.Error(err)
				}
			}
			resp, err := c.ps.askHuman(context.Background(), 42, "run it?", map[string]any{}, 5*time.Second)
			if err != nil || resp.Action != "cancel" {
				t.Errorf("answered %+v, %v", resp, err)
			}
		})
	}
}

// An "allow always" held for a client that lost its stream saves no rule for a
// task taken from its agent.
func TestNoRuleIsSavedForATaskTakenFromItsAgent(t *testing.T) {
	for status, want := range map[string]int{"": 1, "rejected": 0} {
		t.Run("closed "+status, func(t *testing.T) {
			c := newCards(t)
			saved := 0
			c.ps.allowTool = func(context.Context, string) ([]string, error) {
				saved++
				return nil, nil
			}
			c.ps.sessionTasks["gone"] = 42
			c.ask("gone", bash("r", "ls"))
			takes(c.ps, status, nil)
			err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow_always"))
			if !errors.Is(err, ErrVerdictHeld) {
				t.Fatalf("answered: %v", err)
			}
			if saved != want {
				t.Errorf("saved %d rules, want %d", saved, want)
			}
		})
	}
}

// A turn's mark that cannot be cleared leaves what the turn left open, as does
// a server that keeps no turns.
func TestEndingATurnWhoseMarkCannotBeCleared(t *testing.T) {
	ctx := context.Background()
	ps := newCards(t).ps
	if ps.endSeenTurn(ctx, agentlink.CutTurn{TaskID: 42}) {
		t.Error("ended a turn nobody keeps")
	}
	ps.agentSessions = &fakeSessions{claimErr: errors.New("away")}
	if ps.endSeenTurn(ctx, agentlink.CutTurn{TaskID: 42}) {
		t.Error("ended a turn that could not be written")
	}
}
