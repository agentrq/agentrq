// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// lineLink is a native link that says when its agent has an answer, on a line
// that is down.
type lineLink struct{ *fakeLink }

func (lineLink) Reaches() bool { return false }

const lineID = "acp1:line"

func (m *moving) line() {
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
}

// allowed asks and allows a command while the line is down.
func (m *moving) allowed(t *testing.T) *unheardVerdict {
	t.Helper()
	m.line()
	m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:line:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`)
	p := lsCall
	p.ToolCallRowID = 7
	if id, behavior := m.ps.TakenRequest(context.Background(), lineID, m.turn, "s1:c1", p, noWait); id == "" || behavior != "" {
		t.Fatalf("not waiting: %q %q", id, behavior)
	}
	if err := m.ps.SendPermissionVerdict(context.Background(), byID(42, "acp1:line:s1:c1", "allow")); err != nil {
		t.Fatal(err)
	}
	m.wants(t, "allow", true)
	return m.ps.unheardBy(lineID, "acp1:line:s1:c1")
}

func (m *moving) wants(t *testing.T, status string, held bool) {
	t.Helper()
	if md := m.card(t, 5); md["status"] != status || (md[messageMetadataHeld] == true) != held {
		t.Fatalf("the card is %v, want %s, kept: %v", md, status, held)
	}
}

func (m *moving) row(t *testing.T, want string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.statuses) == 0 || m.statuses[len(m.statuses)-1] != "7|"+want {
		t.Fatalf("the tool call went %q, want it to end %s", m.statuses, want)
	}
}

func (m *moving) close(status, why string) {
	_ = m.ps.updateMessageMetadata(context.Background(), 42, 5, map[string]any{"status": status, "taskClosed": why})
}

func TestAnAnswerKeptForANativeAgent(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:line:s1:c1"

	t.Run("goes out as it was given while its task is open", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != "allow" {
			t.Fatalf("answer %q, %v", b, ok)
		}
		m.ps.AgentHasAnswer(ctx, lineID, id)
		m.wants(t, "allow", false)
		m.row(t, "allowed")
		m.ps.AgentHasAnswer(ctx, lineID, id) // told once
		if _, ok := m.ps.AnswerNow(ctx, lineID, id); ok || m.ps.unheardLen() != 0 {
			t.Fatal("still kept")
		}
	})

	t.Run("a closed task refuses it", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.close("deny", "completed")
		if b, _ := m.ps.AnswerNow(ctx, lineID, id); b != "deny" {
			t.Fatalf("answer %q", b)
		}
		m.ps.AgentHasAnswer(ctx, lineID, id)
		m.wants(t, "deny", false)
		m.row(t, "denied")
	})

	t.Run("one that had it as its task closed has it", func(t *testing.T) {
		m := newMoving(t)
		v := m.allowed(t)
		mgr := NewManager(func(int64, string) *WorkspaceServer { return m.ps })
		mgr.Get(100, "u")
		if _, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || !mgr.HoldsCard(5) {
			t.Fatal("not kept")
		}
		m.close("deny", "completed")
		mgr.RefuseCardRequest(ctx, 5, []byte(`{"type":"permission_request","status":"deny","taskClosed":"completed"}`))
		m.row(t, "denied")
		m.ps.AgentHasAnswer(ctx, lineID, id)
		m.wants(t, "allow", false)
		m.row(t, "allowed")
		m.ps.refuseKept(ctx, v, "deny", taskStopped) // too late
		m.row(t, "allowed")
	})

	t.Run("a Stop refuses it on its card at once", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","status":"accept","heldForAgent":true}`)
		m.ps.refuseUnheard(ctx, 42)
		m.wants(t, "deny", true)
		if m.card(t, 6)["status"] != "cancel" {
			t.Fatalf("the question is %v", m.card(t, 6))
		}
		if b, _ := m.ps.AnswerNow(ctx, lineID, id); b != "deny" {
			t.Fatalf("answer %q", b)
		}
		m.readErr = errNoDatabase
		m.ps.refuseUnheard(ctx, 42)
	})

	t.Run("a task that cannot be read refuses it, one read in the end does not", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.readErr = errNoDatabase
		time.AfterFunc(answerAgain/2, func() { m.mu.Lock(); defer m.mu.Unlock(); m.readErr = nil })
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != "allow" {
			t.Fatalf("answer %q, %v", b, ok)
		}
		m.readErr = errNoDatabase
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != "deny" {
			t.Fatalf("answer %q, %v", b, ok)
		}
	})

	t.Run("a moved task's is cancelled", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.close("cancelled", taskMovedAway)
		m.readErr = entity.ErrNotFound
		if b, _ := m.ps.AnswerNow(ctx, lineID, id); b != "deny" {
			t.Fatalf("answer %q", b)
		}
		m.ps.AgentHasAnswer(ctx, lineID, id)
		m.wants(t, "cancelled", false)
		m.row(t, "cancelled")
	})

	t.Run("a link that goes leaves the card's word on the tool call", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.close("deny", "rejected")
		m.ps.DetachAgentLink(ctx, lineID)
		m.row(t, "denied")
		if m.ps.unheardLen() != 0 {
			t.Fatal("still kept")
		}
	})

	t.Run("nobody comes for it once its turn goes on without it", func(t *testing.T) {
		m := newMoving(t)
		m.allowed(t)
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","status":"accept","heldForAgent":true}`)
		m.ps.CloseCutTurn(ctx, m.turn, false)
		m.wants(t, "allow", true) // its link is still there
		if m.card(t, 6)["status"] != "cancel" {
			t.Fatalf("the question is %v", m.card(t, 6))
		}
		m.ps.DetachAgentLink(ctx, lineID)
		m.ps.CloseCutTurn(ctx, m.turn, false)
		m.wants(t, "cancelled", false)
	})

	t.Run("one kept on its card stays there for the link that takes the turn over", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow","heldForAgent":true}`)
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"accept","heldForAgent":true,"expiresAt":"2999-01-01T00:00:00Z"}`)
		m.line()
		if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); b != "allow" {
			t.Fatalf("handed over %q", b)
		}
		q := m.ps.TakenQuestion(ctx, m.turn, agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID})
		if q == nil || q.Answer == nil || q.Answer.ID != "q1" || m.card(t, 6)[messageMetadataHeld] != true {
			t.Fatalf("handed over %+v", q)
		}
		m.wants(t, "allow", true)
		m.ps.AgentHasAnswer(ctx, lineID, "acp1:old:s1:c1")
		m.wants(t, "allow", false)
	})
}

// An allow a rule gave has no card: what closed its task since says that it
// counts no more, also once the task is open again.
func TestAnAllowWithNoCard(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		before, after       int // how often the task was closed as it goes out, and as the agent is back
		beforeErr, afterErr error
		sent, want          string
	}{
		"open all along":              {1, 1, nil, nil, "allow", "allow"},
		"closed before it goes out":   {2, 2, nil, nil, "deny", "deny"},
		"not readable as it goes out": {1, 1, errNoDatabase, nil, "deny", "deny"},
		"closed and reopened":         {1, 2, nil, nil, "allow", "deny"},
		"gone":                        {1, 1, nil, entity.ErrNotFound, "allow", "deny"},
	} {
		m := newMoving(t)
		link := &fakeLink{id: lineID}
		m.ps.AttachAgentLink(lineLink{link})
		closings, readErr := c.before, c.beforeErr
		m.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) { return closings, readErr })
		call := &permissionCall{p: lsCall, taskID: 42, row: 7, session: lineID, closings: 1, answer: entity.PermissionVerdict{Behavior: "allow"}}
		call.p.RequestID = "acp1:line:s1:c2"
		if !m.ps.tellVerdict(ctx, lineID, call, "allow") {
			t.Fatal("not told")
		}
		if want := []string{call.p.RequestID + "=" + c.sent}; !slices.Equal(link.verdicts, want) {
			t.Errorf("%s: told %q, want %q", name, link.verdicts, want)
		}
		closings, readErr = c.after, c.afterErr
		if b, ok := m.ps.AnswerNow(ctx, lineID, call.p.RequestID); !ok || b != c.want {
			t.Errorf("%s: %q, %v, want %q", name, b, ok, c.want)
		}
	}
}

// A command that a rule allowed while its agent was away is refused once its
// task was moved: no close is counted for a move.
func TestARuleWhoseTaskWasMoved(t *testing.T) {
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) { return 0, nil })
	m.ps.getTask = func(context.Context, int64) (entity.Task, error) { return entity.Task{}, entity.ErrNotFound }
	call := &permissionCall{p: lsCall, taskID: 42, row: 7, session: lineID, answer: entity.PermissionVerdict{Behavior: "allow"}}
	call.p.RequestID = "acp1:line:s1:c2"
	if !m.ps.tellVerdict(context.Background(), lineID, call, "allow") {
		t.Fatal("not told")
	}
	if want := []string{call.p.RequestID + "=deny"}; !slices.Equal(link.verdicts, want) {
		t.Errorf("told %q, want %q", link.verdicts, want)
	}
	if call.lost != taskMovedAway || call.refusedRow() != "cancelled" {
		t.Errorf("its task was %q, its tool call says %q", call.lost, call.refusedRow())
	}
}

// A person's answer to a native agent's question is kept from the moment it is
// given, so that a Stop right after it finds it.
func TestAQuestionStoppedAsItIsAnswered(t *testing.T) {
	ctx := context.Background()
	ask := agentlink.Question{Mode: "url", Message: "Open it", URL: "https://example.test", LinkID: lineID}
	for _, stopped := range []bool{false, true} {
		m := newMoving(t)
		m.line()
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"Open it","url":"https://example.test","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
		q := ask
		q.Card = m.ps.TakenQuestion(ctx, m.turn, ask)
		update, first := m.ps.updateMessageMetadata, true
		m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
			if stopped && first { // as the answer is written on the card
				first = false
				m.ps.refuseUnheard(ctx, 42)
			}
			return update(ctx, task, id, md)
		}
		if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); err != nil {
			t.Fatal(err)
		}
		a, err := m.ps.AskHuman(ctx, 42, q)
		want := map[bool]string{false: "accept", true: "cancel"}[stopped]
		if err != nil || a.Action != want || a.ID != "q1" && !stopped {
			t.Fatalf("stopped %v: answered %+v, %v", stopped, a, err)
		}
		m.ps.AgentHasAnswer(ctx, lineID, "q1")
		if md := m.card(t, 6); md["status"] != want || md[messageMetadataHeld] == true {
			t.Fatalf("stopped %v: the card is %v", stopped, md)
		}
	}

	// Answered twice, or by nobody waiting: nothing stays kept.
	m := newMoving(t)
	m.ps.elicitations = map[string]chan elicitationResponse{"q1": make(chan elicitationResponse, 1)}
	m.ps.placeQuestion("q1", askedQuestion{taskID: 42, cardID: 6, link: lineID})
	for i := range 2 {
		if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); errors.Is(err, ErrAnsweredBefore) != (i == 1) {
			t.Fatalf("answer %d: %v", i+1, err)
		}
	}
	if n := m.ps.unheardLen(); n != 1 {
		t.Fatalf("%d answers kept, want the first", n)
	}
}

// A task that closes as its Allow is recorded has the last word.
func TestAnAllowIsLookedAtJustBeforeItGoesOut(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"completed", "answered elsewhere"} {
		m := newMoving(t)
		link := attachLink(m.ps, "acp1:new")
		m.says(5, 1, "agent", lsCard)
		p := lsCall
		p.ToolCallRowID = 7
		m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, noWait)
		record := m.ps.updateToolCallStatus
		m.ps.updateToolCallStatus = func(ctx context.Context, row int64, status, out string) error {
			if status == "allowed" && how == "completed" {
				m.close("deny", "completed")
			} else if status == "allowed" {
				_ = m.ps.updateMessageMetadata(ctx, 42, 5, map[string]any{"status": "deny"})
			}
			return record(ctx, row, status, out)
		}
		err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:old:s1:c1", "allow"))
		var refusal entity.AnswerRefusal
		if err == nil || errors.As(err, &refusal) != (how == "completed") {
			t.Fatalf("%s: answered %v", how, err)
		}
		link.mu.Lock()
		if slices.ContainsFunc(link.verdicts, func(v string) bool { return v == "acp1:old:s1:c1=allow" }) {
			t.Errorf("%s: the agent was told %q", how, link.verdicts)
		}
		link.mu.Unlock()
	}
}

// leavingLink ends as it is given an answer.
type leavingLink struct {
	lineLink
	ps *WorkspaceServer
}

func (l leavingLink) DeliverVerdict(ctx context.Context, p agentlink.PermissionRequest, behavior string) bool {
	l.ps.DetachAgentLink(ctx, l.id)
	return l.lineLink.DeliverVerdict(ctx, p, behavior)
}

// asked puts a request of the line's agent on a card, which waits.
func (m *moving) asked(t *testing.T) {
	t.Helper()
	m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:line:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`)
	p := lsCall
	p.ToolCallRowID = 7
	if id, behavior := m.ps.TakenRequest(context.Background(), lineID, m.turn, "s1:c1", p, noWait); id == "" || behavior != "" {
		t.Fatalf("not waiting: %q %q", id, behavior)
	}
}

// Of an allow and a close at the same moment one is first, for the agent, the
// card, the tool call and the person alike.
func TestAnAllowAsItsTaskCloses(t *testing.T) {
	ctx := context.Background()
	for _, how := range []string{"completed", "stopped", "gone"} {
		m := newMoving(t)
		link := &fakeLink{id: lineID}
		m.ps.AttachAgentLink(lineLink{link})
		m.asked(t)
		write, first := m.ps.updateMessageMetadata, true
		m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
			if update := asMap(t, md); first && update["status"] == "allow" {
				first = false
				switch how {
				case "completed":
					m.close("deny", "completed")
				case "stopped":
					m.ps.refuseUnheard(ctx, 42)
				case "gone":
					return entity.ErrNotFound
				}
			}
			return write(ctx, task, id, md)
		}
		err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow"))
		var refusal entity.AnswerRefusal
		if !errors.As(err, &refusal) || errors.Is(err, ErrVerdictHeld) {
			t.Errorf("%s: the person was told %v", how, err)
		}
		if want := []string{"acp1:line:s1:c1=deny"}; !slices.Equal(link.verdicts, want) {
			t.Errorf("%s: the agent was told %q, want %q", how, link.verdicts, want)
		}
		m.row(t, "denied")
		m.ps.AgentHasAnswer(ctx, lineID, "acp1:line:s1:c1")
		if how != "gone" {
			m.wants(t, "deny", false)
			if md := m.card(t, 5); md["taskClosed"] != how {
				t.Errorf("%s: the card is %v", how, md)
			}
		}
		m.row(t, "denied")
	}
}

// An allow that cannot be written on its card does not go out: the card waits
// on, and the person may answer again.
func TestAnAllowThatCannotBeSaved(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	m.writeErr = errNoDatabase
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow")); !errors.Is(err, errAnswerNotSaved) {
		t.Fatalf("answered %v", err)
	}
	if len(link.verdicts) != 0 || m.ps.unheardLen() != 0 {
		t.Fatalf("the agent was told %q, %d answers kept", link.verdicts, m.ps.unheardLen())
	}
	m.row(t, "pending")
	m.writeErr = nil
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow")); err != nil || len(link.verdicts) != 1 {
		t.Fatalf("answered again: %v, told %q", err, link.verdicts)
	}
	m.row(t, "allowed")
}

// An answer whose connection ends as it goes out is still kept: nobody knows
// that the agent has it.
func TestAnAllowAsItsConnectionEnds(t *testing.T) {
	m := newMoving(t)
	m.ps.AttachAgentLink(leavingLink{lineLink{&fakeLink{id: lineID}}, m.ps})
	m.asked(t)
	if err := m.ps.SendPermissionVerdict(context.Background(), byID(42, "acp1:line:s1:c1", "allow")); err != nil {
		t.Fatal(err)
	}
	m.wants(t, "allow", true)
}

// An allow the agent had, and is given again after its turn moved, counts only
// while no close came since: that left the card alone, as nothing waited on it.
func TestAnAllowGivenAgain(t *testing.T) {
	ctx := context.Background()
	const id = "acp1:old:s1:c1"
	for name, c := range map[string]struct {
		closings int
		err      error
		want     string
	}{
		"open all along": {0, nil, "allow"},
		"closed since":   {1, nil, "deny"},
		"nobody can say": {0, errNoDatabase, "deny"},
	} {
		m := newMoving(t)
		m.line()
		m.says(5, 1, "agent", `{"type":"permission_request","requestId":"`+id+`","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow"}`)
		m.ps.SetClosings(func(_ context.Context, _ int64, since time.Time) (int, error) {
			if !since.Equal(m.turn.StartedAt.Add(time.Second)) {
				t.Errorf("%s: closed since %v, want since its card", name, since)
			}
			return c.closings, c.err
		})
		p := lsCall
		p.ToolCallRowID, p.Answered = 7, true
		if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", p, noWait); b != c.want {
			t.Errorf("%s: given %q, want %q", name, b, c.want)
		}
		if m.card(t, 5)[messageMetadataHeld] != true {
			t.Errorf("%s: the card is %v, want it kept, for a close to find", name, m.card(t, 5))
		}
		if c.want == "allow" {
			m.close("deny", "completed")
			if b, _ := m.ps.AnswerNow(ctx, lineID, id); b != "deny" {
				t.Errorf("%s, then closed: %q", name, b)
			}
		}
		m.ps.AgentHasAnswer(ctx, lineID, id)
		m.wants(t, "deny", false)
		if m.card(t, 5)["taskClosed"] == nil {
			t.Errorf("%s: the card does not say why: %v", name, m.card(t, 5))
		}
	}
}

// A server of an earlier release closes a task without a word on the card of an
// answer that is kept here: the task's closings since the card was posted say it.
func TestAKeptAnswerWhoseCardSaysNothingOfTheClose(t *testing.T) {
	ctx := context.Background()
	closings := 0
	count := func(_ context.Context, _ int64, since time.Time) (int, error) {
		if since.IsZero() {
			t.Error("the closings before its card count too")
		}
		return closings, nil
	}
	check := func(m *moving, id, refusal string) {
		t.Helper()
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || !permits(b) {
			t.Fatalf("on an open task: %q, %v", b, ok)
		}
		closings = 1
		if b, ok := m.ps.AnswerNow(ctx, lineID, id); !ok || b != refusal {
			t.Errorf("closed since: %q, %v, want %q", b, ok, refusal)
		}
		m.ps.AgentHasAnswer(ctx, lineID, id)
		if c := m.card(t, 5); c["status"] != refusal || c["taskClosed"] != taskClosedSince || c[messageMetadataHeld] != nil {
			t.Errorf("the card is %v", c)
		}
		closings = 0
	}

	const id = "acp1:line:s1:c2"
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.ps.SetClosings(count)
	m.says(5, 1, "agent", `{"type":"permission_request","requestId":"`+id+`","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`)
	call := &permissionCall{p: lsCall, taskID: 42, cardID: 5, row: 7, session: lineID, closings: 3, answer: entity.PermissionVerdict{Behavior: "allow"}}
	call.p.RequestID = id
	if !m.ps.tellVerdict(ctx, lineID, call, "allow") {
		t.Fatal("not told")
	}
	check(m, id, "deny")
	m.row(t, "denied")

	m = newMoving(t)
	m.line()
	m.ps.SetClosings(count)
	m.says(5, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"accept","heldForAgent":true}`)
	if q := m.ps.TakenQuestion(ctx, m.turn, agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID}); q == nil || q.Answer == nil || q.Answer.Action != "accept" {
		t.Fatalf("handed over %+v", q)
	}
	check(m, "q1", "cancel")
}

// A Stop with no connection left refuses what is kept on the cards, on their
// tool calls too, and says that it was the Stop.
func TestAStopWithNoConnectionLeft(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.store.calls = map[string][]agentlink.TakenCall{}
	m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow","heldForAgent":true}`)
	get := m.ps.getTask
	m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		t, err := get(ctx, id)
		t.ToolCalls = []entity.ToolCall{{ID: 7, ToolName: "Bash", InputPreview: "{}", Status: "allowed", CreatedAt: m.turn.StartedAt}}
		return t, err
	}
	m.ps.SendCancelNotification(ctx, 42)
	m.wants(t, "deny", false)
	if m.card(t, 5)["taskClosed"] != taskStopped {
		t.Errorf("the card is %v", m.card(t, 5))
	}
	m.row(t, "denied")
}

// The first answer to a question stands, whatever a second tab sends while the
// agent is on its way to it.
func TestASecondAnswerToAQuestion(t *testing.T) {
	ctx := context.Background()
	ask := agentlink.Question{Mode: "url", Message: "Open it", URL: "https://example.test", LinkID: lineID}
	m := newMoving(t)
	m.line()
	m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"Open it","url":"https://example.test","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
	ask.Card = m.ps.TakenQuestion(ctx, m.turn, ask)
	write, first := m.ps.updateMessageMetadata, true
	m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		if first { // the first answer is taken, and on its way to the card
			first = false
			if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); !errors.Is(err, ErrAnsweredBefore) {
				t.Errorf("the second answer: %v", err)
			}
			if held, err := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", nil); held || !errors.Is(err, ErrAnsweredBefore) {
				t.Errorf("the second answer, held: %v, %v", held, err)
			}
			if err := m.ps.RespondToElicitation(context.Background(), "q1", "cancel", nil); err != nil {
				t.Errorf("a cancel: %v", err)
			}
		}
		return write(ctx, task, id, md)
	}
	if err := m.ps.RespondToElicitation(context.Background(), "q1", "decline", nil); err != nil {
		t.Fatal(err)
	}
	if a, err := m.ps.AskHuman(ctx, 42, ask); err != nil || a.Action != "decline" {
		t.Fatalf("answered %+v, %v", a, err)
	}
	if b, _ := m.ps.AnswerNow(ctx, lineID, "q1"); b != "decline" {
		t.Fatalf("it comes to %q now", b)
	}
	m.ps.AgentHasAnswer(ctx, lineID, "q1")
	if md := m.card(t, 6); md["status"] != "decline" || m.ps.unheardLen() != 0 {
		t.Fatalf("the card is %v, %d answers kept", md, m.ps.unheardLen())
	}
}

// A request the agent withdrew as it was answered is closed on its card.
func TestARequestWithdrawnAsItIsAnswered(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.allowed(t)
	m.ps.AgentLeftRequest(ctx, lineID, "acp1:line:s1:c1")
	m.wants(t, "cancelled", false)
	m.row(t, "cancelled")
	m.ps.AgentLeftRequest(ctx, lineID, "acp1:line:s1:c1") // once
	if m.ps.unheardLen() != 0 {
		t.Fatal("still kept")
	}
}

// The word that the agent has its answer is written again when it failed, or
// closing the task would take back what the agent has.
func TestAnAnswerTheAgentHasIsSaidUntilItIsWritten(t *testing.T) {
	retrySoon(t)
	m := newMoving(t)
	m.allowed(t)
	m.mu.Lock()
	m.writeErr = errNoDatabase
	m.mu.Unlock()
	m.ps.AgentHasAnswer(context.Background(), lineID, "acp1:line:s1:c1")
	m.wants(t, "allow", true)
	m.mu.Lock()
	m.writeErr = nil
	m.mu.Unlock()
	for end := time.Now().Add(3 * time.Second); m.card(t, 5)[messageMetadataHeld] == true; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the card is %v", m.card(t, 5))
		}
	}
	m.wants(t, "allow", false)
}

// An answer kept for a turn that moves is written on its card as the turn is
// taken over, and a close then is first too.
func TestAKeptAnswerAsItsTurnIsTakenOver(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.line()
	m.asked(t)
	call := callNamed(m.ps, "acp1:line:s1:c1")
	call.answer = entity.PermissionVerdict{Behavior: "allow"}
	write := m.ps.updateMessageMetadata
	m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		m.ps.updateMessageMetadata = write
		m.close("deny", "completed")
		return write(ctx, task, id, md)
	}
	if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); b != "deny" {
		t.Fatalf("given %q", b)
	}

	m = newMoving(t)
	m.line()
	m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"accept","heldForAgent":true}`)
	get, reads := m.ps.getTask, 0
	m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		if reads++; reads == 2 { // between its card and its answer
			_ = m.ps.updateMessageMetadata(ctx, 42, 6, map[string]any{"status": "cancel", "taskClosed": "completed"})
		}
		return get(ctx, id)
	}
	q := m.ps.TakenQuestion(ctx, m.turn, agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID})
	if q == nil || q.Answer == nil || q.Answer.Action != "cancel" || q.Answer.Content != nil {
		t.Fatalf("handed over %+v", q)
	}
}

// A command that a rule allows on a task whose closings nobody can count is
// refused: it could not be told later whether the task was closed.
func TestARuleWhoseTaskCannotBeRead(t *testing.T) {
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	reads := 0
	m.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) {
		if reads++; reads == 1 {
			return 0, errNoDatabase
		}
		return 0, nil
	})
	call := &permissionCall{p: lsCall, busy: make(chan struct{}, 1), session: lineID, taskID: 42}
	call.p.RequestID = "acp1:line:s1:c2"
	m.ps.allowUnasked(context.Background(), call, 42, clientIdentity{})
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		link.mu.Lock()
		told := slices.Clone(link.verdicts)
		link.mu.Unlock()
		if slices.Equal(told, []string{"acp1:line:s1:c2=deny"}) {
			return
		}
		if len(told) > 0 || time.Now().After(end) {
			t.Fatalf("the agent was told %q", told)
		}
	}
}

// A Stop once a question's answer is on its card, and a second answer while the
// first waits to be taken.
func TestAQuestionStoppedOnceItIsAnswered(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.line()
	m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","mode":"url","message":"m","url":"u","status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`)
	q := agentlink.Question{Mode: "url", Message: "m", URL: "u", LinkID: lineID}
	q.Card = m.ps.TakenQuestion(ctx, m.turn, q)
	write := m.ps.updateMessageMetadata
	m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		m.ps.updateMessageMetadata = write
		err := write(ctx, task, id, md)
		m.ps.refuseUnheard(ctx, 42)
		return err
	}
	if err := m.ps.RespondToElicitation(context.Background(), "q1", "accept", nil); err != nil {
		t.Fatal(err)
	}
	if a, err := m.ps.AskHuman(ctx, 42, q); err != nil || a.Action != "cancel" {
		t.Fatalf("answered %+v, %v", a, err)
	}
	m.ps.AgentHasAnswer(ctx, lineID, "q1")
	if md := m.card(t, 6); md["status"] != "cancel" || md["taskClosed"] != taskStopped || md[messageMetadataHeld] == true {
		t.Fatalf("the card is %v", md)
	}

	full := make(chan elicitationResponse, 1)
	m.ps.elicitations = map[string]chan elicitationResponse{"q2": full}
	m.ps.placeQuestion("q2", askedQuestion{taskID: 42, cardID: 6, link: lineID})
	full <- elicitationResponse{Action: "cancel"}
	_ = write(ctx, 42, 6, map[string]any{"status": "pending", "taskClosed": nil})
	if err := m.ps.RespondToElicitation(context.Background(), "q2", "accept", nil); !errors.Is(err, ErrAnsweredBefore) || m.ps.unheardLen() != 0 {
		t.Fatalf("%v, %d answers kept", err, m.ps.unheardLen())
	}
}

// A question takes one answer, also while the first is being saved.
func TestASecondAnswerWhileTheFirstIsSavedIsRefused(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	var id string
	var second error
	next := m.ps.updateMessageMetadata
	m.ps.updateMessageMetadata = func(ctx context.Context, task, msg int64, md any) error {
		if update, _ := md.(map[string]any); update["status"] == "accept" {
			second = m.ps.RespondToElicitation(context.Background(), id, "accept", nil)
		}
		return next(ctx, task, msg, md)
	}
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		_, _ = m.ps.askHuman(ctx, 42, "q", map[string]any{"type": "elicitation_request"}, time.Minute)
	}()
	eventually(t, "no question waits", func() bool {
		m.ps.elicitationsMu.Lock()
		defer m.ps.elicitationsMu.Unlock()
		for k := range m.ps.questions {
			id = k
		}
		return id != ""
	})
	if err := m.ps.RespondToElicitation(context.Background(), id, "accept", nil); err != nil {
		t.Fatal(err)
	}
	<-answered
	if !errors.Is(second, ErrAnsweredBefore) {
		t.Errorf("the second answer: %v", second)
	}
}

// An agent that is back is told no as soon as nobody waits to read its task.
func TestAnAnswerNobodyCanReadInTime(t *testing.T) {
	m := newMoving(t)
	m.allowed(t)
	m.readErr = errNoDatabase
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if b, ok := m.ps.AnswerNow(ctx, lineID, "acp1:line:s1:c1"); !ok || b != "deny" || time.Since(start) > answerAgain {
		t.Fatalf("answer %q, %v, after %v", b, ok, time.Since(start))
	}
}

// retrySoon has what failed be tried again at once.
func retrySoon(t *testing.T) {
	was := sayAgain
	sayAgain = 5 * time.Millisecond
	t.Cleanup(func() { sayAgain = was })
}

func (m *moving) fails(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeErr = err
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); !is(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func (l *fakeLink) told() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.verdicts)
}

// An answer that could not be saved once says nothing of the next one, which
// only finds the agent away.
func TestAnAnswerAfterOneThatCouldNotBeSaved(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.asked(t)
	m.fails(errNoDatabase)
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow")); !errors.Is(err, errAnswerNotSaved) {
		t.Fatalf("answered %v", err)
	}
	m.fails(nil)
	m.ps.DetachAgentLink(ctx, lineID)
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow")); err != nil {
		t.Fatalf("answered %v, want it kept", err)
	}
	m.wants(t, "allow", true)
}

// A task that cannot be read once is read again before an allow the agent had
// is given again.
func TestAnAllowGivenAgainReadsItsTaskAgain(t *testing.T) {
	for fail := 1; fail <= 6; fail++ {
		m := newMoving(t)
		m.line()
		m.says(5, 1, "agent", `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow"}`)
		m.ps.SetClosings(func(context.Context, int64, time.Time) (int, error) { return 1, nil })
		get, reads := m.ps.getTask, 0
		m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			if reads++; reads == fail {
				return entity.Task{}, errNoDatabase
			}
			return get(ctx, id)
		}
		p := lsCall
		p.Answered = true
		if _, b := m.ps.TakenRequest(context.Background(), lineID, m.turn, "s1:c1", p, noWait); b == "allow" {
			t.Errorf("read %d failed, and it was allowed", fail)
		}
	}
}

// The word that one answer to a request arrived says nothing of the next one
// under the same id.
func TestTwoAnswersToOneRequestID(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	var ids []string
	m.ps.AttachAgentLink(namingLink{lineLink{&fakeLink{id: lineID}}, &ids})
	call := func(card int64) *permissionCall {
		c := &permissionCall{p: lsCall, busy: make(chan struct{}, 1), session: lineID, taskID: 42, cardID: card, answer: entity.PermissionVerdict{Behavior: "allow"}}
		c.p.RequestID = "acp1:line:s1:c1"
		return c
	}
	for card := int64(5); card <= 6; card++ {
		m.says(card, 1, "agent", `{"type":"permission_request","requestId":"acp1:line:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`)
		if !m.ps.tellVerdict(ctx, lineID, call(card), "allow") {
			t.Fatal("not delivered")
		}
	}
	if len(ids) != 2 || ids[0] == ids[1] || ids[0] == "" {
		t.Fatalf("the answers are named %q", ids)
	}
	m.ps.AgentHasAnswer(ctx, lineID, ids[0])
	if m.card(t, 5)[messageMetadataHeld] == true || m.card(t, 6)[messageMetadataHeld] != true {
		t.Fatalf("the cards are %v and %v", m.card(t, 5), m.card(t, 6))
	}
	_ = m.ps.updateMessageMetadata(ctx, 42, 6, map[string]any{"status": "deny", "taskClosed": "completed"})
	if b, ok := m.ps.AnswerNow(ctx, lineID, ids[1]); !ok || b != "deny" {
		t.Fatalf("the second one is %q, %v", b, ok)
	}
}

// namingLink keeps the ids of the answers it is given.
type namingLink struct {
	lineLink
	ids *[]string
}

func (l namingLink) DeliverVerdict(ctx context.Context, p agentlink.PermissionRequest, behavior string) bool {
	*l.ids = append(*l.ids, p.AnswerID)
	return l.lineLink.DeliverVerdict(ctx, p, behavior)
}

// An allow that nobody pressed is given once it can be saved, unless it was
// answered or closed by then.
func TestAnAutomaticAllowThatCannotBeSavedYet(t *testing.T) {
	ctx := context.Background()
	retrySoon(t)
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	call := callNamed(m.ps, "acp1:line:s1:c1")
	m.fails(errNoDatabase)
	if err := m.ps.answerCall(ctx, call, entity.PermissionVerdict{Behavior: "allow"}, verdictAutomatic); !errors.Is(err, errAnswerNotSaved) {
		t.Fatalf("answered %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if told := link.told(); len(told) != 0 {
		t.Fatalf("told %q before it was saved", told)
	}
	m.fails(nil)
	eventually(t, "never given", func() bool { return slices.Equal(link.told(), []string{"acp1:line:s1:c1=allow"}) })
	if m.ps.unsavedStill(call, entity.PermissionVerdict{Behavior: "allow"}) {
		t.Fatal("given again though it has ended")
	}
}

// So is one kept for a turn that another connection takes over: its agent waits
// on, and the card with it.
func TestAKeptAllowThatCannotBeSavedAsItIsTakenOver(t *testing.T) {
	retrySoon(t)
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	callNamed(m.ps, "acp1:line:s1:c1").answer = entity.PermissionVerdict{Behavior: "allow"}
	m.fails(errNoDatabase)
	waits := ""
	if id, b := m.ps.TakenRequest(context.Background(), lineID, m.turn, "s1:c1", lsCall, func(id string) { waits = id }); b != "" || id == "" || waits != id {
		t.Fatalf("given %q for %q, waits on %q", b, id, waits)
	}
	m.fails(nil)
	eventually(t, "never given", func() bool { return slices.Equal(link.told(), []string{"acp1:line:s1:c1=allow"}) })
	m.wants(t, "allow", true)
}

// One for a turn on its way to another server is not taken for kept there.
func TestAnAnswerForAMovingTurnThatCannotBeSaved(t *testing.T) {
	m := newMoving(t)
	m.asked(t)
	m.ps.routed = true
	call := callNamed(m.ps, "acp1:line:s1:c1")
	m.fails(errNoDatabase)
	if err := m.ps.answerCall(context.Background(), call, entity.PermissionVerdict{Behavior: "allow"}, verdictFromHuman); !errors.Is(err, errAnswerNotSaved) || call.end != callOpen {
		t.Fatalf("answered %v, the call ended %v", err, call.end)
	}
}

// refusingLink takes no answer.
type refusingLink struct{ lineLink }

func (refusingLink) DeliverVerdict(context.Context, agentlink.PermissionRequest, string) bool {
	return false
}

// A card that waits again names nobody who answered it.
func TestATakenBackAnswerIsNobodys(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(refusingLink{lineLink{link}})
	m.ps.routed = false // no other server is to have it
	m.asked(t)
	v := byID(42, "acp1:line:s1:c1", "allow")
	v.SlackUserID, v.SlackUserName = "U1", "one"
	if err := m.ps.SendPermissionVerdict(ctx, v); !errors.Is(err, ErrVerdictHeld) {
		t.Fatalf("answered %v", err)
	}
	md := m.card(t, 5)
	if md["status"] != "pending" {
		t.Fatalf("the card is %v", md)
	}
	for key := range byNobody {
		if md[key] != nil {
			t.Errorf("the card still says %s: %v", key, md[key])
		}
	}
}

// However many answers are kept for clients that never come back, a native
// agent's stays listed: a close still refuses it.
func TestANativeAnswerIsNeverDropped(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.asked(t)
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow")); err != nil {
		t.Fatal(err)
	}
	for range maxUnheardVerdicts + 5 {
		m.ps.keepUnheard(&unheardVerdict{sessID: "gone", sess: &mcp.ServerSession{}, given: "allow"})
	}
	if n := m.ps.unheardLen(); n != maxUnheardVerdicts+1 {
		t.Errorf("%d kept, want %d of clients and the agent's", n, maxUnheardVerdicts)
	}
	m.close("deny", "rejected")
	if b, ok := m.ps.AnswerNow(ctx, lineID, "acp1:line:s1:c1"); !ok || b != "deny" {
		t.Errorf("the agent's answer is %q, %v, want deny", b, ok)
	}
}

// "Allow always" makes its rule once the answer is taken, and one that is not
// used makes none.
func TestAnAllowAlwaysThatIsNotUsedMakesNoRule(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		writes error // as its card is written
		away   bool
		rules  int
	}{
		"taken":            {nil, false, 1},
		"kept, agent away": {nil, true, 1},
		"not saved":        {errNoDatabase, false, 0},
		"its task closed":  {&entity.TaskClosedError{Status: "rejected"}, false, 0},
	} {
		m := newMoving(t)
		link := &fakeLink{id: lineID}
		m.ps.AttachAgentLink(lineLink{link})
		m.asked(t)
		rules, toldBefore := 0, false
		m.ps.allowTool = func(_ context.Context, rule string) ([]string, error) {
			rules++
			toldBefore = len(link.told()) > 0
			return []string{rule}, nil
		}
		m.fails(c.writes)
		if c.away {
			m.ps.DetachAgentLink(ctx, lineID)
		}
		_ = m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:line:s1:c1", "allow_always"))
		if rules != c.rules {
			t.Errorf("%s: %d rules, want %d", name, rules, c.rules)
		}
		if toldBefore {
			t.Errorf("%s: the agent went on before its rule was saved", name)
		}
	}
}
