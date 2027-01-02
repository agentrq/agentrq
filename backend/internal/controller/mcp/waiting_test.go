// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"sync/atomic"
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
	held     []int64
	read     []int64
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
			w.messages[i].WaitsForAgent, w.messages[i].NotDelivered = false, false
		}
	}
}

func (w *waitingRows) all(taskID int64) []entity.Message {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(w.messages), func(m entity.Message) bool { return m.TaskID != taskID })
}

func (w *waitingRows) notDelivered() (ids []int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.messages {
		if m.NotDelivered {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func (w *waitingRows) Read(_ int64, ids []int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.read = append(w.read, ids...)
}

func (w *waitingRows) Given(_ context.Context, taskID int64, ids []int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clear(func(m entity.Message) bool { return m.TaskID == taskID && slices.Contains(ids, m.ID) })
	return w.fail
}

func (w *waitingRows) Hold(_ context.Context, taskID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.held = append(w.held, taskID)
	for i, m := range w.messages {
		if m.TaskID == taskID && m.WaitsForAgent {
			w.messages[i].WaitsForAgent, w.messages[i].NotDelivered = false, true
		}
	}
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
	r.reads(func(*entity.Task) {})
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
	heard   []string // verdicts, requestID=behavior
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
				Content   string `json:"content"`
				RequestID string `json:"request_id"`
				Behavior  string `json:"behavior"`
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
		} else if m.Params.Behavior != "" {
			c.heard = append(c.heard, m.Params.RequestID+"="+m.Params.Behavior)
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
	time.Sleep(60 * time.Millisecond) // the stream's own hand-over is over
	r.rows.add(waitedTask, 1)
	r.push(1)
	r.rows.waitsFor(t)
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.quiet(t, 1)
}

// One that is still being written, however long that takes, is on its way.
func TestAMessageBeingWrittenIsNotHandedOver(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1)
	first, second := r.ps.pushes([]int64{1}), r.ps.pushes([]int64{1})
	first()
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.quiet(t, 0)
	second() // and it was not written
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.waitPushes(t, 1)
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
	start := time.Now()
	for id := int64(1); id <= n; id++ {
		r.rows.add(waitedTask, id)
		r.push(id)
	}
	// Each ping waits confirmTimeout for this client: a slow burst takes more.
	most := 2 + int(time.Since(start)/r.ps.confirmTimeout)
	r.ps.HandOver(context.Background(), r.rows.tasks) // all on their way
	r.rows.waitsFor(t)
	c.quiet(t, n)
	c.mu.Lock()
	defer c.mu.Unlock()
	if asked := c.pings - before; asked < 1 || asked > most {
		t.Fatalf("%d pings for %d messages, want at most %d", asked, n, most)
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
		"pushed on its stream":    {sess.ID(), sent{stream: stream, taskID: waitedTask, ids: []int64{1, 2}}, true},
		"another message":         {sess.ID(), sent{stream: stream, taskID: waitedTask, ids: []int64{2}}, false},
		"on the stream before":    {sess.ID(), sent{stream: stream + 1, taskID: waitedTask, ids: []int64{1}}, false},
		"by a session gone since": {"gone", sent{stream: stream, taskID: waitedTask, ids: []int64{1}}, false},
	} {
		for _, asked := range []bool{true, false} {
			held := &confirming{pending: []sent{c.sent}}
			if asked {
				held = &confirming{asked: []sent{c.sent}}
			}
			r.ps.confirmingMu.Lock()
			r.ps.confirming = map[string]*confirming{c.session: held}
			r.ps.confirmingMu.Unlock()
			if got := slices.Contains(r.ps.onTheirWay(), 1); got != c.want {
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
		r.ps.confirm(sess, sent{stream: sess.PushStream() + 1, taskID: waitedTask, ids: []int64{3}})
		r.ps.confirm(sess, sent{stream: sess.PushStream(), taskID: waitedTask, ids: []int64{4}})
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
	t.Run("a new message does not pass older ones while the cut turns cannot be read", func(t *testing.T) {
		r := newWaitingRig(t)
		l := link(t, r)
		r.ps.HandleAgentIdentity(context.Background(), l.id, agentlink.IdentityReport{Name: "claude-acp"})
		store := &fakeSessions{fail: errNoDatabase}
		r.ps.SetAgentSessions(store)
		r.rows.add(waitedTask, 1, 2)
		r.push(2)
		if len(l.tasks) != 0 {
			t.Fatalf("pushed %q ahead of message 1", l.tasks)
		}
		store.fail = nil
		hand(r)
		if len(l.tasks) != 1 || strings.Index(l.tasks[0], "text-1.") > strings.Index(l.tasks[0], "text-2.") {
			t.Fatalf("handed over %q", l.tasks)
		}
	})
	// Somebody else's close holds what waits, so what still does was written
	// before the agent closed the task without having seen it.
	t.Run("a task's its agent closed without having seen them", func(t *testing.T) {
		for _, status := range []string{"completed", "rejected"} {
			r := newWaitingRig(t)
			l := link(t, r)
			r.rows.set(func() { r.rows.tasks[0].Status = status })
			r.rows.add(waitedTask, 1)
			hand(r)
			if len(l.tasks) != 1 || !strings.Contains(l.tasks[0], "text-1.") || strings.Contains(l.tasks[0], "is ongoing") {
				t.Errorf("%s: pushed %q, want the message", status, l.tasks)
			}
		}
	})
	// v0.34's close left what waited waiting.
	t.Run("nothing of a task somebody else closed", func(t *testing.T) {
		r := newWaitingRig(t)
		l := link(t, r)
		r.rows.set(func() { r.rows.tasks[0].Status = "rejected" })
		r.rows.add(waitedTask, 1)
		fail := errors.New("down")
		r.ps.SetTaken(func(context.Context, int64) (int64, string, error) { return 7, "rejected", fail })
		if hand(r); len(l.tasks) != 0 || len(r.rows.waiting()) != 1 {
			t.Fatalf("not known who closed it: pushed %q, waiting %v", l.tasks, r.rows.waiting())
		}
		fail = nil
		r.rows.add(waitedTask, 2)
		if r.push(2); len(l.tasks) != 1 || strings.Contains(l.tasks[0], "text-1.") {
			t.Fatalf("the person's new message: pushed %q, want it alone", l.tasks)
		}
		if hand(r); len(l.tasks) != 1 || len(r.rows.waiting()) != 0 || !slices.Contains(r.rows.notDelivered(), 1) {
			t.Fatalf("pushed %q, waiting %v, not delivered %v", l.tasks, r.rows.waiting(), r.rows.notDelivered())
		}
	})
	t.Run("nothing of a task that is the person's own", func(t *testing.T) {
		for _, task := range []entity.Task{{Status: "completed", Assignee: "human"}, {Status: "ongoing", Assignee: "human"}} {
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
			"a paused task":      func(r *waitingRig, _ *fakeLink) { r.rows.set(func() { r.rows.tasks[0].Status = "paused" }) },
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
		if len(l.tasks) != 1 || len(r.rows.held) != 0 {
			t.Errorf("pushed %q, held %v", l.tasks, r.rows.held)
		}
	})
	t.Run("a link that has just come", func(t *testing.T) {
		r := newWaitingRig(t)
		r.rows.add(waitedTask, 1)
		l := link(t, r)
		for deadline := time.Now().Add(5 * time.Second); len(l.got()) != 1; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("pushed %q", l.got())
			}
		}
	})
}

// A Stop that stopped something starts nothing after it; reading the task's
// conversation is having its messages.
func TestWaitingMessagesHeldAndRead(t *testing.T) {
	ctx := context.Background()
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	r.rows.add(waitedTask, 1, 2)
	if r.ps.StopTask(ctx, waitedTask); len(r.rows.waiting()) != 2 {
		t.Fatal("a Stop with nothing to stop held what waits")
	}
	l.hasTask = map[int64]bool{waitedTask: true}
	if r.ps.StopTask(ctx, waitedTask); len(r.rows.waiting()) != 0 {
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

	// One a Stop held, read with the task, is the agent's too.
	r.rows.add(waitedTask, 9)
	r.ps.StopTask(ctx, waitedTask)
	r.ps.getTask = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{ID: waitedTask, Status: "ongoing", Assignee: "agent", Messages: r.rows.all(waitedTask)}, nil
	}
	if len(r.rows.notDelivered()) == 0 {
		t.Fatal("the Stop held nothing")
	}
	read(GetTaskParams{IncludeConversation: true})
	if held := r.rows.notDelivered(); len(held) != 0 {
		t.Fatalf("read by the agent, still not delivered: %v", held)
	}
}

// The minute check reads once for every workspace with an agent here, and
// starts no server.
func TestWaitingCheckReadsOnceForAll(t *testing.T) {
	shorter(t, &pollInterval, 10*time.Millisecond)
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	r.rows.add(waitedTask, 1)
	m := NewManager(func(int64, string) *WorkspaceServer { t.Error("started a server"); return nil })
	m.servers[1], m.servers[3], m.servers[4] = r.ps, &WorkspaceServer{}, nil
	ctx, cancel := context.WithCancel(context.Background())
	reads := make(chan struct{}, 1000)
	m.StartWaitingCheck(ctx, func(_ context.Context, workspaces []int64) ([]entity.Task, error) {
		reads <- struct{}{}
		if !slices.Equal(workspaces, []int64{1}) {
			t.Errorf("read of workspaces %v, want only the one with an agent", workspaces)
		}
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
	r.ps.HandOverSoon()
	time.Sleep(60 * time.Millisecond)
	r.ps.AgentHasMessages(context.Background(), waitedTask, []int64{1})
	r.ps.AgentReadsMessages(waitedTask, []int64{1})
	if !slices.Equal(r.rows.read, []int64{1}) {
		t.Errorf("the page was told of %v", r.rows.read)
	}
	r.ps.holdWaiting(context.Background(), waitedTask)
	// A server without the store pushes as it always did.
	bare, _, _, _ := pingTestSession(t)
	bare.HandOver(context.Background(), r.rows.tasks)
	bare.HandOverSoon()
	bare.holdWaiting(context.Background(), waitedTask)
	bare.AgentHasMessages(context.Background(), waitedTask, []int64{1})
	bare.AgentReadsMessages(waitedTask, []int64{1})
}

// reads has the server read the task as its row is now.
func (r *waitingRig) reads(change func(*entity.Task)) {
	r.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		msgs, err := r.rows.Messages(ctx, id)
		t := r.rows.tasks[0]
		t.Messages = msgs
		change(&t)
		return t, err
	}
}

func (r *waitingRig) names(sessID, agent string) {
	r.ps.agentIdentitiesMu.Lock()
	defer r.ps.agentIdentitiesMu.Unlock()
	if r.ps.agentIdentities == nil {
		r.ps.agentIdentities = map[string]agentlink.ClientInfo{}
	}
	r.ps.agentIdentities[sessID] = agentlink.ClientInfo{Name: agent}
}

func (l *fakeLink) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.tasks)
}

// After a restart another agent may be back first: a message waits for the
// agent its task names, until that one has been missing for a while.
func TestAWaitingMessageStaysItsAgents(t *testing.T) {
	for _, status := range []string{"ongoing", "completed"} {
		t.Run(status, func(t *testing.T) { waitingMessageStaysItsAgents(t, status) })
	}
}

func waitingMessageStaysItsAgents(t *testing.T, status string) {
	r := newWaitingRig(t)
	r.rows.set(func() { r.rows.tasks[0].Status = status })
	sessions := &fakeSessions{}
	r.ps.SetAgentSessions(sessions)
	r.rows.set(func() { r.rows.tasks[0].ChosenAgentID = sessions.AgentID("mine") })
	r.reads(func(t *entity.Task) {
		if name := sessions.named[waitedTask]; name != "" {
			t.ChosenAgentID = sessions.AgentID(name)
		}
	})
	r.rows.add(waitedTask, 1)
	hand := func() { r.ps.HandOver(context.Background(), r.rows.tasks) }

	r.names("acp1:other", "other")
	other := attachLink(r.ps, "acp1:other")
	time.Sleep(60 * time.Millisecond)
	hand()
	if got := other.got(); len(got) != 0 || len(sessions.named) != 0 {
		t.Fatalf("given to another agent: %q, now named %v", got, sessions.named)
	}
	r.names("acp1:mine", "mine")
	mine := &fakeLink{id: "acp1:mine", queues: true}
	r.ps.AttachAgentLink(mine)
	for deadline := time.Now().Add(5 * time.Second); len(mine.got()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if got := mine.got(); len(got) != 1 || len(other.got()) != 0 {
		t.Fatalf("its own agent got %q, the other %q", got, other.got())
	}
	if len(r.ps.away) != 0 {
		t.Errorf("still away: %v", r.ps.away)
	}

	r.ps.DetachAgentLink(context.Background(), "acp1:mine")
	if hand(); len(other.got()) != 0 {
		t.Fatal("given to another agent as soon as its own had gone")
	}
	a := r.ps.away[waitedTask]
	a.since = a.since.Add(-reconnectGrace)
	r.ps.away[waitedTask] = a
	if hand(); len(other.got()) != 1 {
		t.Fatal("it waits for ever for an agent that does not come back")
	}

	// Back with nothing waiting: the next time it is gone counts from then.
	sessions.named[waitedTask] = "mine"
	r.rows.set(func() { r.rows.messages = nil })
	r.ps.handOverMu.Lock()
	r.ps.away[waitedTask] = a
	r.ps.handOverMu.Unlock()
	attachLink(r.ps, "acp1:mine")
	time.Sleep(60 * time.Millisecond)
	r.ps.DetachAgentLink(context.Background(), "acp1:mine")
	r.rows.add(waitedTask, 2)
	if hand(); len(other.got()) != 1 {
		t.Fatal("given to another agent as its own had only just gone")
	}
}

// A task is as its row says now, not as a list read earlier did, and what was
// stored a moment ago may be what reopens it.
func TestHandOverReadsTheTaskAgain(t *testing.T) {
	for name, c := range map[string]struct {
		listed, now string
		persons     bool // the task is the person's own by now
		young       bool
		fail        error
		pushes      int
		waits       int
	}{
		"reopened since":     {listed: "completed", now: "ongoing", pushes: 1, waits: 1},
		"completed since":    {listed: "ongoing", now: "completed", pushes: 1, waits: 1},
		"a person's since":   {listed: "ongoing", now: "ongoing", persons: true},
		"about to be opened": {listed: "completed", now: "completed", young: true, waits: 1},
		"not readable":       {listed: "completed", now: "completed", fail: errors.New("down"), waits: 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			l := attachLink(r.ps, "acp1:a")
			time.Sleep(60 * time.Millisecond)
			r.rows.add(waitedTask, 1)
			if c.young {
				r.rows.set(func() { r.rows.messages[0].CreatedAt = time.Now().Add(time.Hour) })
			}
			r.ps.getTask = func(context.Context, int64) (entity.Task, error) {
				now := entity.Task{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: c.now}
				if c.persons {
					now.Assignee = "human"
				}
				return now, c.fail
			}
			r.ps.HandOver(context.Background(), []entity.Task{{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: c.listed}})
			got := l.got()
			if len(got) != c.pushes || len(r.rows.waiting()) != c.waits {
				t.Errorf("pushed %q, waiting %v", got, r.rows.waiting())
			}
			if len(got) == 1 && strings.Contains(got[0], "The task is ongoing") != (c.now == "ongoing") {
				t.Errorf("pushed %q for a task now %s", got[0], c.now)
			}
		})
	}
}

// A native agent streams for its tools too: that stream answering a ping says
// nothing of a message queued on its link.
func TestANativeAgentsToolStreamConfirmsNothing(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	time.Sleep(100 * time.Millisecond)
	l := &fakeLink{id: "acp1:a", token: "tok"}
	r.ps.AttachAgentLink(l)
	r.ps.setStreamToken(r.session, "tok")
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1)
	r.push(1)
	c.waitPushes(t, 1)
	time.Sleep(200 * time.Millisecond)
	if got := l.got(); len(got) != 1 {
		t.Fatalf("the link got %q", got)
	}
	r.rows.waitsFor(t, 1)
}

// Another agent looking at the task does not have its messages.
func TestOnlyTheTasksAgentHasWhatItReads(t *testing.T) {
	r := newWaitingRig(t)
	sessions := &fakeSessions{}
	r.ps.SetAgentSessions(sessions)
	r.rows.set(func() { r.rows.tasks[0].ChosenAgentID = sessions.AgentID("mine") })
	r.reads(func(*entity.Task) {})
	var req *mcp.CallToolRequest
	for s := range r.ps.mcpServer.Sessions() {
		req = &mcp.CallToolRequest{Session: s}
	}
	read := func() {
		if _, _, err := r.ps.handleGetTask(context.Background(), req, GetTaskParams{TaskID: monoflake.ID(waitedTask).String(), IncludeConversation: true}); err != nil {
			t.Fatal(err)
		}
	}
	r.names(r.session, "other")
	r.rows.add(waitedTask, 1)
	read()
	r.rows.waitsFor(t, 1)
	r.names(r.session, "mine")
	read()
	r.rows.waitsFor(t)
	// The session a native agent opens for its tools goes by another name.
	r.names(r.session, "its-tools")
	r.names("acp1:a", "mine")
	r.ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "tok", holds: map[int64]bool{waitedTask: true}})
	r.ps.setStreamToken(r.session, "tok")
	r.rows.add(waitedTask, 2)
	read()
	r.rows.waitsFor(t)
}

// Send now stops the running turn alone: what waits still waits.
func TestSendNowKeepsWhatWaits(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	l.hasTask = map[int64]bool{waitedTask: true}
	r.rows.add(waitedTask, 1)
	if out := r.ps.EndTurn(context.Background(), waitedTask); !out.Stopped {
		t.Fatalf("got %+v", out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.stops) != 0 || !slices.Equal(l.turnStops, []int64{waitedTask}) || len(r.rows.held) != 0 {
		t.Fatalf("stopped %v, turns %v, held %v", l.stops, l.turnStops, r.rows.held)
	}
}

// Ending a turn to hand the task to another agent keeps what waits: only the
// person's own Stop holds it.
func TestAHandOffKeepsWhatWaits(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	l.hasTask = map[int64]bool{waitedTask: true}
	r.rows.add(waitedTask, 1)
	if out := r.ps.SendCancelNotification(context.Background(), waitedTask); !out.Stopped {
		t.Fatalf("got %+v", out)
	}
	r.rows.waitsFor(t, 1)
}

// A Stop that could only refuse an approval holds what waits too: the person
// was told that it did something.
func TestAStopThatOnlyRefusesHoldsWhatWaits(t *testing.T) {
	r := newWaitingRig(t)
	r.rows.add(waitedTask, 1)
	if r.ps.StopTask(context.Background(), waitedTask); len(r.rows.held) != 0 {
		t.Fatal("held by a Stop that did nothing")
	}
	cs := newCards(t)
	cs.ps.waiting = r.rows
	attachLink(cs.ps, "one")
	r.rows.add(42, 2)
	cs.ask("one", inTask(bash("req-1", "ls"), 42))
	if out := cs.ps.StopTask(context.Background(), 42); out.Stopped || out.ApprovalsDenied != 1 {
		t.Fatalf("got %+v", out)
	}
	r.rows.waitsFor(t, 1) // another task's
}

// An approval does not wait, so it is pushed by itself, after what does.
func TestAnApprovalArrivesBehindWhatWaits(t *testing.T) {
	r := newWaitingRig(t)
	c, _ := r.connect(t, true)
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1, 2)
	r.push(3)
	got := c.waitPushes(t, 2)
	if !strings.Contains(got[0], "text-1.") || !strings.Contains(got[0], "text-2.") || got[1] != "text-3." {
		t.Fatalf("got %q", got)
	}
	c.quiet(t, 2)
}

func TestWhatMayBeACommand(t *testing.T) {
	for name, c := range map[string]struct {
		sender, metadata string
		want             string
	}{
		"typed":              {"human", "", "/compact"},
		"typed, with a mark": {"human", `{"other":1}`, "/compact"},
		"from Slack":         {"slack", "", ""},
		"a click on a card":  {"human", `{"a2uiAction":{"name":"go"}}`, ""},
		"a follow-up":        {"human", `{"followUp":true}`, ""},
	} {
		m := entity.Message{Sender: c.sender, Text: " /compact", MetadataJSON: []byte(c.metadata), CreatedAt: time.Now()}
		if got := typedCommand(m); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A slash command is one only at the start of a prompt, so it is handed over
// by itself, in its place.
func TestACommandIsHandedOverBare(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.ps.HandleAgentCommands(context.Background(), "acp1:a", agentlink.CommandsReport{Commands: []agentlink.Command{{Name: "compact"}}})
	for id := int64(1); id <= 12; id++ { // 1 and 2 are left out
		r.rows.add(waitedTask, id)
	}
	r.rows.set(func() {
		r.rows.messages[2].Text = " /compact now"
		r.rows.messages[2].Attachments = []entity.Attachment{{ID: "a", Filename: "f.txt"}}
		r.rows.messages[5].Text = "/etc/hosts is wrong"
	})
	r.ps.HandOver(context.Background(), r.rows.tasks)
	want := [][]int64{{3}, {1, 2, 4, 5}, {6}, {7, 8, 9, 10, 11, 12}}
	if len(l.tasks) != len(want) {
		t.Fatalf("%d pushes: %q", len(l.tasks), l.tasks)
	}
	for i := range want {
		if !slices.Equal(l.messages[i], want[i]) {
			t.Errorf("push %d holds %v, want %v", i, l.messages[i], want[i])
		}
	}
	if bare := fmtTask(waitedTask, "/compact now\n"+formatAttachments(r.rows.messages[2].Attachments)); l.tasks[0] != bare {
		t.Errorf("the command went as %q, want %q", l.tasks[0], bare)
	}
	if !strings.Contains(l.tasks[1], "2 older ones are left out") {
		t.Errorf("nothing says what is left out: %q", l.tasks[1])
	}
	if !strings.Contains(l.tasks[2], "[Reply to task") || l.typed[2] != "/etc/hosts is wrong" || l.typed[1] != "" {
		t.Errorf("not known as a command: %q, typed %q", l.tasks[2], l.typed)
	}
}

// The agent is told that the task is open, which a reply may have made it, and
// a card's answer is cut to what a prompt can take.
func TestWhatAHandOverSays(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1)
	r.rows.set(func() {
		r.rows.messages[0].MetadataJSON = []byte(`{"a2uiAction":{"context":"` + strings.Repeat("x", 1<<20) + `"}}`)
	})
	r.ps.HandOver(context.Background(), r.rows.tasks)
	got := l.got()
	if len(got) != 1 || !strings.Contains(got[0], "mark it completed when done") {
		t.Fatalf("got %.300q", got)
	}
	if len(got[0]) > 2*carryOnMessageRunes {
		t.Errorf("the prompt is %d bytes long", len(got[0]))
	}
	r.rows.set(func() { r.rows.tasks[0].Status = "blocked" })
	r.ps.HandOver(context.Background(), r.rows.tasks)
	if got := l.got(); len(got) != 2 || strings.Contains(got[1], "ongoing") {
		t.Errorf("a blocked task: %.300q", got)
	}
}

// One agent whose connection takes no more holds up no other workspace, and
// its own next check does not wait behind it.
func TestAStuckAgentHoldsUpNoOther(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1)
	m := NewManager(func(int64, string) *WorkspaceServer { return nil })
	m.servers[1] = r.ps
	l.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 2 {
			m.handOverWaiting(context.Background(), func(context.Context, []int64) ([]entity.Task, error) { return r.rows.tasks, nil })
			time.Sleep(50 * time.Millisecond)
		}
		r.ps.HandOver(context.Background(), r.rows.tasks)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("the check waits for a stuck agent")
	}
	l.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if got := l.got(); len(got) != 1 {
		t.Errorf("pushed %d times, want once", len(got))
	}
}

// A confirmation that ends leaves a newer one of its session be, whose message
// would otherwise be given twice.
func TestAConfirmationEndsOnlyItself(t *testing.T) {
	r := newWaitingRig(t)
	for sess := range r.ps.mcpServer.Sessions() {
		newer := &confirming{pending: []sent{{stream: sess.PushStream(), taskID: waitedTask, ids: []int64{1}}}}
		r.ps.confirming = map[string]*confirming{sess.ID(): newer}
		r.ps.confirmAll(sess, &confirming{})
		if !slices.Contains(r.ps.onTheirWay(), 1) {
			t.Error("a newer push is forgotten")
		}
	}
}

// A message sent as the agent is just back goes behind the older ones that
// still wait, in one push; with none it goes as it is.
func TestAMessageArrivesBehindTheOnesThatWait(t *testing.T) {
	now := func(r *waitingRig, id int64) {
		r.rows.set(func() {
			r.rows.messages = append(r.rows.messages, entity.Message{ID: id, TaskID: waitedTask, Sender: "human", Text: fmt.Sprintf("text-%d.", id), CreatedAt: time.Now(), WaitsForAgent: true})
		})
		r.push(id)
	}
	t.Run("behind them", func(t *testing.T) {
		r := newWaitingRig(t)
		r.ps.handOverAge = 300 * time.Millisecond
		r.rows.add(waitedTask, 1, 2)
		c, _ := r.connect(t, true)
		now(r, 3)
		got := c.waitPushes(t, 1)[0]
		if one, two, three := strings.Index(got, "text-1."), strings.Index(got, "text-2."), strings.Index(got, "text-3."); one < 0 || two < one || three < two {
			t.Fatalf("pushed %q", got)
		}
		r.rows.waitsFor(t)
		now(r, 4)
		if got := c.waitPushes(t, 2)[1]; got != "text-4." {
			t.Fatalf("with none waiting: %q", got)
		}
		time.Sleep(300 * time.Millisecond) // the hand-over of the stream's opening
		c.quiet(t, 2)
	})
	for name, set := range map[string]func(*waitingRig, *fakeLink){
		"an agent in a turn queues it": func(_ *waitingRig, l *fakeLink) { l.holds = map[int64]bool{waitedTask: true} },
		"the older are on their way": func(r *waitingRig, _ *fakeLink) {
			for sess := range r.ps.mcpServer.Sessions() {
				r.ps.confirming = map[string]*confirming{sess.ID(): {asked: []sent{{stream: sess.PushStream(), taskID: waitedTask, ids: []int64{1}}}}}
			}
		},
		"the older cannot be read": func(r *waitingRig, _ *fakeLink) { r.rows.set(func() { r.rows.fail = errors.New("down") }) },
		"another hand-over is on":  func(r *waitingRig, _ *fakeLink) { r.ps.handOverMu.Lock() },
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			l := attachLink(r.ps, "acp1:a")
			time.Sleep(60 * time.Millisecond)
			r.rows.add(waitedTask, 1)
			set(r, l)
			now(r, 2)
			if got := l.got(); len(got) != 1 || got[0] != fmtTask(waitedTask, "text-2.") {
				t.Fatalf("pushed %q, want the message alone", got)
			}
		})
	}
	t.Run("no agent", func(t *testing.T) {
		r := newWaitingRig(t)
		r.rows.add(waitedTask, 1)
		now(r, 2)
		r.rows.waitsFor(t, 1, 2)
	})
}

// confirmedAfterRead has the message confirmed right after a hand-over read it.
type confirmedAfterRead struct {
	*waitingRows
	confirmed func()
}

func (c confirmedAfterRead) Messages(ctx context.Context, taskID int64) ([]entity.Message, error) {
	messages, err := c.waitingRows.Messages(ctx, taskID)
	c.confirmed()
	return messages, err
}

func TestAMessageConfirmedMeanwhileIsNotGivenTwice(t *testing.T) {
	r := newWaitingRig(t)
	pushed := false
	r.ps.waiting = confirmedAfterRead{r.rows, func() {
		if !pushed {
			return // the push's own look for older ones
		}
		r.ps.confirmingMu.Lock()
		r.ps.confirming = nil
		r.ps.confirmingMu.Unlock()
		r.ps.given(context.Background(), waitedTask, []int64{1})
	}}
	c, _ := r.connect(t, false)
	time.Sleep(400 * time.Millisecond) // the opening ping is over
	r.rows.add(waitedTask, 1)
	r.push(1)
	pushed = true
	r.ps.HandOver(context.Background(), r.rows.tasks)
	c.waitPushes(t, 1)
	c.quiet(t, 1)
}

// A server that its account has left hands nothing over: the next one does.
func TestAClosedServerHandsNothingOver(t *testing.T) {
	r := newWaitingRig(t)
	r.ps.handOverAge = 100 * time.Millisecond
	r.rows.add(waitedTask, 1)
	c, _ := r.connect(t, true)
	r.ps.Close()
	time.Sleep(150 * time.Millisecond)
	c.quiet(t, 0)
	r.rows.waitsFor(t, 1)
}

// Nor does one that closes halfway go on with the other tasks.
func TestAServerClosedDuringAHandOverStops(t *testing.T) {
	r := newWaitingRig(t)
	attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	tasks := []entity.Task{
		{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: "ongoing"},
		{ID: waitedTask + 1, WorkspaceID: 1, Assignee: "agent", Status: "ongoing"},
	}
	r.rows.add(waitedTask, 1)
	r.rows.add(waitedTask+1, 2)
	var read []int64
	r.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		read = append(read, id)
		r.ps.Close()
		return tasks[id-waitedTask], nil
	}
	r.ps.HandOver(context.Background(), tasks)
	if !slices.Equal(read, []int64{waitedTask}) {
		t.Errorf("handed over tasks %v, want the first only", read)
	}
}

// An agent back after days is told how old a message is, and an old slash
// command does not run by itself.
func TestAnOldMessageIsNotHandedOverAsNew(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.ps.HandleAgentCommands(context.Background(), "acp1:a", agentlink.CommandsReport{Commands: []agentlink.Command{{Name: "compact"}}})
	r.rows.add(waitedTask, 1, 2)
	r.rows.set(func() {
		r.rows.messages[0].Text = "/compact"
		r.rows.messages[0].CreatedAt = time.Now().Add(-73 * time.Hour)
	})
	r.ps.HandOver(context.Background(), r.rows.tasks)
	got := l.got()
	if len(got) != 1 || !strings.Contains(got[0], "from 3 day(s) ago") || !strings.Contains(got[0], "/compact") || !strings.Contains(got[0], "text-2.") {
		t.Fatalf("pushed %q", got)
	}
}

// A message sent after a Stop goes the one way waiting ones do: behind the
// older text, a command by itself and only it run as one.
func TestAHeldCommandBehindOlderTextRunsOnce(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1, 2)
	r.rows.set(func() { r.rows.messages[1].Text = "/compact" })
	r.ps.HandOver(context.Background(), r.rows.tasks)
	if len(l.tasks) != 2 || l.typed[0] != "" || !slices.Equal(l.messages[0], []int64{1}) || !slices.Equal(l.messages[1], []int64{2}) {
		t.Fatalf("the agent was given %q, typed %q, holding %v", l.tasks, l.typed, l.messages)
	}
}

// A follow-up a Stop held is in no prompt: not a carry-on's, not an offer's.
func TestAHeldFollowUpIsInNoPrompt(t *testing.T) {
	r := newWaitingRig(t)
	held := entity.Message{ID: 1, Sender: "human", Text: "held-follow-up", MetadataJSON: []byte(`{"followUp":true}`), NotDelivered: true}
	told := held
	told.ID, told.Text, told.NotDelivered = 2, "told-follow-up", false
	task := entity.Task{ID: waitedTask, Status: "ongoing", Assignee: "agent", Messages: []entity.Message{held, told}}
	r.ps.getTask = func(context.Context, int64) (entity.Task, error) { return task, nil }
	carry, err := r.ps.CarryOnTask(context.Background(), waitedTask)
	if err != nil {
		t.Fatal(err)
	}
	offer, _ := r.ps.followUpBlock(context.Background(), task)
	for name, got := range map[string]string{"a carry-on": carry, "an offer": offer} {
		if strings.Contains(got, "held-follow-up") || !strings.Contains(got, "told-follow-up") {
			t.Errorf("%s holds:\n%s", name, got)
		}
	}
}

// A hand-over under way holds a copy it has read: a Stop holds that too.
func TestAStopHoldsWhatAHandOverHasRead(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	r.rows.add(waitedTask, 1, 2)
	r.rows.set(func() { r.rows.messages[1].Text = "/compact" })
	l.delivered = func() {
		r.rows.set(func() { r.rows.messages[1].WaitsForAgent, r.rows.messages[1].NotDelivered = false, true })
	}
	r.ps.HandOver(context.Background(), r.rows.tasks)
	if len(l.tasks) != 1 || !slices.Equal(l.messages[0], []int64{1}) {
		t.Fatalf("the agent was given %q, holding %v", l.tasks, l.messages)
	}
}

// A follow-up sent again on a task not started goes with its offer, so the
// hand-over must not give it a second time.
func TestAFollowUpOfferedWithItsTaskWaitsNoMore(t *testing.T) {
	for status, waiting := range map[string]int{"notstarted": 0, "ongoing": 1} {
		r := newWaitingRig(t)
		r.rows.add(waitedTask, 1)
		r.rows.set(func() { r.rows.messages[0].MetadataJSON = []byte(`{"followUp":true}`) })
		msgs, _ := r.rows.Messages(context.Background(), waitedTask)
		r.ps.followUpBlock(context.Background(), entity.Task{ID: waitedTask, Status: status, Assignee: "agent", Messages: msgs})
		if got, _ := r.rows.Messages(context.Background(), waitedTask); len(got) != waiting {
			t.Errorf("%s: %d wait, want %d", status, len(got), waiting)
		}
	}
}

// A carry-on's prompt holds nothing a Stop held, so nothing there sends it, and
// it keeps its mark.
func TestACarryOnLeavesOutWhatAStopHeld(t *testing.T) {
	r := newWaitingRig(t)
	r.rows.add(waitedTask, 1)
	r.rows.set(func() { r.rows.messages[0].WaitsForAgent, r.rows.messages[0].NotDelivered = false, true })
	r.rows.add(waitedTask, 2)
	r.ps.getTask = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{ID: waitedTask, Status: "ongoing", Assignee: "agent", Messages: r.rows.all(waitedTask)}, nil
	}
	got, err := r.ps.CarryOnTask(context.Background(), waitedTask)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "text-1.") || !strings.Contains(got, "text-2.") {
		t.Fatalf("the prompt:\n%s", got)
	}
	if held := r.rows.notDelivered(); !slices.Equal(held, []int64{1}) {
		t.Fatalf("still not delivered: %v", held)
	}
}

// Send now takes no turn's mark: one queued to be carried on runs, and ends
// with its footer. Stop takes it.
func TestEndTurnKeepsTheTurnsMark(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	l.hasTask = map[int64]bool{waitedTask: true}
	sessions := &fakeSessions{}
	r.ps.SetAgentSessions(sessions)
	r.ps.MarkAgentTurn(context.Background(), waitedTask, time.Now())
	sessions.turns = nil
	if out := r.ps.EndTurn(context.Background(), waitedTask); !out.Stopped || len(sessions.turns) != 0 {
		t.Fatalf("Send now: %+v, marks %q", out, sessions.turns)
	}
	if r.ps.StopTask(context.Background(), waitedTask); !slices.Contains(sessions.turns, fmt.Sprintf("%d|false", int64(waitedTask))) {
		t.Fatalf("a Stop left the mark: %q", sessions.turns)
	}
}

// A closed account's messages wait in their rows, over a restart too, and are
// handed over once it is open.
func TestAClosedAccountsMessagesWait(t *testing.T) {
	r := newWaitingRig(t)
	var shut atomic.Bool
	shut.Store(true)
	r.ps.accountClosed = shut.Load
	l := attachLink(r.ps, "acp1:a")
	r.rows.add(waitedTask, 1)
	time.Sleep(60 * time.Millisecond) // the hand-over of its arrival
	r.ps.HandOver(context.Background(), r.rows.tasks)
	if len(l.tasks) != 0 {
		t.Fatalf("a closed account's agent was handed %q", l.tasks)
	}
	shut.Store(false)
	r.ps.HandOver(context.Background(), r.rows.tasks)
	if len(l.tasks) != 1 || !strings.Contains(l.tasks[0], "text-1.") {
		t.Fatalf("once open: %q", l.tasks)
	}
}

// offersItsConversation makes the rig's task one that was done, and is to be
// started again for what a person wrote since.
func (r *waitingRig) offersItsConversation(since ...entity.Message) listTasksFunc {
	task := entity.Task{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: "notstarted", Body: "The first request."}
	r.rows.set(func() {
		r.rows.messages = append([]entity.Message{{ID: 1, TaskID: waitedTask, Sender: "human", Text: "an-old-answer"}, {ID: 2, TaskID: waitedTask, Sender: "agent", Text: "Done."}}, since...)
	})
	r.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		t := task
		t.Messages = r.rows.all(id)
		return t, nil
	}
	return pendingTaskRepo(task)
}

// The agent is told what to do now with the task, not some seconds after it:
// until then it would do the finished task again. What it was told does not
// come again once the task is ongoing, and an offer repeated still says it.
func TestTheFirstHandOverHoldsTheNewMessages(t *testing.T) {
	r := newWaitingRig(t)
	c, stop := r.connect(t, true)
	defer stop()
	tasks := r.offersItsConversation(
		entity.Message{ID: 3, TaskID: waitedTask, Sender: "human", Text: "now-this.", WaitsForAgent: true},
		entity.Message{ID: 4, TaskID: waitedTask, Sender: "human", Text: "while-queued."}) // it does not wait: the task was queued
	for n := 1; n <= 2; n++ {
		if got := r.ps.pollOnce(tasks); got != waitedTask {
			t.Fatalf("offered %d", got)
		}
		push := c.waitPushes(t, n)[n-1]
		news, context, ok := strings.Cut(push, "\nDetails: ")
		if !ok || !strings.Contains(news, fmt.Sprintf(newMessagesHeader, "")) || !strings.Contains(news, "now-this.") || !strings.Contains(news, "while-queued.") ||
			strings.Contains(push, "an-old-answer") || !strings.Contains(context, "The first request.") {
			t.Errorf("offer %d = %q", n, push)
		}
		r.rows.waitsFor(t)
	}

	ongoing := entity.Task{ID: waitedTask, WorkspaceID: 1, Assignee: "agent", Status: "ongoing"}
	r.ps.getTask = func(context.Context, int64) (entity.Task, error) { return ongoing, nil }
	r.ps.HandOver(context.Background(), []entity.Task{ongoing})
	time.Sleep(50 * time.Millisecond)
	if got := c.got(); len(got) != 2 {
		t.Errorf("handed over again: %q", got[2:])
	}
}

// A native agent is told too, with the files, and has the messages once its
// turn starts, not before.
func TestANativeOfferHoldsTheNewMessages(t *testing.T) {
	r := newWaitingRig(t)
	l := attachLink(r.ps, "acp1:a")
	time.Sleep(60 * time.Millisecond)
	tasks := r.offersItsConversation(entity.Message{ID: 3, TaskID: waitedTask, Sender: "human", Text: "now-this.", WaitsForAgent: true,
		Attachments: storedAttachments(`[{"id":"a1","filename":"trace.log","mimeType":"text/plain"}]`)})
	r.ps.pollOnce(tasks)
	if got := l.got(); len(got) != 1 || !strings.Contains(got[0], "now-this.") || !strings.Contains(got[0], "trace.log") || !slices.Equal(l.messages[0], []int64{3}) {
		t.Fatalf("offered %q holding %v", got, l.messages)
	}
	r.rows.waitsFor(t, 3)
}

// An agent that asks for its next task is told the same.
func TestTheNextTaskHoldsTheNewMessages(t *testing.T) {
	r := newWaitingRig(t)
	r.offersItsConversation(entity.Message{ID: 3, TaskID: waitedTask, Sender: "human", Text: "now-this.", WaitsForAgent: true})
	r.ps.getNextTask = func(ctx context.Context, _ []string) (entity.Task, error) {
		next, err := r.ps.getTask(ctx, waitedTask)
		next.Messages = nil
		return next, err
	}
	res, _, err := r.ps.handleGetTask(context.Background(), nil, GetTaskParams{})
	if err != nil || res.IsError {
		t.Fatalf("get: %v %+v", err, res)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "now-this.") {
		t.Errorf("the next task is %q", text)
	}
	r.rows.waitsFor(t)
}

func TestNewMessagesIn(t *testing.T) {
	human := func(id int64) entity.Message { return entity.Message{ID: id, Sender: "human"} }
	agent := func(id int64, meta string) entity.Message {
		return entity.Message{ID: id, Sender: "agent", MetadataJSON: []byte(meta)}
	}
	with := func(m entity.Message, change func(*entity.Message)) entity.Message { change(&m); return m }
	waits := func(m *entity.Message) { m.WaitsForAgent = true }
	for name, tc := range map[string]struct {
		msgs []entity.Message
		want []int64
	}{
		"no agent has worked on it":       {[]entity.Message{human(1)}, []int64{1}},
		"closed without a word":           {[]entity.Message{human(1), with(human(2), waits)}, []int64{1, 2}},
		"in any order":                    {[]entity.Message{human(4), human(3), agent(2, ""), human(1)}, []int64{3, 4}},
		"the agent's usage is no answer":  {[]entity.Message{agent(1, ""), human(2), agent(3, `{"type":"agent_usage"}`)}, []int64{2}},
		"one waits from before an answer": {[]entity.Message{with(human(1), waits), agent(2, "")}, []int64{1}},
		"answered":                        {[]entity.Message{human(1), agent(2, "")}, nil},
		"held by a Stop":                  {[]entity.Message{agent(1, ""), with(human(2), func(m *entity.Message) { m.NotDelivered = true })}, nil},
		"a hand-off's divider":            {[]entity.Message{agent(1, ""), with(human(2), func(m *entity.Message) { m.MetadataJSON = []byte(`{"type":"agent_handoff"}`) })}, nil},
		"a follow-up, told by itself":     {[]entity.Message{agent(1, ""), human(2), with(human(3), func(m *entity.Message) { m.MetadataJSON = []byte(`{"followUp":true}`) })}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var got []int64
			news, worked := newMessagesIn(tc.msgs)
			for _, m := range news {
				got = append(got, m.ID)
			}
			if worked == (name == "no agent has worked on it") {
				t.Errorf("worked = %v", worked)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Only the newest are told, and that there are more.
func TestNewMessagesTextLeavesTheOldestOut(t *testing.T) {
	var news []entity.Message
	for id := range int64(carryOnMessages + 2) {
		news = append(news, entity.Message{ID: id + 1, Sender: "human", Text: fmt.Sprintf("text-%d.", id+1)})
	}
	got := newMessagesText(news, true)
	if !strings.Contains(got, "2 older ones are left out") || strings.Contains(got, "text-2.") || !strings.Contains(got, "text-3.") || !strings.Contains(got, "text-12.") {
		t.Errorf("text = %q", got)
	}
}
