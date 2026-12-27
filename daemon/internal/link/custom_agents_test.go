// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// useAgentsFile points the supervisor at a fresh folder for one test, and
// answers the file of the profile start links as.
func useAgentsFile(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agents")
	supervisor.SetCustomAgentsDir(dir)
	t.Cleanup(func() { supervisor.SetCustomAgentsDir("") })
	return filepath.Join(dir, "work.json")
}

// askCustomAgents sends one custom-agent op and returns the reply to it.
func askCustomAgents(t *testing.T, b *fakeBackend, id string, op wire.Op, body any) wire.CustomAgentsList {
	t.Helper()
	c := wire.Control{ID: id, Op: op}
	if body != nil {
		c.Body = mustJSON(body)
	}
	f, err := wire.ControlFrame(c)
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	var reply *wire.Control
	waitFor(t, func() bool {
		for _, r := range b.controls(t, wire.OpCustomAgents) {
			if r.ID == id {
				reply = &r
				return true
			}
		}
		return false
	}, "no reply to "+string(op))
	var got wire.CustomAgentsList
	if err := json.Unmarshal(reply.Body, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheHelloSaysCustomAgents(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "no hello")
	var hello wire.Hello
	if err := json.Unmarshal(b.controls(t, wire.OpHello)[0].Body, &hello); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hello.Capabilities, wire.CapabilityCustomAgents) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityCustomAgents)
	}
}

// Saved, listed and removed over the socket, each answered with the list as
// it now stands, and kept in the profile's own file on the machine.
func TestCustomAgentsAreSavedListedAndRemoved(t *testing.T) {
	path := useAgentsFile(t)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b := newBackend(t)
	logged := &syncBuffer{}
	start(t, b, logTo(logged))

	if got := askCustomAgents(t, b, "l0", wire.OpListCustomAgents, nil); len(got.Agents) != 0 || got.Error != "" {
		t.Fatalf("an empty machine listed %+v", got)
	}

	bub := wire.CustomAgent{ID: "bub", Name: "Bub", Command: []string{program, "--acp", "--api-key=sk-kept-here"}}
	got := askCustomAgents(t, b, "s1", wire.OpSaveCustomAgent, bub)
	if got.Error != "" || len(got.Agents) != 1 || got.Agents[0].ID != "bub" {
		t.Fatalf("save answered %+v", got)
	}
	if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), `"bub"`) {
		t.Errorf("work.json = %q, %v", raw, err)
	}
	if got := askCustomAgents(t, b, "l1", wire.OpListCustomAgents, nil); len(got.Agents) != 1 || got.Agents[0].Command[1] != "--acp" {
		t.Errorf("list answered %+v", got)
	}

	if got := askCustomAgents(t, b, "r1", wire.OpRemoveCustomAgent, wire.RemoveCustomAgent{ID: "bub"}); got.Error != "" || len(got.Agents) != 0 {
		t.Errorf("remove answered %+v", got)
	}

	// The log names the program and none of its arguments.
	if out := logged.String(); !strings.Contains(out, "custom ACP agent saved") || strings.Contains(out, "sk-kept-here") {
		t.Errorf("log = %q", out)
	}
}

// A refusal comes back as the reason, with the list unchanged beside it.
func TestARefusedCustomAgentSaysWhy(t *testing.T) {
	useAgentsFile(t)
	b := newBackend(t)
	start(t, b)

	got := askCustomAgents(t, b, "s1", wire.OpSaveCustomAgent,
		wire.CustomAgent{ID: "bub", Command: []string{filepath.Join(t.TempDir(), "no-such-program")}})
	if !strings.HasPrefix(got.Error, "program not found on this machine") || got.Agents == nil || len(got.Agents) != 0 {
		t.Errorf("a missing program answered %+v", got)
	}

	got = askCustomAgents(t, b, "s2", wire.OpSaveCustomAgent, "not an agent")
	if got.Error == "" {
		t.Errorf("an unreadable save answered %+v", got)
	}
	got = askCustomAgents(t, b, "r1", wire.OpRemoveCustomAgent, "not an id")
	if got.Error == "" {
		t.Errorf("an unreadable remove answered %+v", got)
	}
}

// An entry the machine cannot run is reported, beside the ones it can.
func TestAListSaysWhichAgentsWereLeftOut(t *testing.T) {
	path := useAgentsFile(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"agents":[{"id":"bub","command":[`+strconv.Quote(filepath.Join(t.TempDir(), "bub"))+`]},{"id":"x","command":["p|q"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newBackend(t)
	start(t, b)
	got := askCustomAgents(t, b, "l1", wire.OpListCustomAgents, nil)
	if !strings.Contains(got.Error, "left out 1 agent(s)") || len(got.Agents) != 1 || got.Agents[0].ID != "bub" {
		t.Errorf("list answered %+v", got)
	}
}
