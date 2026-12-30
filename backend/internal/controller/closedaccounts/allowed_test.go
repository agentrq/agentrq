// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package closedaccounts

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
)

func closing(t *testing.T) *Accounts {
	t.Helper()
	c := New(Params{
		List:    func(context.Context) ([]int64, error) { return []int64{2}, nil },
		Marks:   &addOn{},
		Message: "closed here", Pages: []string{"/billing", "/invoices"}, Open: []string{"billing:read"},
		NextMark: func() int64 { return 1 },
	})
	if err := c.Changed(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWhatAClosedAccountIsRefused(t *testing.T) {
	if got, want := slices.Sorted(maps.Keys(personsRoutes)), []string{
		"account:delete", "account:export", "account_settings:read", "auth_user:read", "push_subscription:delete",
	}; !slices.Equal(got, want) {
		t.Fatalf("the person's own routes are %v, want %v", got, want)
	}
	c := closing(t)
	if n := c.Notice(2); n == nil || n.Message != "closed here" || !slices.Equal(n.Pages, []string{"/billing", "/invoices"}) {
		t.Fatalf("notice %+v", n)
	}
	for _, route := range []string{"workspace:list", "", "something:new", "account_settings:update"} {
		if c.RefusesRoute(2, route) == nil {
			t.Errorf("%q is let through", route)
		}
	}
	for _, route := range []string{"auth_user:read", "account:export", "account:delete", "billing:read"} {
		if c.RefusesRoute(2, route) != nil {
			t.Errorf("%q is refused", route)
		}
	}
	for _, method := range []string{
		"tools/call", "resources/list", "resources/read", "resources/templates/list", "resources/subscribe",
		"subscriptions/listen", "prompts/get", "completion/complete", "something/new",
	} {
		if c.RefusesMethod(2, method) == nil {
			t.Errorf("%s is let through", method)
		}
	}
	for _, method := range []string{
		"initialize", "server/discover", "ping", "tools/list", "prompts/list", "logging/setLevel", "resources/unsubscribe",
		"notifications/initialized", "notifications/claude/channel/permission_request",
	} {
		if c.RefusesMethod(2, method) != nil {
			t.Errorf("%s is refused", method)
		}
	}
	var none *Accounts
	if c.Notice(3) != nil || c.RefusesRoute(3, "workspace:list") != nil || c.RefusesMethod(3, "tools/call") != nil ||
		none.Notice(2) != nil || none.RefusesRoute(2, "workspace:list") != nil || none.RefusesMethod(2, "tools/call") != nil {
		t.Error("an open account, or a server that closes none, is refused")
	}
}

func TestCheck(t *testing.T) {
	list := func(context.Context) ([]int64, error) { return nil, nil }
	whole := func(change func(*Params)) Params {
		p := Params{List: list, Message: "closed", Pages: []string{"/billing"}}
		if change != nil {
			change(&p)
		}
		return p
	}
	for name, c := range map[string]struct {
		p           Params
		first, want string
	}{
		"whole":           {p: whole(nil)},
		"a second":        {p: whole(nil), first: "billing", want: "billing closes accounts already"},
		"no list":         {p: whole(func(p *Params) { p.List = nil }), want: "needs List, Message and Pages"},
		"no message":      {p: whole(func(p *Params) { p.Message = "" }), want: "needs List, Message and Pages"},
		"no page":         {p: whole(func(p *Params) { p.Pages = nil }), want: "needs List, Message and Pages"},
		"a relative page": {p: whole(func(p *Params) { p.Pages = []string{"billing"} }), want: "not a path of the web app"},
		"another host":    {p: whole(func(p *Params) { p.Pages = []string{"/a", "//evil.example"} }), want: "not a path of the web app"},
		"a query":         {p: whole(func(p *Params) { p.Pages = []string{"/settings?tab=a"} }), want: "not a path of the web app"},
	} {
		err := Check(c.p, c.first)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
