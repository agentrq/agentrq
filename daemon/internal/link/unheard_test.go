// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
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

// This server says that it takes the machine on every connection. It hears
// that an agent runs then, once, as it counts each.
func TestAMachineIsSaidToRunAnAgentOnceAccepted(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	h := start(t, b, func(l *Link) { l.PingEvery = 5 * time.Millisecond })
	accept := func() { b.send(t, controlFrame(t, wire.OpAccepted, struct{}{})) }
	startSeven(t, b)
	waitFor(t, func() bool { return h.link.unheard.count() == 1 }, "the report was not kept")
	time.Sleep(50 * time.Millisecond) // time enough to be sent, or taken as read
	if got := reports(t, b); len(got) != 0 || h.link.unheard.count() != 1 {
		t.Fatalf("told a server that holds the machine %v, %d kept", got, h.link.unheard.count())
	}
	accept()
	waitFor(t, func() bool { return h.link.unheard.count() == 0 }, "the report was never taken as read")
	accept()

	b.dropSocket(t)
	reconnected(t, b, 2)
	accept()
	time.Sleep(50 * time.Millisecond)
	if got := reports(t, b); len(got) != 1 {
		t.Errorf("reported %v, want it once", got)
	}
}

func TestAReconnectRepeatsAReportOnce(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	h := start(t, b) // no ping is answered
	b.send(t, controlFrame(t, wire.OpAccepted, struct{}{}))
	waitFor(t, func() bool { return !h.link.waiting() }, "not accepted")
	startSeven(t, b)
	waitFor(t, func() bool { return len(reports(t, b)) == 1 }, "the agent was never reported running")
	b.dropSocket(t)
	reconnected(t, b, 2)
	b.send(t, controlFrame(t, wire.OpAccepted, struct{}{}))
	waitFor(t, func() bool { return len(reports(t, b)) == 2 }, "the report was not repeated")
	time.Sleep(50 * time.Millisecond)
	if got := reports(t, b); len(got) != 2 {
		t.Errorf("reported %v, want it repeated once", got)
	}
}

// The backend forgets a session on hearing that it ended, so its last screen
// goes first, across a reconnect too: here a child still holds the terminal.
func TestAnEndNeverPassesItsLastScreen(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	startSeven(t, b)
	waitFor(t, func() bool { return len(reports(t, b)) == 1 }, "the agent was never reported running")
	if _, err := h.tty.outW.Write([]byte("last words")); err != nil {
		t.Fatal(err)
	}
	h.tty.mu.Lock()
	h.tty.closed = true
	h.tty.mu.Unlock()
	close(h.tty.done)
	b.dropSocket(t)
	reconnected(t, b, 2)
	waitFor(t, func() bool { return slices.Contains(reports(t, b), "exited") }, "the end was never reported")
	time.Sleep(50 * time.Millisecond)
	screen, ends := -1, []int(nil)
	for i, f := range b.frames() {
		if f.Type != wire.TypeControl {
			continue
		}
		c, err := wire.ParseControl(f)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case c.Op == wire.OpSessionScreen:
			screen = i
		case c.Op == wire.OpSessionState && strings.Contains(string(c.Body), "exited"):
			ends = append(ends, i)
		}
	}
	if screen < 0 || len(ends) != 1 || ends[0] < screen {
		t.Errorf("the screen was frame %d, the end %v: want the end once, after it", screen, ends)
	}
	_ = h.tty.outW.Close()
}

// A page told that an ended agent runs would show it until it is reloaded.
func TestAnEndIsNeverFollowedByAnOlderReport(t *testing.T) {
	u := newUnheard()
	all := func(unheardState) bool { return true }
	u.set(wire.SessionState{SessionID: 7, State: "running"}, time.Time{})
	var mu sync.Mutex
	var sent []string
	sending, goOn := make(chan struct{}), make(chan struct{})
	record := func(st wire.SessionState) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, st.State)
		return nil
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		u.again(func() {}, all, func(st wire.SessionState) error { close(sending); <-goOn; return record(st) })
	})
	<-sending
	wg.Go(func() { u.report(wire.SessionState{SessionID: 7, State: "exited"}, record) })
	time.Sleep(20 * time.Millisecond)
	close(goOn)
	wg.Wait()
	if !slices.Equal(sent, []string{"running", "exited"}) {
		t.Errorf("sent %v", sent)
	}

	// A connection that does not take one is given no more.
	u.set(wire.SessionState{SessionID: 8, State: "running"}, time.Time{})
	tries := 0
	u.again(func() {}, all, func(wire.SessionState) error { tries++; return errWaiting })
	if tries != 1 || u.count() != 2 {
		t.Errorf("%d tries, %d kept", tries, u.count())
	}
}
