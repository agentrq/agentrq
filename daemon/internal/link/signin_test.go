// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// askSignIn sends one sign-in op and returns the reply to it, of either op.
func askSignIn(t *testing.T, b *fakeBackend, id string, op wire.Op, body string) wire.Control {
	t.Helper()
	f, err := wire.ControlFrame(wire.Control{ID: id, Op: op, Body: json.RawMessage(body)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	var reply *wire.Control
	waitFor(t, func() bool {
		for _, r := range append(b.controls(t, wire.OpAgentSignIn), b.controls(t, wire.OpError)...) {
			if r.ID == id {
				reply = &r
				return true
			}
		}
		return false
	}, "no reply to "+string(op))
	return *reply
}

func TestTheHelloSaysAgentSignIn(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "no hello")
	var hello wire.Hello
	if err := json.Unmarshal(b.controls(t, wire.OpHello)[0].Body, &hello); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hello.Capabilities, wire.CapabilityAgentSignIn) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityAgentSignIn)
	}
}

// Listing asks for the profile's own answer; saving keeps the key for that
// profile and answers with the ways as they now stand; a refusal says why.
func TestAgentSignInIsListedAndAKeySaved(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	saved := false
	var gotProfile string
	lists := 0
	h.link.ListAgentSignIn = func(_ context.Context, profile, agent string) wire.AgentSignIn {
		lists++
		gotProfile = profile
		return wire.AgentSignIn{Agent: agent, Listed: true, Ways: []wire.SignInWay{{Method: "gemini-api-key", Kind: wire.SignInKey, Saved: saved}}}
	}
	h.link.SaveAgentKey = func(_ context.Context, profile string, req wire.SaveAgentKey) (wire.AgentSignIn, error) {
		if req.Key == "bad" {
			return wire.AgentSignIn{}, errors.New("supervisor: not a key this agent reads")
		}
		saved = req.Key != ""
		return wire.AgentSignIn{Agent: req.Agent, Listed: true, Ways: []wire.SignInWay{{Method: req.Method, Kind: wire.SignInKey, Saved: saved}}}, nil
	}

	r := askSignIn(t, b, "s1", wire.OpListAgentSignIn, `{"agent":"antigravity-acp"}`)
	var got wire.AgentSignIn
	if err := json.Unmarshal(r.Body, &got); err != nil || r.Op != wire.OpAgentSignIn || got.Agent != "antigravity-acp" || gotProfile != "work" || got.Ways[0].Saved {
		t.Fatalf("list = %s %+v (profile %q), %v", r.Op, got, gotProfile, err)
	}
	r = askSignIn(t, b, "s2", wire.OpSaveAgentKey, `{"agent":"antigravity-acp","method":"gemini-api-key","key":"AIza"}`)
	if err := json.Unmarshal(r.Body, &got); err != nil || r.Op != wire.OpAgentSignIn || !got.Ways[0].Saved {
		t.Fatalf("save = %s %+v, %v", r.Op, got, err)
	}
	// The save's own answer: asking again would start the agent a second time.
	if lists != 1 {
		t.Errorf("listed %d times, want once, for the list alone", lists)
	}
	r = askSignIn(t, b, "s3", wire.OpSaveAgentKey, `{"agent":"antigravity-acp","method":"gemini-api-key","key":"bad"}`)
	if r.Op != wire.OpError || string(r.Body) != `{"error":"not a key this agent reads"}` {
		t.Errorf("refusal = %s %s", r.Op, r.Body)
	}
	for id, op := range map[string]wire.Op{"s4": wire.OpSaveAgentKey, "s5": wire.OpListAgentSignIn} {
		if r := askSignIn(t, b, id, op, `[]`); r.Op != wire.OpError {
			t.Errorf("%s unreadable = %s %s", op, r.Op, r.Body)
		}
	}
}

// Nothing injected: the supervisor's own, which keeps no key without a folder.
func TestAgentSignInDefaultsToTheSupervisors(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	if r := askSignIn(t, b, "s1", wire.OpSaveAgentKey, `{"agent":"antigravity-acp","method":"gemini-api-key"}`); r.Op != wire.OpError {
		t.Errorf("removing with no keys folder = %s %s", r.Op, r.Body)
	}
}
