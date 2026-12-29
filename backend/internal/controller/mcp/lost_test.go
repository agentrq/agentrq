// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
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
	muted atomic.Bool
	cuts  atomic.Int32 // so many words are lost on their way, though sent
	mu    sync.Mutex
	all   []string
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

// muting fails to send a word, once its listener is muted: a no would still go.
type muting struct {
	mcp.Transport
	h *heard
}

func (m muting) Connect(ctx context.Context) (mcp.Connection, error) {
	c, err := m.Transport.Connect(ctx)
	return mutedConn{c, m.h}, err
}

type mutedConn struct {
	mcp.Connection
	h *heard
}

func (c mutedConn) SessionID() string { return c.Connection.SessionID() }

func (c mutedConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	req, ok := msg.(*jsonrpc.Request)
	if ok && c.h.muted.Load() && req.Method == "notifications/claude/channel" {
		return errors.New("stream not connected")
	}
	if ok && c.h.cuts.Load() > 0 && (req.Method == "ping" || strings.HasPrefix(req.Method, "notifications/claude/")) {
		c.h.cuts.Add(-1)
		return nil
	}
	return c.Connection.Write(ctx, msg)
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
	h := &heard{}
	ss, err := ps.mcpServer.Connect(ctx, muting{idTransport{Transport: serverT, id: id}, h}, nil)
	if err != nil {
		t.Fatalf("connect server: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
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
	c.ps.confirmTimeout = 5 * time.Second
	return c
}

// awayWith is a manager of ps on an instance that has lost the database.
func awayWith(ps *WorkspaceServer) *Manager {
	return &Manager{servers: map[int64]*WorkspaceServer{100: ps}, away: func() bool { return true }}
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

	awayWith(c.ps).LetGoAccount("12345")
	wantClosed(t, c.ps)

	// One word on the task, with the first of the noes.
	h.wait(t, lostWord, "r1=deny", "r2=deny")
	c.waitStatuses(t, 42, "cancelled cancelled")
	if card := c.card(t, 42); !card.Expired || !card.AskedAgain {
		t.Errorf("the card says %+v, want it expired with its agent asked again", card)
	}
	if got := c.rowStatuses(); got != "cancelled cancelled" {
		t.Errorf("the rows say %q", got)
	}
}

// A question ends with the server that asked it: answers go to another one now.
// Its agent hears once this instance is back, to ask again, and its card closes
// though the database is slower than that, refusing or not answering at all.
func TestAServerLetGoEndsItsQuestions(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	for _, tc := range []struct{ moved, hangs bool }{{}, {moved: true}, {moved: true, hangs: true}} {
		moved := tc.moved
		c := lostBench(t)
		away := databaseOf(c)
		if read := c.ps.getTask; tc.hangs {
			c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				for away.Load() && ctx.Err() == nil {
					time.Sleep(time.Millisecond)
				}
				return read(ctx, id)
			}
		}
		var fenced atomic.Bool
		c.ps.dbAway = fenced.Load
		done, up := make(chan error, 1), make(chan struct{})
		go func() {
			_, err := c.ps.askOnCard(context.Background(), 42, "Which?", map[string]any{"type": "elicitation_request", "mode": "url", "status": "pending"}, time.Hour, nil, "", nil, func() { close(up) })
			done <- err
		}()
		<-up
		m := &Manager{servers: map[int64]*WorkspaceServer{100: c.ps}, away: func() bool { return !moved }}
		for len(c.ps.questionsWhere(func(askedQuestion) bool { return true })) == 0 {
			time.Sleep(time.Millisecond)
		}
		away.Store(true)
		fenced.Store(!moved)
		m.LetGoAccount("12345")
		if !moved {
			select {
			case err := <-done:
				t.Fatalf("ended with %v while nobody could be asked again", err)
			case <-time.After(20 * time.Millisecond):
			}
			fenced.Store(false)
		}
		select {
		case err := <-done:
			if !errors.Is(err, errAskStopping) {
				t.Errorf("%+v: ended with %v, want word to ask again", tc, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%+v: the agent still waits", tc)
		}
		c.want(t, 42, "pending")
		away.Store(false)
		c.waitStatuses(t, 42, "cancel")
	}
}

// An answer given as the server is let go is still the agent's.
func TestAnAnswerBeforeTheServerIsLetGo(t *testing.T) {
	c := newClosing(t)
	c.ps.done, c.ps.streamsEnded = make(chan struct{}), make(chan struct{})
	answer := c.question(t, 42)
	if err := c.ps.RespondToElicitation(context.Background(), c.waited(t, 701), "accept", nil); err != nil {
		t.Fatal(err)
	}
	c.ps.Close()
	got(t, answer, "accept")
}

// A card closed late does not take back what became of it meanwhile.
func TestACardClosedLateKeepsAnAnswer(t *testing.T) {
	m := newMoving(t)
	m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","status":"accept"}`)
	if done, _ := m.ps.closeWaiting(context.Background(), 42, 6, map[string]any{"status": "cancel"}); !done || m.card(t, 6)["status"] != "accept" {
		t.Errorf("done %v, the card %v", done, m.card(t, 6)["status"])
	}
}

// What the database being away refused is told too, as the word for it goes
// with the server.
func TestAServerLetGoTellsOfARefusalNotYetTold(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ps.checkSoon(42, "one")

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
	h.wait(t, lostWord, "r1=deny")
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
	h.wait(t, lostWord, "r1=deny")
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
			h.wait(t, lostWord, "r1=deny")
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
	h.wait(t, lostWord, "r2=deny")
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
		heard[i].wait(t, lostWord, "r1=deny")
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
	m.SetAway(func() bool { return true })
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
	h.wait(t, lostWord, "r1=deny")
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
	h.wait(t, lostWord, "r1=deny", lostWord, "r2=deny")
}

// With no agent connected the card goes on waiting, and is told of as the
// agent's stream opens.
func TestALostCardWaitsForItsAgent(t *testing.T) {
	ctx := context.Background()
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 42}}, nil
	}
	c.ps.toldLeft.Store(true) // looked at before
	err := c.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"})
	if !errors.Is(err, ErrRequestLost) {
		t.Errorf("the answer returned %v", err)
	}
	c.waitStatuses(t, 42, "pending")
	h := listen(t, c.ps, "new")
	c.ps.streamOpened(ctx, "new")
	h.wait(t, lostWord, "r1=deny")
	c.waitStatuses(t, 42, "cancelled")
	if card := c.card(t, 42); !card.AskedAgain {
		t.Errorf("the card says %+v", card)
	}
}

// A task that cannot be read says nothing of its agent: its card waits.
func TestALostCardWaitsWhileItsTaskCannotBeRead(t *testing.T) {
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	c.ps.getTaskRow = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, errors.New("away") }
	h := listen(t, c.ps, "new")
	err := c.ps.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: 42, CardID: c.msgs[42][0].ID, RequestID: "r1", Behavior: "allow"})
	if !errors.Is(err, ErrRequestLost) {
		t.Errorf("the answer returned %v", err)
	}
	h.wait(t)
	c.waitStatuses(t, 42, "pending")
}

// A mark made on a server whose marks were taken is as good as the first.
func TestAMarkAfterTheMarksWereTaken(t *testing.T) {
	c := lostBench(t)
	c.ps.checkSoon(42, "one")
	c.ps.takeChecks()
	c.ps.checkSoon(42, "one")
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
	h.wait(t, lostWord, "r1=deny")
}

// Only the task's agent hears.
func TestAnotherAgentIsToldNothing(t *testing.T) {
	c := lostBench(t)
	namingTasks(c.ps, &fakeSessions{}, map[int64]string{42: "codex-acp"})
	h := listen(t, c.ps, "one") // Claude Code
	if c.ps.tellAgent(context.Background(), entity.Task{ID: 42, ChosenAgentID: 42}, "r1", lostWord) {
		t.Error("another agent was told")
	}
	h.wait(t)
}

// The server that held a request may be dead, or its word may not have got out
// as the proxy ended its streams: the one its agent streams on next tells of the
// cards nobody holds, once, with nobody having pressed anything.
func TestTheNextServerTellsOfTheCardsLeft(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "new")
	c.ask("new", bash("r2", "pwd")) // held here
	for i, m := range leftCards(t, bash("r1", "ls"), bash("acp1:line:s1:c1", "id")).msgs[42] {
		m.ID = int64(801 + i)
		c.msgs[42] = append(c.msgs[42], m)
	}
	lists := 0
	c.ps.listTasks = func(_ context.Context, f ListTasksFilter) ([]entity.Task, error) {
		if lists++; lists == 1 {
			return nil, errors.New("database away")
		}
		return []entity.Task{{ID: 42, Status: "ongoing", Assignee: "agent"}}, nil
	}
	ctx := context.Background()

	c.ps.streamOpened(ctx, "new")
	h.wait(t)
	c.ps.streamOpened(ctx, "new")
	h.wait(t, lostWord, "r1=deny")
	c.waitStatuses(t, 42, "pending cancelled pending")
	if card := cardOf(c.msgs[42][1]); !card.Expired || !card.AskedAgain {
		t.Errorf("the card says %+v", card)
	}
	c.ps.streamOpened(ctx, "new")
	if lists != 2 {
		t.Errorf("the tasks were listed %d times", lists)
	}
}

// A server may die once it stored an answer and before the agent had it: the
// next one tells the agent, who would wait for good.
func TestTheNextServerTellsOfAnAnswerItsAgentNeverHad(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	ctx := context.Background()
	const card = 801
	lost := []string{lostWord, "r1=deny"}
	for name, tc := range map[string]struct {
		id, status string // of the card left, r1 and held unless said
		had        bool   // not held: the agent has it
		set        func(*cards, *atomic.Bool)
		says       []string
		want       string
		held       bool // in the end
		untold     bool // cancelled, with nothing said
	}{
		"an allow": {status: "allow", says: lost, want: "cancelled"},
		"a no":     {status: "deny", says: []string{"r1=deny"}, want: "deny"},
		"slow to write": {status: "allow", says: lost, want: "cancelled", set: func(_ *cards, broken *atomic.Bool) {
			broken.Store(true)
			time.AfterFunc(300*time.Millisecond, func() { broken.Store(false) })
		}},
		"one the agent had": {status: "allow", had: true, want: "allow"},
		"one kept here": {status: "allow", want: "allow", held: true, set: func(c *cards, _ *atomic.Bool) {
			c.ps.unheard = append(c.ps.unheard, &unheardVerdict{requestID: "r1", cardID: card, taskID: 42})
		}},
		"one the agent has, its card not saying so yet": {status: "allow", want: "allow", held: true, set: func(c *cards, _ *atomic.Bool) {
			c.ps.toldAnswers.Store(int64(card), true)
		}},
		"a native agent's": {id: "acp1:line:s1:c1", status: "deny", want: "deny", held: true},
		"asked again under its id": {status: "allow", want: "cancelled", untold: true, set: func(c *cards, _ *atomic.Bool) {
			c.ps.calls = append(c.ps.calls, &permissionCall{busy: make(chan struct{}, 1), taskID: 42, cardID: 900, p: bash("r1", "id")})
		}},
		"another agent asks under its id": {status: "allow", want: "allow", held: true, set: func(c *cards, _ *atomic.Bool) {
			c.ps.calls = append(c.ps.calls, &permissionCall{busy: make(chan struct{}, 1), taskID: 43, cardID: 900, p: bash("r1", "id")})
		}},
		"one the agent asked another after": {status: "allow", says: lost, want: "cancelled", set: func(c *cards, _ *atomic.Bool) {
			c.msgs[42] = append(c.msgs[42], entity.Message{ID: 802, Sender: "agent", CreatedAt: time.Now().Add(time.Second),
				MetadataJSON: []byte(`{"type":"permission_request","requestId":"r2","status":"allow"}`)})
		}},
		"one the agent went on after": {status: "allow", want: "allow", set: func(c *cards, _ *atomic.Bool) {
			c.msgs[42] = append(c.msgs[42], entity.Message{ID: 802, Sender: "agent", Text: "Done.", CreatedAt: time.Now()})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := lostBench(t)
			c.msgs = leftCards(t, bash(cmp.Or(tc.id, "r1"), "ls")).msgs
			c.msgs[42][0].ID = card
			set := map[string]any{"status": tc.status, messageMetadataAnswered: time.Now()}
			if !tc.had {
				set[messageMetadataHeld] = true
			}
			if err := c.ps.updateMessageMetadata(ctx, 42, card, set); err != nil {
				t.Fatal(err)
			}
			c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
				return []entity.Task{{ID: 42}}, nil
			}
			var broken atomic.Bool
			write := c.ps.updateMessageMetadata
			c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
				if broken.Load() {
					return errors.New("database away")
				}
				return write(ctx, task, id, md)
			}
			h := listen(t, c.ps, "new")
			if len(tc.says) == 2 { // not taken at first
				h.muted.Store(true)
				c.ps.streamOpened(ctx, "new")
				h.wait(t)
				h.muted.Store(false)
			}
			if tc.set != nil {
				tc.set(c, &broken)
			}
			c.ps.streamOpened(ctx, "new")
			h.wait(t, tc.says...)
			c.ps.toldLeft.Store(false)
			c.ps.streamOpened(ctx, "new")
			h.wait(t, tc.says...) // told once
			end := func() cardMetadata { c.mu.Lock(); defer c.mu.Unlock(); return cardOf(c.msgs[42][0]) }
			for range 400 {
				if got := end(); got.Status == tc.want && got.Held == tc.held {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if got := end(); got.Status != tc.want || got.Held != tc.held || got.AskedAgain != (tc.want == "cancelled" && !tc.untold) {
				t.Errorf("the card says %+v", got)
			}
		})
	}
}

// Closed with its task before its card could be written, it says that and no
// other thing.
func TestALostAnswerClosedWithItsTaskMeanwhile(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	card := c.msgs[42][0].ID
	c.msgs[42][0].MetadataJSON = []byte(`{"type":"permission_request","requestId":"r1","status":"allow","heldForAgent":true}`)
	var tries atomic.Int32
	write := c.ps.updateMessageMetadata
	c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		if tries.Add(1) == 1 {
			_ = write(ctx, task, id, map[string]any{"status": "deny", "taskClosed": "completed"})
			return errors.New("database away")
		}
		return write(ctx, task, id, md)
	}
	h := listen(t, c.ps, "new")
	if c.ps.tellAnswerLeft(context.Background(), entity.Task{ID: 42}, card) {
		t.Error("it still waits")
	}
	h.wait(t, lostWord, "r1=deny")
	time.Sleep(100 * time.Millisecond)
	if got := c.card(t, 42); got.Status != "deny" || got.TaskClosed != "completed" || tries.Load() != 1 {
		t.Errorf("after %d writes the card says %+v", tries.Load(), got)
	}
}

// What was sent into a stream that is dead by then is said again on the next:
// the card waits until its agent has it. One that never says so is told twice.
func TestALostAnswerWaitsUntilItsAgentHasIt(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		cuts int32 // the word, the no and the ping are 3
		says []string
	}{
		"lost with its stream":                    {3, []string{lostWord, "r1=deny"}},
		"a client that never says that it has it": {1000, nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := lostBench(t)
			c.ps.routed = true
			c.ps.confirmTimeout = 300 * time.Millisecond
			c.msgs = leftCards(t, bash("r1", "ls")).msgs
			c.msgs[42][0].MetadataJSON = []byte(`{"type":"permission_request","requestId":"r1","status":"allow","heldForAgent":true}`)
			c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return []entity.Task{{ID: 42}}, nil }
			h := listen(t, c.ps, "new")
			h.cuts.Store(tc.cuts)
			c.ps.streamOpened(ctx, "new")
			c.ps.streamOpened(ctx, "new") // not said again while the first is asked about
			for deadline := time.Now().Add(5 * time.Second); c.ps.toldLeft.Load() && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
			if got := c.card(t, 42); got.Status != "allow" || !got.Held {
				t.Errorf("before its agent has it, the card says %+v", got)
			}
			h.wait(t)
			c.ps.streamOpened(ctx, "new")
			h.wait(t, tc.says...)
			c.waitStatuses(t, 42, "cancelled")
		})
	}
}

// A client may be back on a new stream before it is known that the word went
// into its old one: it is told then, as no other stream may open.
func TestALostAnswerIsSaidAgainToAClientThatIsBack(t *testing.T) {
	r := newWaitingRig(t)
	cs := newClosing(t)
	r.ps.getTask, r.ps.updateMessageMetadata, r.ps.idgen = cs.ps.getTask, cs.ps.updateMessageMetadata, cs.ps.idgen
	cs.msgs = leftCards(t, bash("r1", "ls")).msgs
	cs.msgs[42][0].MetadataJSON = []byte(`{"type":"permission_request","requestId":"r1","status":"deny","heldForAgent":true}`)
	first, drop := r.connect(t, true)
	time.Sleep(100 * time.Millisecond) // it has answered the opening ping
	first.setAnswers(false)            // dead, though the server does not know
	r.ps.confirmTimeout = 2 * time.Second
	r.ps.routed = true
	r.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return []entity.Task{{ID: 42}}, nil }
	r.ps.toldLeft.Store(false)
	r.ps.tellLeft(context.Background())
	first.wantHeard(t, "r1=deny")
	drop()
	settle()
	second, _ := r.connect(t, true)
	second.wantHeard(t, "r1=deny")
	for deadline := time.Now().Add(5 * time.Second); cs.kept(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the card still waits for its agent")
		}
	}
	second.wantHeard(t, "r1=deny")
}

// The card is read again before its agent is told, and before it is written.
func TestALostAnswerIsReadAgain(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	card := c.msgs[42][0].ID
	h := listen(t, c.ps, "new")
	var fails, reads atomic.Int32
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if reads.Add(1) == fails.Load() {
			return entity.Task{}, errors.New("database away")
		}
		return get(ctx, id)
	}
	left := func(failing int32, held string) bool {
		c.mu.Lock()
		c.msgs[42][0].MetadataJSON = []byte(`{"type":"permission_request","requestId":"r1","status":"allow"` + held + `}`)
		c.mu.Unlock()
		reads.Store(0)
		fails.Store(failing)
		return c.ps.tellAnswerLeft(context.Background(), entity.Task{ID: 42}, card)
	}
	if left(0, "") {
		t.Error("one the agent has by now still waits")
	}
	if !left(1, `,"heldForAgent":true`) {
		t.Error("one that cannot be read is passed over for good")
	}
	h.wait(t)
	if left(2, `,"heldForAgent":true`) {
		t.Error("one told of still waits")
	}
	h.wait(t, lostWord, "r1=deny")
	c.waitStatuses(t, 42, "cancelled")
}

// A task that cannot be read is passed over, and the others are still told of.
func TestTheNextServerPassesOverATaskItCannotRead(t *testing.T) {
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	get := c.ps.getTask
	c.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if id == 43 {
			return entity.Task{}, errors.New("database away")
		}
		return get(ctx, id)
	}
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 43}, {ID: 42}}, nil
	}
	h := listen(t, c.ps, "new")
	c.ps.streamOpened(context.Background(), "new")
	h.wait(t, lostWord, "r1=deny")
}

// A card its agent did not take goes on waiting, and is told of at its next
// stream.
func TestTheNextServerTriesAgainForACardNotTaken(t *testing.T) {
	c := lostBench(t)
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 42}}, nil
	}
	h := listen(t, c.ps, "new")
	h.muted.Store(true)
	c.ps.streamOpened(context.Background(), "new")
	h.wait(t)
	c.waitStatuses(t, 42, "pending")
	h.muted.Store(false)
	c.ps.streamOpened(context.Background(), "new")
	h.wait(t, lostWord, "r1=deny")
	c.waitStatuses(t, 42, "cancelled")
}

// A card that cannot be written once its agent was told is tried again.
func TestALostCardThatCannotBeWrittenIsTriedAgain(t *testing.T) {
	defer func(d time.Duration) { sayAgain = d }(sayAgain)
	sayAgain = 10 * time.Millisecond
	c := lostBench(t)
	var broken atomic.Bool
	write := c.ps.updateMessageMetadata
	c.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		if broken.Load() {
			return errors.New("database away")
		}
		return write(ctx, task, id, md)
	}
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	broken.Store(true)
	c.ps.letGo()
	wantClosed(t, c.ps)
	h.wait(t, lostWord, "r1=deny")
	broken.Store(false)
	c.waitStatuses(t, 42, "cancelled")
}

// Without cluster mode a card left by a restart is closed by its answer alone.
func TestAServerAloneLeavesTheCards(t *testing.T) {
	c := lostBench(t)
	c.ps.routed = false
	c.msgs = leftCards(t, bash("r1", "ls")).msgs
	c.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 42}}, nil
	}
	h := listen(t, c.ps, "new")
	c.ps.streamOpened(context.Background(), "new")
	h.wait(t)
	c.waitStatuses(t, 42, "pending")
}

// After a move the next server tells: the old one's word would race the proxy
// cutting its streams, so it just closes.
func TestAMovedAccountsServerJustCloses(t *testing.T) {
	c := lostBench(t)
	h := listen(t, c.ps, "one")
	c.ask("one", bash("r1", "ls"))
	(&Manager{servers: map[int64]*WorkspaceServer{100: c.ps}}).LetGoAccount("12345")
	wantClosed(t, c.ps)
	h.wait(t)
	c.waitStatuses(t, 42, "pending")
}

// A word that does not get out is followed by no no, which alone would read as
// a person's: the request and its card wait for the next server.
func TestNoNoGoesOutWithoutItsWord(t *testing.T) {
	for name, tell := range map[string]func(*cards){
		"a server let go": func(c *cards) {
			if lost := c.ps.tellLost(context.Background()); len(lost) != 0 {
				t.Errorf("%d requests were taken for told", len(lost))
			}
		},
		"a word owed": func(c *cards) {
			if c.ps.tellAgent(context.Background(), entity.Task{ID: 42}, "r1", lostWord) {
				t.Error("the agent was taken for told")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := lostBench(t)
			h := listen(t, c.ps, "one")
			c.ask("one", bash("r1", "ls"))
			h.muted.Store(true)
			tell(c)
			h.wait(t)
			c.waitStatuses(t, 42, "pending")
		})
	}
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
