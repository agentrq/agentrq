// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/access"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	none := func(context.Context, int64) (bool, error) { return true, nil }
	with := func(n addon.NoAccount) *addon.Authn { return without(func(a *addon.Authn) { a.NoAccount = &n }) }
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
		"others let in, and said": {true, without(func(a *addon.Authn) {
			a.WorksOn = func(context.Context, int64, int64) (bool, error) { return true, nil }
			a.Shared = func(context.Context, int64) (bool, error) { return true, nil }
		}), ""},
		"others let in, unsaid": {true, without(func(a *addon.Authn) {
			a.WorksOn = func(context.Context, int64, int64) (bool, error) { return true, nil }
		}), "Authn.WorksOn needs Authn.Shared"},
		"none, whole":     {true, with(addon.NoAccount{Is: none, Pages: []string{"/none"}}), ""},
		"none, unasked":   {true, with(addon.NoAccount{Pages: []string{"/none"}}), "NoAccount needs"},
		"none, no page":   {true, with(addon.NoAccount{Is: none}), "NoAccount needs"},
		"none, elsewhere": {true, with(addon.NoAccount{Is: none, Pages: []string{"//evil.example"}}), "not a path of the web app"},
	} {
		withAddOns(t, addon.AddOn{Name: "sso", Block: "sso", SignsIn: tc.signsIn, Build: func(addon.Host) (addon.Parts, error) {
			return addon.Parts{Authn: tc.authn}, nil
		}})
		_, _, err := buildAddOns(addOnsOn(t, "sso"), func(addon.AddOn) (addon.Host, error) { return addon.Host{}, nil })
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
	fine := func(addon.Config) error { return nil }
	withAddOns(t,
		addon.AddOn{Name: "first", Block: "first", SignsIn: true, Build: probeBuild, Check: fine},
		addon.AddOn{Name: "other", Block: "other", Build: probeBuild, Check: fine},
		addon.AddOn{Name: "second", Block: "second", SignsIn: true, Build: probeBuild, Check: fine},
	)
	for _, on := range [][]string{{"first", "other"}, {"second", "other"}} {
		if err := checkAddOns(addOnsOn(t, on...)); err != nil {
			t.Errorf("%v: %v", on, err)
		}
	}
	both := addOnsOn(t, "first", "second")
	_, _, atStart := buildAddOns(both, nil)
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
	if a, off := addOnAuthn(addOnsOn(t, "teams"), []builtAddOn{{name: "teams"}}, false); a != nil || off {
		t.Error("an add-on that is off signs people in")
	}
	running := wholeAuthn()
	if a, off := addOnAuthn(addOnsOn(t, "sso"), []builtAddOn{{name: "teams"}, {name: "sso", parts: addon.Parts{Authn: running}}}, false); a != running || off {
		t.Error("the add-on that runs does not sign people in")
	}
	closed, off := addOnAuthn(addOnsOn(t, "sso", "teams"), []builtAddOn{{name: "teams"}}, false)
	if closed == nil || !off {
		t.Fatal("the server signs people in for an add-on that does not run")
	}
	if page := closed.LoginPage(context.Background()); page.Google || page.GitHub || page.Providers != nil {
		t.Errorf("the login page offers %+v", page)
	}
	// An agent's token goes on working, so what only the account's own person
	// may do stays refused to it.
	if err := auth.NewAgentRights(sharedAccounts(closed)).Own(context.Background(), 3); !errors.Is(err, auth.ErrAgentRightsUnknown) {
		t.Errorf("an agent: %v", err)
	}
	tokens := newTestTokenService(t)
	authn := access.NewAuthenticator(tokens, closed, 0)
	if _, err := authn.Authenticate(context.Background(), newTestToken(t, tokens, "00000000003")); !errors.Is(err, auth.ErrUnavailable) || errors.Is(err, addon.ErrNotSignedIn) {
		t.Errorf("a person: %v", err)
	}
	root, _ := tokens.CreateToken("00000000001", "00000000001", rootaccount.Email, "Root", "")
	if _, err := authn.Authenticate(context.Background(), root); err != nil {
		t.Errorf("root: %v", err)
	}
}

// Where an add-on took the accounts, turning the one that signs people in off
// brings nobody back, and the log does not say to.
func TestAddOnAuthnNamesTheWayBack(t *testing.T) {
	withAddOns(t, addon.AddOn{Name: "sso", Block: "sso", SignsIn: true, Build: probeBuild})
	for moved, want := range map[bool]string{false: "Run it, with a license that covers it", true: "turning it off brings nobody back. To have them, run it again"} {
		log := captureLog(t)
		addOnAuthn(addOnsOn(t, "sso"), nil, moved)
		if !strings.Contains(log.String(), want) || moved == strings.Contains(log.String(), "Run it, with") {
			t.Errorf("moved %v: %s", moved, log)
		}
	}
}

// An add-on that hangs stalls nothing: an open stream keeps its events and
// pings, and ends once the add-on does answer that its person is kept out.
func TestAnEventStreamOutlastsAnAddOnThatHangs(t *testing.T) {
	old := streamPingInterval
	streamPingInterval = 20 * time.Millisecond
	t.Cleanup(func() { streamPingInterval = old })
	tokens := newTestTokenService(t)
	var asked atomic.Int32
	hangs := make(chan struct{})
	authn := access.NewAuthenticator(tokens, &addon.Authn{Authenticate: func(context.Context, string) (addon.Identity, error) {
		if asked.Add(1) == 1 {
			return addon.Identity{UserID: 3}, nil
		}
		<-hangs
		return addon.Identity{}, addon.ErrNotSignedIn
	}}, time.Millisecond)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), authn, tokens))
	defer srv.Close()
	resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokens, "00000000003"), 5*time.Second)
	defer cancel()
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	for pings := 0; pings < 5; {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("after %d pings: %v", pings, err)
		}
		if line == "event: ping\n" {
			pings++
		}
	}
	if asked.Load() != 2 {
		t.Errorf("asked %d times while it hangs", asked.Load())
	}
	close(hangs)
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Errorf("the stream of a person kept out ended with %v, want its end", err)
	}
}
