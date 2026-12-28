// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// What a person has open of another's account ends once they are removed from
// it or deleted, also on another server with the same database. The account's
// own person keeps theirs.
func TestWhatAMemberHasOpenEndsWithThem(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		for _, servers := range []int{1, 2} {
			for _, deleted := range []bool{false, true} {
				t.Run(fmt.Sprintf("postgres=%v/servers=%d/deleted=%v", onPostgres, servers, deleted), func(t *testing.T) {
					membersConnectionsEnd(t, onPostgres, servers, deleted)
				})
			}
		}
	}
}

// membersConnectionsEnd has bob working on alice's account with streams and a
// terminal open on one server, and takes that away on another, or the same one.
func membersConnectionsEnd(t *testing.T, onPostgres bool, servers int, deleted bool) {
	const daemon = "machine-token"
	g := &signer{email: "alice@example.com"}
	g.lets(alice)
	// Short, as the rechecks already are in a test: nothing here waits out a
	// server's own 30 seconds.
	options := Options{AddOns: keeping(g.addOn()), Config: sharedDatabase(t, onPostgres), deletedRefresh: 50 * time.Millisecond}
	changes := Start(t, options)
	holds := changes
	if servers == 2 {
		holds = Start(t, options)
	}
	changes.AddUser(alice, "Alice")
	changes.AddUser(bob, "Bob")
	changes.AddWorkspace(api, alice, "api")
	changes.addTerminal(alice)
	changes.must(changes.db.Model(&model.Machine{}).Where("id = ?", machineID).Update("token_hash", machine.HashSecret(daemon)).Error)
	srv := httptest.NewServer(holds)
	t.Cleanup(srv.Close) // after the streams are closed, which it waits for

	session := func(person int64, account int64) *http.Cookie {
		token, err := holds.tokens.CreateToken(b62(person), b62(account), "", "", "")
		holds.must(err)
		return &http.Cookie{Name: "at", Value: token}
	}
	dial := func(path string, h http.Header) *websocket.Conn {
		t.Helper()
		ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1"+path, h)
		if err != nil {
			t.Fatalf("%s: %v %v", path, res, err)
		}
		t.Cleanup(func() { ws.Close() })
		return ws
	}
	// ended is closed when next fails: the connection is over.
	ended := func(next func() error) <-chan struct{} {
		over := make(chan struct{})
		go func() {
			defer close(over)
			for next() == nil {
			}
		}()
		return over
	}
	reads := func(ws *websocket.Conn) func() error {
		return func() error { _, _, err := ws.ReadMessage(); return err }
	}

	// The dial returns before the server has registered the machine; a pong
	// comes only afterwards.
	agentrqd := dial("/daemon/connect", http.Header{"Authorization": {"Bearer " + daemon}})
	registered := make(chan struct{})
	agentrqd.SetPongHandler(func(string) error { close(registered); return nil })
	ended(reads(agentrqd))
	holds.must(agentrqd.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)))
	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never registered the machine")
	}

	// stream opens an event stream of alice's account, as person.
	stream := func(person int64, path string) <-chan struct{} {
		t.Helper()
		if person != alice {
			path += "?pageAccount=" + b62(alice)
		}
		r, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1"+path, nil)
		holds.must(err)
		r.AddCookie(session(person, alice))
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		holds.must(err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		return ended(func() error { _, err := res.Body.Read(make([]byte, 1<<10)); return err })
	}
	terminal := "/sessions/" + b62(sessionID) + "/terminal"
	ticket := func() string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1"+terminal+"/ticket", nil)
		r.AddCookie(session(bob, alice))
		r.Header.Set("X-AgentRQ-Page-Account", b62(alice))
		w := httptest.NewRecorder()
		holds.ServeHTTP(w, r)
		body, _ := io.ReadAll(w.Body)
		var got struct{ Ticket string }
		if json.Unmarshal(body, &got) != nil || got.Ticket == "" {
			t.Fatalf("the terminal's ticket: %d %s", w.Code, body)
		}
		return url.QueryEscape(got.Ticket)
	}
	events := "/workspaces/" + b62(api) + "/events"
	theirs := map[string]<-chan struct{}{
		"the account's stream": stream(bob, "/events/stream"),
		"a workspace's":        stream(bob, events),
		"the one Fiber has":    stream(bob, events+"/"),
		"the terminal":         ended(reads(dial(terminal+"?ticket="+ticket(), nil))),
	}
	own := stream(alice, "/events/stream")

	if deleted {
		// The add-on still says bob works there: the server knows better.
		if code, body := changes.Call(bob, http.MethodDelete, "/account", `{"confirmation":"DELETE ALL MY DATA"}`); code != http.StatusNoContent {
			t.Fatalf("deleting the member: %d %s", code, body)
		}
	} else {
		g.lets()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for name, over := range theirs {
		select {
		case <-over:
		case <-ctx.Done():
			select {
			case <-over:
			default:
				t.Errorf("%s is still open", name)
			}
		}
	}
	select {
	case <-own:
		t.Error("the account's own person lost their stream")
	default:
	}
}
