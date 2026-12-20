// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
)

// syncBuffer is a log the server's goroutines write while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// lines are the audit lines of action written so far.
func (b *syncBuffer) lines(action audit.Action) []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(b.buf.Bytes()))
	for sc.Scan() {
		var l map[string]any
		if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) && l["action"] == string(action) {
			out = append(out, l)
		}
	}
	return out
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureConnectLog(t *testing.T) *syncBuffer {
	t.Helper()
	audit.ResetRefusalLimits()
	old := log.Logger
	b := &syncBuffer{}
	log.Logger = zerolog.New(b)
	t.Cleanup(func() { log.Logger = old })
	return b
}

func wantFields(t *testing.T, l map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if l[k] != v {
			t.Errorf("%s = %v, want %v in %v", k, l[k], v, l)
		}
	}
}

// An agentrqd refused at the door is audited with why, as the machine; the
// token is never written, and a refusal names no machine it cannot prove.
func TestARefusedMachineConnectionIsAudited(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled bool
		header   http.Header
		reason   string
	}{
		{"no token", false, http.Header{}, "token_missing"},
		{"unknown token", false, http.Header{"Authorization": []string{"Bearer secret-bad"}}, "token_unknown"},
		{"disabled", true, http.Header{"Authorization": []string{"Bearer secret-good"}}, "machine_disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logged := captureConnectLog(t)
			auth := &liveAuth{token: "secret-good", identity: Identity{MachineID: 7, UserID: 42}, disabled: tc.disabled}
			srv := newServer(t, testHandler(auth, NewRegistry("pod-a"), nil))

			if _, _, err := dial(t, srv, tc.header); err == nil {
				t.Fatal("the connection was accepted")
			}
			got := logged.lines(audit.MachineConnect)
			if len(got) != 1 {
				t.Fatalf("lines %v in %s", got, logged)
			}
			wantFields(t, got[0], map[string]any{"outcome": "failure", "actor": "machine", "request_source": "api",
				"reason": tc.reason, "machine_id": nil, "user_id": nil})
			if got[0]["ip"] == nil {
				t.Errorf("no ip in %v", got[0])
			}
			if strings.Contains(logged.String(), "secret-") {
				t.Error("a token reached the log")
			}
		})
	}
}

// Headers that contradict the token are refused, and the line names the
// machine the token proved.
func TestAContradictoryMachineIsAudited(t *testing.T) {
	logged := captureConnectLog(t)
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	h := testHandler(auth, NewRegistry("pod-a"), nil)
	h.DecodeID = func(s string) int64 {
		if s == "other" {
			return 999
		}
		return 0
	}
	srv := newServer(t, h)

	if _, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}, "X-Agentrq-Machine-Id": []string{"other"}}); err == nil {
		t.Fatal("the connection was accepted")
	}
	got := logged.lines(audit.MachineConnect)
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	wantFields(t, got[0], map[string]any{"outcome": "failure", "reason": "identity_mismatch",
		"machine_id": monoflake.ID(7).String(), "user_id": monoflake.ID(42).String()})
}

// A machine's connection is audited when it opens and when it ends.
func TestAMachinesConnectionIsAudited(t *testing.T) {
	logged := captureConnectLog(t)
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	srv := newServer(t, testHandler(auth, NewRegistry("pod-a"), nil))

	ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = ws.Close()

	deadline := time.Now().Add(3 * time.Second)
	for len(logged.lines(audit.MachineDisconnect)) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	machine := map[string]any{"outcome": "success", "actor": "machine", "request_source": "api",
		"machine_id": monoflake.ID(7).String(), "user_id": monoflake.ID(42).String()}
	for _, a := range []audit.Action{audit.MachineConnect, audit.MachineDisconnect} {
		got := logged.lines(a)
		if len(got) != 1 {
			t.Fatalf("%s lines %v", a, got)
		}
		wantFields(t, got[0], machine)
	}
}
