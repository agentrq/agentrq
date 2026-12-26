// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type siteFrame struct {
	Type, Origin, Error string
	Shares              []struct{ Origin, WorkspaceID string }
}

// extension is one browser's socket to the server.
type extension struct {
	t    *testing.T
	ws   *websocket.Conn
	name string
}

// connect opens a browser's socket as alice, and answers what it is told is
// shared.
func connect(t *testing.T, s *Server, server, browser string) (*extension, map[string]string) {
	t.Helper()
	code, body := s.Call(alice, http.MethodPost, "/browser/ticket", "")
	var issued struct{ Ticket string }
	if err := json.Unmarshal([]byte(body), &issued); err != nil || code/100 != 2 {
		t.Fatalf("a browser ticket: %d %s", code, body)
	}
	ws, _, err := (&websocket.Dialer{}).Dial("ws"+strings.TrimPrefix(server, "http")+"/api/v1/browser/connect?browser="+browser+"&ticket="+url.QueryEscape(issued.Ticket),
		http.Header{"Host": {strings.TrimPrefix(Origin, "http://")}})
	s.must(err)
	t.Cleanup(func() { ws.Close() })
	e := &extension{t: t, ws: ws, name: browser}
	return e, e.listed()
}

func (e *extension) next() (f siteFrame) {
	e.t.Helper()
	_ = e.ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := e.ws.ReadJSON(&f); err != nil {
		e.t.Fatalf("%s: %v", e.name, err)
	}
	return f
}

// listed reads a list of shares: the workspace of each origin.
func (e *extension) listed() map[string]string {
	e.t.Helper()
	f := e.next()
	if f.Type != "shares" {
		e.t.Fatalf("%s: got %+v, want the shares", e.name, f)
	}
	out := map[string]string{}
	for _, share := range f.Shares {
		out[share.Origin] = share.WorkspaceID
	}
	return out
}

func (e *extension) send(typ, origin, workspace string) {
	e.t.Helper()
	if err := e.ws.WriteJSON(map[string]any{"type": typ, "origin": origin, "workspaceId": workspace, "tools": []any{}}); err != nil {
		e.t.Fatalf("%s: %v", e.name, err)
	}
}

func (e *extension) refused(origin string) {
	e.t.Helper()
	if f := e.next(); f.Type != "refused" || f.Origin != origin {
		e.t.Fatalf("%s: got %+v, want %s refused", e.name, f, origin)
	}
}

// done waits until everything sent is handled, by sharing what is no origin.
func (e *extension) done() {
	e.t.Helper()
	e.send("announce", "barrier", b62(api))
	f := e.next()
	for f.Type == "shares" {
		f = e.next()
	}
	if f.Type != "refused" || f.Origin != "barrier" {
		e.t.Fatalf("%s: got %+v", e.name, f)
	}
}

const forkOfAPI = int64(77)

// twoWorkspaces is a server with alice's api and a fork of it.
func twoWorkspaces(t *testing.T) (*Server, *gate, string) {
	t.Helper()
	g := &gate{}
	s := Start(t, Options{AddOns: []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn(), g.addOn()}})
	s.AddUser(alice, "Alice")
	s.AddWorkspace(api, alice, "api")
	s.must(s.DB().Create(&model.Workspace{ID: forkOfAPI, UserID: alice, Name: "api-fork", ForkOfID: api}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, g, srv.URL
}

// A browser refused a site another one shares withdraws it, as the extension
// does, and the other's share stays.
func TestARefusedSiteShareEndsNoOtherBrowsers(t *testing.T) {
	const site = "https://theirs.example.com"
	s, _, server := twoWorkspaces(t)
	a, _ := connect(t, s, server, "a")
	a.send("announce", site, b62(api))
	a.done()

	b, _ := connect(t, s, server, "b")
	b.send("announce", site, b62(999))
	b.refused(site)
	b.send("withdraw", site, "")
	b.done()
	if _, got := connect(t, s, server, "a"); got[site] != b62(api) {
		t.Fatalf("another browser's refused attempt left %v", got)
	}
}

// A share into a fork is known as the fork's: the browser is told at once, and
// again on its next connect, and the fork is asked about again.
func TestASiteShareIntoAFork(t *testing.T) {
	const site = "https://forked.example.com"
	s, g, server := twoWorkspaces(t)
	a, _ := connect(t, s, server, "a")
	a.send("announce", site, b62(forkOfAPI))
	if got := a.listed(); got[site] != b62(forkOfAPI) {
		t.Fatalf("shares: %v", got)
	}
	if _, got := connect(t, s, server, "a"); got[site] != b62(forkOfAPI) {
		t.Fatalf("on the next connect: %v", got)
	}

	g.refuse(refuses(addon.ObjectWorkspace, forkOfAPI), nil)
	// A socket is asked about its shares as it connects. An earlier one may
	// still be at it, so which of them removes the share is not told apart.
	connect(t, s, server, "a")
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var left int64
		s.must(s.DB().Model(&model.SiteShare{}).Where("origin = ?", site).Count(&left).Error)
		if left == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the share into a refused fork was left")
		}
	}
}

// Stop sharing in one browser holds in another that had the share, and holds
// when the server hears of it only from what the browser no longer announces.
func TestAStoppedSiteShareStaysStopped(t *testing.T) {
	const both, offline = "https://both.example.com", "https://offline.example.com"
	s, _, server := twoWorkspaces(t)
	a, _ := connect(t, s, server, "a")
	a.send("announce", both, b62(api))
	a.send("announce", offline, b62(api))
	a.done()
	b, _ := connect(t, s, server, "b")
	b.send("announce", both, b62(api))
	b.done()

	a.send("withdraw", both, "")
	a.done()
	b.send("announce", both, b62(api))
	if got := b.listed(); got[both] != "" || got[offline] == "" {
		t.Fatalf("after another browser's stop: %v", got)
	}

	a, got := connect(t, s, server, "a")
	if got[both] != "" || got[offline] == "" {
		t.Fatalf("on the next connect: %v", got)
	}
	a.send("ping", "", "")
	a.done()
	if _, got := connect(t, s, server, "c"); len(got) != 0 {
		t.Fatalf("a share stopped offline was left: %v", got)
	}
}

// A site stopped or moved in one browser while another has no connection stays
// so when that one comes back: it announces what it had, before it reads the
// list.
func TestABrowserThatWasAwayBringsNoShareBack(t *testing.T) {
	s, _, server := twoWorkspaces(t)
	first, second := b62(api), b62(forkOfAPI)
	const stopped, moved = "https://stopped.example.com", "https://moved.example.com"
	a, _ := connect(t, s, server, "a")
	b, _ := connect(t, s, server, "b")
	for _, site := range []string{stopped, moved} {
		for _, e := range []*extension{a, b} {
			e.send("announce", site, first)
			e.listed()
		}
	}
	b.ws.Close()
	a.send("withdraw", stopped, "")
	a.send("announce", moved, second)
	a.done()

	b, _ = connect(t, s, server, "b")
	for range 3 {
		for _, site := range []string{stopped, moved} {
			b.send("announce", site, first)
			if got := b.listed(); got[stopped] != "" || got[moved] != second {
				t.Fatalf("after %s: %v", site, got)
			}
		}
	}
}
