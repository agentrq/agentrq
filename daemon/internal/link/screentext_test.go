// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// The question goes with "asking", and the last screen goes before the report
// of the session's end, while the backend still knows whose it is.
func TestTheQuestionAndTheLastScreenAreSent(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	var question string
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionAsking) {
			var a wire.SessionAsking
			if json.Unmarshal(c.Body, &a) == nil && a.Asking {
				question = a.Question
				return true
			}
		}
		return false
	}, "the question was never told")
	for _, want := range []string{"rm -rf build/", "Do you want to proceed?", "❯ 1. Yes"} {
		if !strings.Contains(question, want) {
			t.Errorf("question = %q, want %q in it", question, want)
		}
	}

	body, _ := json.Marshal(wire.KillSession{SessionID: 9})
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpKillSession, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	// The order the backend heard them in.
	var screen, ended int
	waitFor(t, func() bool {
		screen, ended = 0, 0
		for i, f := range b.frames() {
			c, err := wire.ParseControl(f)
			if f.Type != wire.TypeControl || err != nil {
				continue
			}
			var st wire.SessionState
			var sc wire.SessionScreen
			switch {
			case c.Op == wire.OpSessionScreen && screen == 0 && json.Unmarshal(c.Body, &sc) == nil &&
				sc.SessionID == 9 && strings.Contains(sc.Text, "Do you want to proceed?"):
				screen = i + 1
			case c.Op == wire.OpSessionState && ended == 0 && json.Unmarshal(c.Body, &st) == nil && st.State == "killed":
				ended = i + 1
			}
		}
		return screen > 0 && ended > 0
	}, "the last screen or the end was never sent")
	if screen > ended {
		t.Errorf("the screen came after the end: %d, %d", screen, ended)
	}
}

func TestOnlyTheLastClosedScreensAreKept(t *testing.T) {
	s := newStreams()
	for id := uint64(1); id <= endedScreens+2; id++ {
		p := s.open(id, 40, 5, discard{})
		_, _ = io.WriteString(p.Screen, "bye")
		s.remove(id)
	}
	if got := s.lastScreen(1); got != "" {
		t.Errorf("the oldest is still kept: %q", got)
	}
	if got := s.lastScreen(endedScreens + 2); got != "bye" {
		t.Errorf("lastScreen = %q", got)
	}
	// Taken once, and nothing for a session never seen.
	if s.lastScreen(endedScreens+2) != "" || s.lastScreen(999) != "" {
		t.Error("a screen was handed out twice")
	}
}

// A launch still reports to the connection it began on, which a reconnect has
// closed: its end and last screen go to the one the link holds now.
func TestAnEndIsReportedOnTheConnectionHeldNow(t *testing.T) {
	now := &Conn{out: make(chan []byte, 4), done: make(chan struct{})}
	was := &Conn{out: make(chan []byte, 4), done: make(chan struct{}),
		live:       func() *Conn { return now },
		lastScreen: func(uint64) string { return "from the old one" }}
	now.lastScreen = func(uint64) string { return "bye" }
	close(was.done)
	if err := was.ReportSessionState(wire.SessionState{SessionID: 9, State: "exited"}); err != nil {
		t.Fatal(err)
	}
	if len(now.out) != 2 || len(was.out) != 0 {
		t.Fatalf("sent %d on the new connection, %d on the old", len(now.out), len(was.out))
	}
	// Between connections there is none to send on.
	was.live = func() *Conn { return nil }
	if err := was.ReportSessionState(wire.SessionState{SessionID: 9, State: "exited"}); err == nil {
		t.Error("sent on a closed connection")
	}
}

// Two reports of one end: neither state passes the screen.
func TestTheSecondReportOfAnEndWaitsForTheScreen(t *testing.T) {
	taken := make(chan struct{})
	give := make(chan string)
	first := true
	var mu sync.Mutex
	c := &Conn{out: make(chan []byte, 8), done: make(chan struct{})}
	c.lastScreen = func(uint64) string {
		mu.Lock()
		mine := first
		first = false
		mu.Unlock()
		if !mine {
			return ""
		}
		close(taken)
		return <-give
	}
	end := func(done *sync.WaitGroup) {
		done.Go(func() { _ = c.ReportSessionState(wire.SessionState{SessionID: 9, State: "killed"}) })
	}
	var both sync.WaitGroup
	end(&both)
	<-taken
	end(&both)
	time.Sleep(20 * time.Millisecond)
	if len(c.out) != 0 {
		t.Error("an end was said before the screen")
	}
	give <- "bye"
	both.Wait()
	f, err := wire.Decode(<-c.out)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := wire.ParseControl(f); err != nil || ctl.Op != wire.OpSessionScreen {
		t.Errorf("first sent %v %v", ctl.Op, err)
	}
}

func TestAChangedQuestionIsNotSentEverySecond(t *testing.T) {
	q := func(text string) said { return said{asking: true, question: text} }
	for _, c := range []struct {
		was, now said
		known    bool
		since    time.Duration
		want     bool
	}{
		{said{}, said{}, false, 0, true},
		{q("a"), q("a"), true, time.Hour, false},
		{q("a"), q("b"), true, time.Second, false},
		{q("a"), q("b"), true, rewordAfter, true},
		{q("a"), said{}, true, 0, true},
		{said{}, q("a"), true, 0, true},
	} {
		if got := worthTelling(c.was, c.known, c.now, c.since); got != c.want {
			t.Errorf("worthTelling(%+v, %v, %+v, %v) = %v", c.was, c.known, c.now, c.since, got)
		}
	}
}

// An agent launched before a reconnect ends after it: the server still gets its
// last screen, ahead of its end.
func TestALaunchsLastScreenOutlivesAReconnect(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
		Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")
	if _, err := h.tty.outW.Write([]byte("said before the gap")); err != nil {
		t.Fatal(err)
	}

	hellos := len(b.controls(t, wire.OpHello))
	b.dropSocket(t)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > hellos }, "it never reconnected")

	// It ends on its own, so the launch alone reports it.
	if err := h.tty.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionScreen) {
			var sc wire.SessionScreen
			if json.Unmarshal(c.Body, &sc) == nil && sc.SessionID == 7 && strings.Contains(sc.Text, "said before the gap") {
				return true
			}
		}
		return false
	}, "the last screen was lost with the old connection")
}

// An agent that ends between connections keeps its last screen for the next
// one, which takes it once.
func TestAScreenNoConnectionTookIsSentOnTheNext(t *testing.T) {
	s := newStreams()
	gone := &Conn{out: make(chan []byte, 4), done: make(chan struct{}),
		lastScreen: func(uint64) string { return "bye" }, keepScreen: s.keepScreen}
	close(gone.done)
	if err := gone.ReportSessionState(wire.SessionState{SessionID: 9, State: "exited"}); err == nil {
		t.Fatal("sent on a closed connection")
	}
	s.sendKept(gone.sendScreen)

	next := &Conn{out: make(chan []byte, 4), done: make(chan struct{})}
	s.sendKept(next.sendScreen)
	s.sendKept(next.sendScreen)
	if len(next.out) != 1 {
		t.Fatalf("sent %d times", len(next.out))
	}

	for id := uint64(1); id <= endedScreens+3; id++ {
		s.keepScreen(id, "bye")
	}
	if len(s.unsent) != endedScreens || s.unsent[endedScreens+3] == "" {
		t.Errorf("kept %d", len(s.unsent))
	}
	// One started again under the same id has no earlier screen to send.
	s.open(endedScreens+3, 40, 5, discard{})
	defer s.remove(endedScreens + 3)
	if _, ok := s.unsent[endedScreens+3]; ok {
		t.Error("the screen of the run before is still to be sent")
	}
}

// An agent that ends while the server is out of reach: its last screen arrives
// on the next connection, ahead of the hello that leaves the session out.
func TestAnEndWithNoConnectionKeepsTheLastScreen(t *testing.T) {
	b := newBackend(t)
	h := start(t, b)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
		Cols: 80, Rows: 24,
	}))
	waitFor(t, func() bool { return started(h, 7) }, "the session never started")
	if _, err := h.tty.outW.Write([]byte("said before the gap")); err != nil {
		t.Fatal(err)
	}

	hellos := len(b.controls(t, wire.OpHello))
	b.refuseNext(1 << 20)
	b.dropSocket(t)
	waitFor(t, func() bool { return h.link.current() == nil }, "it never lost the connection")
	if err := h.tty.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		h.link.streams.mu.Lock()
		defer h.link.streams.mu.Unlock()
		return h.link.streams.unsent[7] != ""
	}, "the screen was not kept")
	b.refuseNext(0)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > hellos }, "it never reconnected")

	screens := b.controls(t, wire.OpSessionScreen)
	var sc wire.SessionScreen
	if len(screens) != 1 || json.Unmarshal(screens[0].Body, &sc) != nil || !strings.Contains(sc.Text, "said before the gap") {
		t.Fatalf("screens = %+v", screens)
	}
}

// A program's end is known before what it printed last is read.
func TestTheLastScreenWaitsForTheTerminalToBeRead(t *testing.T) {
	s := newStreams()
	out, in := io.Pipe()
	s.add(7, 80, 24, out, discard{})
	if _, err := io.WriteString(in, "working\r\n"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(in, "the last words")
		_ = in.Close()
	}()
	if got := s.lastScreen(7); !strings.Contains(got, "the last words") {
		t.Errorf("lastScreen = %q", got)
	}
}

// A sign-in's terminal shows its link and code, which are its own dialog's:
// neither its question nor its last screen leaves the machine.
func TestASignInsScreenIsNeverTaken(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{SessionID: 8, Kind: "acp-login", Dir: t.TempDir(), Agent: "a", AuthMethod: "terminal-login"}))
	waitFor(t, func() bool { return len(h.link.streams.all()) == 1 }, "the sign-in never started")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionAsking) {
			var a wire.SessionAsking
			if json.Unmarshal(c.Body, &a) == nil && a.Asking {
				if a.Question != "" {
					t.Errorf("the question was sent: %q", a.Question)
				}
				return true
			}
		}
		return false
	}, "the sign-in was never said to be asking")

	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 8}))
	waitFor(t, func() bool { return len(states(t, b, 8)) > 1 }, "its end was never told")
	if got := b.controls(t, wire.OpSessionScreen); len(got) != 0 {
		t.Errorf("sent %s", got[0].Body)
	}
}

// One session's end waiting for its terminal holds back no other's.
func TestOneEndDoesNotWaitForAnothers(t *testing.T) {
	slow := make(chan struct{})
	waiting := make(chan struct{})
	c := &Conn{out: make(chan []byte, 8), done: make(chan struct{})}
	c.lastScreen = func(id uint64) string {
		if id == 1 {
			close(waiting)
			<-slow
		}
		return ""
	}
	first := make(chan error, 1)
	go func() { first <- c.ReportSessionState(wire.SessionState{SessionID: 1, State: "exited"}) }()
	<-waiting
	second := make(chan error, 1)
	go func() { second <- c.ReportSessionState(wire.SessionState{SessionID: 2, State: "exited"}) }()
	select {
	case err := <-second:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the other session's end waited")
	}
	close(slow)
	if err := <-first; err != nil {
		t.Error(err)
	}
}
