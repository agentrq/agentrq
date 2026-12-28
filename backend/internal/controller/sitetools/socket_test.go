// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

const (
	testUser      int64 = 7
	testWorkspace int64 = 70
	otherUserWS   int64 = 80
)

var (
	errStore  = errors.New("site share store unavailable")
	wsID      = monoflake.ID(testWorkspace).String()
	otherWSID = monoflake.ID(otherUserWS).String()
)

// memStore is a Store in memory. Workspaces testWorkspace and 71 belong to
// testUser; otherUserWS belongs to somebody else.
type memStore struct {
	mu      sync.Mutex
	shares  map[string]Share // by origin; testUser only
	parents map[int64]int64  // a fork's parent
	fail    map[string]bool  // method name → return errStore
	gone    int64            // a workspace that has no row
	holders map[string]bool  // "origin browser" that has had it accepted
	ends    map[string]int64 // "origin browser" not told that its share there is over
	slow    time.Duration    // what Delete takes
	latest  map[string]int64 // each browser's connection
}

func newMemStore() *memStore {
	return &memStore{shares: map[string]Share{}, fail: map[string]bool{}, holders: map[string]bool{}, ends: map[string]int64{}, latest: map[string]int64{}}
}

func (m *memStore) OwnsWorkspace(_ context.Context, userID, workspaceID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["OwnsWorkspace"] {
		return false, errStore
	}
	return userID == testUser && workspaceID != m.gone && (workspaceID == testWorkspace || workspaceID == 71), nil
}

// Home files what is shared into a fork under its parent.
func (m *memStore) Home(_ context.Context, workspaceID int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Home"] {
		return 0, errStore
	}
	if workspaceID == m.gone {
		return 0, entity.ErrNotFound
	}
	if parent, ok := m.parents[workspaceID]; ok {
		return parent, nil
	}
	return workspaceID, nil
}

func (m *memStore) Connect(_ context.Context, userID int64, browserID string) (Browser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Connect"] {
		return Browser{}, errStore
	}
	m.latest[browserID]++
	return Browser{UserID: userID, BrowserID: browserID, ConnectionID: m.latest[browserID]}, nil
}

// old is whether the browser has connected again since; one that never has
// is a test's own. m.mu is held.
func (m *memStore) old(browserID string, connectionID int64) bool {
	latest, ok := m.latest[browserID]
	return ok && latest != connectionID
}

func (m *memStore) Upsert(_ context.Context, s Share, connectionID int64, made bool) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Upsert"] {
		return 0, false, errStore
	}
	if m.old(s.BrowserID, connectionID) {
		return 0, false, ErrOldConnection
	}
	old, ok := m.shares[s.Origin]
	if parent, forked := m.parents[s.WorkspaceID]; forked {
		s.ForkWorkspaceID, s.WorkspaceID = s.WorkspaceID, parent
	}
	me, into := s.Origin+" "+s.BrowserID, cmp.Or(s.ForkWorkspaceID, s.WorkspaceID)
	moved := !ok || cmp.Or(old.ForkWorkspaceID, old.WorkspaceID) != into
	if told, untold := m.ends[me]; made && !ok || untold && moved && told == into {
		return 0, false, ErrEnded
	}
	if ok && moved {
		m.end(s.Origin)
	}
	delete(m.ends, me)
	m.shares[s.Origin] = s
	m.holders[s.Origin+" "+s.BrowserID] = true
	return s.WorkspaceID, !ok || old.WorkspaceID != s.WorkspaceID, nil
}

// end notes for each browser that has the share that it is over; m.mu is held.
func (m *memStore) end(origin string) {
	s := m.shares[origin]
	for holder := range m.holders {
		if _, told := m.ends[holder]; !told && strings.HasPrefix(holder, origin+" ") {
			m.ends[holder] = cmp.Or(s.ForkWorkspaceID, s.WorkspaceID)
		}
	}
}

// stop is Stop sharing in another browser.
func (m *memStore) stop(origin string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.end(origin)
	m.drop(origin)
}

// drop removes a share and its holders with it; m.mu is held.
func (m *memStore) drop(origin string) {
	delete(m.shares, origin)
	maps.DeleteFunc(m.holders, func(k string, _ bool) bool { return strings.HasPrefix(k, origin+" ") })
}

func (m *memStore) Delete(_ context.Context, by Browser, origin string) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Delete"] {
		return 0, false, errStore
	}
	if m.old(by.BrowserID, by.ConnectionID) {
		return 0, false, ErrOldConnection
	}
	time.Sleep(m.slow)
	s, ok := m.shares[origin]
	if ok = ok && (s.BrowserID == by.BrowserID || m.holders[origin+" "+by.BrowserID]); ok {
		m.end(origin)
		m.drop(origin)
	}
	delete(m.ends, origin+" "+by.BrowserID)
	return s.WorkspaceID, ok, nil
}

func (m *memStore) Forget(_ context.Context, by Browser, origin string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Forget"] {
		return errStore
	}
	if m.old(by.BrowserID, by.ConnectionID) {
		return ErrOldConnection
	}
	delete(m.holders, origin+" "+by.BrowserID)
	return nil
}

func (m *memStore) Revoke(_ context.Context, by Browser, s Share) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["Revoke"] {
		return false, errStore
	}
	if m.old(by.BrowserID, by.ConnectionID) {
		return false, ErrOldConnection
	}
	now, ok := m.shares[s.Origin]
	if ok = ok && now.BrowserID == by.BrowserID && now.WorkspaceID == s.WorkspaceID; ok {
		m.drop(s.Origin)
	}
	return ok, nil
}

func (m *memStore) ListForUser(_ context.Context, userID int64) ([]Share, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail["ListForUser"] {
		return nil, errStore
	}
	var out []Share
	for _, s := range m.shares {
		out = append(out, s)
	}
	return out, nil
}

func (m *memStore) get(origin string) (Share, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.shares[origin]
	return s, ok
}

type hookCall struct {
	userID, workspaceID int64
	origin              string
}

type rig struct {
	url      string
	hub      *Hub
	store    *memStore
	mu       sync.Mutex
	shared   []hookCall
	unshared []hookCall
}

func newRig(t *testing.T, store *memStore, opts ...func(*Handler)) *rig {
	t.Helper()
	r := &rig{hub: NewHub("instance-a", func() string { return "call-1" }), store: store}
	h := &Handler{
		Hub:   r.hub,
		Store: store,
		// A test shares again at once, and has a stop fail.
		announceWait: time.Nanosecond, stopWait: time.Nanosecond,
		Auth: func(req *http.Request) (int64, int64, error) {
			if req.URL.Query().Get("ticket") != "good" {
				return 0, 0, errors.New("bad ticket")
			}
			return testUser, testUser, nil
		},
		OnShare: func(u, w int64, o string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.shared = append(r.shared, hookCall{u, w, o})
		},
		OnUnshare: func(u, w int64, o string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.unshared = append(r.unshared, hookCall{u, w, o})
		},
	}
	for _, o := range opts {
		o(h)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	r.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	return r
}

func (r *rig) hooks() (shared, unshared []hookCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hookCall(nil), r.shared...), append([]hookCall(nil), r.unshared...)
}

// dial connects as browser b1 and consumes the shares frame.
func (r *rig) dial(t *testing.T) (*websocket.Conn, Frame) {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser=b1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	return ws, next(t, ws)
}

func next(t *testing.T, ws *websocket.Conn) Frame {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var f Frame
	if err := ws.ReadJSON(&f); err != nil {
		t.Fatalf("read: %v", err)
	}
	return f
}

func send(t *testing.T, ws *websocket.Conn, f Frame) {
	t.Helper()
	if err := ws.WriteJSON(f); err != nil {
		t.Fatal(err)
	}
}

// barrier sends a frame that is always refused and waits for the refusal:
// frames are handled in order, so everything sent before it is done.
func barrier(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	send(t, ws, Frame{Type: FrameAnnounce, Origin: "barrier", WorkspaceID: wsID})
	f := next(t, ws)
	// An accepted announce before it may still be listing the shares.
	for f.Type == FrameShares {
		f = next(t, ws)
	}
	if f.Type != FrameRefused || f.Origin != "barrier" {
		t.Fatalf("barrier: got %+v", f)
	}
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition never held")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func announce(origin, workspaceID string, tools ...Tool) Frame {
	return Frame{Type: FrameAnnounce, Origin: origin, WorkspaceID: workspaceID, LastURL: origin + "/x", Tools: tools}
}

func TestConnectRefusedBeforeUpgrade(t *testing.T) {
	r := newRig(t, newMemStore())
	base := "http" + strings.TrimPrefix(r.url, "ws")
	for _, tc := range []struct {
		name, query string
		want        int
	}{
		{"no ticket", "?browser=b1", http.StatusUnauthorized},
		{"bad ticket", "?ticket=bad&browser=b1", http.StatusUnauthorized},
		{"no browser", "?ticket=good", http.StatusBadRequest},
		{"browser too long", "?ticket=good&browser=" + strings.Repeat("a", 65), http.StatusBadRequest},
		{"browser bad char", "?ticket=good&browser=a_b", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := http.Get(base + "/" + tc.query)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.want)
			}
		})
	}
	if r.hub.Online(testUser, "b1") {
		t.Fatal("a refused connect was registered")
	}
}

func TestConnectAcceptsLongestBrowserID(t *testing.T) {
	r := newRig(t, newMemStore())
	id := strings.Repeat("A-9", 21) + "z"
	ws, _, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser="+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	next(t, ws)
	if !r.hub.Online(testUser, id) {
		t.Fatal("a 64-character browser id was not registered")
	}
}

func TestConnectSendsShares(t *testing.T) {
	store := newMemStore()
	store.shares["https://a.com"] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: "https://a.com", AlwaysAllow: []string{"read"}}
	store.shares["https://b.com"] = Share{UserID: testUser, WorkspaceID: 71, Origin: "https://b.com"}
	r := newRig(t, store)

	_, f := r.dial(t)
	if f.Type != FrameShares || len(f.Shares) != 2 {
		t.Fatalf("first frame = %+v, want two shares", f)
	}
	got := map[string]ShareState{}
	for _, s := range f.Shares {
		got[s.Origin] = s
	}
	if a := got["https://a.com"]; a.WorkspaceID != wsID || len(a.AlwaysAllow) != 1 || a.AlwaysAllow[0] != "read" {
		t.Errorf("a.com = %+v", a)
	}
	if b := got["https://b.com"]; b.WorkspaceID != monoflake.ID(71).String() || b.AlwaysAllow == nil {
		t.Errorf("b.com = %+v, want base62 workspace and a non-nil alwaysAllow", b)
	}
	if !r.hub.Online(testUser, "b1") {
		t.Fatal("not registered in the hub")
	}
}

// An empty shares frame would make the extension forget every share, so a
// failed read closes the socket for the extension to retry instead.
func TestConnectClosesWhenSharesCannotBeRead(t *testing.T) {
	store := newMemStore()
	store.fail["ListForUser"] = true
	r := newRig(t, store)

	ws, _, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser=b1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("got a frame, want the socket closed")
	}
	eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
}

func TestConnectDisplacesEarlierSocket(t *testing.T) {
	r := newRig(t, newMemStore())
	first, _ := r.dial(t)
	second, _ := r.dial(t)

	_ = first.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := first.ReadMessage(); err == nil {
		t.Fatal("the displaced socket is still open")
	}
	barrier(t, second)
	if !r.hub.Online(testUser, "b1") {
		t.Fatal("the displaced socket's close unregistered its replacement")
	}
}

func TestAnnounceSharesSite(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	tool := Tool{Name: "search", Description: "Search"}

	send(t, ws, announce("https://a.com", wsID, tool))
	barrier(t, ws)
	s, ok := r.store.get("https://a.com")
	if !ok {
		t.Fatal("not upserted")
	}
	if s.UserID != testUser || s.WorkspaceID != testWorkspace || s.BrowserID != "b1" || s.InstanceID != "instance-a" ||
		s.LastURL != "https://a.com/x" || len(s.Tools) != 1 || s.Tools[0].Name != "search" {
		t.Errorf("share = %+v", s)
	}

	// The same workspace again is a tools update, not a new share.
	send(t, ws, announce("https://a.com", wsID))
	barrier(t, ws)
	// A move to another workspace is a share into that one.
	send(t, ws, announce("https://a.com", monoflake.ID(71).String()))
	barrier(t, ws)

	shared, _ := r.hooks()
	want := []hookCall{{testUser, testWorkspace, "https://a.com"}, {testUser, 71, "https://a.com"}}
	if len(shared) != 2 || shared[0] != want[0] || shared[1] != want[1] {
		t.Fatalf("OnShare calls = %+v, want %+v", shared, want)
	}
}

func TestAnnounceAcceptsLocalhost(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	for _, o := range []string{"http://localhost", "http://localhost:3000", "https://a.com:8443"} {
		send(t, ws, announce(o, wsID))
	}
	barrier(t, ws)
	for _, o := range []string{"http://localhost", "http://localhost:3000", "https://a.com:8443"} {
		if _, ok := r.store.get(o); !ok {
			t.Errorf("%s was not shared", o)
		}
	}
}

func TestAnnounceRefusals(t *testing.T) {
	store := newMemStore()
	r := newRig(t, store)
	ws, _ := r.dial(t)
	tooMany := make([]Tool, MaxTools+1)
	for i := range tooMany {
		tooMany[i] = Tool{Name: "t" + strings.Repeat("x", i)}
	}

	for _, tc := range []struct {
		name  string
		frame Frame
	}{
		{"http not localhost", announce("http://a.com", wsID)},
		{"path", announce("https://a.com/", wsID)},
		{"deep path", announce("https://a.com/p", wsID)},
		{"query", announce("https://a.com?q", wsID)},
		{"fragment", announce("https://a.com#f", wsID)},
		{"userinfo", announce("https://u@a.com", wsID)},
		{"upper case", announce("https://A.com", wsID)},
		{"no host", announce("https://", wsID)},
		{"port only", announce("https://:443", wsID)},
		{"other scheme", announce("ftp://a.com", wsID)},
		{"unparseable", announce("https://a.com:x", wsID)},
		{"empty", announce("", wsID)},
		{"someone else's workspace", announce("https://a.com", otherWSID)},
		{"no workspace", announce("https://a.com", "")},
		{"too many tools", announce("https://a.com", wsID, tooMany...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			send(t, ws, tc.frame)
			f := next(t, ws)
			if f.Type != FrameRefused || f.Origin != tc.frame.Origin || f.Error == "" {
				t.Fatalf("got %+v, want a refusal for %q", f, tc.frame.Origin)
			}
		})
	}
	if len(store.shares) != 0 {
		t.Fatalf("refused announces were stored: %+v", store.shares)
	}
	if shared, _ := r.hooks(); len(shared) != 0 {
		t.Fatalf("OnShare fired for a refusal: %+v", shared)
	}
	if !r.hub.Online(testUser, "b1") {
		t.Fatal("a refusal closed the socket")
	}
}

func TestAnnounceStoreFailuresAreRefused(t *testing.T) {
	for _, method := range []string{"OwnsWorkspace", "Upsert"} {
		t.Run(method, func(t *testing.T) {
			store := newMemStore()
			r := newRig(t, store)
			ws, _ := r.dial(t)
			store.fail[method] = true
			send(t, ws, announce("https://a.com", wsID))
			if f := next(t, ws); f.Type != FrameRefused || f.Origin != "https://a.com" {
				t.Fatalf("got %+v, want a refusal", f)
			}
			if shared, _ := r.hooks(); len(shared) != 0 {
				t.Fatalf("OnShare fired: %+v", shared)
			}
		})
	}
}

func TestWithdraw(t *testing.T) {
	store := newMemStore()
	r := newRig(t, store)
	ws, _ := r.dial(t)
	send(t, ws, announce("https://a.com", wsID))

	send(t, ws, Frame{Type: FrameWithdraw, Origin: "https://a.com"})
	send(t, ws, Frame{Type: FrameWithdraw, Origin: "https://never.com"})
	barrier(t, ws)

	if _, ok := store.get("https://a.com"); ok {
		t.Fatal("still shared")
	}
	_, unshared := r.hooks()
	if len(unshared) != 1 || unshared[0] != (hookCall{testUser, testWorkspace, "https://a.com"}) {
		t.Fatalf("OnUnshare calls = %+v, want one for a.com", unshared)
	}
}

func TestWithdrawStoreFailureIsRefused(t *testing.T) {
	store := newMemStore()
	r := newRig(t, store)
	ws, _ := r.dial(t)
	store.fail["Delete"] = true
	send(t, ws, Frame{Type: FrameWithdraw, Origin: "https://a.com"})
	if f := next(t, ws); f.Type != FrameRefused || f.Origin != "https://a.com" {
		t.Fatalf("got %+v, want a refusal", f)
	}
}

// The Chrome extension forgets a stop on this: the server says nothing to a
// withdraw, and its refusal of an announce of no site, which names no origin,
// comes after all that was sent before it.
func TestAnAnnounceOfNoSiteIsAnsweredAfterTheWithdrawsBeforeIt(t *testing.T) {
	store := newMemStore()
	r := newRig(t, store)
	ws, _ := r.dial(t)
	send(t, ws, announce("https://a.com", wsID))
	next(t, ws) // listed

	send(t, ws, Frame{Type: FrameWithdraw, Origin: "https://a.com"})
	send(t, ws, Frame{Type: FrameAnnounce})
	if f := next(t, ws); f.Type != FrameRefused || f.Origin != "" {
		t.Fatalf("got %+v, want a refusal that names no origin", f)
	}
	if _, ok := store.get("https://a.com"); ok {
		t.Fatal("still shared when the answer came")
	}

	store.mu.Lock()
	store.fail["Delete"] = true
	store.mu.Unlock()
	send(t, ws, Frame{Type: FrameWithdraw, Origin: "https://a.com"})
	send(t, ws, Frame{Type: FrameAnnounce})
	for _, origin := range []string{"https://a.com", ""} {
		if f := next(t, ws); f.Type != FrameRefused || f.Origin != origin {
			t.Fatalf("got %+v, want a refusal of %q", f, origin)
		}
	}
}

func TestResultReachesPendingCall(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)

	type out struct {
		f   Frame
		err error
	}
	done := make(chan out, 1)
	go func() {
		f, err := r.hub.Call(context.Background(), testUser, "b1", "https://a.com", "search", json.RawMessage(`{"q":1}`))
		done <- out{f, err}
	}()

	call := next(t, ws)
	if call.Type != FrameCall || call.CallID != "call-1" || call.Tool != "search" || string(call.Arguments) != `{"q":1}` {
		t.Fatalf("call frame = %+v", call)
	}
	send(t, ws, Frame{Type: FrameResult, CallID: call.CallID, Text: "found"})

	select {
	case o := <-done:
		if o.err != nil || o.f.Text != "found" {
			t.Fatalf("Call = %+v, %v", o.f, o.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the result never reached the call")
	}
}

func TestClosedClientGoesOffline(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	ws.Close()
	eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
}

func TestUnknownFrameIsIgnored(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	send(t, ws, Frame{Type: "nonsense"})
	barrier(t, ws)
}

func TestUndecodableFrameClosesSocket(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	if err := ws.WriteMessage(websocket.TextMessage, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
}

func TestOversizedFrameClosesSocket(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	big := `{"type":"result","text":"` + strings.Repeat("x", maxFrame) + `"}`
	_ = ws.WriteMessage(websocket.TextMessage, []byte(big))
	eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
}

// A frame at the limit a result may reach still gets through.
func TestLargestResultIsRead(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _ := r.dial(t)
	send(t, ws, Frame{Type: FrameResult, CallID: "nobody", Text: strings.Repeat("x", MaxResult)})
	barrier(t, ws)
}

func TestPings(t *testing.T) {
	r := newRig(t, newMemStore(), func(h *Handler) { h.PingPeriod = 20 * time.Millisecond })
	ws, _ := r.dial(t)
	pinged := make(chan struct{}, 1)
	ws.SetPingHandler(func(string) error {
		select {
		case pinged <- struct{}{}:
		default:
		}
		return ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second))
	})
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()
	select {
	case <-pinged:
	case <-time.After(5 * time.Second):
		t.Fatal("never pinged")
	}
}

func TestWSConnAfterClose(t *testing.T) {
	r := newRig(t, newMemStore())
	ws, _, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser=b1", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &wsConn{ws: ws}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
	if err := c.Send(Frame{Type: FrameShares}); err == nil {
		t.Fatal("Send after Close succeeded")
	}
	if err := c.ping(); err == nil {
		t.Fatal("ping after Close succeeded")
	}
}

func TestPlainGetIsNotUpgraded(t *testing.T) {
	r := newRig(t, newMemStore())
	res, err := http.Get("http" + strings.TrimPrefix(r.url, "ws") + "/?ticket=good&browser=b1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want the upgrader's 400", res.StatusCode)
	}
	if r.hub.Online(testUser, "b1") {
		t.Fatal("a request that never upgraded was registered")
	}
}

func TestKeepaliveStopsOnClosedSocket(t *testing.T) {
	done := make(chan struct{})
	go func() {
		keepalive(context.Background(), nil, &wsConn{closed: true}, time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("keepalive kept pinging a closed socket")
	}
}

// Deleting the person ends their socket to another account.
func TestTheSocketClosesForADeletedPersonOnAnotherAccount(t *testing.T) {
	r := newRig(t, newMemStore(), func(h *Handler) {
		h.Auth = func(*http.Request) (int64, int64, error) { return testUser + 1, testUser, nil }
	})
	ws, _ := r.dial(t)
	r.hub.CloseAccount(testUser + 1)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var err error
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		t.Error("the socket stayed open")
	}
}

// A person who may no longer be here is told so before anything is sent.
func TestABrowserIsAskedAboutBeforeItIsLetIn(t *testing.T) {
	for want, answer := range map[int]error{
		http.StatusForbidden:          auth.ErrNoAccount,
		http.StatusServiceUnavailable: auth.ErrUnavailable,
	} {
		h := &Handler{
			Auth:  func(*http.Request) (int64, int64, error) { return testUser, testUser, nil },
			Admit: func(context.Context, int64, int64) error { return answer },
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?browser=b1", nil))
		if w.Code != want {
			t.Errorf("%v: %d, want %d", answer, w.Code, want)
		}
	}
}

// The socket closes once its person is kept out: no call reaches their
// browser any more.
func TestTheSocketClosesForAPersonKeptOut(t *testing.T) {
	out := make(chan struct{})
	r := newRig(t, newMemStore(), func(h *Handler) {
		h.KeptOut = func(_ context.Context, userID, _ int64) <-chan struct{} {
			if userID != testUser {
				t.Errorf("watching over account %d", userID)
			}
			return out
		}
	})
	ws, _ := r.dial(t)
	barrier(t, ws)
	close(out)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := ws.ReadMessage()
	if ne, ok := err.(interface{ Timeout() bool }); err == nil || ok && ne.Timeout() {
		t.Errorf("the socket stayed open: %v", err)
	}
}

// A share an add-on refuses is neither made nor kept, and one it cannot answer
// about is left.
func TestASharedSiteIsAskedAbout(t *testing.T) {
	store := newMemStore()
	const before, kept, other = "https://before.example.com", "https://kept.example.com", "https://other.example.com"
	for origin, s := range map[string]Share{
		before: {UserID: testUser, WorkspaceID: testWorkspace, Origin: before, BrowserID: "b1"},
		kept:   {UserID: testUser, WorkspaceID: 71, Origin: kept, BrowserID: "b1"},
		// Another browser's share is its own socket's to ask about.
		other: {UserID: testUser, WorkspaceID: testWorkspace, Origin: other, BrowserID: "b2"},
	} {
		store.shares[origin] = s
	}
	var mu sync.Mutex
	answers := map[int64]error{}
	answer := func(workspaceID int64, err error) {
		mu.Lock()
		defer mu.Unlock()
		answers[workspaceID] = err
	}
	answer(testWorkspace, authz.ErrForbidden)
	answer(71, authz.ErrUnavailable)
	r := newRig(t, store, func(h *Handler) {
		h.RecheckPeriod = 10 * time.Millisecond
		h.MayShare = func(_ context.Context, req *http.Request, userID, workspaceID int64) error {
			if req.URL.Query().Get("browser") != "b1" || userID != testUser {
				t.Errorf("asked for %d, %s", userID, req.URL)
			}
			mu.Lock()
			defer mu.Unlock()
			return answers[workspaceID]
		}
	})
	ws, first := r.dial(t)
	if len(first.Shares) != 3 {
		t.Fatalf("shares: %+v", first.Shares)
	}
	// The one made before the no is removed at once, and the browser told.
	if f := next(t, ws); f.Type != FrameRefused || f.Origin != before || f.Error != errNoSuchWorkspace.Error() {
		t.Fatalf("got %+v", f)
	}
	if f := next(t, ws); f.Type != FrameShares || len(f.Shares) != 2 {
		t.Fatalf("got %+v", f)
	}
	if _, unshared := r.hooks(); len(unshared) != 1 || unshared[0] != (hookCall{testUser, testWorkspace, before}) {
		t.Errorf("unshared %+v", unshared)
	}

	for _, want := range []error{errNoSuchWorkspace, authz.ErrUnavailable} {
		origin, workspace := "https://new.example.com", wsID
		if want == authz.ErrUnavailable {
			workspace = monoflake.ID(71).String()
		}
		send(t, ws, announce(origin, workspace, Tool{Name: "t", Description: "d"}))
		if f := next(t, ws); f.Type != FrameRefused || f.Error != want.Error() {
			t.Errorf("got %+v, want %v", f, want)
		}
		if _, ok := store.get(origin); ok {
			t.Errorf("shared, though %v", want)
		}
	}
	for _, origin := range []string{kept, other} {
		if _, ok := store.get(origin); !ok {
			t.Errorf("%s was removed", origin)
		}
	}

	// A store that fails leaves the share for the next time.
	store.mu.Lock()
	store.fail["Revoke"] = true
	store.mu.Unlock()
	answer(71, authz.ErrForbidden)
	time.Sleep(50 * time.Millisecond)
	if _, ok := store.get(kept); !ok {
		t.Fatal("removed, though the store failed")
	}
	store.mu.Lock()
	store.fail["Revoke"] = false
	store.mu.Unlock()
	eventually(t, func() bool { _, ok := store.get(kept); return !ok })
}

// A share into a fork is filed under its parent, so both are asked about; a
// refusal about who may is one to try again, and one kept out is told nothing.
func TestAShareIntoAForkAsksAboutItsParent(t *testing.T) {
	store := newMemStore()
	store.parents = map[int64]int64{71: testWorkspace}
	var mu sync.Mutex
	var asked []int64
	var answer error
	r := newRig(t, store, func(h *Handler) {
		h.MayShare = func(_ context.Context, _ *http.Request, _, workspaceID int64) error {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, workspaceID)
			if workspaceID == testWorkspace {
				return answer
			}
			return nil
		}
	})
	ws, _ := r.dial(t)
	fork, origin := monoflake.ID(71).String(), "https://fork.example.com"
	say := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		answer, asked = err, nil
	}
	say(authz.ErrForbidden)
	send(t, ws, announce(origin, fork, Tool{Name: "t", Description: "d"}))
	if f := next(t, ws); f.Type != FrameRefused || !f.Retry {
		t.Fatalf("got %+v", f)
	}
	if _, ok := store.get(origin); ok {
		t.Fatal("shared into a parent it was refused")
	}
	mu.Lock()
	if !slices.Equal(asked, []int64{71, testWorkspace}) {
		t.Errorf("asked about %v", asked)
	}
	mu.Unlock()

	// A refusal about the site's tools is not one to try again.
	send(t, ws, announce("barrier", wsID))
	if f := next(t, ws); f.Type != FrameRefused || f.Retry {
		t.Fatalf("got %+v", f)
	}

	store.mu.Lock()
	store.fail["Home"] = true
	store.mu.Unlock()
	send(t, ws, announce(origin, fork, Tool{Name: "t", Description: "d"}))
	if f := next(t, ws); f.Type != FrameRefused || f.Error != errShareNotSaved.Error() || !f.Retry {
		t.Fatalf("got %+v", f)
	}
	store.mu.Lock()
	store.fail["Home"] = false
	store.mu.Unlock()

	say(addon.ErrNotSignedIn)
	send(t, ws, announce(origin, fork, Tool{Name: "t", Description: "d"}))
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var f Frame
	if err := ws.ReadJSON(&f); err == nil {
		t.Errorf("one kept out was answered %+v", f)
	}
}

// A share withdrawn or made again while the add-on was answering is left.
func TestOnlyTheShareRefusedIsRemoved(t *testing.T) {
	store := newMemStore()
	const origin = "https://moved.example.com"
	listed := Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
	var unshared int
	s := &socket{h: &Handler{Hub: NewHub("", nil), Store: store, OnUnshare: func(int64, int64, string) { unshared++ }}, conn: &wsConn{closed: true}, personID: testUser, accountID: testUser, browserID: "b1"}
	moved := listed
	moved.WorkspaceID = 71
	store.shares[origin] = moved
	if s.remove(t.Context(), listed, 0) || unshared != 0 {
		t.Error("removed the share made since")
	}
	if _, ok := store.get(origin); !ok {
		t.Fatal("removed the share made since")
	}
	// Another browser announced it since: its share stays.
	theirs := listed
	theirs.BrowserID = "b2"
	store.shares[origin] = theirs
	store.holders[origin+" b1"] = true
	if s.remove(t.Context(), listed, 0) || unshared != 0 {
		t.Error("removed another browser's share")
	}
	store.fail["Revoke"] = true
	store.shares[origin] = listed
	if s.remove(t.Context(), listed, 0) {
		t.Error("reported a share removed that could not be")
	}
	store.fail["Revoke"] = false
	// Announced again since it was listed, as it may be allowed by now.
	s.announced = map[string]int{origin: 1}
	if s.remove(t.Context(), listed, 0) {
		t.Error("removed a share announced since")
	}
	if !s.remove(t.Context(), listed, 1) || unshared != 1 {
		t.Error("the refused share is still there")
	}
}

// failingList fails the nth ListForUser and those after it.
type failingList struct {
	*memStore
	n int
}

func (f *failingList) ListForUser(ctx context.Context, userID int64) ([]Share, error) {
	if f.n--; f.n <= 0 {
		return nil, errStore
	}
	return f.memStore.ListForUser(ctx, userID)
}

// An allowed share is made, and a store that fails while refused ones are
// looked for or listed again stops there.
func TestRecheckingWithAFailingStore(t *testing.T) {
	const origin = "https://site.example.com"
	allow := func(context.Context, *http.Request, int64, int64) error { return nil }
	r := newRig(t, newMemStore(), func(h *Handler) { h.MayShare = allow })
	ws, _ := r.dial(t)
	send(t, ws, announce(origin, wsID, Tool{Name: "t", Description: "d"}))
	barrier(t, ws)
	if _, ok := r.store.get(origin); !ok {
		t.Fatal("an allowed share was not made")
	}

	for n, removed := range map[int]bool{1: false, 3: true} {
		store := newMemStore()
		store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
		h := &Handler{Hub: NewHub("", nil), Store: &failingList{memStore: store, n: n}, OnUnshare: func(int64, int64, string) {},
			MayShare: func(context.Context, *http.Request, int64, int64) error { return authz.ErrForbidden }}
		newSocket(h, nil, &wsConn{closed: true}, testUser, testUser, "b1").revoke(t.Context())
		if _, ok := store.get(origin); ok == removed {
			t.Errorf("failing from list %d: kept %v", n, ok)
		}
	}
}

// An add-on slower than the time a socket may stay silent, as when many sites
// are announced at once, does not cost the browser its connection.
func TestASlowAnswerKeepsTheSocket(t *testing.T) {
	r := newRig(t, newMemStore(), func(h *Handler) {
		h.PingPeriod = 500 * time.Millisecond // the socket ends after two without a pong
		h.RecheckPeriod = time.Hour
		h.MayShare = func(context.Context, *http.Request, int64, int64) error {
			time.Sleep(1200 * time.Millisecond)
			return nil
		}
	})
	ws, _ := r.dial(t)
	send(t, ws, announce("https://a.example.com", wsID, Tool{Name: "t", Description: "d"}))
	barrier(t, ws)
}

// An add-on that does not answer about a site shared already leaves it, a
// fork's too, and says nothing: the extension withdraws what is refused.
func TestAnUnansweredShareStaysAsItIs(t *testing.T) {
	const origin = "https://site.example.com"
	fork := monoflake.ID(71).String()
	for name, tc := range map[string]struct {
		into, fails string
		stored      int64
		answer      error
		want        error
	}{
		"shared there":         {wsID, "", testWorkspace, authz.ErrUnavailable, nil},
		"shared into a fork":   {fork, "", testWorkspace, authz.ErrUnavailable, nil},
		"shared elsewhere":     {wsID, "", 72, authz.ErrUnavailable, authz.ErrUnavailable},
		"never shared":         {wsID, "", 0, authz.ErrUnavailable, authz.ErrUnavailable},
		"a no":                 {wsID, "", testWorkspace, authz.ErrForbidden, errNoSuchWorkspace},
		"the store fails":      {wsID, "ListForUser", testWorkspace, authz.ErrUnavailable, authz.ErrUnavailable},
		"the store fails, too": {wsID, "Home", testWorkspace, authz.ErrUnavailable, authz.ErrUnavailable},
	} {
		store := newMemStore()
		store.parents = map[int64]int64{71: testWorkspace}
		if tc.stored != 0 {
			store.shares[origin] = Share{UserID: testUser, WorkspaceID: tc.stored, Origin: origin, BrowserID: "b2"}
		}
		h := &Handler{Store: store, MayShare: func(context.Context, *http.Request, int64, int64) error {
			if tc.fails != "" {
				store.mu.Lock()
				store.fail[tc.fails] = true
				store.mu.Unlock()
			}
			return tc.answer
		}}
		s := newSocket(h, nil, &wsConn{closed: true}, testUser, testUser, "b1")
		if err := s.announce(t.Context(), announce(origin, tc.into, Tool{Name: "t", Description: "d"})); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if _, ok := store.get(origin); ok != (tc.stored != 0) {
			t.Errorf("%s: the share changed", name)
		}
	}
}

// A workspace refused, one that is not there and somebody else's are answered
// alike, the add-on failing too, whatever is wrong with the tools.
func TestARefusedWorkspaceIsAnsweredAsNone(t *testing.T) {
	missing := monoflake.ID(987).String()
	for _, tc := range []struct{ answer, want error }{
		{authz.ErrForbidden, errNoSuchWorkspace},
		{authz.ErrUnavailable, authz.ErrUnavailable},
		{nil, errNoSuchWorkspace},
	} {
		for _, workspace := range []string{wsID, missing, monoflake.ID(otherUserWS).String()} {
			if workspace == wsID && tc.answer == nil {
				continue
			}
			store := newMemStore()
			store.gone = 987
			h := &Handler{Store: store, MayShare: func(context.Context, *http.Request, int64, int64) error { return tc.answer }}
			s := newSocket(h, nil, &wsConn{closed: true}, testUser, testUser, "b1")
			for _, tool := range []Tool{{Name: "t", Description: "d"}, {}} {
				if err := s.announce(t.Context(), announce("https://site.example.com", workspace, tool)); err != tc.want {
					t.Errorf("%v about %s: %v, want %v", tc.answer, workspace, err, tc.want)
				}
			}
		}
	}
}

// What a browser says of a site shared already, while the add-on does not
// answer, is saved once it does, and never before: the extension does not say
// it again. What it says since goes first.
func TestAnUnansweredAnnounceIsAskedAgain(t *testing.T) {
	const origin = "https://site.example.com"
	type step func(s *socket, store *memStore, answer *error)
	tool := func(name string) Frame { return announce(origin, wsID, Tool{Name: name, Description: "d"}) }
	for name, tc := range map[string]struct {
		then    step
		browser string // whose the share is after, "" for none
		tool    string
	}{
		"still no answer": {func(*socket, *memStore, *error) {}, "b2", "old"},
		"a yes":           {func(_ *socket, _ *memStore, answer *error) { *answer = nil }, "b1", "new"},
		"a no":            {func(_ *socket, _ *memStore, answer *error) { *answer = authz.ErrForbidden }, "b2", "old"},
		"withdrawn since": {func(s *socket, _ *memStore, answer *error) {
			*answer = nil
			s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: origin})
		}, "", ""},
		"announced again since": {func(s *socket, _ *memStore, answer *error) {
			*answer = nil
			s.handle(t.Context(), tool("newer"))
		}, "b1", "newer"},
		"refused since": {func(s *socket, _ *memStore, answer *error) {
			*answer = authz.ErrForbidden
			s.handle(t.Context(), tool("newer"))
			*answer = nil
		}, "b2", "old"},
		"the store fails": {func(_ *socket, store *memStore, answer *error) {
			*answer = nil
			store.fail["Upsert"] = true
		}, "b2", "old"},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b2", Tools: []Tool{{Name: "old"}}}
			store.holders[origin+" b1"] = true
			answer := error(authz.ErrUnavailable)
			h := &Handler{Hub: NewHub("instance-a", nil), Store: store, OnShare: func(int64, int64, string) {}, OnUnshare: func(int64, int64, string) {},
				MayShare: func(context.Context, *http.Request, int64, int64) error { return answer }}
			s := newSocket(h, nil, &wsConn{closed: true}, testUser, testUser, "b1")
			if err := s.announce(t.Context(), tool("new")); err != nil {
				t.Fatal(err)
			}
			if got, _ := store.get(origin); got.BrowserID != "b2" {
				t.Fatal("saved without an answer")
			}
			tc.then(s, store, &answer)
			s.askAgain(t.Context())
			got, ok := store.get(origin)
			if ok != (tc.browser != "") || got.BrowserID != tc.browser || ok && got.Tools[0].Name != tc.tool {
				t.Errorf("the share is %+v", got)
			}
			if waits := s.unanswered[origin] != nil; waits != (name == "still no answer") {
				t.Errorf("still to be asked about: %v", waits)
			}
		})
	}
}

// A withdrawal or a new announce that comes while the add-on is asked again
// wins over the one asked about, and nothing is told of that one.
func TestAskingAgainLosesToTheBrowser(t *testing.T) {
	const origin = "https://site.example.com"
	for _, no := range []error{nil, authz.ErrForbidden} {
		store := newMemStore()
		store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1", InstanceID: "instance-a"}
		h := &Handler{Hub: NewHub("instance-a", nil), Store: store, OnShare: func(int64, int64, string) {}, OnUnshare: func(int64, int64, string) {}}
		s := newSocket(h, nil, &wsConn{closed: true}, testUser, testUser, "b1")
		h.MayShare = func(context.Context, *http.Request, int64, int64) error { return authz.ErrUnavailable }
		if err := s.announce(t.Context(), announce(origin, wsID, Tool{Name: "t", Description: "d"})); err != nil {
			t.Fatal(err)
		}
		h.MayShare = func(context.Context, *http.Request, int64, int64) error {
			s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: origin})
			return no
		}
		s.askAgain(t.Context())
		if got, ok := store.get(origin); ok {
			t.Errorf("%v: withdrawn, and shared again: %+v", no, got)
		}
	}
}

// A browser refused a site withdraws it to forget the attempt: having never
// had it, it leaves the other browser's share. One that had it ends it,
// whoever announced it last.
func TestOnlyABrowserThatHadTheShareEndsIt(t *testing.T) {
	store := newMemStore()
	const theirs, both = "https://theirs.example.com", "https://both.example.com"
	store.shares[theirs] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: theirs, BrowserID: "b2"}
	store.shares[both] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: both, BrowserID: "b2"}
	store.holders[both+" b1"] = true
	r := newRig(t, store)
	ws, _ := r.dial(t)

	// Refused: a workspace that is gone.
	send(t, ws, announce(theirs, monoflake.ID(72).String()))
	if f := next(t, ws); f.Type != FrameRefused || f.Error != errNoSuchWorkspace.Error() {
		t.Fatalf("got %+v", f)
	}
	send(t, ws, Frame{Type: FrameWithdraw, Origin: theirs})
	barrier(t, ws)
	if _, ok := store.get(theirs); !ok {
		t.Fatal("the refused browser removed another browser's share")
	}
	if _, unshared := r.hooks(); len(unshared) != 0 {
		t.Errorf("unshared %+v", unshared)
	}

	// Its own update refused since makes its Stop sharing no less one.
	send(t, ws, announce(both, wsID, Tool{}))
	if f := next(t, ws); f.Type != FrameRefused {
		t.Fatalf("got %+v", f)
	}
	send(t, ws, Frame{Type: FrameWithdraw, Origin: both})
	barrier(t, ws)
	if _, ok := store.get(both); ok {
		t.Error("Stop sharing left the share")
	}
}

// A share is counted where it is filed, a fork's under its parent.
func TestAShareIsCountedWhereItIsFiled(t *testing.T) {
	store := newMemStore()
	store.parents = map[int64]int64{71: testWorkspace}
	r := newRig(t, store)
	ws, _ := r.dial(t)
	send(t, ws, announce("https://forked.example.com", monoflake.ID(71).String()))
	barrier(t, ws)
	if shared, _ := r.hooks(); len(shared) != 1 || shared[0].workspaceID != testWorkspace {
		t.Errorf("counted %+v, want it under the parent", shared)
	}
}

// quiet sends f and fails on any frame it is answered with.
func quiet(t *testing.T, ws *websocket.Conn, f Frame) {
	t.Helper()
	send(t, ws, f)
	send(t, ws, Frame{Type: FrameAnnounce, Origin: "barrier", WorkspaceID: wsID})
	if got := next(t, ws); got.Type != FrameRefused || got.Origin != "barrier" {
		t.Fatalf("got %+v, want nothing", got)
	}
}

// listedIn sends f and wants origin listed in workspace for an answer.
func listedIn(t *testing.T, ws *websocket.Conn, f Frame, origin, workspace string) {
	t.Helper()
	send(t, ws, f)
	wantListed(t, ws, origin, workspace)
}

func wantListed(t *testing.T, ws *websocket.Conn, origin, workspace string) {
	t.Helper()
	got := next(t, ws)
	if got.Type != FrameShares || !slices.ContainsFunc(got.Shares, func(s ShareState) bool { return s.Origin == origin && s.WorkspaceID == workspace }) {
		t.Fatalf("got %+v, want %s listed in %s", got, origin, workspace)
	}
}

// A share is listed as soon as it is accepted, a fork's under the fork, and
// once: the browser drops a refused share only while it has not seen it
// listed, and two lists for two workspaces would answer each other for good.
func TestAnAcceptedShareIsListed(t *testing.T) {
	store := newMemStore()
	store.parents = map[int64]int64{71: testWorkspace}
	fork := monoflake.ID(71).String()
	const origin = "https://forked.example.com"
	r := newRig(t, store)
	ws, _ := r.dial(t)

	listedIn(t, ws, announce(origin, fork), origin, fork)
	quiet(t, ws, announce(origin, fork))
	quiet(t, ws, announce(origin, wsID))
	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
	listedIn(t, ws, announce(origin, fork), origin, fork)

	// A new socket is told of the fork at once. A list it got before the
	// browser shared a site tells it nothing, so its own accept lists again.
	ws, first := r.dial(t)
	if len(first.Shares) != 1 || first.Shares[0].WorkspaceID != fork {
		t.Fatalf("shares: %+v", first.Shares)
	}
	listedIn(t, ws, announce(origin, fork), origin, fork)
	quiet(t, ws, announce(origin, fork))

	// Made, but not listed: the announce stands, and the next one lists it.
	ws, _ = r.dial(t)
	store.mu.Lock()
	store.fail["ListForUser"] = true
	store.mu.Unlock()
	quiet(t, ws, announce(origin, wsID))
	if s, _ := store.get(origin); s.WorkspaceID != testWorkspace || s.ForkWorkspaceID != 0 {
		t.Errorf("share = %+v", s)
	}
	store.mu.Lock()
	store.fail["ListForUser"] = false
	store.mu.Unlock()
	listedIn(t, ws, announce(origin, wsID), origin, wsID)
}

// A fork merged or deleted while the socket is open leaves its share to the
// parent: the refused announce of the fork has the browser told so.
func TestAGoneForksShareIsListedAsTheParents(t *testing.T) {
	store := newMemStore()
	store.parents = map[int64]int64{71: testWorkspace}
	fork := monoflake.ID(71).String()
	const origin = "https://forked.example.com"
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, ForkWorkspaceID: 71, Origin: origin, BrowserID: "b1"}
	r := newRig(t, store)
	ws, _ := r.dial(t)
	refused := func(f Frame) {
		t.Helper()
		send(t, ws, f)
		if got := next(t, ws); got.Type != FrameRefused || got.Error != errNoSuchWorkspace.Error() {
			t.Fatalf("got %+v", got)
		}
	}
	gone := func() {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.gone = 71
		delete(store.parents, 71)
		// As the Store reads a share whose fork is gone.
		store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
	}

	// Refused for what has not changed, or for what the browser was not told,
	// it is told nothing more.
	refused(announce(origin, monoflake.ID(72).String()))
	gone()
	refused(announce(origin, fork))
	wantListed(t, ws, origin, wsID)
	refused(announce(origin, fork))
	refused(announce("https://other.example.com", "", Tool{}))
	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: "https://other.example.com"})

	// A store that cannot say is left for the next connect.
	ws, _ = r.dial(t)
	store.mu.Lock()
	store.fail["ListForUser"] = true
	store.gone = testWorkspace
	store.mu.Unlock()
	refused(announce(origin, wsID))
	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: "https://other.example.com"})
}

// A share into a fork is asked about the fork again, not only about the parent
// it is filed under.
func TestTheForkOfAShareIsAskedAbout(t *testing.T) {
	store := newMemStore()
	store.parents = map[int64]int64{71: testWorkspace}
	const origin = "https://forked.example.com"
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, ForkWorkspaceID: 71, Origin: origin, BrowserID: "b1"}
	r := newRig(t, store, func(h *Handler) {
		h.MayShare = func(_ context.Context, _ *http.Request, _, workspaceID int64) error {
			if workspaceID == 71 {
				return authz.ErrForbidden
			}
			return nil
		}
	})
	ws, _ := r.dial(t)
	if f := next(t, ws); f.Type != FrameRefused || f.Origin != origin {
		t.Fatalf("got %+v", f)
	}
	if f := next(t, ws); f.Type != FrameShares || len(f.Shares) != 0 {
		t.Fatalf("got %+v", f)
	}

}

// Stopped in another browser, a share is not made again by one that had it: it
// is listed the shares without it, and drops it. Its own Stop sharing, which
// the drop sends too, lets the person share the site there again.
func TestAShareEndedElsewhereIsNotMadeAgain(t *testing.T) {
	const origin = "https://both.example.com"
	store := newMemStore()
	r := newRig(t, store)
	ws, _ := r.dial(t)
	listedIn(t, ws, announce(origin, wsID), origin, wsID)
	store.stop(origin)
	for range 2 {
		send(t, ws, announce(origin, wsID))
		if f := next(t, ws); f.Type != FrameShares || len(f.Shares) != 0 {
			t.Fatalf("got %+v, want no shares listed", f)
		}
	}
	// It is told at its next announce when the list cannot be read now.
	store.mu.Lock()
	store.fail["ListForUser"] = true
	store.mu.Unlock()
	quiet(t, ws, announce(origin, wsID))
	store.mu.Lock()
	store.fail["ListForUser"] = false
	store.mu.Unlock()
	if _, ok := store.get(origin); ok {
		t.Fatal("the ended share was made again")
	}
	if shared, _ := r.hooks(); len(shared) != 1 {
		t.Errorf("counted %+v", shared)
	}

	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
	listedIn(t, ws, announce(origin, wsID), origin, wsID)
}

// What a browser had and does not announce once connected was stopped without
// the server hearing of it. Its first ping, after its announces, ends it, and
// leaves what it announced and what only another browser has.
func TestAShareStoppedOfflineIsEnded(t *testing.T) {
	const stopped, kept, theirs = "https://stopped.example.com", "https://kept.example.com", "https://theirs.example.com"
	store := newMemStore()
	for origin, browser := range map[string]string{stopped: "b2", kept: "b1", theirs: "b2"} {
		store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: browser}
	}
	store.holders[stopped+" b1"] = true
	r := newRig(t, store)
	ws, _ := r.dial(t)
	// Refused, it is announced all the same: the browser still has it.
	send(t, ws, announce(kept, wsID, Tool{}))
	if f := next(t, ws); f.Type != FrameRefused {
		t.Fatalf("got %+v", f)
	}
	if _, ok := store.get(stopped); !ok {
		t.Fatal("ended before the browser had announced what it has")
	}
	quiet(t, ws, Frame{Type: FramePing})
	for origin, want := range map[string]bool{stopped: false, kept: true, theirs: true} {
		if _, ok := store.get(origin); ok != want {
			t.Errorf("%s shared: %v, want %v", origin, ok, want)
		}
	}
	if _, unshared := r.hooks(); len(unshared) != 1 || unshared[0].origin != stopped {
		t.Errorf("unshared %+v", unshared)
	}
}

// A share that could not be ended is ended at a later ping, unless the person
// shares the site again before.
func TestAFailedStopIsTriedAgain(t *testing.T) {
	const origin = "https://site.example.com"
	for name, again := range map[string]bool{"stopped": false, "shared again": true} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			r := newRig(t, store)
			ws, _ := r.dial(t)
			listedIn(t, ws, announce(origin, wsID), origin, wsID)
			fail := func(on bool) {
				store.mu.Lock()
				defer store.mu.Unlock()
				store.fail["Delete"] = on
			}
			fail(true)
			send(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
			if f := next(t, ws); f.Type != FrameRefused || !f.Retry {
				t.Fatalf("got %+v", f)
			}
			quiet(t, ws, Frame{Type: FramePing})
			fail(false)
			if again {
				listedIn(t, ws, announce(origin, wsID), origin, wsID)
			}
			quiet(t, ws, Frame{Type: FramePing})
			if _, ok := store.get(origin); ok != again {
				t.Errorf("shared: %v, want %v", ok, again)
			}
		})
	}
}

// elsewhere is another workspace of testUser's.
var elsewhere = monoflake.ID(71).String()

// A browser announces what it had before it reads what became of it while it
// was away, more than once as a page loads. A share stopped in another browser
// is not made again, nor one moved there moved back, whatever the order.
func TestAnOutOfDateAnnounceChangesNothing(t *testing.T) {
	const origin = "https://both.example.com"
	for name, movedTo := range map[string]int64{"stopped": 0, "moved": 71} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b2"}
			store.holders[origin+" b1"] = true
			if movedTo == 0 {
				store.stop(origin)
			} else if _, _, err := store.Upsert(t.Context(), Share{UserID: testUser, WorkspaceID: movedTo, Origin: origin, BrowserID: "b2"}, 0, false); err != nil {
				t.Fatal(err)
			}
			unchanged := func() {
				t.Helper()
				if s, _ := store.get(origin); s.WorkspaceID != movedTo {
					t.Fatalf("shared into %d, want %d", s.WorkspaceID, movedTo)
				}
			}
			r := newRig(t, store, func(h *Handler) { h.announceWait, h.listWait = time.Hour, time.Hour })
			ws, _ := r.dial(t)
			for range 3 {
				send(t, ws, announce(origin, wsID))
				if f := next(t, ws); f.Type != FrameShares || len(f.Shares) != min(1, int(movedTo)) {
					t.Fatalf("got %+v, want the list", f)
				}
				unchanged()
			}
			if movedTo != 0 {
				// It follows, and its Stop sharing ends the share.
				listedIn(t, ws, announce(origin, elsewhere), origin, elsewhere)
				quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
				if _, ok := store.get(origin); ok {
					t.Error("its Stop sharing left the share")
				}
				return
			}
			// It drops the share, and one more announce was on its way.
			quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
			send(t, ws, announce(origin, wsID))
			if f := next(t, ws); f.Type != FrameShares {
				t.Fatalf("got %+v, want the list", f)
			}
			unchanged()
		})
	}
}

// One that shared the site itself while away, into another workspace, is no
// longer the one it had.
func TestAShareMadeAwayFromAnEndedOneIsTaken(t *testing.T) {
	const origin = "https://both.example.com"
	store := newMemStore()
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b2"}
	store.holders[origin+" b1"] = true
	store.stop(origin)
	r := newRig(t, store)
	ws, _ := r.dial(t)
	listedIn(t, ws, announce(origin, elsewhere), origin, elsewhere)
	listedIn(t, ws, announce("https://other.example.com", wsID), "https://other.example.com", wsID)
	quiet(t, ws, announce(origin, wsID)) // moved by the person
	if s, _ := store.get(origin); s.WorkspaceID != testWorkspace {
		t.Fatalf("shared into %d", s.WorkspaceID)
	}
}

// A browser that waits to see its share listed does not drop it for a list
// without it. It is told at a ping, once it had the time to read the list.
func TestAnEndedShareIsRefusedAtAPing(t *testing.T) {
	const origin = "https://both.example.com"
	store := newMemStore()
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
	store.holders[origin+" b1"] = true
	store.stop(origin)
	for name, wait := range map[string]time.Duration{"no time to read": time.Hour, "read": time.Nanosecond} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, store, func(h *Handler) { h.listWait = wait })
			ws, _ := r.dial(t)
			send(t, ws, announce(origin, wsID))
			if f := next(t, ws); f.Type != FrameShares {
				t.Fatalf("got %+v, want the list", f)
			}
			if wait == time.Hour {
				quiet(t, ws, Frame{Type: FramePing})
				return
			}
			send(t, ws, Frame{Type: FramePing})
			if f := next(t, ws); f.Type != FrameRefused || f.Error != errStopped.Error() || !f.Retry {
				t.Fatalf("got %+v", f)
			}
			quiet(t, ws, Frame{Type: FramePing}) // once
			quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
			listedIn(t, ws, announce(origin, wsID), origin, wsID)
		})
	}
}

// Told that its share was moved, a browser withdraws the one it still showed.
// That ends nothing of the browser that moved it.
func TestAToldBrowserEndsNoOthersShare(t *testing.T) {
	const origin = "https://both.example.com"
	store := newMemStore()
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b2"}
	store.holders[origin+" b1"] = true
	if _, _, err := store.Upsert(t.Context(), Share{UserID: testUser, WorkspaceID: 71, Origin: origin, BrowserID: "b2"}, 0, false); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, store, func(h *Handler) { h.listWait = time.Nanosecond })
	ws, _ := r.dial(t)
	listedIn(t, ws, announce(origin, wsID), origin, elsewhere)
	fail := func(on bool) {
		store.mu.Lock()
		defer store.mu.Unlock()
		store.fail["Forget"] = on
	}
	fail(true)
	quiet(t, ws, Frame{Type: FramePing}) // told once that is stored
	fail(false)
	send(t, ws, Frame{Type: FramePing})
	if f := next(t, ws); f.Type != FrameRefused || f.Error != errStopped.Error() {
		t.Fatalf("got %+v", f)
	}
	// Until it withdraws, it may not have heard: what it says moves nothing.
	listedIn(t, ws, announce(origin, wsID), origin, elsewhere)
	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
	if s, _ := store.get(origin); s.WorkspaceID != 71 {
		t.Fatalf("the other browser's share: %+v", s)
	}
}

// One that has followed the list, to where the add-on does not answer yet, is
// told nothing, and its Stop sharing ends the share.
func TestABrowserThatFollowedKeepsItsStop(t *testing.T) {
	const origin = "https://both.example.com"
	store := newMemStore()
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b2"}
	store.holders[origin+" b1"] = true
	if _, _, err := store.Upsert(t.Context(), Share{UserID: testUser, WorkspaceID: 71, Origin: origin, BrowserID: "b2"}, 0, false); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, store, func(h *Handler) {
		h.listWait = time.Nanosecond
		h.MayShare = func(_ context.Context, _ *http.Request, _, workspaceID int64) error {
			if workspaceID == 71 {
				return authz.ErrUnavailable
			}
			return nil
		}
	})
	ws, _ := r.dial(t)
	listedIn(t, ws, announce(origin, wsID), origin, elsewhere)
	quiet(t, ws, announce(origin, elsewhere))
	quiet(t, ws, Frame{Type: FramePing})
	quiet(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
	if s, ok := store.get(origin); ok {
		t.Fatalf("still shared: %+v", s)
	}
}

// An announce on its way as the person stops the site shares nothing, however
// long the stop takes. One into another workspace is the person's next share.
func TestAnAnnounceOnItsWayAtAStop(t *testing.T) {
	const origin = "https://site.example.com"
	for name, tc := range map[string]struct {
		into string
		want int64
	}{"the same share": {into: wsID}, "another": {into: elsewhere, want: 71}} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.slow = 300 * time.Millisecond
			r := newRig(t, store, func(h *Handler) { h.announceWait = 250 * time.Millisecond })
			ws, _ := r.dial(t)
			listedIn(t, ws, announce(origin, wsID), origin, wsID)
			send(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
			send(t, ws, announce(origin, tc.into))
			if f := next(t, ws); f.Type != FrameShares {
				t.Fatalf("got %+v, want the list", f)
			}
			if s, _ := store.get(origin); s.WorkspaceID != tc.want {
				t.Errorf("shared into %d, want %d", s.WorkspaceID, tc.want)
			}
		})
	}
}

// A browser that shares nothing else closes the socket as it stops a site. A
// store that fails then, and not for long, does not leave the site shared. One
// that is back and shares the site again keeps it.
func TestAFailedStopHoldsWithoutTheBrowser(t *testing.T) {
	const origin = "https://site.example.com"
	for name, back := range map[string]bool{"gone": false, "back": true} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			r := newRig(t, store, func(h *Handler) { h.stopWait = time.Second })
			ws, _ := r.dial(t)
			listedIn(t, ws, announce(origin, wsID), origin, wsID)
			fail := func(on bool) {
				store.mu.Lock()
				defer store.mu.Unlock()
				store.fail["Delete"] = on
			}
			fail(true)
			send(t, ws, Frame{Type: FrameWithdraw, Origin: origin})
			if f := next(t, ws); f.Type != FrameRefused {
				t.Fatalf("got %+v", f)
			}
			ws.Close()
			eventually(t, func() bool { return !r.hub.Online(testUser, "b1") })
			if back {
				ws, _ = r.dial(t)
				listedIn(t, ws, announce(origin, wsID), origin, wsID)
				fail(false)
				time.Sleep(200 * time.Millisecond) // several tries
				quiet(t, ws, Frame{Type: FramePing})
				if _, ok := store.get(origin); !ok {
					t.Fatal("the share made again was ended")
				}
				return
			}
			time.Sleep(100 * time.Millisecond)
			if _, ok := store.get(origin); !ok {
				t.Fatal("ended while the store fails")
			}
			fail(false)
			eventually(t, func() bool { _, ok := store.get(origin); return !ok })
		})
	}
}

// An earlier stop says nothing of what is withdrawn now.
func TestAnOldStopNamesNoShare(t *testing.T) {
	const origin = "https://site.example.com"
	s := newSocket(&Handler{Hub: NewHub("instance-a", nil), Store: newMemStore(), announceWait: time.Hour}, nil, &wsConn{closed: true}, testUser, testUser, "b1")
	s.withdrawn[origin] = past{time.Now().Add(-2 * time.Hour), wsID}
	s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: origin})
	if got := s.withdrawn[origin].workspaceID; got != "" {
		t.Errorf("withdrawn from %q", got)
	}
}

// The share withdrawn is the last one announced, taken or not, and stays so
// when the browser withdraws it twice.
func TestTheShareWithdrawnIsTheLastAnnounced(t *testing.T) {
	const origin = "https://site.example.com"
	for name, tc := range map[string]struct {
		unanswered bool
		withdraws  int
		into       string
		want       bool
	}{
		"not answered about": {unanswered: true, withdraws: 1, into: elsewhere},
		"withdrawn twice":    {withdraws: 2, into: wsID},
		"then into another":  {withdraws: 2, into: elsewhere, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			var answer error
			s := newSocket(&Handler{Hub: NewHub("instance-a", nil), Store: store, announceWait: time.Hour, OnShare: func(int64, int64, string) {}, OnUnshare: func(int64, int64, string) {},
				MayShare: func(context.Context, *http.Request, int64, int64) error { return answer }}, nil, &wsConn{closed: true}, testUser, testUser, "b1")
			s.handle(t.Context(), announce(origin, wsID))
			if tc.unanswered {
				answer = authz.ErrUnavailable
				s.handle(t.Context(), announce(origin, elsewhere))
				answer = nil
			}
			for range tc.withdraws {
				s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: origin})
			}
			s.handle(t.Context(), announce(origin, tc.into))
			if got, ok := store.get(origin); ok != tc.want {
				t.Errorf("shared %v %+v, want %v", ok, got, tc.want)
			}
		})
	}
}

// What a browser withdraws is not kept: not what is no site, nor for longer
// than an announce may be on its way.
func TestWithdrawsAreNotKept(t *testing.T) {
	s := newSocket(&Handler{Hub: NewHub("instance-a", nil), Store: newMemStore(), announceWait: time.Nanosecond}, nil, &wsConn{closed: true}, testUser, testUser, "b1")
	for _, origin := range []string{"x", "https://" + strings.Repeat("x", maxOrigin)} {
		s.handle(t.Context(), announce(origin, wsID))
		s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: origin})
		if len(s.withdrawn)+len(s.last) != 0 {
			t.Errorf("kept what is no origin")
		}
	}
	for i := range 5 {
		s.handle(t.Context(), Frame{Type: FrameWithdraw, Origin: "https://" + strings.Repeat("a", i+1) + ".example.com"})
		time.Sleep(time.Microsecond)
	}
	if len(s.withdrawn) > 1 || len(s.last) != 0 {
		t.Errorf("kept %v, %v", s.withdrawn, s.last)
	}
}

// Asked again about a site another browser had shared, the add-on allows it,
// but that browser has stopped it: it is not made. One it still shares, the
// parent's or a fork's, is taken over.
func TestAnUnansweredShareIsNotMadeOnceStopped(t *testing.T) {
	const origin = "https://theirs.example.com"
	for name, tc := range map[string]struct {
		stopped bool
		fork    int64 // their share's
		into    string
	}{
		"stopped":            {stopped: true, into: wsID},
		"shared":             {into: wsID},
		"into a fork of it":  {into: elsewhere},
		"from a fork of its": {fork: 71, into: wsID},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.parents = map[int64]int64{71: testWorkspace}
			store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, ForkWorkspaceID: tc.fork, Origin: origin, BrowserID: "b2"}
			answer := error(authz.ErrUnavailable)
			s := newSocket(&Handler{Hub: NewHub("instance-a", nil), Store: store, MayShare: func(context.Context, *http.Request, int64, int64) error { return answer }},
				nil, &wsConn{closed: true}, testUser, testUser, "b1")
			s.handle(t.Context(), announce(origin, tc.into))
			if tc.stopped {
				store.stop(origin)
			}
			answer = nil
			s.askAgain(t.Context())
			got, ok := store.get(origin)
			if ok == tc.stopped || ok && got.BrowserID != "b1" || len(s.unanswered) != 0 {
				t.Errorf("shared %v %+v, unanswered %v", ok, got, s.unanswered)
			}
		})
	}
}

// movedStore has another browser move each share as it is made.
type movedStore struct {
	*memStore
	to int64
}

func (m *movedStore) Upsert(ctx context.Context, s Share, connectionID int64, made bool) (int64, bool, error) {
	filed, changed, err := m.memStore.Upsert(ctx, s, connectionID, made)
	if m.to != 0 {
		s.WorkspaceID, s.BrowserID = m.to, "b2"
		_, _, _ = m.memStore.Upsert(ctx, s, 0, false)
	}
	return filed, changed, err
}

// A list that names another workspace does not tell the browser its share is
// made, so an announce of where it is now is listed too.
func TestAShareMovedAsItIsMadeIsListedAgain(t *testing.T) {
	const origin = "https://moved.example.com"
	store := &movedStore{newMemStore(), 71}
	r := newRig(t, store.memStore, func(h *Handler) { h.Store = store })
	ws, _ := r.dial(t)
	listedIn(t, ws, announce(origin, wsID), origin, elsewhere)
	store.to = 0
	listedIn(t, ws, announce(origin, elsewhere), origin, elsewhere)
	quiet(t, ws, announce(origin, elsewhere))
}

// A fork merged into its parent since it was listed is refused as one that is
// not there. Its share is the parent's now, which was not refused.
func TestAMergedForksShareIsNotRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		parents map[int64]int64
		fail    bool
		want    bool
	}{
		"still a fork":   {parents: map[int64]int64{71: testWorkspace}, want: true},
		"merged":         {},
		"cannot tell":    {parents: map[int64]int64{71: testWorkspace}, fail: true},
		"another's fork": {parents: map[int64]int64{71: 72}},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			store.parents = tc.parents
			store.fail["Home"] = tc.fail
			s := &socket{personID: testUser, accountID: testUser, h: &Handler{Store: store, MayShare: func(_ context.Context, _ *http.Request, _, workspaceID int64) error {
				if workspaceID == 71 {
					return authz.ErrForbidden
				}
				return nil
			}}}
			if got := s.forbidden(t.Context(), Share{WorkspaceID: testWorkspace, ForkWorkspaceID: 71}); got != tc.want {
				t.Errorf("forbidden = %v, want %v", got, tc.want)
			}
		})
	}
}

// A share is announced, and so kept at the ping, whatever the add-on says of
// it, or while it says nothing.
func TestAPingKeepsWhatTheAddOnDidNotAnswer(t *testing.T) {
	const origin = "https://site.example.com"
	store := newMemStore()
	store.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
	r := newRig(t, store, func(h *Handler) {
		h.MayShare = func(context.Context, *http.Request, int64, int64) error { return authz.ErrUnavailable }
	})
	ws, _ := r.dial(t)
	send(t, ws, announce(origin, wsID))
	send(t, ws, Frame{Type: FramePing})
	barrier(t, ws)
	if _, ok := store.get(origin); !ok {
		t.Error("the share was ended")
	}
}

// A connection the browser has dropped, and the server not yet, writes
// nothing once the browser has connected again, here to another instance. The
// server closes it at the first thing it would write.
func TestADroppedConnectionWritesNothing(t *testing.T) {
	const origin, other = "https://site.example.com", "https://other.example.com"
	var mayShare atomic.Value // what the add-on answers the dropped connection
	var asked atomic.Int64
	recheck := func(h *Handler) {
		h.RecheckPeriod = 10 * time.Millisecond
		h.MayShare = func(context.Context, *http.Request, int64, int64) error {
			asked.Add(1)
			return mayShare.Load().([]error)[0]
		}
	}
	for name, tc := range map[string]struct {
		opts func(*Handler)
		late func(t *testing.T, ws *websocket.Conn) // on the dropped connection
	}{
		"a late announce": {late: func(t *testing.T, ws *websocket.Conn) { send(t, ws, announce(origin, elsewhere)) }},
		"a late stop":     {late: func(t *testing.T, ws *websocket.Conn) { send(t, ws, Frame{Type: FrameWithdraw, Origin: origin}) }},
		"a late ping":     {late: func(t *testing.T, ws *websocket.Conn) { send(t, ws, Frame{Type: FramePing}) }},
		"a late recheck": {
			opts: recheck,
			late: func(*testing.T, *websocket.Conn) { mayShare.Store([]error{authz.ErrForbidden}) },
		},
		"a late answer of the add-on": {
			opts: recheck,
			late: func(t *testing.T, ws *websocket.Conn) {
				mayShare.Store([]error{authz.ErrUnavailable})
				send(t, ws, announce(origin, wsID))
				// The recheck is asking too: well past the announce's own.
				for n := asked.Load() + 10; asked.Load() < n; {
					time.Sleep(time.Millisecond)
				}
				mayShare.Store([]error{nil})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			mayShare.Store([]error{nil})
			store := newMemStore()
			// Stopped while it had no connection, for the ping.
			store.shares[other] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: other, BrowserID: "b1", InstanceID: "instance-z"}
			opts := func(h *Handler) { h.listWait = time.Nanosecond }
			if tc.opts != nil {
				opts = tc.opts
			}
			old, _ := newRig(t, store, opts).dial(t)
			listedIn(t, old, announce(origin, wsID), origin, wsID)

			r := newRig(t, store, func(h *Handler) { h.Hub = NewHub("instance-b", func() string { return "call-2" }) })
			live, _ := r.dial(t)
			listedIn(t, live, announce(origin, wsID), origin, wsID)
			listedIn(t, live, announce(other, wsID), other, wsID)
			tc.late(t, old)
			_ = old.SetReadDeadline(time.Now().Add(5 * time.Second))
			for {
				var f Frame
				if err := old.ReadJSON(&f); err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						t.Fatal("the dropped connection was left open")
					}
					break
				}
			}
			for _, o := range []string{origin, other} {
				if s, ok := store.get(o); !ok || s.InstanceID != "instance-b" || s.WorkspaceID != testWorkspace {
					t.Fatalf("the share announced on the new connection: %+v, %v", s, ok)
				}
			}
			// And the person's stop there ends it.
			quiet(t, live, Frame{Type: FrameWithdraw, Origin: origin})
			if s, ok := store.get(origin); ok {
				t.Fatalf("still shared: %+v", s)
			}
		})
	}
}

// A stop the server reads only once the browser has connected again is not
// lost: the browser does not announce the site there, and its ping ends it.
func TestAStopReadTooLateIsEndedByThePing(t *testing.T) {
	const origin, other = "https://site.example.com", "https://other.example.com"
	store := newMemStore()
	old, _ := newRig(t, store).dial(t)
	listedIn(t, old, announce(origin, wsID), origin, wsID)
	live, _ := newRig(t, store).dial(t)
	send(t, old, Frame{Type: FrameWithdraw, Origin: origin})
	listedIn(t, live, announce(other, wsID), other, wsID)
	quiet(t, live, Frame{Type: FramePing})
	if _, ok := store.get(origin); ok {
		t.Error("the stopped site was left shared")
	}
	if _, ok := store.get(other); !ok {
		t.Error("the other site was ended")
	}
}

// What an old connection finds out of date it tells nobody.
func TestAnOldConnectionForgetsNothing(t *testing.T) {
	const origin = "https://site.example.com"
	store := newMemStore()
	store.holders[origin+" b1"] = true
	store.latest["b1"] = 2
	s := newSocket(&Handler{Hub: NewHub("instance-a", nil), Store: store, listWait: time.Nanosecond}, nil, &wsConn{closed: true}, testUser, testUser, "b1")
	s.connectionID = 1
	s.ended[origin] = past{time.Now().Add(-time.Hour), wsID}
	s.handle(t.Context(), Frame{Type: FramePing})
	if !store.holders[origin+" b1"] {
		t.Error("forgotten for the new connection")
	}
}

// A browser that cannot be connected is told to try again.
func TestConnectRefusedWhileTheStoreFails(t *testing.T) {
	store := newMemStore()
	store.fail["Connect"] = true
	r := newRig(t, store)
	_, res, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser=b1", nil)
	if err == nil || res == nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("got %v, %v", res, err)
	}
}

// A closed account's browser is neither connected nor stored, and it is the
// account's closing that counts, not the person's.
func TestConnectRefusedForAClosedAccount(t *testing.T) {
	const person, account int64 = 9, testUser
	as := func(h *Handler) {
		h.Auth = func(*http.Request) (int64, int64, error) { return person, account, nil }
	}
	store := newMemStore()
	r := newRig(t, store, as, func(h *Handler) { h.Closed = func(id int64) bool { return id == account } })
	res, err := http.Get("http" + strings.TrimPrefix(r.url, "ws") + "/?browser=b1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden || r.hub.Online(account, "b1") {
		t.Errorf("status = %d, online %v", res.StatusCode, r.hub.Online(account, "b1"))
	}

	// One open as it closes is ended.
	shut := make(chan struct{})
	r = newRig(t, newMemStore(), as, func(h *Handler) {
		h.Shut = func(_ context.Context, id int64, also <-chan struct{}) <-chan struct{} {
			if id != account {
				t.Errorf("the closing watched is of %d", id)
			}
			return shut
		}
	})
	ws, _, err := websocket.DefaultDialer.Dial(r.url+"/?browser=b1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	close(shut)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		t.Error("the socket stayed open")
	}
}

// closingStore closes the account while the connection is stored.
type closingStore struct {
	*memStore
	shut chan struct{}
}

func (s closingStore) Connect(ctx context.Context, userID int64, browser string) (Browser, error) {
	close(s.shut)
	return s.memStore.Connect(ctx, userID, browser)
}

// A browser whose account closes as it connects is neither admitted nor sent
// what it shares.
func TestConnectRefusedForAnAccountThatClosedMeanwhile(t *testing.T) {
	mem := newMemStore()
	store := closingStore{mem, make(chan struct{})}
	r := newRig(t, mem, func(h *Handler) {
		h.Store = store
		h.Shut = func(context.Context, int64, <-chan struct{}) <-chan struct{} { return store.shut }
	})
	ws, res, err := websocket.DefaultDialer.Dial(r.url+"/?ticket=good&browser=b1", nil)
	if err == nil {
		ws.Close()
		t.Fatal("the socket opened")
	}
	if res == nil || res.StatusCode != http.StatusForbidden || r.hub.Online(testUser, "b1") {
		t.Errorf("answered %v, online %v", res, r.hub.Online(testUser, "b1"))
	}
}

// stuckStore keeps a share being saved until its caller gives up.
type stuckStore struct {
	*memStore
	stuck          *atomic.Bool
	entered, ended chan error
}

func (s stuckStore) Upsert(ctx context.Context, share Share, connectionID int64, made bool) (int64, bool, error) {
	if !s.stuck.Load() {
		return s.memStore.Upsert(ctx, share, connectionID, made)
	}
	s.entered <- nil
	<-ctx.Done()
	s.ended <- ctx.Err()
	return 0, false, ctx.Err()
}

// An account closing ends a share being saved in the background, rather than
// waiting it out.
func TestAClosingAccountCancelsWhatASocketHasUnderWay(t *testing.T) {
	const origin = "https://site.example.com"
	mem := newMemStore()
	// Shared before, so it waits to be asked about rather than being refused.
	mem.shares[origin] = Share{UserID: testUser, WorkspaceID: testWorkspace, Origin: origin, BrowserID: "b1"}
	mem.holders[origin+" b1"] = true
	store := stuckStore{mem, new(atomic.Bool), make(chan error, 8), make(chan error, 8)}
	var down atomic.Bool
	down.Store(true)
	shut := make(chan struct{})
	r := newRig(t, mem, func(h *Handler) {
		h.Store = store
		h.RecheckPeriod = 10 * time.Millisecond
		h.Shut = func(context.Context, int64, <-chan struct{}) <-chan struct{} { return shut }
		h.MayShare = func(context.Context, *http.Request, int64, int64) error {
			if down.Load() {
				return authz.ErrUnavailable
			}
			return nil
		}
	})
	ws, _ := r.dial(t)
	if err := ws.WriteJSON(announce(origin, wsID, Tool{Name: "t", Description: "d"})); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // it is left unanswered
	store.stuck.Store(true)
	down.Store(false)
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the share was not asked about again")
	}
	close(shut)
	select {
	case err := <-store.ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ended by %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the save went on after the account closed")
	}
}
