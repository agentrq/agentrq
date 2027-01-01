// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

// A session of somebody who loses their account reaches only
// what is theirs at every door, gets the rest back once they have one, and a
// failing add-on is no answer either way.
func TestSomebodyWithNoAccountOfTheirOwn(t *testing.T) {
	var (
		mu   sync.Mutex
		none bool
		down error
	)
	set := func(is bool, err error) {
		mu.Lock()
		defer mu.Unlock()
		none, down = is, err
	}
	g := &signer{email: "alice@example.com", noAccount: &addon.NoAccount{
		Is: func(_ context.Context, person int64) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return none && person == alice, down
		},
		Pages: []string{"/none", "/invited"},
		Open:  []string{"signer_me:read"},
	}}
	s := g.start(t, nil)
	b := s.Browser()
	res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces")
	body(t, res, err)

	send := func(method, path string) (int, string, string) {
		t.Helper()
		req, err := http.NewRequest(method, Origin+path, strings.NewReader(`{"confirmation":"DELETE ALL MY DATA"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Requested-With", "AgentRQ")
		res, err := b.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header.Get("X-AgentRQ-Refusal"), body(t, res, nil)
	}
	at := s.at()
	theirs := []string{"/api/v1/auth/user", "/api/v1/me"}

	for _, path := range theirs {
		if code, _, raw := send("GET", path); code != 200 {
			t.Fatalf("with an account, %s answers %d %.120s", path, code, raw)
		}
	}
	set(true, nil)

	// Every place that reads the cookie, on a session from before and a new one.
	refusedAll := func(when string) {
		t.Helper()
		for _, r := range readers {
			want, why := 403, "no_account"
			if r.path == "/api/v1/auth/user" {
				want, why = 200, ""
			}
			res := at(r.path, session(b))
			if res.StatusCode != want || !strings.Contains(r.path, "authorize") && res.Header.Get("X-AgentRQ-Refusal") != why {
				t.Errorf("%s, %s answers %d %q", when, r.name, res.StatusCode, res.Header.Get("X-AgentRQ-Refusal"))
			}
		}
		for _, path := range theirs {
			if code, _, raw := send("GET", path); code != 200 {
				t.Errorf("%s, %s answers %d %.120s", when, path, code, raw)
			}
		}
	}
	refusedAll("with a session from before")
	if _, _, raw := send("GET", "/api/v1/auth/user"); !strings.Contains(raw, `"noAccount":{"pages":["/none","/invited"]}`) {
		t.Errorf("the user says %s", raw)
	}
	if code, _, raw := send("POST", "/api/v1/auth/refresh"); code != 200 || strings.Contains(raw, "accountId") {
		t.Errorf("the renewal answers %d %s", code, raw)
	}
	refusedAll("renewed")

	set(true, errors.New("down"))
	for _, r := range readers {
		if res := at(r.path, session(b)); res.StatusCode != 503 {
			t.Errorf("with no answer, %s answers %d", r.name, res.StatusCode)
		}
	}
	for _, path := range theirs {
		if code, _, raw := send("GET", path); code != 503 {
			t.Errorf("with no answer, %s answers %d %.120s", path, code, raw)
		}
	}

	set(false, nil)
	if code, _, raw := send("GET", "/api/v1/workspaces"); code != 200 {
		t.Errorf("with an account again, %d %.120s", code, raw)
	}
	if _, _, raw := send("GET", "/api/v1/auth/user"); strings.Contains(raw, "noAccount") {
		t.Errorf("with an account again, the user says %s", raw)
	}

	set(true, nil)
	for _, last := range [][2]string{{"GET", "/api/v1/account/export"}, {"DELETE", "/api/v1/account"}} {
		if code, _, raw := send(last[0], last[1]); code/100 != 2 {
			t.Errorf("%s %s answers %d %.120s", last[0], last[1], code, raw)
		}
	}
}

// Naming a core route opens nothing, and one no running add-on has, as of an
// add-on that is off, keeps no server from starting.
func TestNoAccountOpensOnlyTheAddOnsRoutes(t *testing.T) {
	g := &signer{noAccount: &addon.NoAccount{
		Is:    func(context.Context, int64) (bool, error) { return true, nil },
		Pages: []string{"/none"}, Open: []string{"signer_me:read", "gone:list", "workspace:list"},
	}}
	s := Start(t, Options{AddOns: keeping(g.addOn())})
	s.AddUser(alice, "Alice")
	if code, raw := s.Call(alice, http.MethodGet, "/workspaces", ""); code != http.StatusForbidden {
		t.Errorf("a core route named by an add-on: %d %.120s", code, raw)
	}
}
