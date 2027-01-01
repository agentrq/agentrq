// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

type fakeSender struct {
	mu      sync.Mutex
	frames  []wire.Frame
	err     error
	failFor int // fail this many sends, then succeed
}

func (s *fakeSender) Send(f wire.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failFor > 0 {
		s.failFor--
		return ErrBackpressure
	}
	if s.err != nil {
		return s.err
	}
	s.frames = append(s.frames, f)
	return nil
}

func (s *fakeSender) all() []wire.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wire.Frame(nil), s.frames...)
}

func (s *fakeSender) ofType(t wire.Type) []wire.Frame {
	var matching []wire.Frame
	for _, f := range s.all() {
		if f.Type == t {
			matching = append(matching, f)
		}
	}
	return matching
}

func newTestPump(t *testing.T) (*Pump, *fakeSender, *time.Time) {
	t.Helper()
	snd := &fakeSender{}
	now := t0
	p := NewPump(7, NewScreen(40, 10), snd)
	p.Now = func() time.Time { return now }
	return p, snd, &now
}

// The screen has to be correct the moment somebody attaches, and it cannot be
// rebuilt later from bytes nobody kept.
func TestTheScreenIsFedEvenWithNoViewer(t *testing.T) {
	p, snd, _ := newTestPump(t)

	if err := p.Feed([]byte("written while detached\r\n")); err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if len(snd.all()) != 0 {
		t.Error("output was sent with nobody attached")
	}

	if err := p.Attach(); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	replays := snd.ofType(wire.TypeReplay)
	if len(replays) != 1 {
		t.Fatalf("attach produced %d replays, want 1", len(replays))
	}
	if !bytes.Contains(replays[0].Payload, []byte("written while detached")) {
		t.Error("the replay does not contain what was written while detached")
	}
}

func TestAttachSendsARedrawNotHistory(t *testing.T) {
	p, snd, _ := newTestPump(t)

	// A thousand redraws of one line.
	for i := 0; i < 1000; i++ {
		if err := p.Feed([]byte("\rworking...")); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}

	replays := snd.ofType(wire.TypeReplay)
	if len(replays) != 1 {
		t.Fatalf("attach produced %d replays, want 1", len(replays))
	}
	// One line's worth, not a thousand.
	if n := len(replays[0].Payload); n > 2048 {
		t.Errorf("replay is %d bytes for one redrawn line", n)
	}
	if strings.Count(string(replays[0].Payload), "working...") > 1 {
		t.Error("the replay contains the line more than once — it is history, not a screen")
	}
}

func TestOutputIsSentOnceTheWindowCloses(t *testing.T) {
	p, snd, now := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}

	if err := p.Feed([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if len(snd.ofType(wire.TypeOutput)) != 0 {
		t.Error("output was sent before the window closed")
	}

	*now = now.Add(Window)
	if err := p.Feed([]byte(" world")); err != nil {
		t.Fatal(err)
	}

	outputs := snd.ofType(wire.TypeOutput)
	if len(outputs) != 1 {
		t.Fatalf("the closed window produced %d output frames, want 1", len(outputs))
	}
	if got := string(outputs[0].Payload); got != "hello world" {
		t.Errorf("the output frame carries %q, want the whole batch \"hello world\"", got)
	}
}

// The assertion the terminal feature rests on, through the pump this time.
func TestArbitraryBytesSurviveThePump(t *testing.T) {
	p, snd, now := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}

	payload := []byte{0x1b, '[', '2', 'K', 0xff, 0xfe, 0x00, 'a'}
	if err := p.Feed(payload); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(Window)
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}

	outputs := snd.ofType(wire.TypeOutput)
	if len(outputs) != 1 {
		t.Fatalf("the flush produced %d output frames, want 1", len(outputs))
	}
	if !bytes.Equal(outputs[0].Payload, payload) {
		t.Errorf("payload changed:\n got %#v\nwant %#v", outputs[0].Payload, payload)
	}
}

// Dropping bytes without a redraw would leave the viewer's terminal
// permanently wrong. This is the only safe way to shed load.
func TestBackpressureResyncsRatherThanDropping(t *testing.T) {
	snd := &fakeSender{}
	now := t0
	p := NewPump(7, NewScreen(40, 10), snd)
	p.Now = func() time.Time { return now }

	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	if err := p.Feed([]byte("some output\r\n")); err != nil {
		t.Fatal(err)
	}

	// The next send is refused.
	snd.mu.Lock()
	snd.failFor = 1
	snd.mu.Unlock()

	now = now.Add(Window)
	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if p.Resyncs() != 1 {
		t.Errorf("the pump counted %d resyncs, want 1", p.Resyncs())
	}
	// A redraw arrived in place of the dropped batch, so the viewer's screen
	// is correct rather than missing a chunk.
	replays := snd.ofType(wire.TypeReplay)
	if len(replays) < 2 { // one from Attach, one from the resync
		t.Fatalf("%d replays were sent, want at least 2: one from Attach and one resync redraw", len(replays))
	}
	if !bytes.Contains(replays[len(replays)-1].Payload, []byte("some output")) {
		t.Error("the resync redraw does not show the current screen")
	}
	// And the loss is counted rather than hidden.
	if p.Elided() == 0 {
		t.Error("discarded bytes were not counted")
	}
}

// Even the redraw could not go. There is nothing further to try, and the
// screen stays correct here for the next attach.
func TestAFailedResyncDoesNotEndTheSession(t *testing.T) {
	snd := &fakeSender{failFor: 2}
	p := NewPump(7, NewScreen(40, 10), snd)
	p.Now = func() time.Time { return t0 }
	p.attached = true

	if err := p.Feed([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(); err != nil {
		t.Errorf("Flush returned %v, want nil — a failed resync must not kill the session", err)
	}
}

// A broken connection and backpressure want opposite responses.
func TestARealSendFailureIsReported(t *testing.T) {
	errSocket := errors.New("socket closed")
	snd := &fakeSender{err: errSocket}
	p := NewPump(7, NewScreen(40, 10), snd)
	p.Now = func() time.Time { return t0 }
	p.attached = true

	if err := p.Feed([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(); !errors.Is(err, errSocket) {
		t.Errorf("Flush returned %v, want the socket error %v", err, errSocket)
	}
}

// Stopping would mean the next attach shows whatever was on screen when the
// last viewer left.
func TestDetachKeepsFeedingTheScreen(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	p.Detach()

	if err := p.Feed([]byte("after the viewer left\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}

	replays := snd.ofType(wire.TypeReplay)
	last := replays[len(replays)-1]
	if !bytes.Contains(last.Payload, []byte("after the viewer left")) {
		t.Error("the screen stopped being fed while detached")
	}
}

// Sending both would paint the screen and then paint a fragment of its history
// on top of it.
func TestAttachDiscardsWhatWasPending(t *testing.T) {
	p, snd, _ := newTestPump(t)
	p.attached = true
	if err := p.Feed([]byte("pending")); err != nil {
		t.Fatal(err)
	}
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	if got := snd.ofType(wire.TypeOutput); len(got) != 0 {
		t.Errorf("a pending batch was sent after the redraw: %d frames", len(got))
	}
}

func TestRunShipsEverythingBeforeItReturns(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	// A pty read ends with an error rather than EOF when the child exits, so
	// the pending batch has to be flushed on the way out either way.
	if err := p.Run(bytes.NewReader([]byte("final output"))); err != nil {
		t.Fatalf("Run: %v", err)
	}
	outputs := snd.ofType(wire.TypeOutput)
	if len(outputs) != 1 || string(outputs[0].Payload) != "final output" {
		t.Errorf("Run sent the output frames %+v, want one carrying \"final output\"", outputs)
	}
}

// A session outlives the socket its output was going to.
//
// The pump is what carries a terminal across a reconnect: the old connection's
// writes fail, and a pump left pointing at it leaves the agent running and its
// terminal silent for ever.
func TestRebindMovesTheOutputToTheNewConnection(t *testing.T) {
	p, old, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	fresh := &fakeSender{}
	p.Rebind(fresh)

	// The viewer is forgotten with the socket, so the caller repaints for one
	// that is still there — a redraw of the screen now, not the fragment of
	// history that was queued for a connection that has gone.
	if err := p.Attach(); err != nil {
		t.Fatalf("Attach after Rebind: %v", err)
	}
	if err := p.Feed([]byte("after the gap\r\n")); err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if !sentContains(fresh, "after the gap") {
		t.Error("output written after the reconnect never reached the new connection")
	}
	if sentContains(old, "after the gap") {
		t.Error("output was still being written to the connection that had gone")
	}
}

// Rebinding forgets the viewer: whoever was watching was watching through the
// socket that just went.
func TestRebindForgetsTheViewer(t *testing.T) {
	p, _, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	fresh := &fakeSender{}
	p.Rebind(fresh)

	if err := p.Feed([]byte("nobody is watching this\r\n")); err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if err := p.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(fresh.all()) != 0 {
		t.Error("output was sent over the new connection with nobody attached")
	}
}

// A pump with nowhere to send is not a crash. Rebind takes whatever the caller
// has, and a nil sender is what "not connected" looks like.
func TestAPumpWithNoConnectionKeepsTheScreen(t *testing.T) {
	p, _, _ := newTestPump(t)
	p.Rebind(nil)
	if err := p.Attach(); err != nil {
		t.Fatalf("Attach with no connection: %v", err)
	}
	if err := p.Feed([]byte("still recorded\r\n")); err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if !strings.Contains(string(p.Screen.Redraw()), "still recorded") {
		t.Error("the screen stopped being fed when there was nowhere to send")
	}
}

func sentContains(s *fakeSender, want string) bool {
	for _, f := range s.all() {
		if strings.Contains(string(f.Payload), want) {
			return true
		}
	}
	return false
}

// A viewer's window decides the screen's size. A screen left at its launch
// size wraps every row of the redraw a smaller viewer gets.
func TestResizeRepaintsAViewerAtTheNewSize(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	if err := p.Feed([]byte("pending")); err != nil {
		t.Fatal(err)
	}

	if err := p.Resize(20, 5); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if c, r := p.Screen.Size(); c != 20 || r != 5 {
		t.Errorf("screen is %dx%d, want 20x5", c, r)
	}
	replays := snd.ofType(wire.TypeReplay)
	if len(replays) != 2 {
		t.Fatalf("got %d replays, want the attach's and the resize's", len(replays))
	}
	if !bytes.Contains(replays[1].Payload, []byte("pending")) {
		t.Error("the repaint lost what was on the screen")
	}
	// The pending batch is in the repaint, so it must not follow it as well.
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if n := len(snd.ofType(wire.TypeOutput)); n != 0 {
		t.Errorf("%d output frames followed the repaint", n)
	}
}

func TestResizeWithNoViewerOnlyResizesTheScreen(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Resize(20, 5); err != nil {
		t.Fatal(err)
	}
	if c, r := p.Screen.Size(); c != 20 || r != 5 {
		t.Errorf("screen is %dx%d, want 20x5", c, r)
	}
	if n := len(snd.all()); n != 0 {
		t.Errorf("%d frames sent with nobody attached", n)
	}
}

// The same size again is not a change, or every fit would repaint.
func TestResizeToTheSameSizeOrNoWindowDoesNothing(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{40, 10}, {0, 10}, {40, 0}} {
		if err := p.Resize(size[0], size[1]); err != nil {
			t.Fatalf("Resize(%v): %v", size, err)
		}
	}
	if n := len(snd.ofType(wire.TypeReplay)); n != 1 {
		t.Errorf("got %d replays, want only the attach's", n)
	}
	if c, r := p.Screen.Size(); c != 40 || r != 10 {
		t.Errorf("screen is %dx%d, want 40x10", c, r)
	}
}

func TestResizeReportsARepaintThatCouldNotBeSent(t *testing.T) {
	p, snd, _ := newTestPump(t)
	if err := p.Attach(); err != nil {
		t.Fatal(err)
	}
	if err := p.Feed([]byte("x")); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("connection gone")
	snd.mu.Lock()
	snd.err = broken
	snd.mu.Unlock()
	if err := p.Resize(20, 5); !errors.Is(err, broken) {
		t.Errorf("Resize = %v, want %v", err, broken)
	}
}

// brokenOnce is a socket that has gone, until it is replaced.
type brokenOnce struct{ sends int }

func (b *brokenOnce) Send(wire.Frame) error { b.sends++; return io.ErrClosedPipe }

// A terminal nobody reads blocks its agent once it is full, so a socket that
// closes under a viewer must not end the reading.
func TestRunReadsOnWhenTheSocketIsGone(t *testing.T) {
	r, w := io.Pipe()
	gone := &brokenOnce{}
	p := NewPump(7, NewScreen(80, 24), gone)
	now := time.Now()
	p.Now = func() time.Time { now = now.Add(time.Second); return now }
	_ = p.Attach()
	ended := make(chan error, 1)
	go func() { ended <- p.Run(r) }()

	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		for _, s := range []string{"one ", "two ", "three"} {
			_, _ = w.Write([]byte(s))
		}
	}()
	select {
	case <-wrote:
	case err := <-ended:
		t.Fatalf("stopped reading: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the agent is blocked on its own terminal")
	}
	_ = w.Close()
	if err := <-ended; err != nil {
		t.Errorf("Run: %v", err)
	}
	if got := p.Screen.Text(); !strings.Contains(got, "one two three") {
		t.Errorf("the screen shows %q", got)
	}
	if gone.sends < 2 {
		t.Errorf("only %d sends failed: the test proves nothing", gone.sends)
	}
}
