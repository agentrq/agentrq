// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// An answer given while the line is down is looked at again before it is sent,
// and the workspace hears once that the agent's side has it.
func TestAnAnswerIsLookedAtAgainAsTheLineIsBack(t *testing.T) {
	const askRun = `{"sessionId":"sess-1","toolCall":{"toolCallId":"c9","title":"ls","kind":"execute","rawInput":{"cmd":"ls"}},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Deny","kind":"reject_once"}]}`
	for name, c := range map[string]struct{ given, stands, want string }{
		"stands":                {"allow", "", `{"outcome":{"outcome":"selected","optionId":"yes"}}`},
		"stands, says so":       {"allow", "allow", `{"outcome":{"outcome":"selected","optionId":"yes"}}`},
		"counts no more":        {"allow", "deny", `{"outcome":{"outcome":"selected","optionId":"no"}}`},
		"a no is never changed": {"deny", "allow", `{"outcome":{"outcome":"selected","optionId":"no"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec, a, l := midTurn(t, agentOpts{})
			a.request(7, methodRequestPermission, askRun)
			asked := rec.permissionRequests(t, 1)[0]
			reaches := l.(interface{ Reaches() bool }).Reaches
			if !reaches() {
				t.Fatal("does not reach an agent on line")
			}
			a.drop()
			waitFor(t, func() bool { return !reaches() })
			if !l.DeliverVerdict(context.Background(), asked, c.given) {
				t.Fatal("the answer was not taken")
			}
			waitFor(t, func() bool {
				a.hub.mu.Lock()
				conn := a.hub.byID[a.connID]
				a.hub.mu.Unlock()
				conn.mu.Lock()
				defer conn.mu.Unlock()
				return len(conn.sent.standing(0)) == 1
			})
			rec.read(func() { rec.stands = c.stands })
			a.resume()
			if got := a.answerTo(7); string(got.Result) != c.want {
				t.Fatalf("the agent was answered %s, want %s", got.Result, c.want)
			}
			go func() { _, _, _ = a.ws.ReadMessage() }() // answers the ping that follows it
			rec.wait(t, func() bool { return slices.Equal(rec.hasAnswer, []string{asked.RequestID}) })
		})
	}
}

func TestAQuestionsAnswerIsLookedAtAgain(t *testing.T) {
	rec := &recorder{}
	e := &engineV1{ws: rec, linkID: "acp1:x", ctx: context.Background()}
	s, ok := e.elicited(agentlink.Answer{Action: "accept", Content: map[string]any{"a": "b"}, ID: "q1"}).(standing)
	if !ok || string(encodeReply([]byte("1"), s.now(context.Background()), nil)) != `{"jsonrpc":"2.0","id":1,"result":{"action":"accept","content":{"a":"b"}}}` {
		t.Fatalf("answered %+v, want the person's", s)
	}
	rec.stands = "cancel"
	if got := string(encodeReply([]byte("1"), s.now(context.Background()), nil)); got != `{"jsonrpc":"2.0","id":1,"result":{"action":"cancel"}}` {
		t.Fatalf("answered %s, want it cancelled", got)
	}
	if s.had(); !slices.Equal(rec.hasAnswer, []string{"q1"}) {
		t.Fatalf("the agent is said to have %v", rec.hasAnswer)
	}

	// Where nothing can be sent again, it goes as any other answer.
	var sent string
	p := &peer{send: func(f []byte) error { sent = string(f); return nil }}
	if p.reply([]byte("1"), s, nil); sent != `{"jsonrpc":"2.0","id":1,"result":{"action":"accept","content":{"a":"b"}}}` {
		t.Fatalf("sent %s", sent)
	}
}

// An answer settled while the line was down, and on its way out only once the
// line is back, is looked at again too: that resume had not seen it.
func TestAnAnswerSettledBeforeTheLineWasBackIsLookedAtAgain(t *testing.T) {
	for name, back := range map[string]bool{"the line never dropped": false, "the line came back": true} {
		t.Run(name, func(t *testing.T) {
			settled, goOut := make(chan bool), make(chan bool)
			rec, a, _ := midTurn(t, agentOpts{})
			rec.read(func() {
				rec.ask = func(context.Context, agentlink.Question) (agentlink.Answer, error) {
					close(settled)
					<-goOut
					return agentlink.Answer{Action: "accept", ID: "q1"}, nil
				}
			})
			a.request(7, methodElicitationCreate, `{"sessionId":"sess-1","mode":"form","message":"Which?","requestedSchema":{"type":"object","properties":{}}}`)
			<-settled
			want := `{"action":"accept"}`
			if back {
				a.drop()
				rec.read(func() { rec.stands = "cancel" }) // as its task is deleted
				a.resume()
				want = `{"action":"cancel"}`
			}
			close(goOut)
			if got := a.answerTo(7); string(got.Result) != want {
				t.Fatalf("the agent was answered %s, want %s", got.Result, want)
			}
		})
	}
}

// The bridge may come back again while an answer is looked at.
func TestAnAnswerIsLookedAtForEveryReturn(t *testing.T) {
	c := newConnection("A", 100, "user-1", bridgeMeta{})
	since, asked := c.Resumes(), 0
	_ = c.renew(0)
	_ = c.SendAnswer(since, []byte("yes"), func(context.Context) []byte {
		if asked++; asked == 1 {
			_ = c.renew(0)
			return []byte("yes")
		}
		return []byte("no")
	}, func() {})
	if got, _ := c.sent.after(0); len(got) != 1 || string(got[0].frame) != "no" || asked != 2 {
		t.Fatalf("asked %d times and sends %d frames, want the no after two", asked, len(got))
	}
}

// A call refused after it was allowed is no longer marked as allowed.
func TestACallThatIsRefusedAfterAll(t *testing.T) {
	c := newConnection("A", 100, "user-1", bridgeMeta{})
	had := make(chan struct{}, 2)
	_ = c.SendAnswer(0, []byte("yes!"), func(context.Context) []byte { return []byte("no") }, func() { had <- struct{}{} })
	_ = c.Send([]byte("more"))
	c.renew(0)
	if got, _ := c.sent.after(0); string(got[0].frame) != "no" || c.sent.bytes != len("nomore") {
		t.Fatalf("kept %q in %d bytes, want the no", got[0].frame, c.sent.bytes)
	}
	c.sent.ack(1)
	c.sent.has(2)
	<-had
	c.renew(0)
	select {
	case <-had:
		t.Fatal("told twice")
	default:
	}
	if c.sent.bytes != len("more") {
		t.Fatalf("%d bytes are kept, want only the frame not received", c.sent.bytes)
	}
}

// An answer's arrival is told though too much was sent since to resume.
func TestAnAnswerArrivesAfterTheRingOverflowed(t *testing.T) {
	r := newRing()
	had := make(chan struct{}, 1)
	r.push(&kept{frame: []byte("yes"), had: func() { had <- struct{}{} }})
	for _, f := range frames(replayMaxFrames + 1) {
		r.push(&kept{frame: f})
	}
	if !r.broken {
		t.Fatal("it did not overflow")
	}
	r.has(1)
	select {
	case <-had:
	case <-time.After(3 * time.Second):
		t.Fatal("nobody was told")
	}
}

// A bridge that is back does not wait for a database that is not: its answers
// are looked at within one deadline, and its grace is over meanwhile.
func TestAnswersAreLookedAtWithinADeadline(t *testing.T) {
	shrink(t, &renewWithin, 60*time.Millisecond)
	shrink(t, &graceWindow, 30*time.Millisecond)
	srvWS, _ := socketPair(t)
	c := newConnection("A", 100, "user-1", bridgeMeta{})
	c.mu.Lock()
	c.ws, c.out = srvWS, make(chan outgoing, 1)
	c.detachLocked(errNewSocket)
	c.mu.Unlock()
	for range 5 {
		_ = c.SendAnswer(0, []byte("yes"), func(ctx context.Context) []byte { <-ctx.Done(); return []byte("no") }, func() {})
	}
	start := time.Now()
	if err := c.renew(0); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("it took %v", took)
	}
	select {
	case <-c.Done():
		t.Fatalf("the connection ended with %v while its bridge was back", c.Err())
	default:
	}
	if got, _ := c.sent.after(0); string(got[4].frame) != "no" {
		t.Fatalf("sends %q", got[4].frame)
	}
	c.End(errBridgeBye)

	// What is asked may panic: the connection ends, and holds up nobody.
	c = newConnection("B", 100, "user-1", bridgeMeta{})
	_ = c.SendAnswer(0, []byte("yes"), func(context.Context) []byte { panic("boom") }, func() {})
	if err := c.attach(nil, 0, true); !errors.Is(err, errPeerClosed) {
		t.Fatalf("attached: %v", err)
	}
}

// withdrawing answers a request just after the agent withdrew it.
type withdrawing struct {
	p    *peer
	left func()
}

func (w *withdrawing) request(context.Context, string, json.RawMessage) (any, *rpcError) {
	w.p.receive([]byte(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":7}}`))
	return standing{result: "yes", left: w.left}, nil
}

func (w *withdrawing) notification(string, json.RawMessage) {}

// The workspace is told of an answer that its agent withdrew the request of.
func TestARequestWithdrawnAsItIsAnswered(t *testing.T) {
	var sent string
	left := 0
	w := &withdrawing{left: func() { left++ }}
	p := newPeer(func(f []byte) error { sent = string(f); return nil }, w)
	w.p = p
	p.receive([]byte(`{"jsonrpc":"2.0","id":7,"method":"x"}`))
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.served) == 0 })
	if left != 1 || sent != `{"jsonrpc":"2.0","id":7,"error":{"code":-32800,"message":"request cancelled"}}` {
		t.Fatalf("told %d times, sent %s", left, sent)
	}
}

func TestAnAnswerWhoseRequestWasWithdrawn(t *testing.T) {
	rec := &recorder{}
	e := &engineV1{ws: rec, linkID: "acp1:x", ctx: context.Background()}
	e.elicited(agentlink.Answer{Action: "accept", ID: "q1"}).(standing).left()
	e.answered(nil, "r1", requestPermissionRequest{}, "", permissionOutcome{}).left()
	if want := []string{"q1", "r1"}; !slices.Equal(rec.leftRequests, want) {
		t.Fatalf("told of %q, want %q", rec.leftRequests, want)
	}
}

// The arrival of a request's "cancelled" is not that of the answer to the next
// one under its id.
func TestACancelledRequestConfirmsNoAnswer(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	request := `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"ls"},"options":[{"optionId":"approved","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}`
	a.request(5, methodRequestPermission, request)
	asked := rec.permissionRequests(t, 1)[0]
	a.request(6, methodRequestPermission, request)
	a.answerTo(5)
	asked.AnswerID = "answer:2"
	if !l.DeliverVerdict(context.Background(), asked, "allow") {
		t.Fatal("not delivered")
	}
	a.answerTo(6)
	go func() { _, _, _ = a.ws.ReadMessage() }() // answers the ping that follows it
	rec.wait(t, func() bool { return slices.Equal(rec.hasAnswer, []string{"answer:2"}) })
	if l.DeliverVerdict(context.Background(), asked, "allow") {
		t.Fatal("delivered twice")
	}
}

// A verdict that comes just as its request ends is the answer, or is left when
// the agent withdrew: never one that its card alone knows of.
func TestAVerdictAsItsRequestEnds(t *testing.T) {
	request := `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"ls"},"options":[{"optionId":"approved","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}`
	for range 40 {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		asked := rec.permissionRequests(t, 1)[0]
		asked.AnswerID = "answer:1"
		given := make(chan bool)
		go func() { given <- l.DeliverVerdict(context.Background(), asked, "allow") }()
		a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":5}}`)
		go func() { // answers the ping that follows an answer
			for {
				if _, _, err := a.ws.ReadMessage(); err != nil {
					return
				}
			}
		}()
		if <-given {
			rec.wait(t, func() bool {
				return slices.Contains(rec.leftRequests, "answer:1") || slices.Contains(rec.hasAnswer, "answer:1")
			})
		} else {
			rec.wait(t, func() bool { return slices.Contains(rec.closed, asked.RequestID) })
		}
	}
}

// Both at once, for certain: the verdict is there before the wait begins.
func TestAVerdictAtTheVeryMomentItsRequestEnds(t *testing.T) {
	request := `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"ls"},"options":[{"optionId":"approved","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}`
	was := defaultPermissionWait
	t.Cleanup(func() { defaultPermissionWait = was })
	for _, withdrawn := range []bool{false, true} {
		if defaultPermissionWait = was; !withdrawn {
			defaultPermissionWait = time.Nanosecond
		}
		for range 30 { // which of the two the engine sees first is a coin's toss
			rec, a, l := midTurn(t, agentOpts{})
			given, asked, ended := make(chan bool, 1), make(chan bool), make(chan bool)
			rec.onPermission = func(p agentlink.PermissionRequest) {
				close(asked)
				<-ended
				p.AnswerID = "answer:1"
				given <- l.DeliverVerdict(context.Background(), p, "allow")
			}
			a.request(5, methodRequestPermission, request)
			<-asked
			if withdrawn {
				a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":5}}`)
				time.Sleep(5 * time.Millisecond)
			}
			close(ended)
			go func() { // answers the ping that follows an answer
				for {
					if _, _, err := a.ws.ReadMessage(); err != nil {
						return
					}
				}
			}()
			if !<-given {
				t.Fatal("nobody took the verdict")
			}
			rec.wait(t, func() bool {
				return slices.Contains(rec.leftRequests, "answer:1") || slices.Contains(rec.hasAnswer, "answer:1")
			})
			if len(rec.closedRequests()) != 0 {
				t.Fatal("the card was closed over its answer")
			}
		}
	}
}
