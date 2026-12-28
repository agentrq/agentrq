// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
)

// heard is what a client was pushed: "<request id>=<behavior>" for a verdict,
// the text of a word.
type heard struct {
	mu  sync.Mutex
	all []string
}

func (h *heard) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.all)
}

// wait waits for the client to have heard exactly want, and a little more, so
// that nothing else follows it.
func (h *heard) wait(t *testing.T, want ...string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(h.list()) < len(want) && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := h.list(); !slices.Equal(got, want) {
		t.Errorf("the agent heard %q, want %q", got, want)
	}
}

type tapped struct {
	mcp.Transport
	h *heard
}

func (t tapped) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := t.Transport.Connect(ctx)
	return tappedConn{c, t.h}, err
}

type tappedConn struct {
	mcp.Connection
	h *heard
}

func (c tappedConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	if req, ok := msg.(*jsonrpc.Request); ok && strings.HasPrefix(req.Method, "notifications/claude/") {
		var p struct {
			RequestID string `json:"request_id"`
			Behavior  string `json:"behavior"`
			Content   string `json:"content"`
		}
		_ = json.Unmarshal(req.Params, &p)
		said := p.Content
		if said == "" {
			said = p.RequestID + "=" + p.Behavior
		}
		c.h.mu.Lock()
		c.h.all = append(c.h.all, said)
		c.h.mu.Unlock()
	}
	return msg, err
}

// listen attaches a client to ps as the MCP session id, and returns what it is
// pushed.
func listen(t *testing.T, ps *WorkspaceServer, id string) *heard {
	t.Helper()
	if ps.mcpServer == nil {
		ps.mcpServer = mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	}
	serverT, clientT := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := ps.mcpServer.Connect(ctx, idTransport{Transport: serverT, id: id}, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	h := &heard{}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, tapped{clientT, h}, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return h
}

// lostBench is newCards whose tasks are an agent's, with a server to close.
func lostBench(t *testing.T) *cards {
	c := newCards(t)
	c.ps.done, c.ps.streamsEnded = make(chan struct{}), make(chan struct{})
	stopping := make(chan struct{})
	c.ps.stopping = stopping
	t.Cleanup(func() { close(stopping) })
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	tokens.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
	c.ps.tokenSvc = tokens
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		task, err := get(ctx, id)
		task.Assignee = "agent"
		return task, err
	}
	c.ps.agentConnections.Store(1)
	return c
}

func wantClosed(t *testing.T, ps *WorkspaceServer) {
	t.Helper()
	select {
	case <-ps.streamsEnded:
	case <-time.After(10 * time.Second):
		t.Fatal("the server is still open")
	}
}

func (c *cards) waitStatuses(t *testing.T, task int64, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); c.statuses(task) != want && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	c.want(t, task, want)
}

func (c *cards) card(t *testing.T, task int64) cardMetadata {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	return cardOf(c.msgs[task][0])
}

// A server let go forgets what its agents asked: each is told so while its
// stream is still open, with a no and one word a task, and its card closes.
func TestAServerLetGoTellsItsAgents(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	c.ask("one", bash("r2", "pwd"))

	(&Manager{servers: map[int64]*WorkspaceServer{100: c.ps}}).LetGoAccount("12345")
	wantClosed(t, c.ps)

	// One word on the task, with the first of the noes.
	h.wait(t, "r1=deny", lostWord, "r2=deny")
	c.waitStatuses(t, 42, "cancelled cancelled")
	if card := c.card(t, 42); !card.Expired || !card.AskedAgain {
		t.Errorf("the card says %+v, want it expired with its agent asked again", card)
	}
	if got := c.rowStatuses(); got != "cancelled cancelled" {
		t.Errorf("the rows say %q", got)
	}
}

// What the database being away refused is told too, as the word for it goes
// with the server.
func TestAServerLetGoTellsOfARefusalNotYetTold(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ps.checkSoon(42, check{word: refusalCheck, session: "one"})

	c.ps.letGo()
	wantClosed(t, c.ps)
	h.wait(t, refusalCheck)
}

// Nothing is said of a request with its answer, and a native agent's is taken
// over with its turn.
func TestAServerLetGoLeavesWhatHasItsOwnWay(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	link := attachLink(c.ps, "native")
	c.ps.sessionTasks["native"] = 43
	c.ask("native", bash("acp1:1", "ls"))
	c.ask("one", bash("r1", "ls"))
	call := c.ps.callsWhere(func(c *permissionCall) bool { return c.p.RequestID == "r1" })[0]
	call.answer = entity.PermissionVerdict{Behavior: "allow"}

	c.ps.letGo()
	wantClosed(t, c.ps)
	h.wait(t)
	wantSent(t, link)
	c.want(t, 42, "pending")
	c.want(t, 43, "pending")
}

// With nobody to hear it the card waits, and an answer to it says the rest.
func TestAServerLetGoWithItsAgentGoneLeavesTheCard(t *testing.T) {
	c := lostBench(t)
	c.ask("one", bash("r1", "ls"))

	c.ps.letGo()
	wantClosed(t, c.ps)
	c.want(t, 42, "pending")
}

// The database being away is often why the server is let go: the agent hears
// at once, and the card closes once it can.
func TestAServerLetGoWithTheDatabaseAway(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	c := lostBench(t)
	away := databaseOf(c)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	away.Store(true)

	c.ps.letGo()
	wantClosed(t, c.ps)
	h.wait(t, "r1=deny", lostWord)
	c.want(t, 42, "pending")
	away.Store(false)
	c.waitStatuses(t, 42, "cancelled")
}

// An automatic allow that could not be written on its card did not go out: the
// server let go does not send it later, and tells of the request as lost.
func TestAServerLetGoSendsNoAllowItStillOwed(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 20 * time.Millisecond
	c := lostBench(t)
	away := databaseOf(c)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	away.Store(true)
	call := c.ps.callsWhere(func(*permissionCall) bool { return true })[0]
	call.lock(nil)
	call.answer, call.answeredAt = entity.PermissionVerdict{Behavior: "allow"}, time.Now()
	err := c.ps.giveKept(context.Background(), call)
	call.unlock()
	if !errors.Is(err, errAnswerNotSaved) {
		t.Fatalf("the allow returned %v", err)
	}

	c.ps.letGo()
	away.Store(false)
	wantClosed(t, c.ps)
	time.Sleep(10 * sayAgain)
	h.wait(t, "r1=deny", lostWord)
	c.waitStatuses(t, 42, "cancelled")
}

// With the database away the agent would ask again to nobody: its stream is
// held, and nothing more is started on it, until the server is served again.
func TestAServerLetGoWaitsForTheDatabase(t *testing.T) {
	defer func(tick, wait time.Duration) { awayTick, awayWait = tick, wait }(awayTick, awayWait)
	awayTick = time.Millisecond
	for name, tc := range map[string]struct {
		wait       time.Duration
		comesBack  bool
		serverStop bool
	}{
		"until it is back":    {wait: time.Minute, comesBack: true},
		"for so long":         {wait: 100 * time.Millisecond},
		"or the server stops": {wait: time.Minute, serverStop: true},
	} {
		t.Run(name, func(t *testing.T) {
			awayWait = tc.wait
			c := lostBench(t)
			var away atomic.Bool
			away.Store(true)
			c.ps.dbAway = away.Load
			stopping := make(chan struct{})
			c.ps.stopping = stopping
			h := listen(t, c.ps, "one")
			c.ask("one", bash("r1", "ls"))

			c.ps.letGo()
			if c.ps.takesMessages() {
				t.Error("a server let go still takes messages for its agent")
			}
			if tc.comesBack || tc.serverStop {
				h.wait(t)
				select {
				case <-c.ps.streamsEnded:
					t.Fatal("the stream ended with the database away")
				default:
				}
			}
			if tc.comesBack {
				away.Store(false)
			}
			if tc.serverStop {
				close(stopping)
			}
			wantClosed(t, c.ps)
			h.wait(t, "r1=deny", lostWord)
		})
	}
}

// A request being posted or answered holds its lock: the server ends its
// streams all the same, in its time.
func TestAServerLetGoDoesNotWaitForGood(t *testing.T) {
	defer func(d time.Duration) { letGoWait = d }(letGoWait)
	letGoWait = 20 * time.Millisecond
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	c.ask("one", bash("r2", "pwd"))
	call := c.ps.callsWhere(func(*permissionCall) bool { return true })[0]
	call.lock(nil)
	defer call.unlock()

	c.ps.letGo()
	wantClosed(t, c.ps)
	h.wait(t, "r2=deny", lostWord)
}

// A shutdown closes the streams next, so it waits for every server let go to
// tell its agents, one whose database is away included.
func TestAShutdownWaitsForTheAgentsToBeTold(t *testing.T) {
	servers := []*cards{lostBench(t), lostBench(t)}
	m := NewManager(func(workspaceID int64, _ string) *WorkspaceServer { return servers[workspaceID-1].ps })
	m.SetRouted()
	m.SetAway(func() bool { return true })
	var heard []*heard
	for i, c := range servers {
		m.Get(int64(i+1), c.ps.userID)
		heard = append(heard, listen(t, c.ps, "one"))
		c.ask("one", bash("r1", "ls"))
	}

	m.LetGoAccount("12345")
	m.CloseQuestions()
	for i, c := range servers {
		c.want(t, 42, "cancelled") // tried before the shutdown goes on
		wantClosed(t, c.ps)
		heard[i].wait(t, "r1=deny", lostWord)
	}
	// Those done are not kept for the next one.
	next := lostBench(t)
	servers = append(servers, next)
	m.Get(3, next.ps.userID)
	next.ask("one", bash("r1", "ls"))
	m.LetGoAccount("12345")
	if len(m.telling) != 1 {
		t.Errorf("%d servers kept as telling, want the last alone", len(m.telling))
	}
	wantClosed(t, next.ps)
}

// A server stuck telling does not hold the shutdown for good.
func TestAShutdownDoesNotWaitForGood(t *testing.T) {
	defer func(tell, let time.Duration) { tellWait, letGoWait = tell, let }(tellWait, letGoWait)
	tellWait, letGoWait = 20*time.Millisecond, 200*time.Millisecond
	c := lostBench(t)
	m := NewManager(func(int64, string) *WorkspaceServer { return c.ps })
	m.Get(1, c.ps.userID)
	listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	call := c.ps.callsWhere(func(*permissionCall) bool { return true })[0]
	call.lock(nil)
	defer call.unlock()

	m.LetGoAccount("12345")
	m.CloseQuestions()
	select {
	case <-c.ps.streamsEnded:
		t.Error("waited for the server, not for so long")
	default:
	}
	wantClosed(t, c.ps)
}

// A card is closed once: not when it has none, nor after another server
// closed or answered it.
func TestALostCardAlreadyClosedIsLeft(t *testing.T) {
	c := lostBench(t)
	c.ask("one", bash("r1", "ls"))
	id := c.msgs[42][0].ID
	c.ps.expireLost(lostCard{taskID: 42})
	c.want(t, 42, "pending")
	if err := c.ps.updateMessageMetadata(context.Background(), 42, id, map[string]any{"status": "allow"}); err != nil {
		t.Fatal(err)
	}
	c.ps.expireLost(lostCard{taskID: 42, cardID: id})
	c.want(t, 42, "allow")
}

// An answer to a card a server left behind, as one that crashed leaves it, has
// the agent told: never the answer, a no and the word to ask again.
func TestAnAnswerToALostRequestTellsTheAgentToAskAgain(t *testing.T) {
	ctx := context.Background()
	c := lostBench(t)
	left := leftCards(t, bash("r1", "ls"))
	c.msgs, c.rows = left.msgs, left.rows
	h := listen(t, c.ps, "new")
	answer := entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"}

	for range 2 { // and a second press says the same, with nothing more sent
		if err := c.ps.SendPermissionVerdict(ctx, answer); !errors.Is(err, ErrRequestLost) {
			t.Errorf("the answer returned %v, want %v", err, ErrRequestLost)
		}
	}
	h.wait(t, "r1=deny", lostWord)
	c.want(t, 42, "cancelled")
	if card := c.card(t, 42); !card.Expired || !card.AskedAgain {
		t.Errorf("the card says %+v, want it expired with its agent asked again", card)
	}
}

// A person's no is passed on as theirs, with no word to ask again.
func TestADenyOfALostRequestIsPassedOn(t *testing.T) {
	c := lostBench(t)
	left := leftCards(t, bash("r1", "ls"))
	c.msgs = left.msgs
	h := listen(t, c.ps, "new")
	err := c.ps.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "deny"})
	if err != nil {
		t.Errorf("the deny returned %v", err)
	}
	h.wait(t, "r1=deny")
	if card := c.card(t, 42); card.AskedAgain {
		t.Errorf("the card says %+v", card)
	}
}

// Each lost request's no goes with the word, however soon after the last: a no
// alone reads as a person's.
func TestEveryLostRequestIsToldWithItsWord(t *testing.T) {
	c := lostBench(t)
	left := leftCards(t, bash("r1", "ls"), bash("r2", "pwd"))
	c.msgs = left.msgs
	h := listen(t, c.ps, "new")
	for _, m := range slices.Clone(c.msgs[42]) {
		err := c.ps.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: 42, CardID: m.ID, RequestID: cardOf(m).RequestID, Behavior: "allow"})
		if !errors.Is(err, ErrRequestLost) {
			t.Errorf("the answer returned %v", err)
		}
	}
	h.wait(t, "r1=deny", lostWord, "r2=deny", lostWord)
}

// With no agent connected the no and the word wait for one, a server let go
// meanwhile included.
func TestAWordToALostRequestWaitsForItsAgent(t *testing.T) {
	ctx := context.Background()
	for name, send := range map[string]func(*cards){
		"the poller":      func(c *cards) { c.ps.sendRefusalChecks(ctx) },
		"a server let go": func(c *cards) { c.ps.letGo() },
	} {
		t.Run(name, func(t *testing.T) {
			c := lostBench(t)
			left := leftCards(t, bash("r1", "ls"))
			c.msgs = left.msgs
			err := c.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"})
			if !errors.Is(err, ErrRequestLost) {
				t.Errorf("the answer returned %v", err)
			}
			h := listen(t, c.ps, "new")
			send(c)
			h.wait(t, "r1=deny", lostWord)
		})
	}
}

// A mark made on a server whose marks were taken is as good as the first.
func TestAMarkAfterTheMarksWereTaken(t *testing.T) {
	c := lostBench(t)
	c.ps.checkSoon(42, check{word: refusalCheck})
	c.ps.takeChecks()
	c.ps.keepCheck(42, check{word: refusalCheck}) // nothing to put it back into
	c.ps.checkSoon(42, check{word: refusalCheck})
	if !c.ps.takeCheck(42) {
		t.Error("the mark was not there")
	}
}

// A server that owes nothing closes at once, and one whose request is busy for
// a moment tells of it once it is free.
func TestAServerLetGoWithNothingOrSomethingBusy(t *testing.T) {
	idle := lostBench(t)
	if told := idle.ps.letGo(); told != nil {
		t.Error("an idle server had something to tell")
	}
	wantClosed(t, idle.ps)

	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	call := c.ps.callsWhere(func(*permissionCall) bool { return true })[0]
	call.lock(nil)
	told := c.ps.letGo()
	h.wait(t)
	call.unlock()
	<-told
	h.wait(t, "r1=deny", lostWord)
}

// Only the task's agent hears.
func TestAnotherAgentIsToldNothing(t *testing.T) {
	c := lostBench(t)
	namingTasks(c.ps, &fakeSessions{}, map[int64]string{42: "codex-acp"})
	h := listen(t, c.ps, "one") // Claude Code
	if c.ps.tellAgent(context.Background(), entity.Task{ID: 42, ChosenAgentID: 42}, []string{"r1"}, lostWord) {
		t.Error("another agent was told")
	}
	h.wait(t)
}

// Deleting an account is no interruption: its agents are told nothing.
func TestADeletedAccountsAgentsAreToldNothing(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	(&Manager{servers: map[int64]*WorkspaceServer{100: c.ps}}).RemoveAccount("12345")
	wantClosed(t, c.ps)
	h.wait(t)
}

// Nothing is sent for a task its agent no longer works on, or with a request
// under the same id waiting.
func TestNoWordToAskAgainWhereNoneIsWanted(t *testing.T) {
	ctx := context.Background()
	for name, set := range map[string]func(*entity.Task){
		"completed":       func(t *entity.Task) { t.Status = "completed" },
		"rejected":        func(t *entity.Task) { t.Status = "rejected" },
		"blocked":         func(t *entity.Task) { t.Status = "blocked" },
		"the human's own": func(t *entity.Task) { t.Assignee = "human" },
	} {
		t.Run(name, func(t *testing.T) {
			c := lostBench(t)
			left := leftCards(t, bash("r1", "ls"))
			c.msgs = left.msgs
			h := listen(t, c.ps, "new")
			get := c.ps.getTask
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := get(ctx, id)
				set(&task)
				return task, err
			}
			err := c.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"})
			wantExpired(t, err)
			h.wait(t)
		})
	}

	t.Run("the same id waits", func(t *testing.T) {
		c := lostBench(t)
		left := leftCards(t, bash("r1", "ls"))
		c.msgs = left.msgs
		h := listen(t, c.ps, "one")
		old := c.msgs[42][0].ID
		c.ask("one", agentlink.PermissionRequest{RequestID: "r1", ToolName: "Bash", InputPreview: "pwd", TaskID: "h"})
		err := c.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: old, RequestID: "r1", Behavior: "allow"})
		if errors.Is(err, ErrRequestLost) {
			t.Errorf("the answer returned %v", err)
		}
		h.wait(t)
	})
}

// A stopped task's agent is not told to ask again by a late answer either.
func TestAStopClosesACardLeftBehind(t *testing.T) {
	ctx := context.Background()
	c := lostBench(t)
	left := leftCards(t, bash("r1", "ls"))
	c.msgs = left.msgs
	h := listen(t, c.ps, "new")

	c.ps.StopTask(ctx, 42)
	c.want(t, 42, "cancelled")
	err := c.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"})
	wantExpired(t, err)
	h.wait(t, "r1=deny")
}
