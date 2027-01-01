// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// shAnswerPing answers the ping line carries, if it is one, with answer.
func shAnswerPing(url, id, line, answer string) {
	var ping struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ping) != nil || ping.Method != "ping" {
		return
	}
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,%s}`, ping.ID, answer)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Session-Id", id)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

// takeoverRig is a server with one session, whose client the test plays.
type takeoverRig struct {
	srv     *Server
	h       *StreamableHTTPHandler
	url, id string
	changes chan int64
}

func newTakeoverRig(t *testing.T, probe time.Duration) *takeoverRig {
	t.Helper()
	r := &takeoverRig{srv: shServer(nil), changes: make(chan int64, 16)}
	r.h = shHandler(r.srv, &StreamableHTTPOptions{SessionIDs: newSHIDs(), OnStreamChange: func(d int64) { r.changes <- d }})
	r.h.probe = probe
	hs := httptest.NewServer(r.h)
	t.Cleanup(hs.Close)
	r.url = hs.URL
	resp, _ := shPost(t, r.url, shInit(1, "2025-11-25", "c"))
	r.id = resp.Header.Get("Mcp-Session-Id")
	return r
}

func (r *takeoverRig) open(t *testing.T) *shStream {
	t.Helper()
	return shOpen(t, r.url, http.MethodGet, "", "Mcp-Session-Id", r.id, "Accept", "text/event-stream")
}

// opened is open for a stream that must be given.
func (r *takeoverRig) opened(t *testing.T) *shStream {
	t.Helper()
	st := r.open(t)
	if st.resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream was refused with %d", st.resp.StatusCode)
	}
	if line := st.next(t); line != ": ok" {
		t.Fatalf("the stream opened with %q", line)
	}
	return st
}

func (r *takeoverRig) notify(t *testing.T, text string) {
	t.Helper()
	if err := shSession(t, r.srv, r.id).Notify(context.Background(), "notifications/x", map[string]any{"text": text}); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
}

// ends reads st to its end and returns what it still carried.
func ends(t *testing.T, st *shStream) (left []string) {
	t.Helper()
	for {
		line := st.next(t)
		if line == "" {
			return left
		}
		left = append(left, line)
	}
}

// carries reads st up to a line with text, past any ping.
func carries(t *testing.T, st *shStream, text string) {
	t.Helper()
	for {
		line := st.next(t)
		if strings.Contains(line, text) {
			return
		}
		if !strings.Contains(line, `"method":"ping"`) {
			t.Fatalf("the stream carried %q before %q", line, text)
		}
	}
}

// A network that went away without a word leaves the old stream open on the
// server. The client that comes back gets the stream, not a 409, which it
// takes as final and then hears nothing more.
func TestTakeOverOfASilentStream(t *testing.T) {
	r := newTakeoverRig(t, 100*time.Millisecond)
	dead := r.opened(t)
	back := r.opened(t)
	r.notify(t, "after")
	carries(t, back, "after")
	for _, line := range ends(t, dead) {
		if !strings.Contains(line, `"method":"ping"`) {
			t.Fatalf("the old stream also carried %q", line)
		}
	}
	if held := <-r.changes + <-r.changes + <-r.changes; held != 1 {
		t.Fatalf("%d streams are counted open, want 1", held)
	}
	if n := shSession(t, r.srv, r.id).PushStream(); n != 2 {
		t.Fatalf("the session is on stream %d, want 2", n)
	}
}

// A client that is still there keeps its stream, even when all it can say to
// a ping is that it cannot: two clients with one session id do not take the
// stream from each other.
func TestNoTakeOverOfAStreamThatAnswers(t *testing.T) {
	for _, answer := range []string{`"result":{}`, `"error":{"code":-32603,"message":"busy"}`} {
		r := newTakeoverRig(t, 5*time.Second)
		first := r.opened(t)
		go func() { shAnswerPing(r.url, r.id, first.next(t), answer) }()
		if second := r.open(t); second.resp.StatusCode != http.StatusConflict {
			t.Fatalf("answered %s: the second GET got %d", answer, second.resp.StatusCode)
		}
		r.notify(t, "still here")
		carries(t, first, "still here")
	}
}

// Two clients that answer no ping, on one session id: the second takes the
// stream once, and the first does not take it back.
func TestTakeOverDoesNotGoRound(t *testing.T) {
	r := newTakeoverRig(t, 50*time.Millisecond)
	a := r.opened(t)
	b := r.opened(t)
	ends(t, a)
	time.Sleep(100 * time.Millisecond) // the ping that asks b, unanswered
	if again := r.open(t); again.resp.StatusCode != http.StatusConflict {
		t.Fatalf("the first client took the stream back: %d", again.resp.StatusCode)
	}
	r.notify(t, "stays")
	carries(t, b, "stays")

	// Not for good: a minute later it may be asked for again.
	sess := r.h.sessions[r.id]
	sess.mu.Lock()
	sess.tookOverAt = time.Now().Add(-takeOverEvery)
	sess.mu.Unlock()
	r.opened(t)
}

// A stream whose client has left is given at once, though its GET has not
// returned: it is no take over, to be tried or counted.
func TestAStreamAlreadyLeftIsNotTried(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	left, block := make(chan struct{}), make(chan struct{})
	var first sync.Once
	r.h.opts.OnStreamOpen = func(ctx context.Context, _ string) {
		first.Do(func() {
			<-ctx.Done()
			close(left)
			<-block
		})
	}
	defer close(block)
	gone := r.opened(t)
	sess := r.h.sessions[r.id]
	lately := time.Now()
	sess.mu.Lock()
	sess.tookOverAt = lately // and this client answers no ping
	sess.mu.Unlock()
	gone.resp.Body.Close()
	<-left

	back := r.opened(t)
	r.notify(t, "back")
	carries(t, back, "back")
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if !sess.tookOverAt.Equal(lately) {
		t.Errorf("counted as a take over at %v", sess.tookOverAt)
	}
}

// A client that does answer pings gets its stream back however often its
// network goes away.
func TestTakeOverTwiceInAMinute(t *testing.T) {
	r := newTakeoverRig(t, 300*time.Millisecond)
	r.opened(t)
	second := r.opened(t)
	shAnswerPing(r.url, r.id, second.next(t), `"result":{}`) // asked as it opened
	r.opened(t)
}

// A message on its way out as the stream is taken over reaches the client on
// the new one, once.
func TestTakeOverCarriesWhatWasUnderWay(t *testing.T) {
	before := streamWriteTimeout
	streamWriteTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { streamWriteTimeout = before })
	r := newTakeoverRig(t, 100*time.Millisecond)
	shRawStream(t, r.url, r.id) // reads nothing from here on
	ss := shSession(t, r.srv, r.id)

	// The first write is stuck, more than the socket holds, and the second
	// waits for it.
	fill := json.RawMessage(`"` + strings.Repeat("x", 16<<20) + `"`)
	stuck := make(chan error, 1)
	go func() {
		stuck <- ss.Notify(context.Background(), "notifications/x", map[string]any{"text": "stuck", "fill": fill})
	}()
	old := r.h.sessions[r.id].standalone
	for held := 0; held < 5; held++ { // held for 100 ms on end: the write is stuck
		time.Sleep(20 * time.Millisecond)
		if old.mu.TryLock() {
			old.mu.Unlock()
			held = -1
		}
	}
	waiting := make(chan error, 1)
	go func() {
		waiting <- ss.Notify(context.Background(), "notifications/x", map[string]any{"text": "waiting"})
	}()
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	_, back := shRawStream(t, r.url, r.id)
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Fatalf("the new stream waited %v for a write on the old one", took)
	}
	go func() { // both are through before the last goes out
		for name, errs := range map[string]chan error{"stuck": stuck, "waiting": waiting} {
			if err := <-errs; err != nil {
				t.Errorf("%s was reported undelivered: %v", name, err)
			}
		}
		_ = ss.Notify(context.Background(), "notifications/x", map[string]any{"text": "last"})
	}()
	seen := map[string]int{}
	for seen["last"] == 0 {
		line, err := back.ReadString('\n')
		if err != nil {
			t.Fatalf("the new stream ended with %v: %v", seen, err)
		}
		for _, text := range []string{"stuck", "waiting", "last"} {
			if strings.Contains(line, `"text":"`+text+`"`) {
				seen[text]++
			}
		}
	}
	if seen["stuck"] != 1 || seen["waiting"] != 1 {
		t.Fatalf("the new stream carried %v", seen)
	}
}

// A client that leaves while its old stream is tried takes nothing over.
func TestNoTakeOverForAClientThatLeft(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	first := r.opened(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", r.id)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("answered %d before the ping's time was up", resp.StatusCode)
	}
	time.Sleep(100 * time.Millisecond)
	if n := shSession(t, r.srv, r.id).PushStream(); n != 1 {
		t.Fatalf("the session is on stream %d, want its first", n)
	}
	r.notify(t, "kept")
	carries(t, first, "kept")
}

// A session evicted while its old stream is tried is rebuilt for the client
// that asked, which gets its stream all the same.
func TestTakeOverOfASessionEvictedMeanwhile(t *testing.T) {
	r := newTakeoverRig(t, 300*time.Millisecond)
	r.opened(t)
	evicted := shSession(t, r.srv, r.id)
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = evicted.Close()
	}()
	back := r.opened(t)
	if shSession(t, r.srv, r.id) == evicted {
		t.Fatal("the closed session is still there")
	}
	r.notify(t, "rebuilt")
	carries(t, back, "rebuilt")
}

// The client can be back while CloseUnlessBack is only half done: what is sent
// to the session by its id must reach the rebuilt one.
func TestTakeOverOfASessionHalfClosed(t *testing.T) {
	r := newTakeoverRig(t, 300*time.Millisecond)
	r.opened(t)
	old := shSession(t, r.srv, r.id)
	if !old.out.(*httpSession).closeUnlessBack(old.PushStream()) {
		t.Fatal("the session was not closed")
	}
	back := r.opened(t)
	if shSession(t, r.srv, r.id) == old {
		t.Fatal("the closed session is still found first")
	}
	r.notify(t, "rebuilt")
	carries(t, back, "rebuilt")
}

func TestPushStreamOfAnotherTransport(t *testing.T) {
	st, ct := NewInMemoryTransports()
	ss, err := shServer(nil).Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	_ = ct
	if n := ss.PushStream(); n != 0 {
		t.Fatalf("an in-memory session is on push stream %d", n)
	}
}
