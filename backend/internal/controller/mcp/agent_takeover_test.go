// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

var (
	errNoDatabase = errors.New("database unavailable")
	task42ID      = monoflake.ID(42).String()
)

// moving is a workspace server whose task 42 has a turn marked running, and
// whose messages are kept as the database keeps them.
type moving struct {
	*entryRecorder
	store *fakeSessions
	turn  agentlink.CutTurn

	mu       sync.Mutex
	msgs     []entity.Message
	statuses []string // "row|status"
	readErr  error
	writeErr error
}

func newMoving(t *testing.T) *moving {
	t.Helper()
	m := &moving{entryRecorder: newEntryServer(t), store: &fakeSessions{},
		turn: agentlink.CutTurn{TaskID: 42, StartedAt: time.Now().Add(-time.Minute).UTC()}}
	running := m.turn
	m.store.running = &running
	ps := m.ps
	ps.routed = true // as in cluster mode, where a turn moves between servers
	ps.SetAgentSessions(m.store)
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		newest := slices.Clone(m.msgs)
		slices.Reverse(newest)
		return entity.Task{ID: id, Messages: newest}, m.readErr
	}
	ps.updateMessageMetadata = func(_ context.Context, _, id int64, metadata any) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.writeErr != nil {
			return m.writeErr
		}
		for i := range m.msgs {
			if m.msgs[i].ID == id {
				md := map[string]any{}
				_ = json.Unmarshal(m.msgs[i].MetadataJSON, &md)
				if err := entity.CheckClosedCard(md, asMap(t, metadata)); err != nil {
					return err
				}
				maps.Copy(md, asMap(t, metadata))
				m.msgs[i].MetadataJSON, _ = json.Marshal(md)
			}
		}
		return nil
	}
	ps.updateToolCallStatus = func(_ context.Context, row int64, status, _ string) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.statuses = append(m.statuses, fmt.Sprintf("%d|%s", row, status))
		return nil
	}
	return m
}

// says adds a message to the task, after seconds into the turn.
func (m *moving) says(id int64, after int, sender, metadata string) {
	m.msgs = append(m.msgs, entity.Message{ID: id, Sender: sender, Text: fmt.Sprintf("message %d", id),
		CreatedAt: m.turn.StartedAt.Add(time.Duration(after) * time.Second), MetadataJSON: []byte(metadata)})
}

func (m *moving) card(t *testing.T, id int64) map[string]any {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, msg := range m.msgs {
		if msg.ID == id {
			md := map[string]any{}
			_ = json.Unmarshal(msg.MetadataJSON, &md)
			return md
		}
	}
	t.Fatalf("no message %d", id)
	return nil
}

const (
	lsCard   = `{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"pending"}`
	whichOne = `{"type":"elicitation_request","requestId":"q1","mode":"form","message":"Which?","requestedSchema":{"properties":{"a":{"type":"string"}},"type":"object"},"nativeAgent":true,"status":"pending","expiresAt":"2999-01-01T00:00:00Z"}`
	footer   = `{"type":"agent_usage","text":"","turnStartedAt":"2026-12-25T06:00:00Z"}`
)

var lsCall = agentlink.PermissionRequest{ToolName: "Bash", Description: "ls", InputPreview: "{}"}

func TestTakeOverTurn(t *testing.T) {
	ctx := context.Background()

	t.Run("says what the turn posted, and takes its footer", func(t *testing.T) {
		m := newMoving(t)
		m.store.calls = map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "running"}}}
		m.says(1, -5, "agent", `{"type":"agent_thought","text":"An older turn's."}`)
		m.says(2, -4, "agent", `{"type":"agent_usage","text":"","turnStartedAt":null,"sessionEnded":true}`)
		m.says(3, 1, "agent", `{"type":"agent_thought","text":"Hm."}`)
		m.says(4, 2, "agent", `{"type":"agent_notice","text":"Slow"}`)
		taken, ok, _ := m.ps.TakeOverTurn(ctx, "acp1:new", m.turn)
		if !ok || taken.Turn.CarryOns != 1 || len(taken.Calls["c1"]) != 1 {
			t.Fatalf("TakeOverTurn = %+v, %v", taken, ok)
		}
		if want := []agentlink.TelemetryReport{{Kind: "thought", Text: "Hm."}, {Kind: "notice", Text: "Slow"}}; fmt.Sprint(taken.Said) != fmt.Sprint(want) {
			t.Errorf("said %+v, want %+v", taken.Said, want)
		}
		if md := m.card(t, 2); md["turnStartedAt"] == nil || md["takenOverAt"] != md["turnStartedAt"] || md["sessionEnded"] != false {
			t.Errorf("the footer is %v, want it running", md)
		}
		m.ps.HandleAgentTelemetry(ctx, "acp1:new", agentlink.TelemetryReport{TaskID: task42ID, Kind: "usage", Data: map[string]any{}})
		if len(m.postedMessages()) != 0 || m.card(t, 2)["turnStartedAt"] != nil {
			t.Errorf("posted %+v and the footer is %v, want it revised in place", m.postedMessages(), m.card(t, 2))
		}
	})

	t.Run("a footer already running is left as it is, one that cannot be written stops nothing", func(t *testing.T) {
		m := newMoving(t)
		m.says(2, -4, "agent", footer)
		if _, ok, _ := m.ps.TakeOverTurn(ctx, "acp1:new", m.turn); !ok || m.card(t, 2)["turnStartedAt"] != "2026-12-25T06:00:00Z" {
			t.Fatalf("taken: %v, footer %v", ok, m.card(t, 2))
		}
		m = newMoving(t)
		m.says(2, -4, "agent", `{"type":"agent_usage"}`)
		m.writeErr = errNoDatabase
		if _, ok, _ := m.ps.TakeOverTurn(ctx, "acp1:new", m.turn); !ok {
			t.Fatal("the turn was not taken")
		}
	})

	for name, spoil := range map[string]func(*moving){
		"with no store":                  func(m *moving) { m.ps.SetAgentSessions(nil) },
		"whose task cannot be read":      func(m *moving) { m.readErr = errNoDatabase },
		"whose calls cannot be read":     func(m *moving) { m.store.callsErr = errNoDatabase },
		"that cannot be claimed":         func(m *moving) { m.store.claimErr = errNoDatabase },
		"another has carried on already": func(m *moving) { m.store.running.CarryOns++ },
	} {
		t.Run("not a turn "+name, func(t *testing.T) {
			m := newMoving(t)
			spoil(m)
			if _, ok, _ := m.ps.TakeOverTurn(ctx, "acp1:new", m.turn); ok {
				t.Fatal("the turn was taken over")
			}
		})
	}
}

func TestTurnEndAndHolder(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	if h := m.ps.HolderOfTurn(ctx, m.turn); h != agentlink.TurnMine {
		t.Fatalf("holder = %v, want the caller", h)
	}
	other := m.turn
	other.CarryOns = 3
	// end is EndAgentTurn, checked to say whether it took the mark.
	end := func(turn agentlink.CutTurn, wantMarked bool) bool {
		t.Helper()
		ours, marked := m.ps.EndAgentTurn(ctx, turn)
		if marked != wantMarked {
			t.Fatalf("ended the marked turn: %v, want %v", marked, wantMarked)
		}
		return ours
	}
	if h := m.ps.HolderOfTurn(ctx, other); h != agentlink.TurnOthers || end(other, false) {
		t.Fatalf("holder = %v, or another's turn was ended", h)
	}
	if !end(m.turn, true) || m.ps.HolderOfTurn(ctx, m.turn) != agentlink.TurnOver {
		t.Fatal("the caller's turn did not end")
	}
	if !end(m.turn, false) {
		t.Fatal("a turn whose mark a Stop cleared is not the caller's to post")
	}
	m.store.claimErr, m.store.fail = errNoDatabase, errNoDatabase
	if !end(m.turn, false) || m.ps.HolderOfTurn(ctx, m.turn) != agentlink.TurnUnread {
		t.Fatal("a database that is away cost the answer")
	}
	m.ps.SetAgentSessions(nil)
	if !end(m.turn, false) || m.ps.HolderOfTurn(ctx, m.turn) != agentlink.TurnMine {
		t.Fatal("with no store, the turn is not the caller's")
	}
}

func TestLeaveTurn(t *testing.T) {
	ctx := context.Background()
	m := newMoving(t)
	m.says(2, -4, "agent", footer)
	attachLink(m.ps, "acp1:old")
	if _, ok, _ := m.ps.TakeOverTurn(ctx, "acp1:old", m.turn); !ok {
		t.Fatal("not taken")
	}
	m.ps.LeaveTurn("acp1:old", 42)
	m.ps.DetachAgentLink(ctx, "acp1:old")
	if md := m.card(t, 2); md["sessionEnded"] != nil || md["turnStartedAt"] == nil {
		t.Fatalf("the footer of a turn left running is %v", md)
	}
}

func TestTakenRequest(t *testing.T) {
	ctx := context.Background()

	t.Run("an open card goes on, and its answer reaches the new link", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		link := attachLink(m.ps, "acp1:new")
		p, waits := lsCall, ""
		p.ToolCallRowID = 7
		id, behavior := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, func(id string) { waits = id })
		if id != "acp1:old:s1:c1" || waits != id || behavior != "" {
			t.Fatalf("TakenRequest = %q, %q, waiting on %q", id, behavior, waits)
		}
		if n := len(m.postedMessages()); n != 0 {
			t.Fatalf("%d more cards were posted", n)
		}
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, id, "allow")); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(link.verdicts, []string{id + "=allow"}) || !slices.Equal(m.statuses, []string{"7|allowed"}) || m.card(t, 5)["status"] != "allow" {
			t.Fatalf("verdicts %q, rows %q, card %v", link.verdicts, m.statuses, m.card(t, 5))
		}
	})

	t.Run("one answered while no server ran the turn is answered, once", func(t *testing.T) {
		for behavior, want := range map[string]string{"allow": "allow", "allow_always": "allow", "deny": "deny"} {
			m := newMoving(t)
			m.says(5, 1, "agent", lsCard)
			if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:old:s1:c1", behavior)); err != nil {
				t.Fatalf("%s: %v", behavior, err)
			}
			if _, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {}); got != want {
				t.Errorf("%s was handed over as %q", behavior, got)
			}
			if _, again := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {}); again != "" {
				t.Errorf("%s was handed over twice", behavior)
			}
		}
	})

	t.Run("none for another call, an older turn, an answer the agent had, or an unreadable task", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		rm := lsCall
		rm.InputPreview = `{"command":"rm -rf /"}`
		if id, _ := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", rm, func(string) {}); id != "" {
			t.Error("a card asking about another command was reused under its id")
		}
		m.msgs[0].MetadataJSON = []byte(`{"type":"permission_request","requestId":"acp1:old:s1:c1","toolName":"Bash","description":"ls","inputPreview":"{}","status":"allow"}`)
		if id, got := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {}); id != "" || got != "" {
			t.Error("an approval the agent had already was given again")
		}
		m.msgs[0].CreatedAt = m.turn.StartedAt.Add(-time.Second)
		if id, _ := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {}); id != "" {
			t.Error("an older turn's card was reused")
		}
		over, end := context.WithCancel(ctx)
		end()
		m.readErr = errNoDatabase
		if id, _ := m.ps.TakenRequest(over, "acp1:new", m.turn, "s1:c1", lsCall, func(string) {}); id != "" {
			t.Error("a card was found in an unreadable task")
		}
	})

	t.Run("an answer to a turn that is going nowhere is refused", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		m.store.running = nil
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:old:s1:c1", "allow")); err == nil {
			t.Error("an answer nobody will read was accepted")
		}
		m.store.running, m.readErr = &m.turn, errNoDatabase
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, "acp1:old:s1:c1", "allow")); err == nil {
			t.Error("an answer to a card that cannot be read was accepted")
		}
	})

	t.Run("allow-all switched on meanwhile answers the open card", func(t *testing.T) {
		m := newMoving(t)
		m.says(5, 1, "agent", lsCard)
		link := attachLink(m.ps, "acp1:new")
		read := m.ps.getTask
		m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
			task, err := read(ctx, id)
			task.AllowAllCommands = true
			return task, err
		}
		p := lsCall
		p.ToolCallRowID = 7
		m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, func(string) {})
		deadline := time.Now().Add(2 * time.Second)
		for {
			link.mu.Lock()
			n := len(link.verdicts)
			link.mu.Unlock()
			if n == 1 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the open card was never allowed")
			}
			time.Sleep(5 * time.Millisecond)
		}
	})

	t.Run("a card that says what it asks is only for that request", func(t *testing.T) {
		for asked, asks := range map[string]string{"acp1:old.aa:s1:c1": "aa", "acp1:old:s1:c1": "aa", "acp1:old.bb:s1:c1": ""} {
			m := newMoving(t)
			attachLink(m.ps, "acp1:new")
			m.says(5, 1, "agent", strings.Replace(lsCard, "acp1:old:s1:c1", asked, 1))
			if asks != "" {
				p := lsCall
				p.RequestID = "acp1:new.other:s1:c1"
				if id, _ := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, noWait); (id == "") != (requestMark(asked) != "") {
					t.Errorf("%s: another request took %q", asked, id)
				}
			}
			p := lsCall
			if asks != "" {
				p.RequestID = "acp1:new." + asks + ":s1:c1"
			}
			if id, _ := m.ps.TakenRequest(ctx, "acp1:new", m.turn, "s1:c1", p, noWait); id != asked {
				t.Errorf("%s: its request took %q", asked, id)
			}
		}
	})

	if got := requestKey("r1"); got != "r1" {
		t.Errorf("requestKey(r1) = %q", got)
	}
	if got := requestMark("r1"); got != "" {
		t.Errorf("requestMark(r1) = %q", got)
	}
}

func TestTakenQuestion(t *testing.T) {
	ctx := context.Background()
	q := agentlink.Question{Mode: "form", Message: "Which?", RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}}

	t.Run("an open card is waited on, and answered in place", func(t *testing.T) {
		m := newMoving(t)
		m.says(6, 1, "agent", whichOne)
		q := q
		if q.Card = m.ps.TakenQuestion(ctx, m.turn, q); q.Card == nil || q.Card.Answer != nil {
			t.Fatalf("card = %+v, want the open one", q.Card)
		}
		answered := make(chan agentlink.Answer, 1)
		go func() { a, _ := m.ps.AskHuman(ctx, 42, q); answered <- a }()
		for m.ps.RespondToElicitation(context.Background(), "q1", "accept", map[string]any{"a": "b"}) != nil {
			time.Sleep(time.Millisecond)
		}
		if a := <-answered; a.Action != "accept" || a.Content["a"] != "b" || len(m.postedMessages()) != 0 || m.card(t, 6)["status"] != "accept" {
			t.Fatalf("answered %+v, posted %+v, card %v", a, m.postedMessages(), m.card(t, 6))
		}
	})

	t.Run("one answered meanwhile hands its answer over, once", func(t *testing.T) {
		m := newMoving(t)
		m.says(6, 1, "agent", whichOne)
		if held, _ := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "accept", map[string]any{"a": "b"}); !held {
			t.Fatal("the answer was not held")
		}
		c := m.ps.TakenQuestion(ctx, m.turn, q)
		if c == nil || c.Answer == nil || c.Answer.Action != "accept" || c.Answer.Content["a"] != "b" {
			t.Fatalf("card = %+v, want the answer", c)
		}
		if again := m.ps.TakenQuestion(ctx, m.turn, q); again != nil {
			t.Fatalf("handed over twice: %+v", again)
		}
	})

	t.Run("one closed with its task is cancelled, whatever was written since", func(t *testing.T) {
		for _, written := range []string{`"status":"cancel"`, `"status":"accept","heldForAgent":true`, `"status":"pending"`} {
			m := newMoving(t)
			m.says(6, 1, "agent", strings.Replace(whichOne, `"status":"pending"`, written+`,"taskClosed":"rejected"`, 1))
			c := m.ps.TakenQuestion(ctx, m.turn, q)
			if c == nil || c.Answer == nil || c.Answer.Action != "cancel" {
				t.Fatalf("%s: card = %+v, want it cancelled", written, c)
			}
			if card := m.card(t, 6); card["status"] != "cancel" || card["heldForAgent"] != nil {
				t.Errorf("%s: the card says %v", written, card)
			}
		}
	})

	t.Run("an answer is held only for a question whose turn is on its way", func(t *testing.T) {
		held := func(m *moving) bool {
			held, _ := m.ps.HoldElicitationAnswer(ctx, 42, "q1", "decline", nil)
			return held
		}
		m := newMoving(t)
		if held(m) {
			t.Error("held with no such card")
		}
		m.says(6, 1, "agent", `{"type":"elicitation_request","requestId":"q1","nativeAgent":true,"status":"pending","expiresAt":"2020-01-01T00:00:00Z"}`)
		if held(m) {
			t.Error("held past the question's deadline")
		}
		m.msgs[0].MetadataJSON = []byte(whichOne)
		link := attachLink(m.ps, "acp1:here")
		link.holds = map[int64]bool{42: true}
		if held(m) {
			t.Error("held for a turn a link here runs")
		}
		link.holds = nil
		ofNone, _ := m.ps.HoldElicitationAnswer(ctx, 0, "q1", "decline", nil)
		if !held(m) || ofNone {
			t.Error("a question on its way was not held, or one of no task was")
		}
		m.ps.updateMessageMetadata = nil
		if held(m) {
			t.Error("held with nowhere to keep it")
		}
		m.ps.unhold(ctx, 42, 6)
	})

	t.Run("a held mark that cannot be cleared costs nothing", func(t *testing.T) {
		m := newMoving(t)
		m.says(6, 1, "agent", whichOne)
		m.ps.HoldElicitationAnswer(ctx, 42, "q1", "decline", nil)
		m.writeErr = errNoDatabase
		if c := m.ps.TakenQuestion(ctx, m.turn, q); c == nil || c.Answer == nil {
			t.Fatal("the answer was lost")
		}
	})

	t.Run("a connection ended with its turn moving leaves the question open", func(t *testing.T) {
		m := newMoving(t)
		ctx, cancel := context.WithCancelCause(ctx)
		m.says(701, 1, "agent", whichOne)
		done := make(chan error, 1)
		go func() { _, err := m.ps.AskHuman(ctx, 42, q); done <- err }()
		<-m.posts
		cancel(agentlink.ErrTurnMoves)
		if err := <-done; err == nil || m.card(t, 701)["status"] != "pending" {
			t.Fatalf("err %v, card %v; want it open", err, m.card(t, 701))
		}
	})

	t.Run("a question asked before no card is found for is asked anew", func(t *testing.T) {
		if c := newMoving(t).ps.TakenQuestion(ctx, agentlink.CutTurn{TaskID: 42}, q); c != nil {
			t.Fatalf("card = %+v, want none", c)
		}
	})
}

func TestWrittenSince(t *testing.T) {
	m := newMoving(t)
	at := m.turn.StartedAt
	m.says(1, 0, "human", "")
	m.says(2, 1, "agent", "")
	m.says(3, 2, "human", `{"a2uiAction":{"name":"go"}}`)
	m.says(4, 3, "human", "")
	m.msgs[3].Attachments = []entity.Attachment{{ID: "a1", Filename: "x.png", MimeType: "image/png"}}
	m.says(5, 50, "human", "")
	m.says(6, 4, "human", "") // a Stop held it as the turn was taken over
	m.msgs[len(m.msgs)-1].NotDelivered = true
	got, err := m.ps.WrittenSince(context.Background(), 42, at, at.Add(10*time.Second))
	if err != nil || len(got) != 2 || got[0].Text != "message 3\n[A2UI action] {\"name\":\"go\"}" || !got[0].At.Equal(at.Add(2*time.Second)) || !strings.Contains(got[1].Text, "name=x.png") {
		t.Fatalf("WrittenSince = %+v, %v; want messages 3 and 4, oldest first", got, err)
	}
	m.readErr = errNoDatabase
	if _, err := m.ps.WrittenSince(context.Background(), 42, at, at); err == nil {
		t.Fatal("an unreadable task has no error")
	}
}

func TestCloseCutTurn(t *testing.T) {
	ctx := context.Background()
	fill := func(m *moving) {
		m.store.calls = map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "pending"}, {Row: 8, Status: "running"}}}
		m.says(1, -9, "agent", lsCard)
		m.says(2, -8, "agent", footer)
		m.says(5, 1, "agent", lsCard)
		m.says(6, 1, "agent", whichOne)
	}

	t.Run("a Stop as the turn moves closes its cards and ends its footer", func(t *testing.T) {
		m := newMoving(t)
		fill(m)
		if o := m.ps.SendCancelNotification(ctx, 42); !o.Stopped || m.store.running != nil {
			t.Fatalf("outcome %+v, still marked %v", o, m.store.running)
		}
		if m.card(t, 5)["status"] != "cancelled" || m.card(t, 6)["status"] != "cancel" || m.card(t, 1)["status"] != "pending" {
			t.Fatalf("cards %v, %v, an older turn's %v", m.card(t, 5), m.card(t, 6), m.card(t, 1))
		}
		if md := m.card(t, 2); md["turnStartedAt"] != nil || md["reportedAt"] == nil {
			t.Fatalf("the footer is %v, want it ended", md)
		}
		if !slices.Equal(m.statuses, []string{"7|cancelled", "8|cancelled"}) {
			t.Fatalf("rows moved %q, want the one waiting and the one running", m.statuses)
		}
	})

	// The mark is what stops the turn as it arrives.
	t.Run("Send now as the turn moves does the same, and takes the mark", func(t *testing.T) {
		m := newMoving(t)
		fill(m)
		if o := m.ps.EndTurn(ctx, 42); !o.Stopped || m.store.running != nil {
			t.Fatalf("outcome %+v, still marked %v", o, m.store.running)
		}
		if got := m.ps.HolderOfTurn(ctx, m.turn); got != agentlink.TurnOver {
			t.Fatalf("the turn is held by %v, want over", got)
		}
		if m.card(t, 5)["status"] != "cancelled" || m.card(t, 2)["turnStartedAt"] != nil {
			t.Fatalf("card %v, footer %v", m.card(t, 5), m.card(t, 2))
		}
	})

	t.Run("a carried on turn keeps its footer, and a question waited on its card", func(t *testing.T) {
		m := newMoving(t)
		fill(m)
		m.ps.elicitations = map[string]chan elicitationResponse{"q1": nil}
		m.store.callsErr = errNoDatabase
		m.ps.CloseCutTurn(ctx, m.turn, false)
		if m.card(t, 6)["status"] != "pending" || m.card(t, 2)["turnStartedAt"] == nil || m.card(t, 5)["status"] != "cancelled" {
			t.Fatalf("question %v, footer %v, request %v", m.card(t, 6), m.card(t, 2), m.card(t, 5))
		}
	})

	t.Run("a carried on turn that asked nothing has nothing to close", func(t *testing.T) {
		m := newMoving(t)
		m.says(2, -8, "agent", footer)
		m.store.calls = map[string][]agentlink.TakenCall{"c1": {{Row: 8, Status: "running"}}}
		m.ps.CloseCutTurn(ctx, m.turn, false)
		if m.card(t, 2)["turnStartedAt"] == nil || len(m.statuses) != 0 {
			t.Fatalf("footer %v, rows moved %q", m.card(t, 2), m.statuses)
		}
	})

	t.Run("what cannot be read or written stops nothing", func(t *testing.T) {
		m := newMoving(t)
		fill(m)
		m.writeErr = errNoDatabase
		m.ps.CloseCutTurn(ctx, m.turn, true)
		m.readErr = errNoDatabase
		m.ps.CloseCutTurn(ctx, m.turn, true)
	})
}
