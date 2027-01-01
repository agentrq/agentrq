// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/gorilla/websocket"
)

var turnStart = time.Date(2026, 12, 25, 6, 0, 0, 123456000, time.UTC)

// running is a recorder whose task 42 has a turn marked running on old-1.
func running() *recorder {
	return &recorder{kept: keptOld(), cut: []agentlink.CutTurn{{TaskID: 42, StartedAt: turnStart}}}
}

// offerOf is the bridge's offer of the turn running() marks.
func offerOf(from string) string {
	return fmt.Sprintf(`{"agentrqBridge":"turn","connectionId":%q,"taskId":%q,"sessionId":"old-1","turn":%q,"session":{"modes":{"currentModeId":"ask","availableModes":[{"id":"ask","name":"Ask"}]}}}`,
		from, b62(42), agentlink.CutTurn{StartedAt: turnStart}.Token())
}

// offering connects an agent whose bridge speaks the newer protocol, and sends
// its word on the running turn once the handshake is done.
func offering(t *testing.T, rec *recorder, offer string, deps ...func(*EngineDeps)) *agent {
	t.Helper()
	o := agentOpts{newer: true}
	if len(deps) > 0 {
		o.deps = deps[0]
	}
	a := startAgentWith(t, rec, o)
	a.control(offer)
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	return a
}

// told waits for the server's answer to an offer.
func (a *agent) told() bool {
	a.t.Helper()
	for {
		f := readFrame(a.t, a.ws)
		if !isControl([]byte(f)) {
			a.received++
			a.backlog = append(a.backlog, decodeFrame(a.t, f))
			continue
		}
		if ctl, _ := decodeControl([]byte(f)); ctl.Kind == "turn" {
			return ctl.Accepted != nil && *ctl.Accepted
		}
	}
}

// takenOver is offering, taken.
func takenOver(t *testing.T, rec *recorder, deps ...func(*EngineDeps)) (*agent, agentlink.Link) {
	t.Helper()
	a := offering(t, rec, offerOf("gone"), deps...)
	if !a.told() {
		t.Fatal("the running turn was not taken over")
	}
	return a, rec.link(t)
}

func (a *agent) caughtUp() { a.write(`{"jsonrpc":"2.0","method":"agentrq/caughtUp"}`) }

// ends answers the prompt of the turn taken over.
func (a *agent) ends(result string) { a.write(`{"jsonrpc":"2.0","id":0,"result":` + result + `}`) }

const askLs = `"params":{"sessionId":"old-1","toolCall":{"toolCallId":"c9","title":"Run ls","rawInput":{"cmd":"ls"}},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Deny","kind":"reject_once"}]}}`

func TestSubprotocols(t *testing.T) {
	for name, c := range map[string]struct {
		offered []string
		want    string
	}{
		"an older bridge keeps the older protocol": {[]string{bridgeSubprotocol}, bridgeSubprotocol},
		"a bridge offering both gets the newer":    {[]string{takeoverSubprotocol, bridgeSubprotocol}, takeoverSubprotocol},
		"a bridge offering only the newer gets it": {[]string{takeoverSubprotocol}, takeoverSubprotocol},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := serve(t)
			d := websocket.Dialer{Subprotocols: c.offered}
			ws, _, err := d.Dial(wsURL(srv), bridgeHeader(""))
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			if ws.Subprotocol() != c.want {
				t.Fatalf("got %q, want %q", ws.Subprotocol(), c.want)
			}
		})
	}
}

func TestPromptNamesItsTurn(t *testing.T) {
	for name, c := range map[string]struct {
		newer, unmarked, want bool
	}{
		"for a bridge that can offer it":  {newer: true, want: true},
		"not for an older one":            {},
		"not when it could not be marked": {newer: true, unmarked: true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{unmarked: c.unmarked}
			a := startAgentWith(t, rec, agentOpts{newer: c.newer})
			if c.newer {
				a.control(`{"agentrqBridge":"turn"}`)
			}
			l := a.ready(rec, `{"sessionId":"idle-1"}`)
			l.DeliverTask(context.Background(), 42, "go")
			p := a.expect("session/prompt")
			if got := strings.Contains(string(p.Params), `"_meta":{"agentrq.com/turn":{"taskId":"`+b62(42)+`","turn":"`); got != c.want {
				t.Fatalf("prompted %s, names its turn: %v, want %v", p.Params, got, c.want)
			}
			a.answer(p, `{"stopReason":"end_turn"}`)
			rec.wait(t, func() bool { return rec.ends(42) == 1 })
			rec.read(func() {
				if rec.turnMarks[len(rec.turnMarks)-1] != "42|false" {
					t.Fatalf("marks were %q, want the end", rec.turnMarks)
				}
			})
		})
	}
}

func TestTakeOver(t *testing.T) {
	t.Run("the turn goes on: nothing is asked again, and nothing said before is said twice", func(t *testing.T) {
		rec := running()
		rec.past = agentlink.TakenTurn{
			Calls: map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "completed"}}, "c2": {{Row: 8, Status: "running"}}, "c3": {{Row: 9, Status: "allowed"}}},
			Said:  []agentlink.TelemetryReport{{Kind: "thought", Text: "Hm."}, {Kind: "notice", Text: "Slow"}},
		}
		counted := 0
		a, l := takenOver(t, rec, func(d *EngineDeps) {
			d.OnTakeOver = func(context.Context, int64, string) { counted++ }
		})
		if !l.Holds(42) {
			t.Fatal("the link does not hold the task it took over")
		}
		a.chunk("old-1", "agent_thought_chunk", "Hm.")
		a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","status":"in_progress"}`)
		a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
		a.update("old-1", `{"sessionUpdate":"notice","severity":"info","title":"Slow"}`)
		a.update("old-1", `{"sessionUpdate":"plan","entries":[{"content":"one","status":"pending","priority":"high"}]}`)
		a.update("old-1", `{"sessionUpdate":"plan","entries":[{"content":"two","status":"pending","priority":"high"}]}`)
		a.chunk("old-1", "agent_message_chunk", "Work")
		a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c3","title":"Bash","status":"in_progress"}`)
		a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"Sleep","status":"in_progress"}`)
		a.sync(l)
		rec.read(func() {
			if len(rec.toolCalls)+len(rec.callStatus)+len(rec.activity)+len(rec.log)+len(rec.drafts) != 0 {
				t.Fatalf("the replay wrote calls %+v, statuses %q, activity %+v, log %q, drafts %+v; want nothing", rec.toolCalls, rec.callStatus, rec.activity, rec.log, rec.drafts)
			}
		})
		a.caughtUp()
		a.sync(l)
		a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c2","status":"completed"}`)
		a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c3","status":"failed","content":[{"type":"content","content":{"type":"text","text":"boom"}}]}`)
		a.chunk("old-1", "agent_thought_chunk", "Hm.")
		a.chunk("old-1", "agent_message_chunk", "Done.")
		a.ends(`{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|Work\n\nDone."}) {
				t.Errorf("replies were %q, want one, whole", rec.replies)
			}
			if len(rec.toolCalls) != 0 || !slices.Equal(rec.callStatus, []string{"8|completed", "9|failed|boom"}) {
				t.Errorf("recorded %+v and moved %q, want only the running rows moved on", rec.toolCalls, rec.callStatus)
			}
			if len(rec.log) != 4 || !strings.Contains(rec.log[0], "two") || !strings.HasPrefix(rec.log[1], "thought:") {
				t.Errorf("the human read %q, want the last plan, the new thought, the reply and the footer", rec.log)
			}
			if len(rec.turnStarts) != 0 || rec.takeovers != 1 || counted != 1 || len(rec.cut) != 0 {
				t.Errorf("starts %+v, take-overs %d counted %d, left marked %+v", rec.turnStarts, rec.takeovers, counted, rec.cut)
			}
		})
		a.quiet() // no session/new, no prompt
	})

	t.Run("a message written meanwhile is the next turn, a command bare", func(t *testing.T) {
		rec := running()
		rec.written = []agentlink.Message{{Text: "also this", At: turnStart.Add(time.Second)}, {Text: "/compact now", At: turnStart.Add(2 * time.Second)}}
		a, _ := takenOver(t, rec)
		a.update("old-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"x"}]}`)
		a.caughtUp()
		a.ends(`{"stopReason":"end_turn"}`)
		p := a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] also this")
		rec.read(func() {
			if len(rec.cut) != 1 || !rec.cut[0].StartedAt.Equal(turnStart.Add(time.Second)) {
				t.Errorf("marked %+v, want the message's own time", rec.cut)
			}
		})
		a.answer(p, `{"stopReason":"end_turn"}`)
		a.expectPrompt("old-1", "/compact now")
	})

	// The agent set its task completed before it had seen the message.
	t.Run("a turn whose task its agent has completed, with the message that waits behind it", func(t *testing.T) {
		rec := running()
		rec.agentClosed = true
		rec.written = []agentlink.Message{{ID: 8, Text: "one more thing", At: turnStart.Add(time.Second)}}
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.chunk("old-1", "agent_message_chunk", "All done.")
		a.ends(`{"stopReason":"end_turn"}`)
		p := a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] one more thing")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 2 })
		a.sync(l)
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|All done."}) || !slices.Equal(rec.has, []int64{8}) {
				t.Errorf("replies %q, messages the agent has %v; want its closing words and message 8", rec.replies, rec.has)
			}
		})
		a.quiet() // given once
	})

	t.Run("one whose task its agent has completed is not carried on when nobody offers it", func(t *testing.T) {
		rec := running()
		rec.agentClosed = true
		a := startAgentWith(t, rec, agentOpts{newer: true})
		a.control(`{"agentrqBridge":"turn"}`)
		a.ready(rec, `{"sessionId":"idle-1"}`)
		a.quiet()
	})

	t.Run("a turn carried on before is taken over with what was written since that prompt", func(t *testing.T) {
		rec := running()
		rec.cut[0].CarryOns, rec.cut[0].CarriedOnAt = 1, turnStart.Add(time.Minute)
		a := offering(t, rec, strings.Replace(offerOf("gone"), agentlink.CutTurn{StartedAt: turnStart}.Token(), rec.cut[0].Token(), 1))
		if !a.told() {
			t.Fatal("the turn was not taken over")
		}
		rec.read(func() {
			if !rec.writtenAfter.Equal(turnStart.Add(time.Minute)) {
				t.Fatalf("read what was written after %v, want the prompt that carried it on", rec.writtenAfter)
			}
		})
	})

	t.Run("messages that cannot be read do not stop it", func(t *testing.T) {
		rec := running()
		shrink(t, &readMost, time.Millisecond)
		rec.writtenErr = errors.New("database unavailable")
		a, _ := takenOver(t, rec)
		a.caughtUp()
		a.ends(`{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
	})

	t.Run("a Stop pressed before the link was there stops the agent", func(t *testing.T) {
		rec := running()
		rec.onAttach = func(agentlink.Link) { go rec.MarkAgentTurn(context.Background(), 42, time.Time{}) }
		shrink(t, &turnOfferWait, 100*time.Millisecond) // the second look
		a, _ := takenOver(t, rec)
		a.expectParams("session/cancel", `{"sessionId":"old-1"}`)
		a.caughtUp()
		a.ends(`{"stopReason":"cancelled"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
	})

	t.Run("an offer repeated on a new socket gets the same answer", func(t *testing.T) {
		a, _ := takenOver(t, running())
		a.control(offerOf("gone"))
		if !a.told() {
			t.Fatal("the same offer was refused the second time")
		}
		a.control(strings.Replace(offerOf("gone"), `"turn":"`, `"turn":"9`, 1))
		if a.told() {
			t.Fatal("another turn was accepted after the fact")
		}
	})
}

// A database that fails for a moment costs a take-over a moment: an error read
// as "no such turn" cancels the agent's work and has it done again.
func TestTakeOverWaitsForTheDatabase(t *testing.T) {
	for _, method := range []string{"AgentSession", "MovableAgentTurns", "TakeOverTurn", "TakeOverTurn's answer", "WrittenSince"} {
		t.Run(method, func(t *testing.T) {
			shrink(t, &readWait, time.Millisecond)
			rec := running()
			rec.failures = map[string]int{method: 3}
			rec.written = []agentlink.Message{{ID: 8, Text: "and this"}}
			a, _ := takenOver(t, rec)
			a.caughtUp()
			a.ends(`{"stopReason":"end_turn"}`)
			a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] and this")
			rec.read(func() {
				if rec.ends(42) != 1 || len(rec.replies) != 0 {
					t.Fatalf("%d footers, replies %q; want the turn to go on", rec.ends(42), rec.replies)
				}
			})
		})
	}

	t.Run("a Stop it could not read of at first", func(t *testing.T) {
		shrink(t, &readWait, time.Millisecond)
		shrink(t, &turnOfferWait, 100*time.Millisecond)
		rec := running()
		rec.failures = map[string]int{"HolderOfTurn": 3}
		rec.onAttach = func(agentlink.Link) { rec.MarkAgentTurn(context.Background(), 42, time.Time{}) }
		a, _ := takenOver(t, rec)
		a.expectParams("session/cancel", `{"sessionId":"old-1"}`)
	})

	t.Run("a Stop read of only once the next turn runs", func(t *testing.T) {
		shrink(t, &turnOfferWait, 50*time.Millisecond)
		rec := running()
		asked, release := make(chan struct{}), make(chan struct{})
		var looks atomic.Int32
		rec.onHolder = func() {
			if looks.Add(1) == 2 { // the look after a while
				close(asked)
				<-release
			}
		}
		a, l := takenOver(t, rec)
		<-asked
		a.caughtUp()
		a.ends(`{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.MarkAgentTurn(context.Background(), 42, time.Time{})
		l.DeliverTask(context.Background(), 42, "next")
		a.expectPrompt("old-1", "next")
		rec.mu.Lock()
		rec.cut = nil // the turn asked about is over
		rec.mu.Unlock()
		close(release)
		a.quiet()
	})

	t.Run("what was written meanwhile goes before what comes by the link", func(t *testing.T) {
		shrink(t, &readWait, time.Millisecond)
		rec := running()
		rec.failures = map[string]int{"WrittenSince": 3}
		rec.written = []agentlink.Message{{ID: 8, Text: "older"}}
		rec.onAttach = func(l agentlink.Link) {
			l.DeliverTask(agentlink.WithMessages(context.Background(), 9), 42, "newer")
		}
		a, _ := takenOver(t, rec)
		a.caughtUp()
		a.ends(`{"stopReason":"end_turn"}`)
		a.answer(a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] older"), `{"stopReason":"end_turn"}`)
		a.expectPrompt("old-1", "newer")
	})

	t.Run("not once another server has taken the turn", func(t *testing.T) {
		shrink(t, &readWait, 20*time.Millisecond)
		rec := running()
		rec.failures = map[string]int{"TakeOverTurn": 1}
		a := offering(t, rec, offerOf("gone"))
		rec.wait(t, func() bool { return rec.failures["TakeOverTurn"] == 0 })
		rec.mu.Lock()
		rec.cut[0].CarryOns++
		rec.mu.Unlock()
		if a.told() {
			t.Fatal("it was taken from the server that has it")
		}
	})

	t.Run("nor while its bridge has no socket here", func(t *testing.T) {
		shrink(t, &readWait, 10*time.Millisecond)
		rec := running()
		rec.failures = map[string]int{"MovableAgentTurns": 1 << 30}
		a := offering(t, rec, offerOf("gone"))
		rec.wait(t, func() bool { return rec.failures["MovableAgentTurns"] < 1<<30 })
		c := connectionOf(a)
		a.drop()
		for c.reaches() {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // a try under way
		rec.mu.Lock()
		rec.failures = nil
		rec.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		rec.read(func() {
			if rec.takeovers != 0 {
				t.Error("taken for a bridge that may be at another server")
			}
		})
		a.resume()
		rec.wait(t, func() bool { return rec.takeovers == 1 })
	})

	t.Run("no longer than the connection stands", func(t *testing.T) {
		rec := running()
		rec.failures = map[string]int{"MovableAgentTurns": 1 << 30}
		a := offering(t, rec, offerOf("gone"))
		rec.wait(t, func() bool { return rec.failures["MovableAgentTurns"] < 1<<30 })
		done := make(chan struct{})
		go func() { a.hub.CloseAll("bye"); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("still reading for a connection that is gone")
		}
		left := 0
		rec.read(func() { left = rec.failures["MovableAgentTurns"] })
		time.Sleep(20 * time.Millisecond)
		rec.read(func() {
			if rec.failures["MovableAgentTurns"] != left {
				t.Error("it reads on")
			}
			if len(rec.replies) != 0 {
				t.Errorf("the task is told %q, though the next connection may take the turn", rec.replies)
			}
		})
	})
}

func connectionOf(a *agent) *connection {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return a.hub.byID[a.connID]
}

// A Stop pressed while the card of a replayed request was looked for: the
// person is not asked it anew.
func TestAStopWhileACardIsLookedFor(t *testing.T) {
	for name, asks := range map[string]string{
		"approval": `{"jsonrpc":"2.0","id":"1:5","method":"session/request_permission",` + askLs,
		"question": `{"jsonrpc":"2.0","id":"1:5","method":"elicitation/create","params":{"mode":"form","sessionId":"old-1","message":"Which?","requestedSchema":{"type":"object","properties":{}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := running()
			rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: "pending"}}}
			rec.onLookedFor = func() { rec.link(t).CancelTask(context.Background(), 42) }
			a, _ := takenOver(t, rec)
			a.write(asks)
			for {
				if m := a.next(); m.Method == "" {
					if got := string(m.Result); !strings.Contains(got, "cancel") {
						t.Fatalf("answered %s", got)
					}
					break
				}
			}
			rec.read(func() {
				if len(rec.permissions) != 0 || len(rec.questions) != 0 {
					t.Errorf("asked anew: %v, %v", rec.permissions, rec.questions)
				}
				if name == "approval" && !slices.Contains(rec.callStatus, "7|cancelled") {
					t.Errorf("the row was moved %q", rec.callStatus)
				}
			})
		})
	}
}

func TestTakeOverRefused(t *testing.T) {
	for name, c := range map[string]struct {
		offer func(string) string
		rec   func(*recorder)
	}{
		"another workspace's or account's task": {rec: func(r *recorder) { r.kept = nil }},
		"another session":                       {offer: func(o string) string { return strings.Replace(o, "old-1", "old-2", 1) }},
		"another turn":                          {offer: func(o string) string { return strings.Replace(o, `"turn":"`, `"turn":"9`, 1) }},
		"no session named":                      {offer: func(o string) string { return strings.Replace(o, "old-1", "", 1) }},
		"a task id that is none":                {offer: func(o string) string { return strings.Replace(o, b62(42), "no-task", 1) }},
		"a turn another connection took first":  {rec: func(r *recorder) { r.taken = true }},
		"a task a person took from the agent":   {rec: func(r *recorder) { r.unmovable = true }},
	} {
		t.Run(name, func(t *testing.T) {
			rec, offer := running(), offerOf("gone")
			if c.rec != nil {
				c.rec(rec)
			}
			if c.offer != nil {
				offer = c.offer(offer)
			}
			a := offering(t, rec, offer)
			if a.told() {
				t.Fatal("the turn was taken over")
			}
			a.expect("session/new") // and it starts as any connection does
			rec.read(func() {
				if rec.takeovers != 0 || len(rec.links) != 0 {
					t.Fatalf("%d take-overs, links %v; want neither", rec.takeovers, rec.links)
				}
			})
		})
	}

	t.Run("one that could not be read for long is, and the task is told", func(t *testing.T) {
		shrink(t, &readWait, time.Millisecond)
		shrink(t, &readMost, 20*time.Millisecond)
		for _, method := range []string{"AgentSession", "MovableAgentTurns", "TakeOverTurn"} {
			rec := running()
			rec.failures = map[string]int{method: 1 << 30}
			a := offering(t, rec, offerOf("gone"))
			if a.told() {
				t.Fatalf("%s fails: the turn was taken over", method)
			}
			a.expect("session/new")
			rec.wait(t, func() bool { return slices.Contains(rec.replies, "42|"+noteTurnUnread) })
		}
	})

	t.Run("a refused turn is carried on", func(t *testing.T) {
		rec := running()
		a := offering(t, rec, strings.Replace(offerOf("gone"), "old-1", "old-2", 1))
		if a.told() {
			t.Fatal("the turn was taken over")
		}
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carriesOn)
		rec.read(func() {
			if !slices.Equal(rec.cutClosed, []int64{42}) {
				t.Fatalf("closed the cards of %v, want task 42's", rec.cutClosed)
			}
		})
	})

	t.Run("an agent that keeps no sessions has no turn to take", func(t *testing.T) {
		a := startAgentWith(t, running(), agentOpts{newer: true})
		a.control(offerOf("gone"))
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentInfo":{"name":"example-agent"}}`)
		if a.told() {
			t.Fatal("the turn was taken over")
		}
	})

	t.Run("a bridge that never says is not waited for, and refused after", func(t *testing.T) {
		shrink(t, &turnOfferWait, 20*time.Millisecond)
		a := startAgentWith(t, running(), agentOpts{newer: true})
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.expect("session/new")
		a.control(offerOf("gone"))
		if a.told() {
			t.Fatal("an offer was taken after the connection had gone on")
		}
	})
}

// A connection may end at any step of a take-over.
func TestTakeOverCutShort(t *testing.T) {
	bare := func(ctx context.Context) *engineV1 {
		c := newConnection("A", 100, "user-1", bridgeMeta{})
		c.takesOver = true
		return &engineV1{c: c, ctx: ctx, lim: currentLimits(), offers: make(chan control, 1), updates: make(chan update), sessions: newSessionSet(),
			ws: running(), caps: agentCapabilities{LoadSession: true}, agent: agentlink.IdentityReport{Name: "example-agent"}}
	}
	offer, _ := decodeControl([]byte(offerOf("gone")))

	t.Run("before the bridge says", func(t *testing.T) {
		e := bare(context.Background())
		e.c.End(errGraceExpired)
		if e.takeOver() {
			t.Fatal("took a turn nobody offered")
		}
	})

	t.Run("as the turn is taken", func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		stop()
		if _, err := bare(ctx).claim(offer); !errors.Is(err, errPeerClosed) {
			t.Fatalf("claim returned %v, want %v", err, errPeerClosed)
		}
	})

	t.Run("before the answer is waited for", func(t *testing.T) {
		p := newPeer(func([]byte) error { return nil }, nil)
		p.close(errPeerClosed, nil)
		if err := p.adopt()(context.Background(), nil); !errors.Is(err, errPeerClosed) {
			t.Fatalf("the answer is %v, want %v", err, errPeerClosed)
		}
	})

	t.Run("before the bridge is told", func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		stop()
		bare(ctx).runTaken(delivery{taken: &takenTurn{ready: make(chan struct{})}}) // would panic on the nil session if it went on
	})

	t.Run("a request read after the end is refused", func(t *testing.T) {
		e := bare(context.Background())
		e.cause = errGraceExpired
		if _, err := e.request(context.Background(), methodRequestPermission, nil); err == nil {
			t.Fatal("the request was put to the human")
		}
	})

	t.Run("an offer repeated before the first is looked at waits for its answer", func(t *testing.T) {
		e := bare(context.Background())
		e.offerFrom(offer)
		e.offerFrom(offer)
		if len(e.offers) != 1 {
			t.Fatalf("%d offers wait, want 1", len(e.offers))
		}
	})

	t.Run("a Stop looked for once the turn is over stops nothing", func(t *testing.T) {
		bare(context.Background()).heedStop(&takenTurn{s: &session{}}) // would panic with no link
	})

	t.Run("word of a replay with none running is ignored", func(t *testing.T) {
		bare(context.Background()).caughtUp()
	})
}

func TestIsCommand(t *testing.T) {
	e := &engineV1{sessions: newSessionSet()}
	if e.isCommand(42, "/compact") {
		t.Error("a command of an agent that advertised none")
	}
	e.commands = &agentlink.CommandsReport{Commands: []agentlink.Command{{Name: "compact"}}}
	for text, want := range map[string]bool{"/compact": true, "/compact now": true, "/other": false, "/": false, "/ compact": false, "compact": false, "/compactor": false} {
		if got := e.isCommand(42, text); got != want {
			t.Errorf("isCommand(%q) = %v, want %v", text, got, want)
		}
	}
	// An agent that advertises none still has AgentRQ's own.
	e.commands = nil
	e.caps.Auth.Logout = json.RawMessage("{}")
	if !e.isCommand(42, "/logout") || e.isCommand(42, "/mode") {
		t.Error("want /logout alone, for an agent that can log out")
	}
}

func TestTakenRequests(t *testing.T) {
	ask := `{"jsonrpc":"2.0","id":"1:5","method":"session/request_permission",` + askLs
	for name, c := range map[string]struct {
		verdict, option, status string
	}{
		"an approval given meanwhile is the answer": {"allow", "yes", "allowed"},
		"and so is a refusal":                       {"deny", "no", "denied"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := running()
			rec.openRequest, rec.heldVerdict = "acp1:gone:old-1:c9", c.verdict
			rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: "pending"}}}
			a, _ := takenOver(t, rec)
			a.write(ask)
			if m := a.next(); string(m.ID) != `"1:5"` || !strings.Contains(string(m.Result), `"optionId":"`+c.option+`"`) {
				t.Fatalf("answered %s %s, want %s", m.ID, m.Result, c.option)
			}
			rec.read(func() {
				if len(rec.permissions) != 0 || len(rec.toolCalls) != 0 || !slices.Equal(rec.callStatus, []string{"7|" + c.status}) || !slices.Equal(rec.keysAsked, []string{"old-1:c9"}) {
					t.Fatalf("asked %+v, recorded %+v, moved %q, looked for %q", rec.permissions, rec.toolCalls, rec.callStatus, rec.keysAsked)
				}
			})
		})
	}

	t.Run("a card still open goes on under its own id", func(t *testing.T) {
		rec := running()
		rec.openRequest = "acp1:gone:old-1:c9"
		rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: "pending"}}}
		a, l := takenOver(t, rec)
		a.write(ask)
		a.caughtUp() // the bridge does not wait for the request to be read
		rec.wait(t, func() bool { return len(rec.takenAsks) == 1 })
		rec.read(func() {
			if rec.takenAsks[0].ToolCallRowID != 7 || rec.takenAsks[0].Answered || len(rec.permissions) != 0 {
				t.Fatalf("looked for %+v and asked %+v; want the row it has, and no second card", rec.takenAsks, rec.permissions)
			}
		})
		if !l.DeliverVerdict(context.Background(), openCard(rec), "allow") {
			t.Fatal("the answer to the open card reached nobody")
		}
		if m := a.next(); !strings.Contains(string(m.Result), `"yes"`) {
			t.Fatalf("answered %s", m.Result)
		}
	})

	t.Run("a request made after the replay looks for no card", func(t *testing.T) {
		rec := running()
		rec.openRequest, rec.heldVerdict = "acp1:gone:old-1:c9", "allow"
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.write(ask)
		if p := rec.permissionRequests(t, 1)[0]; !strings.HasPrefix(p.RequestID, l.ID()+".") || !strings.HasSuffix(p.RequestID, ":old-1:c9") {
			t.Fatalf("asked as %q, want an id of its own", p.RequestID)
		}
	})

	question := `{"jsonrpc":"2.0","id":"1:6","method":"elicitation/create","params":{"sessionId":"old-1","mode":"form","message":"Which?","requestedSchema":{"type":"object"}}}`
	t.Run("a question answered meanwhile is not asked again", func(t *testing.T) {
		rec := running()
		rec.openQuestion = &agentlink.TakenQuestion{ID: "q1", Answer: &agentlink.Answer{Action: "accept", Content: map[string]any{"a": "b"}}}
		a, _ := takenOver(t, rec)
		a.write(question)
		if m := a.next(); string(m.Result) != `{"action":"accept","content":{"a":"b"}}` {
			t.Fatalf("answered %s", m.Result)
		}
	})

	t.Run("one still open is waited on, on its card", func(t *testing.T) {
		rec := running()
		rec.openQuestion = &agentlink.TakenQuestion{ID: "q1"}
		rec.ask = func(context.Context, agentlink.Question) (agentlink.Answer, error) {
			return agentlink.Answer{Action: "decline"}, nil
		}
		a, _ := takenOver(t, rec)
		a.write(question)
		if m := a.next(); string(m.Result) != `{"action":"decline"}` {
			t.Fatalf("answered %s", m.Result)
		}
		rec.read(func() {
			if len(rec.questions) != 1 || rec.questions[0].q.Card != rec.openQuestion {
				t.Fatalf("asked %+v, want it on the open card", rec.questions)
			}
		})
	})
}

// askingMidTurn is an agent in the middle of task 42's turn, waiting on a permission.
func askingMidTurn(t *testing.T, rec *recorder, newer bool) *agent {
	t.Helper()
	a := startAgentWith(t, rec, agentOpts{newer: newer})
	if newer {
		a.control(`{"agentrqBridge":"turn"}`)
	}
	l := a.ready(rec, `{"sessionId":"old-1"}`)
	l.DeliverTask(context.Background(), 42, "go")
	a.expect("session/prompt")
	a.write(`{"jsonrpc":"2.0","id":5,"method":"session/request_permission",` + askLs)
	rec.permissionRequests(t, 1)
	return a
}

func (r *recorder) gone(t *testing.T) {
	t.Helper()
	r.wait(t, func() bool { return len(r.detached) == 1 })
}

func TestTurnLeftToAnotherConnection(t *testing.T) {
	takenElsewhere := func(r *recorder) { r.cut[0].CarryOns++ }
	endedElsewhere := func(r *recorder) { r.cut = nil }
	for name, c := range map[string]struct {
		older bool
		end   func(*Hub)
		mark  func(*recorder)
		left  bool
		moves bool // recorded as cut off by its server
	}{
		"a server going away":                      {end: func(h *Hub) { h.CloseAll("bye") }, left: true, moves: true},
		"an account moving":                        {end: func(h *Hub) { h.CloseAccount("user-1", "moved") }, left: true, moves: true},
		"a bridge started over":                    {end: endAll(errReplaced), left: true},
		"an older bridge's turn is cut as ever":    {end: func(h *Hub) { h.CloseAll("bye") }, older: true},
		"a bridge lost for good":                   {end: endAll(errGraceExpired)},
		"a member removed":                         {end: endAll(errAccessEnded)},
		"one lost here whose turn another took":    {end: endAll(errGraceExpired), mark: takenElsewhere, left: true},
		"one lost here whose turn ended elsewhere": {end: endAll(errGraceExpired), mark: endedElsewhere, left: true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{}
			a := askingMidTurn(t, rec, !c.older)
			if c.mark != nil {
				rec.read(func() { c.mark(rec) })
			}
			c.end(a.hub)
			rec.gone(t)
			rec.read(func() {
				quiet := len(rec.replies) == 0 && rec.ends(42) == 0 && len(rec.closed) == 0 && slices.Equal(rec.left, []int64{42})
				if quiet != c.left {
					t.Fatalf("left quietly: %v, want %v (replies %q, footers %d, cards closed %q, left %v)", quiet, c.left, rec.replies, rec.ends(42), rec.closed, rec.left)
				}
				if moves := slices.Equal(rec.moved, []int64{42}); moves != c.moves {
					t.Errorf("recorded as moving: %v, want %v", rec.moved, c.moves)
				}
			})
		})
	}

	t.Run("an older bridge's turn is told of the restart", func(t *testing.T) {
		rec := &recorder{}
		a := askingMidTurn(t, rec, false)
		a.hub.CloseAll("bye")
		rec.gone(t)
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|" + noteRestarted}) || rec.ends(42) != 1 {
				t.Fatalf("replies %q, footers %d; want the restart, and its end", rec.replies, rec.ends(42))
			}
		})
	})

	// Its footer ends here and no note says why, so what does is recorded.
	t.Run("an older bridge's turn is recorded as the account moves", func(t *testing.T) {
		rec := &recorder{}
		a := askingMidTurn(t, rec, false)
		a.hub.CloseAccount("user-1", "moved")
		rec.gone(t)
		rec.read(func() {
			if len(rec.replies) != 0 || rec.ends(42) != 1 || !slices.Equal(rec.moved, []int64{42}) {
				t.Fatalf("replies %q, footers %d, moved %v; want its end, and the move on record", rec.replies, rec.ends(42), rec.moved)
			}
		})
	})

	t.Run("a turn stopped here ends here", func(t *testing.T) {
		rec := &recorder{}
		a := askingMidTurn(t, rec, true)
		rec.MarkAgentTurn(context.Background(), 42, time.Time{})
		rec.link(t).CancelTask(context.Background(), 42)
		a.hub.CloseAll("bye")
		rec.gone(t)
		rec.read(func() {
			if rec.ends(42) != 1 || len(rec.left) != 0 {
				t.Fatalf("%d footers, left %v; want its end", rec.ends(42), rec.left)
			}
		})
	})

	t.Run("an answer that comes once another has the turn is not posted", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{newer: true})
		a.control(`{"agentrqBridge":"turn"}`)
		l := a.ready(rec, `{"sessionId":"old-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		rec.read(func() { takenElsewhere(rec) })
		a.chunk("old-1", "agent_message_chunk", "Done.")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return len(rec.left) == 1 })
		rec.read(func() {
			if len(rec.replies) != 0 || rec.ends(42) != 0 {
				t.Fatalf("posted %q and %d footers, want neither", rec.replies, rec.ends(42))
			}
		})
	})

	t.Run("a bridge back on a new connection takes its turn from the older one here", func(t *testing.T) {
		rec := &recorder{}
		a := askingMidTurn(t, rec, true)
		var offer string
		rec.read(func() {
			offer = strings.Replace(offerOf(a.connID), agentlink.CutTurn{StartedAt: turnStart}.Token(), rec.cut[0].Token(), 1)
		})
		a.drop()
		b := a.again()
		b.control(offer)
		b.answer(b.expect("initialize"), string(fixture(t, "initialize.response.json")))
		if !b.told() {
			t.Fatal("the turn was not taken from the older connection")
		}
		rec.read(func() {
			if len(rec.detached) != 1 || len(rec.replies) != 0 || rec.ends(42) != 0 || len(rec.closed) != 0 || len(rec.links) != 2 {
				t.Fatalf("detached %v, replies %q, closed %q, links %d; want the older one gone without a word", rec.detached, rec.replies, rec.closed, len(rec.links))
			}
		})
	})
}

// endAll ends every connection of a hub for one reason.
func endAll(why error) func(*Hub) {
	return func(h *Hub) {
		h.mu.Lock()
		var all []*connection
		for _, c := range h.byID {
			all = append(all, c)
		}
		h.mu.Unlock()
		for _, c := range all {
			c.End(why)
		}
	}
}

func TestTaskIDOf(t *testing.T) {
	for in, want := range map[string]int64{b62(42): 42, "": 0, "no-task": 0, "zzzzzzzzzzzz": 0, "ZZZZZZZZZZZ": 0, "é": 0} {
		if got := taskIDOf(in); got != want {
			t.Errorf("taskIDOf(%q) = %d, want %d", in, got, want)
		}
	}
}

// openCard is the request of the card rec has open, as the workspace holds it.
func openCard(rec *recorder) agentlink.PermissionRequest {
	var p agentlink.PermissionRequest
	rec.read(func() {
		p = rec.takenAsks[0]
		p.RequestID = rec.openRequest
	})
	return p
}

// Whoever else is attached carries on what a removed member's agent was doing.
func TestARemovedMembersTurnIsToldToTheOthers(t *testing.T) {
	rec := &recorder{}
	a := askingMidTurn(t, rec, true)
	held, ok := a.hub.lookup(a.connID, 100, "user-1", "")
	if !ok {
		t.Fatal("no connection")
	}
	other, err := a.hub.admit(100, "user-1", "t", bridgeMeta{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.End(errReplaced)
	told := make(chan []agentlink.CutTurn, 1)
	other.OnLost(func(turns []agentlink.CutTurn) { told <- turns })
	held.End(errAccessEnded)
	select {
	case turns := <-told:
		if len(turns) != 1 || turns[0].TaskID != 42 {
			t.Errorf("told of %+v", turns)
		}
	case <-time.After(5 * time.Second):
		t.Error("told nobody")
	}
}
