// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// waitingRows keeps waiting messages as the database does.
type waitingRows struct {
	mu       sync.Mutex
	tasks    []entity.Task
	messages []entity.Message
	fail     error
	dropped  []int64
	reads    int // of a task's messages
}

func (w *waitingRows) Tasks(context.Context) ([]entity.Task, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(w.tasks), func(t entity.Task) bool {
		return !slices.ContainsFunc(w.messages, func(m entity.Message) bool { return m.TaskID == t.ID && m.WaitsForAgent })
	}), w.fail
}

func (w *waitingRows) Messages(_ context.Context, taskID int64) ([]entity.Message, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads++
	return slices.DeleteFunc(slices.Clone(w.messages), func(m entity.Message) bool { return m.TaskID != taskID || !m.WaitsForAgent }), w.fail
}

func (w *waitingRows) clear(of func(entity.Message) bool) {
	for i := range w.messages {
		if of(w.messages[i]) {
			w.messages[i].WaitsForAgent = false
		}
	}
}

func (w *waitingRows) Given(_ context.Context, taskID int64, ids []int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clear(func(m entity.Message) bool { return m.TaskID == taskID && slices.Contains(ids, m.ID) })
	return w.fail
}

func (w *waitingRows) Drop(_ context.Context, taskID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dropped = append(w.dropped, taskID)
	w.clear(func(m entity.Message) bool { return m.TaskID == taskID })
	return w.fail
}

func (w *waitingRows) waiting() []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return waitingIn(w.messages)
}

// waitsFor waits until exactly these messages wait.
func (w *waitingRows) waitsFor(t *testing.T, ids ...int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Equal(w.waiting(), ids) {
		if time.Now().After(deadline) {
			t.Fatalf("waiting: %v, want %v", w.waiting(), ids)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *waitingRows) add(taskID int64, ids ...int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range ids {
		w.messages = append(w.messages, entity.Message{ID: id, TaskID: taskID, Sender: "human", Text: fmt.Sprintf("text-%d.", id), CreatedAt: time.Now().Add(-time.Minute), WaitsForAgent: true})
	}
}

// set changes the rows as another request would.
func (w *waitingRows) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func shorter(t *testing.T, d *time.Duration, to time.Duration) {
	old := *d
	*d = to
	t.Cleanup(func() { *d = old })
}

type waitingRig struct {
	ps           *WorkspaceServer
	rows         *waitingRows
	url, session string
}

const waitedTask = int64(41)

func newWaitingRig(t *testing.T) *waitingRig {
	t.Helper()
	ps, url, session, _ := pingTestSession(t)
	ps.tokenSvc = auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
	r := &waitingRig{ps: ps, url: url, session: session, rows: &waitingRows{tasks: []entity.Task{{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: "ongoing"}}}}
	ps.SetWaitingMessages(r.rows)
	ps.handOverAge, ps.confirmTimeout = 20*time.Millisecond, 300*time.Millisecond
	return r
}

// push is a person's message on its way, as the handler sends it.
func (r *waitingRig) push(id int64) {
	r.ps.SendChannelNotification(agentlink.WithMessages(context.Background(), id), waitedTask, fmt.Sprintf("text-%d.", id))
}

// client reads a push stream, answering the pings while answers is true.
type client struct {
	mu      sync.Mutex
	answers bool
	pushes  []string
	pings   int
	unasked []json.RawMessage
}

func (r *waitingRig) connect(t *testing.T, answers bool) (*client, func()) {
	t.Helper()
	stream, stop := openPushStream(t, r.url, r.session)
	c := &client{answers: answers}
	go c.read(r, stream)
	return c, stop
}

func (c *client) read(r *waitingRig, stream *bufio.Reader) {
	for {
		line, err := stream.ReadString('\n')
		if err != nil {
			return
		}
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok {
			continue
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Content string `json:"content"`
			} `json:"params"`
		}
		_ = json.Unmarshal([]byte(data), &m)
		c.mu.Lock()
		answer := false
		if m.Method == "ping" {
			c.pings++
			answer = c.answers
			if !answer {
				c.unasked = append(c.unasked, m.ID)
			}
		} else {
			c.pushes = append(c.pushes, m.Params.Content)
		}
		c.mu.Unlock()
		if answer {
			// Not mcpPost: the test may have ended, and its server with it.
			req, _ := http.NewRequest(http.MethodPost, r.url, strings.NewReader(`{"jsonrpc":"2.0","id":`+string(m.ID)+`,"result":{}}`))
			for k, v := range map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-11-25", "Mcp-Session-Id": r.session} {
				req.Header.Set(k, v)
			}
			if rs, err := http.DefaultClient.Do(req); err == nil {
				rs.Body.Close()
			}
		}
	}
}

func (c *client) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.pushes)
}

func (c *client) waitPushes(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(c.got()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("got %d pushes, want %d: %q", len(c.got()), n, c.got())
		}
		time.Sleep(5 * time.Millisecond)
	}
	return c.got()
}

// quiet requires that nothing more is pushed.
func (c *client) quiet(t *testing.T, n int) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	if got := c.got(); len(got) != n {
		t.Fatalf("%d pushes, want %d: %q", len(got), n, got)
	}
}

// A message waits until the client answers the ping sent after it, and is not
// given a second time.
func TestAMessageWaitsUntilThePingAfterItIsAnswered(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	r.rows.add(waitedTask, 1)
	r.push(1)
	r.rows.waitsFor(t)
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.quiet(t, 1)
}

// What was sent while no stream was open is given as one is, once, in order.
func TestMissedMessagesAreHandedOverAsTheStreamOpens(t *testing.T) {
	r := newWaitingRig(t)
	first, drop := r.connect(t, true)
	r.rows.add(waitedTask, 1)
	r.push(1)
	r.rows.waitsFor(t)
	drop()
	settle()
	for id := int64(2); id <= 3; id++ {
		r.rows.add(waitedTask, id)
		r.push(id)
	}
	r.rows.waitsFor(t, 2, 3)

	back, _ := r.connect(t, true)
	got := back.waitPushes(t, 1)[0]
	if a, b := strings.Index(got, "text-2."), strings.Index(got, "text-3."); a < 0 || b < a || strings.Contains(got, "text-1.") {
		t.Fatalf("handed over %q", got)
	}
	if !strings.HasPrefix(got, "[Reply to task "+monoflake.ID(waitedTask).String()+"]") {
		t.Fatalf("it does not name its task: %q", got)
	}
	r.rows.waitsFor(t)
	r.ps.HandOver(context.Background(), r.rows.tasks)
	back.quiet(t, 1)
	first.quiet(t, 1)
}

// A client that answered before and now does not is gone: its message waits
// for the next stream. One that never answers has what was written to it.
func TestAnUnansweredPing(t *testing.T) {
	t.Run("from a client that answered before", func(t *testing.T) {
		r := newWaitingRig(t)
		c, _ := r.connect(t, true)
		r.rows.add(waitedTask, 1)
		r.push(1)
		r.rows.waitsFor(t)
		c.mu.Lock()
		c.answers = false
		c.mu.Unlock()
		r.rows.add(waitedTask, 2)
		r.push(2)
		time.Sleep(500 * time.Millisecond)
		r.rows.waitsFor(t, 2)

		back, _ := r.connect(t, true)
		if got := back.waitPushes(t, 1); !strings.Contains(got[0], "text-2.") {
			t.Fatalf("handed over %q", got)
		}
		r.rows.waitsFor(t)
	})
	t.Run("from a client that never does", func(t *testing.T) {
		r := newWaitingRig(t)
		c, _ := r.connect(t, false)
		r.rows.add(waitedTask, 1)
		r.push(1)
		r.rows.waitsFor(t)
		r.ps.HandOver(context.Background(), r.rows.tasks)
		c.quiet(t, 1)
	})
}

// A burst is covered by few pings, one on its way at a time.
func TestABurstIsCoveredByOnePing(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, false)
	time.Sleep(400 * time.Millisecond) // the ping of the stream's opening
	c.mu.Lock()
	before := c.pings
	c.mu.Unlock()
	const n = 30
	for id := int64(1); id <= n; id++ {
		r.rows.add(waitedTask, id)
		r.push(id)
	}
	r.ps.HandOver(context.Background(), r.rows.tasks) // all on their way
	r.rows.waitsFor(t)
	c.quiet(t, n)
	c.mu.Lock()
	defer c.mu.Unlock()
	if asked := c.pings - before; asked < 1 || asked > 2 {
		t.Fatalf("%d pings for %d messages, want one, or two", asked, n)
	}
}

// Only a push whose ping is still out, on its session's own stream, is on its
// way.
func TestOnItsWay(t *testing.T) {
	r := newWaitingRig(t)
	r.connect(t, true)
	var sess *mcp.ServerSession
	for s := range r.ps.mcpServer.Sessions() {
		sess = s
	}
	stream := sess.PushStream()
	for name, c := range map[string]struct {
		session string
		sent    sent
		want    bool
	}{
		"pushed on its stream":    {sess.ID(), sent{stream, waitedTask, []int64{1, 2}}, true},
		"another message":         {sess.ID(), sent{stream, waitedTask, []int64{2}}, false},
		"on the stream before":    {sess.ID(), sent{stream + 1, waitedTask, []int64{1}}, false},
		"by a session gone since": {"gone", sent{stream, waitedTask, []int64{1}}, false},
	} {
		for _, asked := range []bool{true, false} {
			held := &confirming{pending: []sent{c.sent}}
			if asked {
				held = &confirming{asked: []sent{c.sent}}
			}
			r.ps.confirmingMu.Lock()
			r.ps.confirming = map[string]*confirming{c.session: held}
			r.ps.confirmingMu.Unlock()
			if got := r.ps.onItsWay(1); got != c.want {
				t.Errorf("%s, its ping sent %v: %v, want %v", name, asked, got, c.want)
			}
		}
	}
}

// A ping answered on another stream than the one a push went out on says
// nothing of the push.
func TestAPingOnAnotherStreamConfirmsNothing(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	r.rows.add(waitedTask, 1, 2)
	c.waitPushes(t, 1) // what waits as the stream opens
	r.rows.waitsFor(t)
	r.rows.add(waitedTask, 3, 4)
	for sess := range r.ps.mcpServer.Sessions() {
		r.ps.confirm(sess, sess.PushStream()+1, waitedTask, []int64{3})
		r.ps.confirm(sess, sess.PushStream(), waitedTask, []int64{4})
	}
	r.rows.waitsFor(t, 3)
}

// Who is given what waits, and who is not.
func TestHandOver(t *testing.T) {
	hand := func(r *waitingRig) { r.ps.HandOver(context.Background(), r.rows.tasks) }
	link := func(t *testing.T, r *waitingRig) *fakeLink {
		l := attachLink(r.ps, "acp1:a")
		time.Sleep(60 * time.Millisecond) // the hand-over of its arrival
		return l
	}
	t.Run("the newest ten of a flood, oldest first, and how many are left out", func(t *testing.T) {
		r := newWaitingRig(t)
		l := link(t, r)
		for id := int64(1); id <= 25; id++ {
			r.rows.add(waitedTask, id)
		}
		r.rows.set(func() {
			r.rows.messages[24].Text = strings.Repeat("x", carryOnMessageRunes+7)
			r.rows.messages[23].Attachments = []entity.Attachment{{ID: "a", Filename: "f.txt", URL: "https://files.example/a"}}
		})
		hand(r)
		if len(l.tasks) != 1 {
			t.Fatalf("%d pushes", len(l.tasks))
		}
		got := l.tasks[0]
		if strings.Contains(got, "text-15.") || !strings.Contains(got, "text-16.") || !strings.Contains(got, "15 older ones are left out") || !strings.Contains(got, "7 more characters left out") {
			t.Fatalf("handed over %.600q", got)
		}
		if len(l.attachments) != 1 {
			t.Fatalf("attachments %v", l.attachments)
		}
	})
	t.Run("nothing of a task that is over or the person's own", func(t *testing.T) {
		for _, task := range []entity.Task{{Status: "completed", Assignee: "agent"}, {Status: "rejected", Assignee: "agent"}, {Status: "ongoing", Assignee: "human"}} {
			r := newWaitingRig(t)
			l := link(t, r)
			task.ID = waitedTask
			r.rows.set(func() { r.rows.tasks = []entity.Task{task} })
			r.rows.add(waitedTask, 1)
			hand(r)
			if len(l.tasks) != 0 || len(r.rows.waiting()) != 0 {
				t.Errorf("%+v: pushed %q, waiting %v", task, l.tasks, r.rows.waiting())
			}
		}
	})
	t.Run("not yet", func(t *testing.T) {
		for name, set := range map[string]func(*waitingRig, *fakeLink){
			"a task not started": func(r *waitingRig, _ *fakeLink) { r.rows.set(func() { r.rows.tasks[0].Status = "notstarted" }) },
			"a cut turn is to be carried on": func(r *waitingRig, _ *fakeLink) {
				r.ps.SetAgentSessions(&fakeSessions{cut: cutTasks(waitedTask)})
				r.ps.agentIdentitiesMu.Lock()
				r.ps.agentIdentities = map[string]agentlink.ClientInfo{"acp1:a": {Name: "claude-acp"}}
				r.ps.agentIdentitiesMu.Unlock()
			},
			"behind a turn": func(_ *waitingRig, l *fakeLink) { l.holds = map[int64]bool{waitedTask: true} },
			"just stored": func(r *waitingRig, _ *fakeLink) {
				r.rows.set(func() { r.rows.messages[0].CreatedAt = time.Now().Add(time.Hour) })
			},
			"an archived workspace":   func(r *waitingRig, _ *fakeLink) { now := time.Now(); r.ps.archivedAt = &now },
			"no agent":                func(r *waitingRig, _ *fakeLink) { r.ps.DetachAgentLink(context.Background(), "acp1:a") },
			"messages cannot be read": func(r *waitingRig, _ *fakeLink) { r.rows.set(func() { r.rows.fail = errors.New("down") }) },
		} {
			r := newWaitingRig(t)
			l := link(t, r)
			r.rows.add(waitedTask, 1)
			set(r, l)
			r.rows.set(func() { r.rows.reads = 0 })
			hand(r)
			if name == "no agent" && r.rows.reads != 0 {
				t.Error("read the messages though no agent is there to take them")
			}
			if len(l.tasks) != 0 || len(r.rows.waiting()) != 1 {
				t.Errorf("%s: pushed %q, waiting %v", name, l.tasks, r.rows.waiting())
			}
		}
	})
	t.Run("a blocked task's", func(t *testing.T) {
		r := newWaitingRig(t)
		l := link(t, r)
		r.rows.set(func() { r.rows.tasks[0].Status = "blocked" })
		r.rows.add(waitedTask, 1)
		hand(r)
		if len(l.tasks) != 1 || len(r.rows.dropped) != 0 {
			t.Errorf("pushed %q, dropped %v", l.tasks, r.rows.dropped)
		}
	})
	t.Run("a link that has just come", func(t *testing.T) {
		r := newWaitingRig(t)
		r.rows.add(waitedTask, 1)
		l := link(t, r)
		if l.mu.Lock(); len(l.tasks) != 1 {
			t.Errorf("pushed %q", l.tasks)
		}
		l.mu.Unlock()
	})
}

// A Stop that stopped something starts nothing after it; reading the task's
// conversation is having its messages.
func TestWaitingMessagesDroppedAndRead(t *testing.T) {
	ctx := context.Background()
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	r.rows.add(waitedTask, 1, 2)
	if r.ps.SendCancelNotification(ctx, waitedTask); len(r.rows.waiting()) != 2 {
		t.Fatal("a Stop with nothing to stop dropped what waits")
	}
	l.hasTask = map[int64]bool{waitedTask: true}
	if r.ps.SendCancelNotification(ctx, waitedTask); len(r.rows.waiting()) != 0 {
		t.Fatalf("still waiting after a Stop: %v", r.rows.waiting())
	}

	r.rows.add(waitedTask, 3, 4)
	r.ps.getTask = func(context.Context, int64) (entity.Task, error) {
		msgs, _ := r.rows.Messages(ctx, waitedTask)
		return entity.Task{ID: waitedTask, Status: "ongoing", Assignee: "agent", Messages: msgs}, nil
	}
	read := func(p GetTaskParams) {
		p.TaskID = monoflake.ID(waitedTask).String()
		if _, _, err := r.ps.handleGetTask(ctx, nil, p); err != nil {
			t.Fatal(err)
		}
	}
	if read(GetTaskParams{}); len(r.rows.waiting()) != 2 {
		t.Fatal("reading the task without its conversation counted as having its messages")
	}
	read(GetTaskParams{IncludeConversation: true, Limit: 1})
	r.rows.waitsFor(t, 4)
	if _, err := r.ps.CarryOnTask(ctx, waitedTask); err != nil {
		t.Fatal(err)
	}
	r.rows.waitsFor(t)
}

// The minute check reads once for every workspace, and starts no server.
func TestWaitingCheckReadsOnceForAll(t *testing.T) {
	shorter(t, &pollInterval, 10*time.Millisecond)
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	r.rows.add(waitedTask, 1)
	m := NewManager(func(int64, string) *WorkspaceServer { t.Error("started a server"); return nil })
	m.servers[1] = r.ps
	ctx, cancel := context.WithCancel(context.Background())
	reads := make(chan struct{}, 1000)
	m.StartWaitingCheck(ctx, func(context.Context) ([]entity.Task, error) {
		reads <- struct{}{}
		if len(reads) == 1 {
			return nil, errors.New("down")
		}
		return []entity.Task{{ID: 9, WorkspaceID: 2, Assignee: "agent", Status: "ongoing"}, r.rows.tasks[0]}, nil
	})
	deadline := time.Now().Add(5 * time.Second)
	for given := 0; given == 0; {
		l.mu.Lock()
		given = len(l.tasks)
		l.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the check handed nothing over")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	time.Sleep(50 * time.Millisecond)
	n := len(reads)
	time.Sleep(50 * time.Millisecond)
	if len(reads) != n {
		t.Fatal("the check goes on after the server stopped")
	}
}

// A database that cannot be reached loses nothing: the messages still wait.
func TestWaitingMessagesOutlastAFailingDatabase(t *testing.T) {
	r := newWaitingRig(t)
	attachLink(r.ps, "acp1:a")
	r.rows.set(func() { r.rows.fail = errors.New("down") })
	r.rows.add(waitedTask, 1)
	r.ps.handOverSoon()
	time.Sleep(60 * time.Millisecond)
	r.ps.AgentHasMessages(context.Background(), waitedTask, []int64{1})
	r.ps.dropWaiting(context.Background(), waitedTask)
	// A server without the store pushes as it always did.
	bare, _, _, _ := pingTestSession(t)
	bare.HandOver(context.Background(), r.rows.tasks)
	bare.handOverSoon()
	bare.dropWaiting(context.Background(), waitedTask)
	bare.AgentHasMessages(context.Background(), waitedTask, []int64{1})
}
