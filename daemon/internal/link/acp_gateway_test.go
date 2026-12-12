// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// useGatewayDir points the supervisor at a fresh folder for one test, and
// answers the file of the profile start links as.
func useGatewayDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "gateway")
	supervisor.SetGatewayDir(dir)
	t.Cleanup(func() { supervisor.SetGatewayDir("") })
	return filepath.Join(dir, "work.json")
}

// askAcpGateway sends one acp-gateway op and returns the reply to it.
func askAcpGateway(t *testing.T, b *fakeBackend, id string, op wire.Op, body string) wire.AcpGateway {
	t.Helper()
	c := wire.Control{ID: id, Op: op}
	if body != "" {
		c.Body = json.RawMessage(body)
	}
	f, err := wire.ControlFrame(c)
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)
	var reply *wire.Control
	waitFor(t, func() bool {
		for _, r := range b.controls(t, wire.OpAcpGateway) {
			if r.ID == id {
				reply = &r
				return true
			}
		}
		return false
	}, "no reply to "+string(op))
	var got wire.AcpGateway
	if err := json.Unmarshal(reply.Body, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheHelloSaysAcpGateway(t *testing.T) {
	b := newBackend(t)
	start(t, b)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > 0 }, "no hello")
	var hello wire.Hello
	if err := json.Unmarshal(b.controls(t, wire.OpHello)[0].Body, &hello); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hello.Capabilities, wire.CapabilityAcpGateway) {
		t.Errorf("capabilities = %v, want %q", hello.Capabilities, wire.CapabilityAcpGateway)
	}
}

// Read, set and cleared over the socket, each answered with the setting as
// it now stands, and kept in the profile's own file on the machine.
func TestAcpGatewayIsReadSetAndCleared(t *testing.T) {
	path := useGatewayDir(t)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	supervisor.SetGatewayProgram(program)
	t.Cleanup(func() { supervisor.SetGatewayProgram("") })
	b := newBackend(t)
	start(t, b)

	if got := askAcpGateway(t, b, "g1", wire.OpGetAcpGateway, ""); got != (wire.AcpGateway{Default: program}) {
		t.Errorf("first read = %+v", got)
	}
	body, _ := json.Marshal(wire.SetAcpGateway{Program: program})
	if got := askAcpGateway(t, b, "g2", wire.OpSetAcpGateway, string(body)); got.Program != program || got.Error != "" {
		t.Errorf("set = %+v", got)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "program") {
		t.Errorf("file = %q, %v", b, err)
	}
	if got := askAcpGateway(t, b, "g3", wire.OpSetAcpGateway, `{"program": ""}`); got.Program != "" || got.Error != "" {
		t.Errorf("cleared = %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("file left after clearing: %v", err)
	}
}

// A refused set says why, and the setting is unchanged; so does one that
// does not decode, and a read of a file that cannot be read.
func TestAcpGatewayRefusalsSayWhy(t *testing.T) {
	path := useGatewayDir(t)
	b := newBackend(t)
	start(t, b)

	got := askAcpGateway(t, b, "r1", wire.OpSetAcpGateway, `{"program": "acp-gateway"}`)
	if !strings.HasPrefix(got.Error, "give the program's full path") || got.Program != "" {
		t.Errorf("a bare name = %+v", got)
	}
	if got := askAcpGateway(t, b, "r2", wire.OpSetAcpGateway, `[]`); got.Error == "" {
		t.Errorf("not an object = %+v", got)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := askAcpGateway(t, b, "r3", wire.OpGetAcpGateway, ""); got.Error == "" || got.Program != "" {
		t.Errorf("unreadable = %+v", got)
	}
}
