// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/daemon/wire"
)

// liveAuth is an Authenticator that accepts one token.
type liveAuth struct {
	fakeAuth
	token    string
	identity Identity
	disabled bool
}

func (a *liveAuth) AuthenticateMachine(_ context.Context, token string) (Identity, error) {
	if token != a.token {
		return Identity{}, ErrUnknownToken
	}
	if a.disabled {
		return Identity{}, ErrMachineDisabled
	}
	return a.identity, nil
}

// dial connects to a test server as a daemon would.
func dial(t *testing.T, srv *httptest.Server, headers http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	ws, resp, err := websocket.DefaultDialer.Dial(url, headers)
	if err == nil {
		t.Cleanup(func() { _ = ws.Close() })
	}
	return ws, resp, err
}

func newServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	// Server.Close does not wait for upgraded connections to finish logging.
	tracked := &trackedHandler{Handler: h}
	srv := httptest.NewServer(tracked)
	t.Cleanup(tracked.running.Wait)
	t.Cleanup(srv.Close)
	return srv
}

// trackedHandler counts the requests its handler is still serving.
type trackedHandler struct {
	http.Handler
	running sync.WaitGroup
}

func (h *trackedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.running.Add(1)
	defer h.running.Done()
	h.Handler.ServeHTTP(w, r)
}

// viewerHandlerOf is the handler a viewerServer serves.
func viewerHandlerOf(srv *httptest.Server) *ViewerHandler {
	return srv.Config.Handler.(*trackedHandler).Handler.(*ViewerHandler)
}

func testHandler(auth Authenticator, r *Registry, onFrame func(context.Context, *Session, wire.Frame) error) *Handler {
	return &Handler{
		Registry: r,
		Auth:     auth,
		DecodeID: func(string) int64 { return 0 },
		OnFrame:  onFrame,
	}
}

// The assertion the whole terminal feature rests on, now through a real
// socket: arbitrary bytes survive the trip.
func TestFramesSurviveARealWebSocket(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}

	got := make(chan wire.Frame, 1)
	h := testHandler(auth, r, func(_ context.Context, _ *Session, f wire.Frame) error {
		got <- f
		return nil
	})
	srv := newServer(t, h)

	hdr := http.Header{"Authorization": []string{"Bearer good"}}
	ws, _, err := dial(t, srv, hdr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = ws.Close() }()

	payload := []byte{0x1b, '[', '2', 'K', 0xff, 0xfe, 0x00}
	f, err := wire.SessionFrame(wire.TypeOutput, 9, payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		t.Fatalf("write: %v", err)
	}

	select {
	case f := <-got:
		if string(f.Payload) != string(payload) {
			t.Errorf("payload changed: got %#v want %#v", f.Payload, payload)
		}
		if f.SessionID != 9 || f.Type != wire.TypeOutput {
			t.Errorf("header changed: %s", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame arrived")
	}
}

func TestSocketRefusesWithoutAGoodToken(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7}}
	srv := newServer(t, testHandler(auth, r, nil))

	tests := []struct {
		name   string
		header http.Header
		want   int
	}{
		{"no header", http.Header{}, http.StatusUnauthorized},
		{"wrong scheme", http.Header{"Authorization": []string{"Basic good"}}, http.StatusUnauthorized},
		{"wrong token", http.Header{"Authorization": []string{"Bearer bad"}}, http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, resp, err := dial(t, srv, tc.header)
			if err == nil {
				t.Fatal("the connection was accepted")
			}
			if resp == nil || resp.StatusCode != tc.want {
				t.Errorf("the machine was answered %v, want %d", resp, tc.want)
			}
		})
	}
	if r.Count() != 0 {
		t.Errorf("a refused connection was registered: %d", r.Count())
	}
}

// Disabled is the kill switch, and whoever just used it deserves to see why.
// An unknown token gets no such explanation.
func TestDisabledMachineIsToldSoAndUnknownTokenIsNot(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7}, disabled: true}
	srv := newServer(t, testHandler(auth, r, nil))

	_, resp, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err == nil {
		t.Fatal("a disabled machine was allowed to connect")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("the machine was answered %v, want 403 for a disabled machine", resp)
	}
}

// Identity comes from the token. A header that contradicts it has no
// legitimate cause.
func TestContradictoryIdentityHeaderIsRefused(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	h := testHandler(auth, r, nil)
	h.DecodeID = func(s string) int64 {
		if s == "other" {
			return 999
		}
		return 0
	}
	srv := newServer(t, h)

	_, resp, err := dial(t, srv, http.Header{
		"Authorization":        []string{"Bearer good"},
		"X-Agentrq-Machine-Id": []string{"other"},
	})
	if err == nil {
		t.Fatal("a contradictory header was accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("the machine was answered %v, want 403", resp)
	}
}

func TestConnectionRegistersAndReleases(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	srv := newServer(t, testHandler(auth, r, nil))

	ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	// Registered shortly after the upgrade.
	deadline := time.Now().Add(3 * time.Second)
	for r.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r.Count() != 1 {
		t.Fatal("the connection was never registered")
	}

	_ = ws.Close()

	// And gone once the daemon disconnects.
	//
	// Waited on separately, because closing is two steps in this order: the
	// registry entry goes first, and only then — and only if this connection
	// was still the holder — is the stored pairing cleared. Waiting for the
	// count to drop and then asserting the release reads the earlier effect
	// and tests the later one, which fails whenever the goroutine is
	// descheduled in between. That is roughly one run in three on a loaded
	// machine, and was a flake on every pull request until it was this one's.
	deadline = time.Now().Add(3 * time.Second)
	for r.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r.Count() != 0 {
		t.Error("the connection was not released after the socket closed")
	}

	deadline = time.Now().Add(3 * time.Second)
	released := 0
	for time.Now().Before(deadline) {
		if _, released = auth.counts(); released > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if released == 0 {
		t.Error("the stored pairing was not cleared")
	}
}

// The protocol is binary. A text frame is a client that has misunderstood it,
// and continuing would mean guessing.
func TestTextFramesEndTheConnection(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7}}
	srv := newServer(t, testHandler(auth, r, nil))

	ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Error("the connection survived a text frame")
	}
}

// gorilla permits one concurrent writer, and this socket is written to by the
// relay, by control messages and by the keepalive at once. Without the mutex
// those interleave and corrupt a frame — a terminal that garbles under load,
// far from the code that caused it.
func TestConcurrentSendsDoNotCorruptFrames(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7}}
	srv := newServer(t, testHandler(auth, r, nil))

	ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = ws.Close() }()

	deadline := time.Now().Add(3 * time.Second)
	for r.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	conn, err := r.Get(7)
	if err != nil {
		t.Fatalf("not registered: %v", err)
	}

	const writers, each = 8, 25
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			f, _ := wire.SessionFrame(wire.TypeOutput, uint64(n+1), []byte{byte(n)})
			for j := 0; j < each; j++ {
				_ = conn.Send(f)
			}
		}(i)
	}
	wg.Wait()

	// Every frame that arrives must decode, and carry the session its writer
	// used. A torn write shows up here as a decode failure.
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < writers*each; i++ {
		typ, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if typ != websocket.BinaryMessage {
			t.Fatalf("message %d is not binary", i)
		}
		f, err := wire.Decode(data)
		if err != nil {
			t.Fatalf("message %d did not decode — a write was torn: %v", i, err)
		}
		if len(f.Payload) != 1 || uint64(f.Payload[0])+1 != f.SessionID {
			t.Fatalf("message %d is internally inconsistent: %s payload=%v", i, f, f.Payload)
		}
	}
}

// A frame the handler rejects ends the connection rather than being skipped.
func TestRejectedFrameEndsTheConnection(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7}}
	srv := newServer(t, testHandler(auth, r, func(context.Context, *Session, wire.Frame) error {
		return errors.New("unexpected frame from the machine")
	}))

	ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	f, _ := wire.SessionFrame(wire.TypeOutput, 1, []byte("x"))
	b, _ := f.Encode()
	if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Error("the connection survived a rejected frame")
	}
}

// The keepalive must fire well before the read deadline, or connections are
// declared dead between pings that were never sent.
func TestKeepaliveTimingIsCoherent(t *testing.T) {
	if pingPeriod >= pongWait {
		t.Errorf("pingPeriod %v >= pongWait %v", pingPeriod, pongWait)
	}
	if pongWait <= HeartbeatInterval {
		t.Errorf("pongWait %v does not outlast a heartbeat interval %v", pongWait, HeartbeatInterval)
	}
}

// Gone is told when a machine's connection ends with none in its place, and not
// when the daemon reconnects over it.
func TestAMachinesLastConnectionEndingIsTold(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	h := testHandler(auth, r, nil)
	gone := make(chan int64, 2)
	h.Gone = func(machineID int64) { gone <- machineID }
	srv := newServer(t, h)
	connect := func() *websocket.Conn {
		ws, _, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		return ws
	}

	first := connect()
	waitFor(t, func() bool { _, err := r.Get(7); return err == nil }, "first connection never registered")
	second := connect()
	// The server closes the one displaced.
	_ = first.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := first.ReadMessage(); err == nil {
		t.Fatal("the displaced connection stayed")
	}
	select {
	case <-gone:
		t.Fatal("a reconnect was told as the machine going")
	case <-time.After(100 * time.Millisecond):
	}
	_ = second.Close()
	select {
	case id := <-gone:
		if id != 7 {
			t.Errorf("gone: %d", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the machine going was never told")
	}
}

// Without its database the server does not know the token, and says so rather
// than refuse the machine.
func TestSocketWithNoDatabaseIsAnOutage(t *testing.T) {
	auth := StoreAuthenticator{Store: &fakeStore{getErr: driver.ErrBadConn}}
	_, res, err := dial(t, newServer(t, testHandler(auth, NewRegistry("pod-a"), nil)), http.Header{"Authorization": []string{"Bearer good"}})
	if err == nil || res == nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("answered %v, %v, want 503", res, err)
	}
}

func TestRecheckPingsTheDaemon(t *testing.T) {
	r := NewRegistry("pod-a")
	auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42}}
	srv := newServer(t, testHandler(auth, r, nil))
	ws, _, err := dial(t, srv, http.Header{"Authorization": {"Bearer good"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	pinged := make(chan struct{}, 1)
	ws.SetPingHandler(func(string) error { pinged <- struct{}{}; return nil })
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
	deadline := time.After(5 * time.Second)
	for {
		r.Recheck(7)
		select {
		case <-pinged:
			return
		case <-deadline:
			t.Fatal("no ping")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// A machine that was moved still names the account it was enrolled with: it is
// let in, and its session knows, so that it can be told.
func TestAMovedMachineIsLetInUnderItsFormerAccount(t *testing.T) {
	ids := map[string]int64{"m7": 7, "u42": 42, "u43": 43}
	for named, former := range map[string]bool{"u42": false, "u43": true} {
		auth := &liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42, FormerUserID: 41}}
		names := make(chan bool, 1)
		h := testHandler(auth, NewRegistry("pod-a"), func(_ context.Context, s *Session, _ wire.Frame) error {
			names <- s.Identity.NamesFormer
			return nil
		})
		h.DecodeID = func(s string) int64 { return ids[s] }
		ws, _, err := dial(t, newServer(t, h), http.Header{"Authorization": {"Bearer good"}, "X-AgentRQ-Machine-Id": {"m7"}, "X-AgentRQ-User-Id": {named}})
		if err != nil {
			t.Fatalf("one that names %s: %v", named, err)
		}
		b, err := AccountMovedFrame("x").Encode()
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-names:
			if got != former {
				t.Errorf("one that names %s is told its account: %v", named, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no frame arrived")
		}
		_ = ws.Close()
	}
}

// A machine brought here for the account it left, by a proxy that cannot bring it
// on, is told its account and goes: its pages are another server's, so it is
// never online here. Where they are here too, it stays.
func TestAMovedMachineServedElsewhereIsToldAndLetGo(t *testing.T) {
	hello := func(capabilities ...string) []byte {
		body, _ := json.Marshal(wire.Hello{Capabilities: capabilities})
		f, err := wire.ControlFrame(wire.Control{Op: wire.OpHello, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		b, err := f.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	heartbeat, _ := AccountMovedFrame("x").Encode()
	serve := func(t *testing.T, here bool) (*Registry, *websocket.Conn) {
		t.Helper()
		registry := NewRegistry("pod-a")
		h := testHandler(&liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42, FormerUserID: 41}}, registry, nil)
		h.Stamped = func(*http.Request) (int64, bool) { return 41, true }
		h.Serves = func(userID int64) bool { return here && userID == 42 }
		ws, _, err := dial(t, newServer(t, h), http.Header{"Authorization": {"Bearer good"}})
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		return registry, ws
	}
	send := func(t *testing.T, ws *websocket.Conn, typ int, b []byte) {
		t.Helper()
		if err := ws.WriteMessage(typ, b); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("one that can keep the account", func(t *testing.T) {
		registry, ws := serve(t, false)
		// None of these is a hello.
		send(t, ws, websocket.TextMessage, []byte("hello"))
		send(t, ws, websocket.BinaryMessage, []byte{1})
		send(t, ws, websocket.BinaryMessage, heartbeat)
		send(t, ws, websocket.BinaryMessage, hello(wire.CapabilityAccountMoved))
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		f, err := wire.Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := wire.ParseControl(f); err != nil || c.Op != wire.OpAccountMoved || !strings.Contains(string(c.Body), monoflake.ID(42).String()) {
			t.Errorf("it is told %+v: %v", c, err)
		}
		if n := registry.Count(); n != 0 {
			t.Errorf("%d machines are online", n)
		}
	})
	t.Run("one too old to", func(t *testing.T) {
		registry, ws := serve(t, false)
		send(t, ws, websocket.BinaryMessage, hello())
		// Not "going away", after which agentrqd is back at once.
		if _, _, err := ws.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseTryAgainLater) {
			t.Errorf("it is let go with %v", err)
		}
		if n := registry.Count(); n != 0 {
			t.Errorf("%d machines are online", n)
		}
	})
	t.Run("by a proxy that can bring it on", func(t *testing.T) {
		h := testHandler(&liveAuth{token: "good", identity: Identity{MachineID: 7, UserID: 42, FormerUserID: 41}}, NewRegistry("pod-a"), nil)
		h.Stamped = func(*http.Request) (int64, bool) { return 41, true }
		_, resp, err := dial(t, newServer(t, h), http.Header{"Authorization": {"Bearer good"}, clusterauth.HeaderFollowsMoves: {"1"}})
		if err == nil || resp.StatusCode != http.StatusMisdirectedRequest || resp.Header.Get(clusterauth.HeaderMovedTo) != "42" {
			t.Errorf("it is answered %+v: %v", resp, err)
		}
	})
	t.Run("whose pages are here", func(t *testing.T) {
		registry, _ := serve(t, true)
		for end := time.Now().Add(5 * time.Second); registry.Count() != 1; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("it is not online")
			}
		}
	})
}

func TestAccountMovedFrame(t *testing.T) {
	c, err := wire.ParseControl(AccountMovedFrame("abc"))
	if err != nil || c.Op != wire.OpAccountMoved || string(c.Body) != `{"userId":"abc"}` {
		t.Errorf("the frame is %+v: %v", c, err)
	}
}
