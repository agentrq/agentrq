// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"testing"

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

// A call refused after it was allowed is no longer marked as allowed.
func TestACallThatIsRefusedAfterAll(t *testing.T) {
	c := newConnection("A", 100, "user-1", bridgeMeta{})
	had := make(chan struct{}, 2)
	_ = c.SendAnswer([]byte("yes!"), func(context.Context) []byte { return []byte("no") }, func() { had <- struct{}{} })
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
