// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// reports are the states the backend was told of session 7, in order.
func reports(t *testing.T, b *fakeBackend) []string {
	t.Helper()
	var out []string
	for _, c := range b.controls(t, wire.OpSessionState) {
		var st wire.SessionState
		if err := json.Unmarshal(c.Body, &st); err != nil {
			t.Fatal(err)
		}
		if st.SessionID == 7 {
			out = append(out, st.State)
		}
	}
	return out
}

func startSeven(t *testing.T, b *fakeBackend) {
	t.Helper()
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 80, Rows: 24,
	}))
}

func reconnected(t *testing.T, b *fakeBackend, hellos int) {
	t.Helper()
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) >= hellos }, "the daemon did not come back")
}

// The connection is replaced while a gateway's launch still asks Node its
// version. The agent starts on the old one: its report and its terminal belong
// to the new one, or the row stays "starting" and the terminal blank.
func TestAnAgentThatStartsAcrossAReconnectIsReportedAndShown(t *testing.T) {
	for name, inTheGap := range map[string]bool{"after the reconnect": false, "between two connections": true} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			clock := make(chan time.Time)
			asked, goOn := make(chan struct{}), make(chan struct{})
			tty := newTTY()
			h := start(t, b, func(l *Link) {
				l.After = func(time.Duration) <-chan time.Time { return clock }
				l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) {
					close(asked)
					<-goOn
					return tty, nil
				}, 0, 0)
			})
			startSeven(t, b)
			<-asked
			b.dropSocket(t)
			waitFor(t, func() bool { return !h.link.Connected() }, "the daemon kept a closed connection")
			started := func() {
				close(goOn)
				waitFor(t, func() bool { _, ok := h.link.streams.get(7); return ok }, "the terminal has no stream")
			}
			if inTheGap {
				started()
				clock <- time.Time{}
				reconnected(t, b, 2)
			} else {
				clock <- time.Time{}
				waitFor(t, h.link.Connected, "the daemon did not come back")
				started()
			}
			waitFor(t, func() bool { return len(reports(t, b)) == 1 }, "the agent was never reported running")

			b.send(t, controlFrame(t, wire.OpAttach, wire.KillSession{SessionID: 7}))
			waitFor(t, func() bool { return h.link.viewers.get(7) > 0 }, "the viewer was not let in")
			if _, err := tty.outW.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool {
				for _, f := range b.frames() {
					if f.Type != wire.TypeControl && strings.Contains(string(f.Payload), "hello") {
						return true
					}
				}
				return false
			}, "the terminal stayed blank")

			_ = tty.Close()
			waitFor(t, func() bool { return len(reports(t, b)) == 2 }, "the agent's end was never reported")
		})
	}
}

// A server killed before it read a report leaves the row as it was: the report
// is made again, but not one a server is known to have read, which counts each.
func TestAReportIsRepeatedUntilAServerReadIt(t *testing.T) {
	for name, tc := range map[string]struct {
		ping time.Duration
		want int
	}{
		"the server went before it answered a ping": {time.Hour, 2},
		"the server answered a ping after it":       {5 * time.Millisecond, 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			h := start(t, b, func(l *Link) { l.PingEvery = tc.ping })
			startSeven(t, b)
			waitFor(t, func() bool { return len(reports(t, b)) == 1 }, "the agent was never reported running")
			if tc.want == 1 {
				waitFor(t, func() bool { return h.link.unheard.count() == 0 }, "the report was never taken as read")
			}
			b.dropSocket(t)
			reconnected(t, b, 2)
			waitFor(t, func() bool { return len(reports(t, b)) >= tc.want }, "the report was not repeated")
			time.Sleep(50 * time.Millisecond)
			if got := reports(t, b); len(got) != tc.want {
				t.Errorf("reported %v, want %d", got, tc.want)
			}
		})
	}
}

// A held machine's reports are dropped, though its pings are answered: they
// are made again once it is accepted.
func TestAReportOfAMachineThatWaitsIsRepeatedOnceAccepted(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	h := start(t, b, func(l *Link) { l.PingEvery = 5 * time.Millisecond })
	startSeven(t, b)
	waitFor(t, func() bool { return len(reports(t, b)) == 1 }, "the agent was never reported running")
	time.Sleep(50 * time.Millisecond)
	if h.link.unheard.count() != 1 {
		t.Fatal("a pong of a server that holds the machine was taken for its word")
	}
	b.send(t, controlFrame(t, wire.OpAccepted, struct{}{}))
	waitFor(t, func() bool { return len(reports(t, b)) == 2 }, "the report was not repeated")
	waitFor(t, func() bool { return h.link.unheard.count() == 0 }, "the report was never taken as read")
}
