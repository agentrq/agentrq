// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/authzanswer"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/daemon/wire"
)

type fakeLookup struct {
	at  Attachment
	err error
}

func (l fakeLookup) LookupSession(*http.Request, uint64) (Attachment, error) {
	return l.at, l.err
}

// viewerServer wires a relay to a real HTTP server, with a real daemon socket
// on the other side.
func viewerServer(t *testing.T, sessionID uint64) (*httptest.Server, *Relay, *fakeConn) {
	t.Helper()
	return viewerServerFor(t, sessionID, 3)
}

func viewerServerFor(t *testing.T, sessionID uint64, accountID int64) (*httptest.Server, *Relay, *fakeConn) {
	t.Helper()
	reg := NewRegistry("pod-a")
	daemon := &fakeConn{}
	reg.Add(11, daemon)
	relay := NewRelay(reg)

	h := &ViewerHandler{
		Relay:     relay,
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: 3, AccountID: accountID, ViewerName: "Ada"}},
		SessionID: func(*http.Request) uint64 { return sessionID },
	}
	return newServer(t, h), relay, daemon
}

// readSession reads the next frame that belongs to the session, skipping the
// presence announcements that arrive on the same socket.
func readSession(t *testing.T, ws *websocket.Conn, name string) wire.Frame {
	t.Helper()
	for {
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		typ, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("%s: read: %v", name, err)
		}
		if typ != websocket.BinaryMessage {
			t.Fatalf("%s: not a binary frame", name)
		}
		f, err := wire.Decode(data)
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		if f.Type != wire.TypeControl {
			return f
		}
	}
}

func dialViewer(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

// THE test the milestone asks for: bytes through a real WebSocket, both ways,
// byte-for-byte. Esc and invalid UTF-8 are the ones most likely to be
// "helpfully" transformed by something in the middle.
func TestBytesSurviveARealSocketInBothDirections(t *testing.T) {
	const sessionID = 7
	srv, relay, daemon := viewerServer(t, sessionID)
	ws := dialViewer(t, srv)

	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")

	payloads := map[string][]byte{
		"escape":       {0x1b},
		"csi clear":    []byte("\x1b[2K"),
		"invalid utf8": {0xff, 0xfe, 0x80},
		"nul":          {0x00, 0x00},
		"every byte":   allBytes(),
	}

	t.Run("daemon to browser", func(t *testing.T) {
		sender := &Session{Identity: Identity{MachineID: 11}}
		for name, payload := range payloads {
			f, err := wire.SessionFrame(wire.TypeOutput, sessionID, payload)
			if err != nil {
				t.Fatal(err)
			}
			relay.FromDaemon(sender, f)

			got := readSession(t, ws, name)
			if !bytes.Equal(got.Payload, payload) {
				t.Errorf("%s changed:\n got %#v\nwant %#v", name, got.Payload, payload)
			}
		}
	})

	t.Run("browser to daemon", func(t *testing.T) {
		for name, payload := range payloads {
			// Input frames only, on both the wait and the read. The relay
			// sends the daemon an attach control frame when the viewer
			// registers, and it sends it *after* the viewer is counted — so
			// waiting on "any frame" here can finish on that attach, before
			// the keystroke has gone anywhere, and then compare the attach's
			// JSON against the bytes this test wrote. That is exactly how
			// this failed in CI.
			before := daemon.countOfType(wire.TypeInput)

			f, err := wire.SessionFrame(wire.TypeInput, sessionID, payload)
			if err != nil {
				t.Fatal(err)
			}
			b, err := f.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
				t.Fatalf("%s: write: %v", name, err)
			}

			waitFor(t, func() bool { return daemon.countOfType(wire.TypeInput) > before },
				name+": never reached the daemon")

			got, ok := daemon.lastOfType(wire.TypeInput)
			if !ok {
				t.Fatalf("%s: no input frame reached the daemon", name)
			}
			if !bytes.Equal(got.Payload, payload) {
				t.Errorf("%s changed on the way in:\n got %#v\nwant %#v", name, got.Payload, payload)
			}
		}
	})
}

func allBytes() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// Without this, an attached browser could type into any session on that
// machine by changing a number in the frame it sends.
func TestAViewerCannotTypeIntoAnotherSession(t *testing.T) {
	const mine = 7
	srv, relay, daemon := viewerServer(t, mine)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(mine) == 1 }, "never attached")

	// Claim a different session in the frame.
	f, err := wire.SessionFrame(wire.TypeInput, 999, []byte("rm -rf /\r"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		t.Fatal(err)
	}

	// Waited on by type, not by count: attaching makes the relay send the
	// daemon a control frame first, so "any frame has arrived" is satisfied
	// before the keystroke has gone anywhere near it.
	waitFor(t, func() bool {
		_, ok := daemon.firstOfType(wire.TypeInput)
		return ok
	}, "the keystroke never reached the daemon")

	got, _ := daemon.firstOfType(wire.TypeInput)
	if got.SessionID != mine {
		t.Errorf("input was delivered to session %d, want %d — a viewer escaped its session",
			got.SessionID, mine)
	}
}

// A terminal panel that connects and then shows nothing is the worst version
// of this failure, because it looks like the agent is simply quiet.
func TestAttachToAMachineHeldElsewhereIsRefusedBeforeUpgrading(t *testing.T) {
	reg := NewRegistry("pod-a") // holds nothing
	h := &ViewerHandler{
		Relay:     NewRelay(reg),
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-b"}},
		SessionID: func(*http.Request) uint64 { return 7 },
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err == nil {
		t.Fatal("the connection was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusConflict {
		t.Errorf("the viewer was answered %v, want 409 naming the problem", resp)
	}
}

func TestViewerHandlerRefusesNonsense(t *testing.T) {
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})

	t.Run("no session in the path", func(t *testing.T) {
		h := &ViewerHandler{Relay: NewRelay(reg), Lookup: fakeLookup{at: Attachment{MachineID: 11}},
			SessionID: func(*http.Request) uint64 { return 0 }}
		srv := httptest.NewServer(h)
		defer srv.Close()
		_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err == nil || resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("the viewer was answered %v, want 422", resp)
		}
	})

	t.Run("session the caller may not see", func(t *testing.T) {
		h := &ViewerHandler{Relay: NewRelay(reg),
			Lookup:    fakeLookup{err: errors.New("session not found")},
			SessionID: func(*http.Request) uint64 { return 7 }}
		srv := httptest.NewServer(h)
		defer srv.Close()
		_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err == nil || resp.StatusCode != http.StatusNotFound {
			t.Errorf("the viewer was answered %v, want 404", resp)
		}
	})
}

// The handler audits a detach after removing the viewer. Wait for both
// before reading or replacing the audit logger.
func awaitViewerDetach(t *testing.T, srv *httptest.Server) func() {
	t.Helper()
	done := make(chan struct{})
	srv.Config.Handler.(*ViewerHandler).OnDetach = func(*http.Request, uint64, Attachment) { close(done) }
	return func() {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the viewer never finished detaching")
		}
	}
}

// Detaching on disconnect is what stops a dead browser holding a session's
// stream open forever.
func TestClosingTheBrowserDetaches(t *testing.T) {
	const sessionID = 7
	srv, relay, _ := viewerServer(t, sessionID)
	detached := awaitViewerDetach(t, srv)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "never attached")

	_ = ws.Close()
	detached()
	if relay.Viewers(sessionID) != 0 || len(relay.rates) != 0 {
		t.Fatal("the relay kept the viewer or its rate counter after disconnect")
	}
}

// The audit record is the attach, and only the attach.
//
// Keystrokes are credentials, tokens and file contents. Recording them would
// build the most sensitive log in the system to answer a question nobody
// asked; that somebody opened this session is the fact worth keeping.
func TestTheAttachIsAuditedAndTheKeystrokesAreNot(t *testing.T) {
	const sessionID = 7

	var logged syncBuffer
	previous := log.Logger
	log.Logger = zerolog.New(&logged)
	t.Cleanup(func() { log.Logger = previous })

	srv, relay, _ := viewerServer(t, sessionID)
	detached := awaitViewerDetach(t, srv)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")

	secret := []byte("hunter2-my-actual-password\r")
	f, err := wire.SessionFrame(wire.TypeInput, sessionID, secret)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		t.Fatal(err)
	}
	_ = ws.Close()
	detached()
	out := logged.String()

	for _, want := range []string{"terminal attached", "terminal detached", `"action":"machine.terminal.attach"`, `"action":"machine.terminal.detach"`,
		`"audit":1`, `"user_id":"00000000003"`, `"session_id":7`, `"machine_id":"0000000000B"`, `"ip":"127.0.0.1"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the audit record does not mention %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Errorf("a keystroke reached the log:\n%s", out)
	}
}

// Presence reaches the browser over the same socket as the terminal traffic.
func TestPresenceReachesTheBrowser(t *testing.T) {
	const sessionID = 7
	srv, relay, _ := viewerServer(t, sessionID)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")

	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	frame, err := wire.Decode(data)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	c, err := wire.ParseControl(frame)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if c.Op != wire.OpPresence {
		t.Fatalf("first frame was %s, want a presence announcement", c.Op)
	}
	var p wire.Presence
	if err := json.Unmarshal(c.Body, &p); err != nil {
		t.Fatalf("presence body: %v", err)
	}
	if p.SessionID != sessionID || len(p.Viewers) != 1 || p.Viewers[0] != "Ada" {
		t.Errorf("the presence frame is %+v, want session %d with the one viewer Ada", p, sessionID)
	}
}

// A browser cannot name a session — it holds base62 ids and the header wants a
// number — so it names none, and this side supplies it.
//
// This is the test that was missing. Input over a real socket was covered, but
// always with a frame a Go client had built, and a Go client has the number to
// hand. The browser does not, and the keystroke it actually sends looks like
// this one.
func TestAViewerNeedNotNameItsSession(t *testing.T) {
	const sessionID = 7
	srv, relay, daemon := viewerServer(t, sessionID)
	ws := dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")

	// Exactly what the browser puts on the wire: type, eight zero bytes where
	// the session would be, then the keystroke.
	raw := make([]byte, 9+1)
	raw[0] = byte(wire.TypeInput)
	raw[9] = 'y'
	if err := ws.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatal(err)
	}

	// Waited on by type, not by count: attaching makes the relay send the
	// daemon a control frame first, so "any frame has arrived" is satisfied
	// before the keystroke has gone anywhere near it.
	waitFor(t, func() bool {
		_, ok := daemon.firstOfType(wire.TypeInput)
		return ok
	}, "the keystroke never reached the daemon")

	got, _ := daemon.firstOfType(wire.TypeInput)
	if string(got.Payload) != "y" {
		t.Errorf("the daemon got the keystroke %q, want \"y\"", got.Payload)
	}
	// Supplied here, from the socket the viewer attached to, which is what
	// stops a browser typing into another session by changing a number.
	if got.SessionID != sessionID {
		t.Errorf("the keystroke was addressed to session %d, want %d", got.SessionID, sessionID)
	}
}

// An open terminal closes once its person is kept out, and is watched no
// longer than it is open.
func TestAnOpenTerminalClosesForAPersonKeptOut(t *testing.T) {
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	out := make(chan struct{})
	watched := make(chan context.Context, 1)
	srv := httptest.NewServer(&ViewerHandler{
		Relay:     NewRelay(reg),
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: 3, AccountID: 3}},
		SessionID: func(*http.Request) uint64 { return 7 },
		KeptOut: func(ctx context.Context, userID, _ int64) <-chan struct{} {
			if userID != 3 {
				t.Errorf("watching over account %d", userID)
			}
			watched <- ctx
			return out
		},
	})
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctx := <-watched
	if ctx.Err() != nil {
		t.Error("the watch ended before the terminal")
	}
	close(out)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		t.Error("the terminal stayed open")
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("still watching a terminal that closed")
	}
}

// An add-on's no keeps a terminal shut, and closes one that is open.
func TestATerminalTheAddOnRefuses(t *testing.T) {
	// The other doors' answer for what is not there, which this one's must be.
	notThere := httptest.NewRecorder()
	authzanswer.NotFound(notThere)
	for want, err := range map[int]error{
		http.StatusNotFound:           authz.ErrForbidden, // as one that is not there
		http.StatusServiceUnavailable: fmt.Errorf("%w: down", authz.ErrUnavailable),
	} {
		h := &ViewerHandler{Lookup: fakeLookup{err: err}, SessionID: func(*http.Request) uint64 { return 7 }}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != want {
			t.Errorf("%v: %d, want %d", err, w.Code, want)
		}
		if want == http.StatusNotFound && (w.Body.String() != notThere.Body.String() || !reflect.DeepEqual(w.Header(), notThere.Header())) {
			t.Errorf("refused: %q %v, want %q %v", w.Body, w.Header(), notThere.Body, notThere.Header())
		}
	}

	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	out := make(chan struct{})
	srv := httptest.NewServer(&ViewerHandler{
		Relay: NewRelay(reg),
		Lookup: fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: 3, AccountID: 3,
			Watch: func(context.Context, <-chan struct{}) <-chan struct{} { return out }}},
		SessionID: func(*http.Request) uint64 { return 7 },
	})
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	close(out)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		t.Error("the terminal stayed open")
	}
}

// A refusal about the account is told apart from a terminal that is not there.
func TestATerminalRefusedForItsAccount(t *testing.T) {
	// And an add-on that does not answer is a 503, as at every other door.
	down := httptest.NewRecorder()
	(&ViewerHandler{Lookup: fakeLookup{err: auth.ErrUnavailable}, SessionID: func(*http.Request) uint64 { return 7 }}).
		ServeHTTP(down, httptest.NewRequest(http.MethodGet, "/", nil))
	if down.Code != http.StatusServiceUnavailable {
		t.Errorf("no answer: %d", down.Code)
	}
	for want, err := range map[int]error{http.StatusForbidden: auth.ErrAccountNotAllowed, http.StatusConflict: auth.ErrPageAccount} {
		h := &ViewerHandler{Lookup: fakeLookup{err: err}, SessionID: func(*http.Request) uint64 { return 7 }}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != want || w.Header().Get(auth.RefusalHeader) != err.Error() {
			t.Errorf("%v: %d %v", err, w.Code, w.Header())
		}
	}
}

// All the requests resolve to the same person and session, as repeated
// connections with one ticket do.
func TestConcurrentViewerUpgrades(t *testing.T) {
	srv, relay, _ := viewerServer(t, 7)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	start := make(chan struct{})
	type result struct {
		ws     *websocket.Conn
		status int
		err    error
	}
	results := make(chan result, 2*maxSessionViewers)
	for range cap(results) {
		go func() {
			<-start
			ws, resp, err := websocket.DefaultDialer.Dial(url, nil)
			var status int
			if resp != nil {
				status = resp.StatusCode
				resp.Body.Close()
			}
			results <- result{ws, status, err}
		}()
	}
	close(start)
	var open []*websocket.Conn
	for range cap(results) {
		got := <-results
		if got.err == nil {
			open = append(open, got.ws)
		} else if got.status != http.StatusTooManyRequests {
			t.Errorf("upgrade returned %d: %v", got.status, got.err)
		}
	}
	if len(open) != maxSessionViewers {
		t.Errorf("upgraded %d connections, want %d", len(open), maxSessionViewers)
	}
	for _, ws := range open {
		_ = ws.Close()
	}
	waitFor(t, func() bool {
		relay.mu.RLock()
		defer relay.mu.RUnlock()
		return relay.total == 0 && len(relay.perPerson) == 0 && len(relay.perSession) == 0
	}, "viewer reservations leaked")
	dialViewer(t, srv)
}

func TestViewerReservationLimits(t *testing.T) {
	r := NewRelay(nil)
	for i := range maxViewers {
		if !r.reserve(int64(i/maxPersonViewers+1), uint64(i+1)) {
			t.Fatalf("reservation %d refused", i)
		}
		if i+1 == maxPersonViewers && r.reserve(1, maxViewers+1) {
			t.Fatal("another terminal bypassed the person limit")
		}
	}
	if r.reserve(maxViewers+1, maxViewers+1) {
		t.Fatal("another person bypassed the server limit")
	}
	r.release(1, 1)
	if !r.reserve(1, 1) {
		t.Fatal("released slot unavailable")
	}
}

func TestFailedViewerUpgradeReleasesSlot(t *testing.T) {
	srv, r, _ := viewerServer(t, 7)
	for range maxSessionViewers + 1 {
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid upgrade returned %d", w.Code)
		}
	}
	r.CloseAccount(3)
	ws := dialViewer(t, srv)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("attach after deletion succeeded")
	}
	waitFor(t, func() bool {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.total == 0
	}, "failed attach held a reservation")
}

func TestViewerQueueBoundsBytesAndClosesOnWriteError(t *testing.T) {
	v := &viewerConn{ws: liveSocket(t), out: make(chan []byte, viewerQueueSize)}
	f := outFrame(t, 7, make([]byte, wire.MaxPayload))
	for range 2 {
		if err := v.Send(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Send(f); !errors.Is(err, errViewerSlow) || !v.closed.Load() {
		t.Fatalf("overfull queue returned %v, closed %v", err, v.closed.Load())
	}
	v.writeLoop(nil) // the socket closed with writes still pending
	if got := v.queued.Load(); got != maxFrame {
		t.Errorf("queued %d bytes", got)
	}
}
