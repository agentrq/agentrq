// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

func wholeAuthn() *addon.Authn {
	return &addon.Authn{
		Routes:       func(fiber.Router) {},
		Authenticate: func(context.Context, string) (addon.Identity, error) { return addon.Identity{}, nil },
		LoginPage:    func(context.Context) addon.LoginPage { return addon.LoginPage{} },
	}
}

// An add-on that signs people in has every part of it, and says so.
func TestCheckAddOnAuthn(t *testing.T) {
	without := func(drop func(a *addon.Authn)) *addon.Authn {
		a := wholeAuthn()
		drop(a)
		return a
	}
	for name, tc := range map[string]struct {
		signsIn bool
		authn   *addon.Authn
		want    string
	}{
		"neither":         {false, nil, ""},
		"both":            {true, wholeAuthn(), ""},
		"not said":        {false, wholeAuthn(), "go together"},
		"said, not given": {true, nil, "go together"},
		"no routes":       {true, without(func(a *addon.Authn) { a.Routes = nil }), "Authn needs"},
		"no authenticate": {true, without(func(a *addon.Authn) { a.Authenticate = nil }), "Authn needs"},
		"no login page":   {true, without(func(a *addon.Authn) { a.LoginPage = nil }), "Authn needs"},
	} {
		withAddOns(t, addon.AddOn{Name: "sso", Block: "sso", SignsIn: tc.signsIn, Build: func(addon.Host) (addon.Parts, error) {
			return addon.Parts{Authn: tc.authn}, nil
		}})
		_, err := buildAddOns(addOnsOn(t, "sso"), func(addon.AddOn) (addon.Host, error) { return addon.Host{}, nil })
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

// addOnsOn is the bundled config with blocks turned on.
func addOnsOn(t *testing.T, blocks ...string) config.Service {
	t.Helper()
	on := map[string][]byte{}
	for _, b := range blocks {
		on[b] = []byte("enabled: true\n")
	}
	c, err := config.Overlay(bundledConfig(t), on)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A second add-on that signs people in is refused by name, at a save as well
// as at start: a save let through would stop the next start.
func TestOneAddOnSignsPeopleIn(t *testing.T) {
	setConfigEnv(t)
	withAddOns(t,
		addon.AddOn{Name: "first", Block: "first", SignsIn: true, Build: probeBuild},
		addon.AddOn{Name: "other", Block: "other", Build: probeBuild},
		addon.AddOn{Name: "second", Block: "second", SignsIn: true, Build: probeBuild},
	)
	for _, on := range [][]string{{"first", "other"}, {"second", "other"}} {
		if err := checkAddOns(addOnsOn(t, on...)); err != nil {
			t.Errorf("%v: %v", on, err)
		}
	}
	both := addOnsOn(t, "first", "second")
	_, atStart := buildAddOns(both, nil)
	for when, err := range map[string]error{"a save": checkConfig(both), "start": atStart} {
		if err == nil || !strings.Contains(err.Error(), "add-on second: first already signs people in") {
			t.Errorf("%s: %v", when, err)
		}
	}
}

// Without an add-on that signs people in, the server does. One that is on but
// not running still takes its place, and lets nobody in: the server's own
// sign-in would let in whom it keeps out.
func TestAddOnAuthn(t *testing.T) {
	withAddOns(t, addon.AddOn{Name: "sso", Block: "sso", SignsIn: true, Build: probeBuild}, addon.AddOn{Name: "teams", Block: "teams", Build: probeBuild})
	if a := addOnAuthn(addOnsOn(t, "teams"), []builtAddOn{{name: "teams"}}); a != nil {
		t.Error("an add-on that is off signs people in")
	}
	running := wholeAuthn()
	if a := addOnAuthn(addOnsOn(t, "sso"), []builtAddOn{{name: "teams"}, {name: "sso", parts: addon.Parts{Authn: running}}}); a != running {
		t.Error("the add-on that runs does not sign people in")
	}
	closed := addOnAuthn(addOnsOn(t, "sso", "teams"), []builtAddOn{{name: "teams"}})
	if closed == nil {
		t.Fatal("the server signs people in for an add-on that does not run")
	}
	if page := closed.LoginPage(context.Background()); page.Google || page.GitHub || page.Providers != nil {
		t.Errorf("the login page offers %+v", page)
	}
	tokens := newTestTokenService(t)
	authn := newAuthenticator(tokens, closed)
	if _, err := authn.Authenticate(context.Background(), newTestToken(t, tokens, "00000000003")); err != errSignInClosed {
		t.Errorf("a person: %v", err)
	}
	root, _ := tokens.CreateToken("00000000001", auth.RootEmail, "Root", "")
	if _, err := authn.Authenticate(context.Background(), root); err != nil {
		t.Errorf("root: %v", err)
	}
}

// An open event stream ends once the add-on keeps its person out, though
// their token has expired since, and stays while the add-on only fails.
func TestAnEventStreamEndsForAPersonKeptOut(t *testing.T) {
	old := streamPingInterval
	streamPingInterval = 20 * time.Millisecond
	t.Cleanup(func() { streamPingInterval = old })
	tokens := newTestTokenService(t)
	for name, tc := range map[string]struct {
		answer error
		ends   bool
	}{"kept out": {addon.ErrNotSignedIn, true}, "failing": {errFlaky, false}, "let in": {nil, false}} {
		var asked atomic.Int32
		authn := newAuthenticator(tokens, &addon.Authn{Authenticate: func(context.Context, string) (addon.Identity, error) {
			if asked.Add(1) == 1 {
				return addon.Identity{UserID: 3}, nil
			}
			return addon.Identity{UserID: 3}, tc.answer
		}})
		srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), authn))
		resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokens, "00000000003"), 3*time.Second)
		r := bufio.NewReader(resp.Body)
		pings, err := 0, error(nil)
		for pings < 5 && err == nil {
			var line string
			if line, err = r.ReadString('\n'); line == "event: ping\n" {
				pings++
			}
		}
		if ended := err == io.EOF; ended != tc.ends {
			t.Errorf("%s: after %d pings the stream gave %v, want it to end: %v", name, pings, err, tc.ends)
		}
		cancel()
		resp.Body.Close()
		srv.Close()
	}
}
