// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// replayingLink holds task 42, whose turn it is still being told.
type replayingLink struct {
	*fakeLink
	waits atomic.Bool // the request is waited on by now
	asked func()      // called as an answer looks whether the turn is being replayed
}

func (l *replayingLink) Holds(int64) bool { return true }
func (l *replayingLink) Replays(int64) bool {
	if l.asked != nil {
		l.asked()
	}
	return true
}
func (l *replayingLink) DeliverVerdict(ctx context.Context, p agentlink.PermissionRequest, behavior string) bool {
	return l.waits.Load() && l.fakeLink.DeliverVerdict(ctx, p, behavior)
}

func noWait(string) {}

// An answer the agent was sent and did not act on is given again; one it acted
// on, or a card closed without one, is not.
func TestAnswerLostWithTheConnection(t *testing.T) {
	ctx := context.Background()
	for status, want := range map[string]string{"allow": "allow", "allow_always": "allow", "deny": "deny", "reject": "deny", "cancelled": ""} {
		m := newMoving(t)
		m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"`+status+`"}`)
		if _, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, noWait); got != "" {
			t.Errorf("%s: handed over %q to a call that acted on it", status, got)
		}
		p := lsCall
		p.Answered = true
		if _, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, noWait); got != want {
			t.Errorf("%s: handed over %q, want %q", status, got, want)
		}
	}
}

// A question answered while no socket carries the answer keeps it on its card.
func TestQuestionAnsweredWithNoSocket(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(6, 1, "agent", whichOne)
	q := agentlink.Question{Mode: "form", Message: "Which?", RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}}
	asked := q
	asked.Card = m.ps.TakenQuestion(ctx, m.turn, q)
	asked.Reaches = func() bool { return false }
	if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", map[string]any{"a": "b"}); err != nil {
		t.Fatalf("an answer given before AskHuman waits is lost: %v", err)
	}
	if a, err := m.ps.AskHuman(ctx, 42, asked); err != nil || a.Action != "accept" {
		t.Fatalf("AskHuman = %+v, %v", a, err)
	}
	if c := m.ps.TakenQuestion(ctx, m.turn, q); c == nil || c.Answer == nil || c.Answer.Content["a"] != "b" {
		t.Fatalf("card = %+v, want the answer the agent never got", c)
	}
}

// Two questions asking the same never share a card, nor do two whose forms
// differ.
func TestOneCardForOneQuestion(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(6, 1, "agent", whichOne)
	q := agentlink.Question{Mode: "form", Message: "Which?", RequestedSchema: map[string]any{"type": "object"}}
	if c := m.ps.TakenQuestion(ctx, m.turn, q); c != nil {
		t.Fatalf("another form was given the card: %+v", c)
	}
	q.RequestedSchema["properties"] = map[string]any{"a": map[string]any{"type": "string"}}
	if m.ps.TakenQuestion(ctx, m.turn, q) == nil || m.ps.TakenQuestion(ctx, m.turn, q) != nil {
		t.Fatal("want the card for the first question, and none for the second")
	}
}

// An answer given while the turn is being replayed is kept for the request
// still to come, or reaches the one that just came.
func TestAnswerDuringTheReplay(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:old:s1:c1"
	server := func(t *testing.T) (*moving, *replayingLink) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		m.says(6, 1, "agent", whichOne)
		l := &replayingLink{fakeLink: &fakeLink{id: "acp1:new"}}
		m.ps.AttachAgentLink(l)
		return m, l
	}

	t.Run("before the request", func(t *testing.T) {
		m, _ := server(t)
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); err != nil {
			t.Fatal(err)
		}
		if _, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, noWait); got != "allow" {
			t.Fatalf("handed over %q, want the answer", got)
		}
	})

	// Whichever comes first, the agent has the answer once: from the link, or
	// off the card.
	for name, look := range map[string]int{"just after the request arrives": 1, "just before the request arrives": 2} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, l := server(t)
				taken := make(chan string, 1)
				l.asked = func() {
					if look--; look != 0 {
						return
					}
					go func() {
						_, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) { l.waits.Store(true) })
						taken <- got
					}()
					synctest.Wait()
				}
				if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				_, _, sent := l.recorded()
				if got := <-taken; len(sent) == 1 == (got == "allow") {
					t.Errorf("the link was sent %q and the request answered %q; want one of them", sent, got)
				}
				if c := m.card(t, 5); c["status"] != "allow" || c["heldForAgent"] != nil {
					t.Errorf("card %v; want it allowed, not held", c)
				}
			})
		})
	}

	t.Run("to a question just waited on again", func(t *testing.T) {
		m, _ := server(t)
		ch := m.ps.awaitAnswer("q1")
		if held, _ := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "decline", nil); !held || (<-ch).Action != "decline" || m.card(t, 6)["status"] != "pending" {
			t.Fatalf("card %v; want the answer handed to who waits", m.card(t, 6))
		}
	})
}

// A mark a native agent left does not make an MCP agent's requests wait for a
// take-over that is not coming.
func TestMarkLeftBehindAnMCPAgent(t *testing.T) {
	ctx := context.Background()

	t.Run("its approvals are refused by a Stop", func(t *testing.T) {
		m := newMoving(t)
		l := attachLink(m.ps, "sess-1")
		fileID(m.ps, "sess-1", 42, 700, "req-7")
		fileID(m.ps, "", 42, 700, "acp1:old:s1:c1")
		o := m.ps.SendCancelNotification(ctx, 42)
		if _, _, got := l.recorded(); o.Stopped || o.ApprovalsDenied != 1 || !slices.Equal(got, []string{"req-7=deny"}) {
			t.Fatalf("outcome %+v, verdicts %q; want its one request refused", o, got)
		}
	})

	t.Run("nor is it said to have stopped", func(t *testing.T) {
		m := newMoving(t)
		m.ps.sessionTasks["sess-1"], m.ps.sessionTasks["sess-2"] = 42, 43
		m.ps.streaming = map[string]int{"sess-1": 1}
		if o := m.ps.SendCancelNotification(ctx, 42); o.Acted() || m.store.running != nil {
			t.Fatalf("outcome %+v, mark %v; want the mark gone and nothing claimed", o, m.store.running)
		}
	})

	t.Run("a verdict it missed is kept for it, not on the card", func(t *testing.T) {
		m := newMoving(t)
		fileID(m.ps, "gone", 42, 700, "req-7")
		if m.ps.SendPermissionVerdict(ctx, byID(42, "req-7", "allow")) == nil || keptAnswer(m.ps, "req-7") != "allow" {
			t.Fatal("the verdict was not remembered for the session to come back")
		}
	})

	t.Run("nor is the answer to its question held", func(t *testing.T) {
		m := newMoving(t)
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
		if held, _ := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil); held {
			t.Fatal("held for an agent that will not come back for it")
		}
	})
}

// An answer to a question whose server has ended closes it: nobody waits on it
// in the whole cluster. Not one that is waited on here, nor a native agent's.
func TestAnAnswerClosesAQuestionNobodyWaitsOn(t *testing.T) {
	ctx := context.Background()
	const left = `{"type":"elicitation_request","requestId":"q1","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`
	for name, tc := range map[string]struct {
		card, want string
		set        func(*moving)
		err        error
	}{
		"left":         {card: left, want: "cancel", err: ErrQuestionLeft},
		"gone":         {card: left, want: "pending", set: func(m *moving) { m.writeErr = entity.ErrNotFound }},
		"native":       {card: whichOne, want: "pending"},
		"waited on":    {card: left, want: "pending", set: func(m *moving) { m.ps.awaitAnswer("q1") }},
		"not written":  {card: left, want: "pending", set: func(m *moving) { m.writeErr = errNoDatabase }, err: errNoDatabase},
		"not readable": {card: left, want: "pending", set: func(m *moving) { m.readErr = errNoDatabase }, err: errNoDatabase},
	} {
		m := newMoving(t)
		m.store.running = nil
		m.says(6, 1, "agent", tc.card)
		if tc.set != nil {
			tc.set(m)
		}
		held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil)
		if held || !errors.Is(err, tc.err) || m.card(t, 6)["status"] != tc.want {
			t.Errorf("%s: held %v, %v, the card %v; want it %s", name, held, err, m.card(t, 6)["status"], tc.want)
		}
	}
}

// Of two answers one is used, and the other is told so though the question
// ended between its two looks at it.
func TestAnAnswerToAQuestionThatJustEnded(t *testing.T) {
	m := newMoving(t)
	ch := m.ps.awaitAnswer("q1")
	delete(m.ps.elicitations, "q1")
	if m.ps.deliverAnswer("q1", ch, elicitationResponse{Action: "decline"}) {
		t.Error("an answer nobody reads was taken")
	}
}

// A turn replaced by a later one is over, its end still its runner's to post,
// and leaving it does not take the later one's footer.
func TestTurnReplacedByAnother(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	mine := m.turn
	later := m.turn
	later.StartedAt = later.StartedAt.Add(time.Second)
	m.store.running = &later
	h := m.ps.HolderOfTurn(ctx, mine)
	if ours, marked := m.ps.EndAgentTurn(ctx, mine); h != agentlink.TurnOver || !ours || marked || m.store.running == nil {
		t.Fatalf("holder %v; want the turn over, its end to post, and the later one marked", h)
	}
	key := agentTelemetryMessageKey(42, agentTelemetryKindUsage)
	m.ps.agentTelemetryMessages[key] = 9
	m.ps.rememberUsageMessage("acp1:old", 42, 9)
	m.ps.rememberUsageMessage("acp1:new", 42, 9)
	m.ps.LeaveTurn("acp1:old", 42)
	if m.ps.agentTelemetryMessages[key] != 9 {
		t.Fatal("the later turn lost its footer")
	}
	m.ps.LeaveTurn("acp1:new", 42)
	if _, kept := m.ps.agentTelemetryMessages[key]; kept {
		t.Fatal("a footer nobody revises is still the task's")
	}
}

// What a queued turn is shown to have done starts at its own prompt.
func TestTakenTurnStartsAtItsPrompt(t *testing.T) {
	m := newMoving(t)
	m.turn.PromptedAt = m.turn.StartedAt.Add(10 * time.Second)
	m.says(2, 5, "agent", `{"type":"agent_thought","text":"the turn before"}`)
	m.says(3, 15, "agent", `{"type":"agent_thought","text":"this turn"}`)
	got, ok, _ := m.ps.TakeOverTurn(context.Background(), "acp1:new", m.turn)
	if !ok || len(got.Said) != 1 || got.Said[0].Text != "this turn" {
		t.Fatalf("took %+v, %v; want this turn's reasoning alone", got.Said, ok)
	}
}

func TestCloseLeftTurns(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		agent, status string
		holds         bool
		closed        bool // its card and footer are closed
		marked        bool // it is still there for its agent to carry on
	}{
		"its agent never came back":         {"other", "ongoing", false, true, true},
		"its agent is here, to carry it on": {"claude-acp", "ongoing", false, false, true},
		"its task is done":                  {"claude-acp", "completed", false, true, false},
		"a link here runs it":               {"other", "ongoing", true, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMoving(t)
			m.says(2, -8, "agent", footer)
			m.says(5, 1, "agent", lsCard)
			m.store.marked = []agentlink.MarkedTurn{{Turn: m.turn, AgentID: m.store.AgentID(c.agent)}}
			read := m.ps.getTask
			m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := read(ctx, id)
				task.Status, task.Assignee = c.status, "agent"
				return task, err
			}
			l := attachLink(m.ps, "acp1:here")
			l.holds = map[int64]bool{42: c.holds}
			attachLink(m.ps, "acp1:unnamed")
			m.ps.HandleAgentIdentity(ctx, "acp1:here", agentlink.IdentityReport{Name: "claude-acp"})
			m.ps.CloseLeftTurns(ctx)
			if closed := m.card(t, 5)["status"] == "cancelled" && m.card(t, 2)["turnStartedAt"] == nil; closed != c.closed || (m.store.running != nil) != c.marked {
				t.Fatalf("closed %v, marked %v; want %v, %v", closed, m.store.running != nil, c.closed, c.marked)
			}
		})
	}

	// Nothing carries on a turn of a task that is not ongoing: the task says so.
	for name, c := range map[string]struct {
		status, assignee string
		taken            int64
		ended            bool // by another server, first
		failed           bool // the note
		tells            bool
	}{
		"completed by its agent":  {status: "completed", assignee: "agent", tells: true},
		"blocked":                 {status: "blocked", assignee: "agent", tells: true},
		"the note cannot be put":  {status: "blocked", assignee: "agent", failed: true},
		"rejected by the person":  {status: "rejected", assignee: "agent", taken: 7},
		"nobody knows who did":    {status: "completed", assignee: "agent", taken: -1},
		"the person's own by now": {status: "blocked", assignee: "human"},
		"to be offered whole":     {status: "notstarted", assignee: "agent"},
		"still to be carried on":  {status: "ongoing", assignee: "agent"},
		"told by another server":  {status: "completed", assignee: "agent", ended: true},
	} {
		t.Run("a turn lost in a task "+name, func(t *testing.T) {
			m := newMoving(t)
			m.store.marked = []agentlink.MarkedTurn{{Turn: m.turn, AgentID: 11}}
			m.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
				return entity.Task{ID: id, Status: c.status, Assignee: c.assignee}, nil
			}
			m.ps.SetTaken(func(context.Context, int64) (int64, string, error) {
				if c.taken < 0 {
					return 0, "", errNoDatabase
				}
				return c.taken, c.status, nil
			})
			if c.ended {
				m.store.running = nil
			}
			var told []string
			m.ps.reply = func(ctx context.Context, _, text string, _ []entity.Attachment, _ any) (int64, error) {
				if c.failed {
					return 0, errNoDatabase
				}
				told = append(told, fmt.Sprintf("%d: %s", entity.GetTaskAgent(ctx).ID, text))
				return 1, nil
			}
			m.ps.CloseLeftTurns(ctx)
			m.ps.CloseLeftTurns(ctx)
			want := []string(nil)
			if c.tells {
				want = []string{"11: " + noteTurnCut}
			}
			if !slices.Equal(told, want) {
				t.Fatalf("told %q, want %q", told, want)
			}
		})
	}

	// takenOver is a footer whose turn was taken over, after seconds into it.
	started := newMoving(t).turn.StartedAt
	takenOver := func(f string, after int) string {
		at := started.Add(time.Duration(after) * time.Second)
		return strings.TrimSuffix(f, "}") + `,"takenOverAt":"` + at.Format(time.RFC3339Nano) + `"}`
	}
	// What the task is told is what the server that had the turn left on its
	// footer: another server may be the one that looks.
	ended := strings.Replace(footer, `"2026-12-25T06:00:00Z"`, `null`, 1)
	for name, c := range map[string]struct {
		footers []string
		note    int  // seconds into the turn a note said why the agent stopped
		moves   bool // the server that had it recorded that it goes away
		later   bool // the turn was taken over since
		alone   bool // not in cluster mode
		want    string
	}{
		"told already, its gateway stopped":    {footers: []string{ended}, note: 30},
		"whose footer ended without a word":    {footers: []string{ended}, want: noteTurnCut},
		"after one that was told":              {footers: []string{ended}, note: -30, want: noteTurnCut},
		"told of, then taken over and killed":  {footers: []string{footer}, note: 30, want: noteTurnCut},
		"whose server moved":                   {footers: []string{footer}, moves: true, want: noteTurnMoved},
		"whose server moved, its footer ended": {footers: []string{ended}, moves: true, want: noteTurnMoved},
		"moved, with a later footer":           {footers: []string{footer, ended}, moves: true, want: noteTurnMoved},
		"whose only server restarted":          {footers: []string{footer}, moves: true, alone: true, want: noteTurnRestarted},
		"whose server was killed":              {footers: []string{footer}, want: noteTurnCut},
		"killed on the server it moved to":     {footers: []string{footer}, moves: true, later: true, want: noteTurnCut},
		"taken over after its note":            {footers: []string{takenOver(ended, 40)}, note: 30, want: noteTurnCut},
		"taken over, then told again":          {footers: []string{takenOver(ended, 20)}, note: 30},
		"told on the server it moved to":       {footers: []string{ended}, note: 30, moves: true, later: true},
	} {
		t.Run("a turn "+name, func(t *testing.T) {
			first, second := newMoving(t), newMoving(t)
			first.turn.StartedAt = started
			second.ps.routed = !c.alone
			for i, f := range c.footers {
				first.says(int64(2+i), i, "agent", f)
			}
			if c.note != 0 {
				first.says(9, c.note, "agent", `{}`)
				first.msgs[len(first.msgs)-1].Text = "⚠️ The agent stopped: its gateway was shut down."
			}
			if c.moves {
				first.ps.agentTelemetryMessages[agentTelemetryMessageKey(42, agentTelemetryKindUsage)] = 2
				first.ps.TurnMoves(ctx, first.turn)
			}
			// The second server has the same database.
			second.msgs, second.turn = first.msgs, first.turn
			if c.later {
				second.turn.CarryOns++
			}
			running := second.turn
			second.store.running = &running
			second.store.marked = []agentlink.MarkedTurn{{Turn: second.turn, AgentID: 11}}
			read := second.ps.getTask
			second.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				task, err := read(ctx, id)
				task.Status, task.Assignee = "completed", "agent"
				return task, err
			}
			second.ps.CloseLeftTurns(ctx)
			second.ps.CloseLeftTurns(ctx)
			var told []string
			for _, m := range second.postedMessages() {
				told = append(told, m.text)
			}
			if got := strings.Join(told, "|"); got != c.want {
				t.Fatalf("told %q, want %q", got, c.want)
			}
			if second.store.running != nil {
				t.Error("the turn is still marked as running")
			}
		})
	}

	t.Run("one whose look was cut short is told at the next", func(t *testing.T) {
		m := newMoving(t)
		m.says(2, 0, "agent", footer)
		m.store.marked = []agentlink.MarkedTurn{{Turn: m.turn, AgentID: 11}}
		read := m.ps.getTask
		m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := read(ctx, id)
			task.Status, task.Assignee = "completed", "agent"
			return task, err
		}
		m.store.claimErr = errNoDatabase
		m.ps.CloseLeftTurns(ctx)
		if m.card(t, 2)["turnStartedAt"] != nil || len(m.postedMessages()) != 0 {
			t.Fatalf("the footer is %v, told %+v; want it ended, and nothing said", m.card(t, 2), m.postedMessages())
		}
		m.store.claimErr = nil
		m.ps.CloseLeftTurns(ctx)
		if told := m.postedMessages(); len(told) != 1 || told[0].text != noteTurnCut {
			t.Fatalf("told %+v, want the note once", told)
		}
	})

	t.Run("two agents that start together tell it once", func(t *testing.T) {
		m := newMoving(t)
		m.says(2, 0, "agent", footer)
		m.store.marked = []agentlink.MarkedTurn{{Turn: m.turn, AgentID: 11}}
		read, write := m.ps.getTask, m.ps.updateMessageMetadata
		m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := read(ctx, id)
			task.Status, task.Assignee = "completed", "agent"
			return task, err
		}
		other := make(chan struct{})
		var once sync.Once
		m.ps.updateMessageMetadata = func(ctx context.Context, taskID, id int64, metadata any) error {
			err := write(ctx, taskID, id, metadata)
			once.Do(func() { // the footer is closed: the other looks now
				go func() {
					defer close(other)
					m.ps.CloseLeftTurns(ctx)
				}()
				select {
				case <-other:
				case <-time.After(100 * time.Millisecond): // it waits its turn
				}
			})
			return err
		}
		m.ps.CloseLeftTurns(ctx)
		<-other
		if told := m.postedMessages(); len(told) != 1 || told[0].text != noteTurnCut {
			t.Fatalf("told %+v, want the note once", told)
		}
	})

	t.Run("one that cannot be read is left", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		m.store.marked = []agentlink.MarkedTurn{{Turn: m.turn}}
		m.store.fail, m.readErr = errNoDatabase, errNoDatabase
		m.ps.CloseLeftTurns(ctx)
		if m.card(t, 5)["status"] != "pending" {
			t.Fatal("its card was closed")
		}
		m.ps.SetAgentSessions(nil)
		m.ps.CloseLeftTurns(ctx)
	})
}

// A move is recorded on the turn's own footer, or nowhere.
func TestTurnMovesWithoutItsFooter(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(2, 0, "agent", footer)
	m.ps.TurnMoves(ctx, m.turn) // no footer known here
	m.ps.agentTelemetryMessages[agentTelemetryMessageKey(42, agentTelemetryKindUsage)] = 2
	m.writeErr = errNoDatabase
	m.ps.TurnMoves(ctx, m.turn)
	if md := m.card(t, 2); md[messageMetadataMoved] != nil {
		t.Fatalf("the footer is %v", md)
	}
	m.writeErr = nil
	m.ps.TurnMoves(ctx, m.turn)
	if md := m.card(t, 2); md[messageMetadataMoved] != turnMark(m.turn) || md["turnStartedAt"] == nil {
		t.Fatalf("the footer is %v, want it running, and the turn that moves", md)
	}
}

// Closing a turn a native agent left does not touch what an MCP agent, on the
// task since, waits for.
func TestCloseCutTurnLeavesAnMCPAgents(t *testing.T) {
	m := newMoving(t)
	m.says(2, -8, "agent", footer)
	m.says(5, 1, "agent", lsCard)
	m.says(6, 1, "agent", `{"type":"permission_request","requestId":"req-7","status":"pending"}`)
	m.ps.sessionTasks["sess-1"] = 42
	m.ps.streaming = map[string]int{"sess-1": 1}
	m.ps.CloseCutTurn(context.Background(), m.turn, true)
	if m.card(t, 5)["status"] != "cancelled" || m.card(t, 6)["status"] != "pending" || m.card(t, 2)["turnStartedAt"] != nil {
		t.Fatalf("cards %v and %v, footer %v; want the native one closed, and the turn over", m.card(t, 5), m.card(t, 6), m.card(t, 2))
	}
}

// A message that started a turn is not one written since it.
func TestWrittenSinceItsOwnMessage(t *testing.T) {
	m := newMoving(t)
	m.says(4, 1, "human", `{}`)
	at := m.msgs[len(m.msgs)-1].CreatedAt.Truncate(time.Microsecond)
	m.msgs[len(m.msgs)-1].CreatedAt = at.Add(789)
	if got, err := m.ps.WrittenSince(context.Background(), 42, at, at.Add(time.Second)); err != nil || len(got) != 0 {
		t.Fatalf("read %+v, %v; want not the turn's own message", got, err)
	}
}

// A turn on a task with no session kept is not marked, and is known not to be.
func TestMarkWithNoSession(t *testing.T) {
	m := newMoving(t)
	m.store.unkept = true
	if m.ps.MarkAgentTurn(context.Background(), 42, time.Now()) {
		t.Fatal("reported a mark nobody will find")
	}
	if m.ps.RunsTask(42) {
		t.Fatal("no agent is attached")
	}
}

// A link that only has the task queued is in no turn of it.
type queuedLink struct {
	*fakeLink
	runs bool
}

func (l *queuedLink) Holds(int64) bool { return true }
func (l *queuedLink) Runs(int64) bool  { return l.runs }

func TestRunsTask(t *testing.T) {
	m := newMoving(t)
	l := &queuedLink{fakeLink: &fakeLink{id: "acp1:new"}}
	m.ps.AttachAgentLink(l)
	if m.ps.RunsTask(42) {
		t.Fatal("a queued task is not being run")
	}
	l.runs = true
	if !m.ps.RunsTask(42) {
		t.Fatal("the task is being run")
	}
}

// What a card asked about is told apart from what the agent only reported.
func TestTakenTurnKnowsWhatWasAsked(t *testing.T) {
	m := newMoving(t)
	m.says(5, 1, "agent", lsCard)
	got, ok, _ := m.ps.TakeOverTurn(context.Background(), "acp1:new", m.turn)
	if !ok || len(got.Asked) != 1 || !got.Asked["s1:c1"] {
		t.Fatalf("asked %v, %v; want s1:c1", got.Asked, ok)
	}
}

// An answer names the card of a turn on its way here by its id as well, and is
// refused once that card is closed.
func TestAnswerToAMovingTurnsCard(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(5, 1, "agent", lsCard)
	m.says(6, 1, "agent", strings.Replace(lsCard, `"pending"`, `"allow"`, 1))
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:old:s1:c1", "allow")); !errors.Is(err, ErrAnswerOnCard) {
		t.Errorf("the id alone returned %v, want it refused", err)
	}
	wantExpired(t, m.ps.SendPermissionVerdict(ctx, onCard(42, 6, "deny")))
	if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "deny")); err != nil {
		t.Fatal(err)
	}
	if c := m.card(t, 5); c["status"] != "deny" || c["heldForAgent"] != true {
		t.Errorf("card %v, want the deny held on it", c)
	}
	wantExpired(t, m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")))
	if n := len(m.ps.calls); n != 0 {
		t.Errorf("%d calls are left open", n)
	}
	m.readErr = errNoDatabase
	if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")); !errors.Is(err, errNoDatabase) {
		t.Errorf("got %v, want the failure to read the card", err)
	}
}

// An answer this server kept, its agent out of reach, is handed to the
// connection that takes the turn over.
func TestTakenRequestTakesAKeptAnswer(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(5, 1, "agent", lsCard)
	const id = "acp1:old:s1:c1"
	p := lsCall
	p.RequestID = id
	call := fileAsked(m.ps, "acp1:old", 42, 5, p)
	call.answer = byExtension(42, id, "deny", "guardrail")
	if got, behavior := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, noWait); got != id || behavior != "deny" {
		t.Errorf("took %q, %q, want the deny", got, behavior)
	}
	if c := m.card(t, 5); c["status"] != "deny" || c["decidedBy"] != "guardrail" {
		t.Errorf("card %v, want it denied by the extension", c)
	}
}

// A card answered as its turn is taken over is read again, not waited on.
func TestTakenRequestAsItsCardIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		const id = "acp1:old:s1:c1"
		p := lsCall
		p.RequestID = id
		fileAsked(m.ps, "acp1:old", 42, 5, p)
		var got string
		m.ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "acp1:old"}, during: func() bool {
			go func() {
				_, got = m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) { t.Error("it waits on an answered card") })
			}()
			synctest.Wait()
			return true
		}})
		if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got != "" {
			t.Errorf("an answer the agent had was handed over again: %q", got)
		}
	})
}

// A card that is gone by the time it is looked for again is nobody's.
func TestCardCallOfACardThatIsGone(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	if call, _, _ := m.ps.cardCall(ctx, 42, 5); call != nil {
		t.Errorf("filed %+v from no card", call)
	}
	if call, _ := m.ps.pendingCall(ctx, 42, 5); call != nil {
		t.Errorf("%+v waits on no card", call)
	}
	m.readErr = errNoDatabase
	if call, _, _ := m.ps.cardCall(ctx, 42, 5); call != nil {
		t.Errorf("filed %+v from an unreadable task", call)
	}
}

// So is one whose task is deleted between the two reads.
func TestTakenRequestOfACardThatGoes(t *testing.T) {
	m := newMoving(t)
	m.says(5, 1, "agent", lsCard)
	read := m.ps.getTask
	m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		m.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
		return read(ctx, id)
	}
	if id, behavior := m.ps.TakenRequest(context.Background(), "acp1:new", m.turn, "s1:c1", lsCall, noWait); id != "" || behavior != "" {
		t.Errorf("took %q, %q from a card that is gone", id, behavior)
	}
}

// A read the database fails is made again: taken for "no card", the person
// would be asked a second time, and the first card stay open for nobody.
func TestTakenCardIsReadUntilTheDatabaseSays(t *testing.T) {
	for _, fails := range []int{1, 2, 3} {
		synctest.Test(t, func(t *testing.T) {
			m := newMoving(t)
			m.says(5, 1, "agent", lsCard)
			m.says(6, 1, "agent", whichOne)
			read, reads := m.ps.getTask, 0
			m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
				if reads++; reads == fails {
					return entity.Task{}, errNoDatabase
				}
				return read(ctx, id)
			}
			waits := ""
			if id, _ := m.ps.TakenRequest(t.Context(), "acp1:new", m.turn, "s1:c1", lsCall, func(id string) { waits = id }); id != "acp1:old:s1:c1" || waits != id {
				t.Errorf("read %d failed: took %q and waits on %q, want its card", fails, id, waits)
			}
			reads = fails - 1
			which := agentlink.Question{Mode: "form", Message: "Which?", RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}}
			if q := m.ps.TakenQuestion(t.Context(), m.turn, which); q == nil || q.MessageID != 6 {
				t.Errorf("the read of a question failed: took %+v, want its card", q)
			}
			synctest.Wait()
		})
	}
}

// unreadOnce is a store whose database fails the first read of a turn.
type unreadOnce struct {
	*fakeSessions
	read bool
}

func (s *unreadOnce) Turn(ctx context.Context, taskID int64) (agentlink.CutTurn, bool, error) {
	if !s.read {
		s.read = true
		return agentlink.CutTurn{}, false, errNoDatabase
	}
	return s.fakeSessions.Turn(ctx, taskID)
}

// What cannot be read is no reason to call an answer too late, or a Stop done.
func TestNobodyIsToldNoWhileTheTurnCannotBeRead(t *testing.T) {
	ctx := context.Background()
	unread := func(t *testing.T) *moving {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		m.says(6, 1, "agent", whichOne)
		m.store.running, m.store.fail = nil, errNoDatabase
		return m
	}
	m := unread(t)
	if held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil); held || !errors.Is(err, errNoDatabase) {
		t.Errorf("held = %v, %v; want the failure", held, err)
	}
	if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")); !errors.Is(err, errNoDatabase) {
		t.Errorf("the answer to an approval: %v; want the failure", err)
	}
	if o := m.ps.StopTask(ctx, 42); !errors.Is(o.Err, errNoDatabase) {
		t.Errorf("stopped: %+v; want the failure", o)
	}

	m = unread(t)
	p := lsCall
	p.RequestID = "acp1:old:s1:c1"
	fileAsked(m.ps, "acp1:old", 42, 5, p)
	if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")); !errors.Is(err, errAnswerNotSaved) {
		t.Errorf("an answer for a link that is gone: %v; want it given again", err)
	}

	// Nor does its card go on saying what was not saved.
	m = unread(t)
	m.says(5, 1, "agent", lsCard)
	marked := ""
	m.ps.AttachAgentLink(&raceLink{fakeLink: &fakeLink{id: "acp1:old"}, during: func() bool {
		marked, _ = m.card(t, 5)["status"].(string)
		return false
	}})
	fileAsked(m.ps, "acp1:old", 42, 5, p)
	if err := m.ps.SendPermissionVerdict(ctx, onCard(42, 5, "allow")); !errors.Is(err, errAnswerNotSaved) || marked != "allow" || m.card(t, 5)["status"] != "pending" {
		t.Errorf("an answer its link does not take: %v, the card %v; want it to wait", err, m.card(t, 5))
	}

	// A Stop that could not read the turn leaves its mark for the next one.
	m = unread(t)
	if o := m.ps.StopTask(ctx, 42); !errors.Is(o.Err, errNoDatabase) || len(m.store.turns) != 0 {
		t.Errorf("stopped: %+v, marked %q; want the turn left as it was", o, m.store.turns)
	}

	// One running here ends all the same, and its mark with it.
	for _, archived := range []bool{false, true} {
		m = newMoving(t)
		m.store.running = &m.turn
		m.ps.AttachAgentLink(&replayingLink{fakeLink: &fakeLink{id: "acp1:new", hasTask: map[int64]bool{42: true}}})
		m.ps.agentSessions = &unreadOnce{fakeSessions: m.store}
		var seen *agentlink.CutTurn
		if archived {
			seen = &m.turn
		}
		if o := m.ps.cancel(ctx, 42, true, seen); !o.Stopped || m.store.running != nil {
			t.Errorf("archived %v: stopped %+v, still marked %v", archived, o, m.store.running)
		}
	}

	m = newMoving(t)
	m.says(6, 1, "agent", whichOne)
	m.writeErr = errNoDatabase
	if held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil); held || !errors.Is(err, errNoDatabase) {
		t.Errorf("held = %v, %v on a card that was not written; want the failure", held, err)
	}
	read, reads := m.ps.getTask, 0
	m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if reads++; reads == 2 {
			return entity.Task{}, errNoDatabase
		}
		return read(ctx, id)
	}
	m.says(5, 1, "agent", lsCard)
	if _, err := m.ps.movingCall(ctx, onCard(42, 5, "allow"), func(msg entity.Message, _ cardMetadata) bool { return msg.ID == 5 }); !errors.Is(err, errNoDatabase) {
		t.Errorf("a card read the second time only: %v; want the failure", err)
	}
}

// An answer to a question is not kept when its card cannot be read.
func TestHoldElicitationAnswerToAnUnreadableTask(t *testing.T) {
	m := newMoving(t)
	m.readErr = errNoDatabase
	if held, err := m.ps.HoldElicitationAnswer(context.Background(), 42, "q1", "accept", nil); held || !errors.Is(err, errNoDatabase) {
		t.Errorf("held = %v, %v on a card nobody read; want the failure", held, err)
	}
}
