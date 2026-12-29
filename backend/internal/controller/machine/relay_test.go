// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

type fakeViewer struct {
	who    string
	mu     sync.Mutex
	got    []wire.Frame
	err    error
	closed bool
}

func (v *fakeViewer) Name() string { return v.who }

func (v *fakeViewer) Send(f wire.Frame) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err != nil {
		return v.err
	}
	v.got = append(v.got, f)
	return nil
}

func (v *fakeViewer) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	return nil
}

// frames is what reached the terminal. Control frames are presence
// announcements rather than session traffic, and are asked for separately.
func (v *fakeViewer) frames() []wire.Frame {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]wire.Frame, 0, len(v.got))
	for _, f := range v.got {
		if f.Type != wire.TypeControl {
			out = append(out, f)
		}
	}
	return out
}

// presence is the most recent list of viewers this one was told about, and
// how many times it has been told.
func (v *fakeViewer) presence(t *testing.T) ([]string, int) {
	names, _, n := v.presenceWithSelf(t)
	return names, n
}

// presenceWithSelf also returns where the viewer was told it sits in the list.
func (v *fakeViewer) presenceWithSelf(t *testing.T) ([]string, int, int) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	var names []string
	you, n := 0, 0
	for _, f := range v.got {
		if f.Type != wire.TypeControl {
			continue
		}
		c, err := wire.ParseControl(f)
		if err != nil || c.Op != wire.OpPresence {
			continue
		}
		var p wire.Presence
		if err := json.Unmarshal(c.Body, &p); err != nil {
			t.Fatalf("presence body: %v", err)
		}
		names = p.Viewers
		you = p.You
		n++
	}
	return names, you, n
}

func (v *fakeViewer) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

func relayWithMachine(t *testing.T) (*Relay, *Registry, *fakeConn) {
	t.Helper()
	reg := NewRegistry("pod-a")
	c := &fakeConn{}
	reg.Add(11, c)
	return NewRelay(reg), reg, c
}

func outFrame(t *testing.T, session uint64, payload []byte) wire.Frame {
	t.Helper()
	f, err := wire.SessionFrame(wire.TypeOutput, session, payload)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOutputReachesEveryViewer(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	r, _, _ := relayWithMachine(t)
	a, b := &fakeViewer{}, &fakeViewer{}

	if err := r.Attach(7, 11, a); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if err := r.Attach(7, 11, b); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if r.Viewers(7) != 2 {
		t.Fatalf("viewers = %d", r.Viewers(7))
	}

	payload := []byte{0x1b, '[', '2', 'K', 0xff, 0x00}
	r.FromDaemon(sender, outFrame(t, 7, payload))

	for name, v := range map[string]*fakeViewer{"a": a, "b": b} {
		fs := v.frames()
		if len(fs) != 1 {
			t.Fatalf("viewer %s got %d frames", name, len(fs))
		}
		if !bytes.Equal(fs[0].Payload, payload) {
			t.Errorf("viewer %s payload changed: %#v", name, fs[0].Payload)
		}
	}
}

// Asking again would make the daemon repaint for everyone every time somebody
// opened a second tab.
func TestOnlyTheFirstViewerAsksTheDaemonToAttach(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	if err := r.Attach(7, 11, &fakeViewer{}); err != nil {
		t.Fatal(err)
	}
	after := conn.count()
	if after != 1 {
		t.Fatalf("daemon received %d frames for the first attach, want 1", after)
	}
	if err := r.Attach(7, 11, &fakeViewer{}); err != nil {
		t.Fatal(err)
	}
	if conn.count() != after {
		t.Error("a second viewer made the daemon repaint for everyone")
	}
}

func TestTheDaemonIsToldWhenTheLastViewerLeaves(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	a, b := &fakeViewer{}, &fakeViewer{}
	if err := r.Attach(7, 11, a); err != nil {
		t.Fatal(err)
	}
	if err := r.Attach(7, 11, b); err != nil {
		t.Fatal(err)
	}
	before := conn.count()

	r.Detach(7, a)
	if conn.count() != before {
		t.Error("the daemon was told to detach while somebody was still watching")
	}
	r.Detach(7, b)
	if conn.count() != before+1 {
		t.Error("the daemon was not told when the last viewer left")
	}
	if r.Viewers(7) != 0 {
		t.Errorf("viewers = %d after everyone left", r.Viewers(7))
	}
}

// One slow browser must not stall a session for everyone else, nor back up
// into the daemon.
func TestASlowViewerIsDroppedRatherThanBlockingTheOthers(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	srv, r, _ := viewerServer(t, 7)
	good := &fakeViewer{}
	if err := r.Attach(7, 11, good); err != nil {
		t.Fatal(err)
	}
	bad := dialViewer(t, srv)
	waitFor(t, func() bool { return r.Viewers(7) == 2 }, "the viewer never attached")

	// Hold its writer, as a browser that stopped reading does.
	var stalled *viewerConn
	r.mu.RLock()
	for v := range r.viewers[7] {
		if c, ok := v.(*viewerConn); ok {
			stalled = c
		}
	}
	r.mu.RUnlock()
	stalled.mu.Lock()
	release := sync.OnceFunc(stalled.mu.Unlock)
	defer release()

	// The writer takes one frame in hand before it waits.
	const sent = viewerQueueSize + 2
	for range sent {
		r.FromDaemon(sender, outFrame(t, 7, []byte("hello")))
	}
	if len(good.frames()) != sent {
		t.Error("the working viewer missed a frame because of the broken one")
	}
	if !stalled.closed.Load() {
		t.Error("the stalled viewer was not closed")
	}
	waitFor(t, func() bool { return r.Viewers(7) == 1 }, "the stalled viewer stayed attached")
	release()
	_ = bad.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, _, err := bad.ReadMessage(); err != nil {
			if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
				t.Error("the stalled viewer's socket stayed open")
			}
			return
		}
	}
}

// Output queues from the attach, so it is written from then too: what follows
// the attach may wait for the database.
func TestAViewerIsWrittenToBeforeItsAttachIsCounted(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	srv, r, _ := viewerServer(t, 7)
	resume := make(chan struct{})
	srv.Config.Handler.(*ViewerHandler).OnAttach = func(*http.Request, uint64, Attachment) { <-resume }
	defer close(resume)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return r.Viewers(7) == 1 }, "the viewer never attached")

	r.FromDaemon(sender, outFrame(t, 7, []byte("hello")))
	if got := readSession(t, ws, "during the count"); string(got.Payload) != "hello" {
		t.Errorf("read %q", got.Payload)
	}
}

// A stall of some seconds on a busy terminal is a few hundred small frames,
// far under the bytes that mean a browser fell behind.
func TestAShortStallDoesNotCutAViewerOff(t *testing.T) {
	v := &viewerConn{out: make(chan []byte, viewerQueueSize)}
	f := outFrame(t, 7, make([]byte, 512))
	for i := range 10 * 40 {
		if err := v.Send(f); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
}

// A terminal panel that opens, shows nothing and gives no reason is worse than
// an error.
func TestAttachingToAMachineHeldElsewhereIsRefused(t *testing.T) {
	r := NewRelay(NewRegistry("pod-a")) // holds nothing
	if err := r.Attach(7, 11, &fakeViewer{}); !errors.Is(err, ErrSessionNotHere) {
		t.Errorf("error = %v, want ErrSessionNotHere", err)
	}
}

// A viewer must not be able to synthesise output or an exit, which would let
// one browser lie to every other viewer of the same session.
func TestAViewerMaySendOnlyInputAndResize(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	v := &fakeViewer{}
	if err := r.Attach(7, 11, v); err != nil {
		t.Fatal(err)
	}
	before := conn.count()

	for _, typ := range []wire.Type{wire.TypeInput, wire.TypeResize} {
		f, err := wire.SessionFrame(typ, 7, []byte(`{"cols":80,"rows":24}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.FromViewer(7, v, f); err != nil {
			t.Errorf("FromViewer(%s) = %v, want it allowed", typ, err)
		}
	}
	if conn.count() != before+2 {
		t.Errorf("input and resize did not reach the daemon")
	}

	for _, typ := range []wire.Type{wire.TypeOutput, wire.TypeExit, wire.TypeReplay} {
		f, err := wire.SessionFrame(typ, 7, []byte("x"))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.FromViewer(7, v, f); err == nil {
			t.Errorf("a viewer was allowed to send %s", typ)
		}
	}
}

func TestInputToAnUnattachedSessionIsRefused(t *testing.T) {
	r, _, _ := relayWithMachine(t)
	f, err := wire.SessionFrame(wire.TypeInput, 99, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.FromViewer(99, nil, f); !errors.Is(err, ErrSessionNotHere) {
		t.Errorf("error = %v, want ErrSessionNotHere", err)
	}
}

func TestRelayRatesFollowViewers(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	r, _, _ := relayWithMachine(t)
	f := outFrame(t, 7, []byte("hello"))
	r.FromDaemon(sender, f)
	if len(r.rates) != 0 {
		t.Fatal("unwatched output created a rate counter")
	}
	v := &fakeViewer{}
	if err := r.Attach(7, 11, v); err != nil {
		t.Fatal(err)
	}
	other := &Session{Identity: Identity{MachineID: 12}}
	r.FromDaemon(other, f)
	if len(v.frames()) != 0 || r.rates[7].used != 0 {
		t.Fatal("foreign output reached a viewer or used the terminal's budget")
	}
	r.FromDaemon(sender, f)
	if len(v.frames()) != 1 || r.rates[7].used != len(f.Payload) {
		t.Fatal("watched output was not delivered and counted")
	}
	second := &fakeViewer{}
	if err := r.Attach(7, 11, second); err != nil {
		t.Fatal(err)
	}
	r.Detach(7, v)
	if r.rates[7].used != len(f.Payload) {
		t.Fatal("a change of viewers reset the terminal's budget")
	}
	r.Detach(7, second)
	r.FromDaemon(sender, f)
	if len(r.rates) != 0 {
		t.Fatal("late output left a rate counter after the last viewer detached")
	}
}

// Twenty busy terminals held up for ten seconds arrive all at once.
func TestABacklogOfOutputIsNotDropped(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	r, _, _ := relayWithMachine(t)
	const terminals, frames = 20, 10 * 40
	v := &fakeViewer{}
	for id := range uint64(terminals) {
		if err := r.Attach(id+1, 11, v); err != nil {
			t.Fatal(err)
		}
	}
	before := len(v.frames())
	for i := range terminals * frames {
		r.FromDaemon(sender, outFrame(t, uint64(i%terminals+1), []byte("x")))
	}
	if got := len(v.frames()) - before; got != terminals*frames {
		t.Fatalf("delivered %d of %d queued frames", got, terminals*frames)
	}
}

func TestRelayFrameLimitIsPerConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _, _ := relayWithMachine(t)
		v := &fakeViewer{}
		if err := r.Attach(7, 11, v); err != nil {
			t.Fatal(err)
		}
		sender := &Session{Identity: Identity{MachineID: 11}}
		for i := range daemonFrameLimit {
			r.FromDaemon(sender, wire.Frame{Type: wire.TypeOutput, SessionID: uint64(i + 8)})
		}
		f := outFrame(t, 7, []byte("hello"))
		r.FromDaemon(sender, f)
		if len(v.frames()) != 0 || len(r.rates) != 1 {
			t.Fatal("unwatched frames bypassed the connection limit or allocated session counters")
		}
		r.FromDaemon(&Session{Identity: sender.Identity}, f)
		if len(v.frames()) != 1 {
			t.Fatal("a new connection inherited the frame limit")
		}
		time.Sleep(RateWindow)
		r.FromDaemon(sender, f)
		if len(v.frames()) != 2 {
			t.Fatal("the connection was still limited after the window elapsed")
		}
	})
}

// Megabytes a second is not somebody working, it is a process that has gone
// wrong. The daemon's own resync is what repairs the viewer's screen.
func TestTheRateCapStopsARunawaySession(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	r, _, _ := relayWithMachine(t)
	v := &fakeViewer{}
	if err := r.Attach(7, 11, v); err != nil {
		t.Fatal(err)
	}

	chunk := bytes.Repeat([]byte("x"), 64*1024)
	sent := 0
	for i := 0; i < 64; i++ { // 4 MiB in one window
		r.FromDaemon(sender, outFrame(t, 7, chunk))
		sent++
	}

	got := len(v.frames())
	if got == sent {
		t.Error("the rate cap let everything through")
	}
	if got == 0 {
		t.Error("the rate cap blocked everything, including the start of the window")
	}
	// Roughly the cap's worth got through, not four times it.
	if got*len(chunk) > RateLimit*2 {
		t.Errorf("forwarded %d bytes against a %d cap", got*len(chunk), RateLimit)
	}
}

// Separate sessions have separate budgets: one noisy session must not silence
// a quiet one.
func TestTheRateCapIsPerSession(t *testing.T) {
	sender := &Session{Identity: Identity{MachineID: 11}}
	r, _, _ := relayWithMachine(t)
	noisy, quiet := &fakeViewer{}, &fakeViewer{}
	if err := r.Attach(7, 11, noisy); err != nil {
		t.Fatal(err)
	}
	if err := r.Attach(8, 11, quiet); err != nil {
		t.Fatal(err)
	}

	chunk := bytes.Repeat([]byte("x"), 64*1024)
	for i := 0; i < 64; i++ {
		r.FromDaemon(sender, outFrame(t, 7, chunk))
	}
	r.FromDaemon(sender, outFrame(t, 8, []byte("just a little")))

	if len(quiet.frames()) != 1 {
		t.Error("a noisy session silenced a quiet one")
	}
}

// Two people on one terminal is allowed. Being surprised by it is not: a
// keystroke arriving from nowhere is indistinguishable from a machine that has
// gone wrong, so every viewer is told who else is here.
func TestViewersAreToldWhoElseIsWatching(t *testing.T) {
	r, _, _ := relayWithMachine(t)
	const session = 9

	ada := &fakeViewer{who: "Ada"}
	if err := r.Attach(session, 11, ada); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if names, n := ada.presence(t); n != 1 || len(names) != 1 || names[0] != "Ada" {
		t.Fatalf("first viewer was told %v after %d announcements", names, n)
	}

	grace := &fakeViewer{who: "Grace"}
	if err := r.Attach(session, 11, grace); err != nil {
		t.Fatalf("second attach: %v", err)
	}

	// Both of them, and sorted, so the UI does not reshuffle the names on
	// every announcement.
	want := []string{"Ada", "Grace"}
	for _, v := range []*fakeViewer{ada, grace} {
		names, _ := v.presence(t)
		if len(names) != 2 || names[0] != want[0] || names[1] != want[1] {
			t.Errorf("%s was told %v, want %v", v.who, names, want)
		}
	}

	// And when one leaves, the other stops being told the terminal is shared.
	r.Detach(session, grace)
	if names, _ := ada.presence(t); len(names) != 1 || names[0] != "Ada" {
		t.Errorf("after a viewer left, the remaining one was told %v", names)
	}
}

// The same person in two tabs is two entries. That is the honest answer: it is
// two terminals, and both of them can type.
func TestTheSamePersonTwiceIsTwoViewers(t *testing.T) {
	r, _, _ := relayWithMachine(t)
	const session = 9

	first := &fakeViewer{who: "Ada"}
	second := &fakeViewer{who: "Ada"}
	_ = r.Attach(session, 11, first)
	_ = r.Attach(session, 11, second)

	// Two identical names, and each tab is told which of the two it is —
	// there is no way to work that out from the list alone.
	firstNames, firstSelf, _ := first.presenceWithSelf(t)
	_, secondSelf, _ := second.presenceWithSelf(t)
	if len(firstNames) != 2 {
		t.Errorf("two tabs were reported as %v", firstNames)
	}
	if firstSelf == secondSelf {
		t.Errorf("both tabs were told they are viewer %d", firstSelf)
	}
}

// The last viewer leaving is a detach, not an announcement to nobody.
func TestTheLastViewerLeavingAnnouncesNothing(t *testing.T) {
	r, _, daemon := relayWithMachine(t)
	const session = 9

	v := &fakeViewer{who: "Ada"}
	_ = r.Attach(session, 11, v)
	before, _ := v.presence(t)
	r.Detach(session, v)

	if _, n := v.presence(t); n != len(before) {
		t.Errorf("a departed viewer was sent a presence update")
	}
	if got := daemon.lastFrame(); got.Type != wire.TypeControl {
		t.Fatalf("the daemon was not told to detach")
	}
}

// A viewer whose socket has already gone must not be reaped from inside an
// announcement it provoked — that re-enters Detach from within Detach.
func TestAnnouncingToADeadViewerDoesNotReapIt(t *testing.T) {
	r, _, _ := relayWithMachine(t)
	const session = 9

	dead := &fakeViewer{who: "Gone", err: errors.New("socket closed")}
	live := &fakeViewer{who: "Ada"}
	_ = r.Attach(session, 11, dead)
	_ = r.Attach(session, 11, live)

	if r.Viewers(session) != 2 {
		t.Fatalf("a failed announcement changed the viewer count")
	}
	if dead.isClosed() {
		t.Errorf("a failed announcement closed the viewer")
	}
}

// The server types into a session nobody is watching.
//
// This is the whole reason SendInput exists apart from FromViewer: a task that
// asks for a clean context sends /clear whether or not a browser happens to be
// attached, and FromViewer refuses a session with no viewer because its
// bookkeeping is populated by Attach.
func TestTheServerCanTypeIntoAnUnwatchedSession(t *testing.T) {
	r, _, conn := relayWithMachine(t)

	if err := r.SendInput(11, 42, []byte("/clear\r")); err != nil {
		t.Fatalf("SendInput: %v", err)
	}

	if n := conn.count(); n != 1 {
		t.Fatalf("frames sent = %d, want 1 (no attach, just the keystrokes)", n)
	}
	f, ok := conn.firstOfType(wire.TypeInput)
	if !ok {
		t.Fatal("no input frame reached the daemon")
	}
	if f.SessionID != 42 {
		t.Errorf("session = %d, want 42", f.SessionID)
	}
	// Exactly the bytes asked for. A relay that rewrote input would be a relay
	// that could get it wrong.
	if !bytes.Equal(f.Payload, []byte("/clear\r")) {
		t.Errorf("payload = %q, want %q", f.Payload, "/clear\r")
	}
	// No viewer was attached, and none was needed.
	if n := r.Viewers(42); n != 0 {
		t.Errorf("viewers = %d, want 0", n)
	}
}

// A machine this instance does not hold cannot be typed into, and says so
// rather than reporting a write that went nowhere.
func TestTypingIntoAMachineHeldElsewhereFails(t *testing.T) {
	r, _, _ := relayWithMachine(t)

	if err := r.SendInput(999, 42, []byte("/clear\r")); err == nil {
		t.Error("SendInput to an unheld machine returned nil, want an error")
	}
}

func resizeFrom(t *testing.T, cols, rows uint16) wire.Frame {
	t.Helper()
	body, err := json.Marshal(wire.Resize{Cols: cols, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	f, err := wire.SessionFrame(wire.TypeResize, 7, body)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// lastSize is the size the daemon was last told, and how many resizes it got.
func lastSize(t *testing.T, c *fakeConn) (wire.Resize, int) {
	t.Helper()
	f, ok := c.lastOfType(wire.TypeResize)
	if !ok {
		return wire.Resize{}, 0
	}
	var r wire.Resize
	if err := json.Unmarshal(f.Payload, &r); err != nil {
		t.Fatalf("resize payload %q: %v", f.Payload, err)
	}
	return r, c.countOfType(wire.TypeResize)
}

// Two windows on one terminal: the last to resize used to win, and the
// narrower one wrapped every row the agent drew, lines on top of each other.
func TestTheTerminalIsTheSmallestWindowWatching(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	small, big := &fakeViewer{who: "small"}, &fakeViewer{who: "big"}
	for _, v := range []*fakeViewer{small, big} {
		if err := r.Attach(7, 11, v); err != nil {
			t.Fatal(err)
		}
	}

	if err := r.FromViewer(7, small, resizeFrom(t, 100, 40)); err != nil {
		t.Fatal(err)
	}
	if got, _ := lastSize(t, conn); got != (wire.Resize{Cols: 100, Rows: 40}) {
		t.Fatalf("size = %+v, want the only window's 100x40", got)
	}

	// Wider but shorter: columns and rows are each the smallest.
	if err := r.FromViewer(7, big, resizeFrom(t, 120, 30)); err != nil {
		t.Fatal(err)
	}
	if got, _ := lastSize(t, conn); got != (wire.Resize{Cols: 100, Rows: 30}) {
		t.Errorf("size = %+v, want 100x30", got)
	}

	// The small window leaves: the one still here gets its own size back.
	r.Detach(7, small)
	if got, _ := lastSize(t, conn); got != (wire.Resize{Cols: 120, Rows: 30}) {
		t.Errorf("size after the small window left = %+v, want 120x30", got)
	}
}

// A window leaving that changes nothing sends nothing, and neither does one
// leaving before anybody has a size.
func TestALeavingWindowResizesOnlyWhenTheSizeChanges(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	a, b, c := &fakeViewer{who: "a"}, &fakeViewer{who: "b"}, &fakeViewer{who: "c"}
	for _, v := range []*fakeViewer{a, b, c} {
		if err := r.Attach(7, 11, v); err != nil {
			t.Fatal(err)
		}
	}
	r.Detach(7, c) // nobody has a size yet
	if _, n := lastSize(t, conn); n != 0 {
		t.Fatalf("%d resizes before any window had a size", n)
	}

	if err := r.FromViewer(7, a, resizeFrom(t, 80, 24)); err != nil {
		t.Fatal(err)
	}
	if err := r.FromViewer(7, b, resizeFrom(t, 80, 24)); err != nil {
		t.Fatal(err)
	}
	_, before := lastSize(t, conn)
	r.Detach(7, b) // same size as the one staying
	if _, n := lastSize(t, conn); n != before {
		t.Errorf("a window of the same size leaving sent %d resizes", n-before)
	}
}

// A malformed or empty resize is not a window size: it is passed on for the
// daemon to report, and remembers nothing. A frame from a viewer that has
// already gone records nothing either.
func TestAResizeThatIsNotAWindowIsPassedOn(t *testing.T) {
	r, _, conn := relayWithMachine(t)
	v := &fakeViewer{}
	if err := r.Attach(7, 11, v); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"{", `{"cols":0,"rows":24}`} {
		f, err := wire.SessionFrame(wire.TypeResize, 7, []byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.FromViewer(7, v, f); err != nil {
			t.Fatal(err)
		}
		if got, ok := conn.lastOfType(wire.TypeResize); !ok || string(got.Payload) != payload {
			t.Errorf("resize %q was not passed on as it was", payload)
		}
	}

	_, n := lastSize(t, conn)
	if err := r.FromViewer(7, &fakeViewer{}, resizeFrom(t, 50, 10)); err != nil {
		t.Fatal(err)
	}
	if _, after := lastSize(t, conn); after != n {
		t.Error("a window that is not attached resized the terminal")
	}
	if err := r.FromViewer(7, v, resizeFrom(t, 90, 30)); err != nil {
		t.Fatal(err)
	}
	if got, _ := lastSize(t, conn); got != (wire.Resize{Cols: 90, Rows: 30}) {
		t.Errorf("size = %+v, want 90x30: a window not attached was counted", got)
	}
}
