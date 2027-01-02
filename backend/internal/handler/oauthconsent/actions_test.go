// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
)

// withActions offers two actions in workspaces and one of the whole account,
// and keeps what was issued.
func withActions(req Request, issued *[2][]string) Request {
	req.Actions = []ActionGroup{
		{Name: "Tasks", Actions: []Action{{Value: "task:read", Label: "See tasks", Checked: true}, {Value: "task:create", Label: "Create tasks", Warning: "Agents start on them."}}},
		{Name: "Docs", Account: true, Actions: []Action{{Value: "doc:read", Label: "See docs"}}},
	}
	req.Workspaces = []Workspace{{ID: "ws-a", Name: "Docs"}, {ID: "ws-b", Name: "Site"}}
	req.IssueFor = func(actions, workspaces []string) (string, error) {
		*issued = [2][]string{actions, workspaces}
		return "code-1", nil
	}
	return req
}

func TestThePageOffersActionsAndWorkspaces(t *testing.T) {
	var o outcome
	var issued [2][]string
	req := withActions(newRequest(&o), &issued)
	body := showPage(t, newTokens(), req).Body.String()
	for _, want := range []string{
		`type="checkbox" name="action" value="task:read" checked`,
		`type="checkbox" name="action" value="task:create">`,
		`Agents start on them.`,
		`data-account data-test="consent-group"`,
		`In your whole account, whichever workspaces you choose.`,
		`Choose the workspaces it can use`,
		`type="checkbox" name="workspace" value="ws-a"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
	for _, not := range []string{`<details`, `consent-access`, `type="radio"`} {
		if strings.Contains(body, not) {
			t.Errorf("the page shows %q", not)
		}
	}

	// A long list is folded, and says how much of each group is ticked.
	for range foldFrom {
		req.Actions[0].Actions = append(req.Actions[0].Actions, Action{Value: "x", Label: "x"})
	}
	if body := showPage(t, newTokens(), req).Body.String(); !strings.Contains(body, `<details`) || !strings.Contains(body, `<small>1 of 11</small>`) {
		t.Error("a long list is not folded")
	}

	// What is all of the account's needs no workspace.
	req.Actions = req.Actions[1:]
	if body := showPage(t, newTokens(), req).Body.String(); strings.Contains(body, `<fieldset class="picker" data-test="consent-workspaces"`) || !strings.Contains(body, "consent-allow") {
		t.Error("the account's actions alone ask for a workspace")
	}
}

func TestActionsAreAllowedInTheChosenWorkspaces(t *testing.T) {
	for name, tc := range map[string]struct {
		actions, workspaces []string
		fails               error
		code                int
		issued              [2][]string
	}{
		"in the page's order":          {[]string{"task:create", "task:read"}, []string{"ws-b", "ws-a"}, nil, http.StatusFound, [2][]string{{"task:read", "task:create"}, {"ws-b", "ws-a"}}},
		"the account's alone":          {[]string{"doc:read"}, nil, nil, http.StatusFound, [2][]string{{"doc:read"}, nil}},
		"the account's, and workspace": {[]string{"doc:read"}, []string{"ws-a"}, nil, http.StatusFound, [2][]string{{"doc:read"}, nil}},
		"nothing":                      {nil, []string{"ws-a"}, nil, http.StatusBadRequest, [2][]string{}},
		"no workspace":                 {[]string{"task:read"}, nil, nil, http.StatusBadRequest, [2][]string{}},
		"an action not offered":        {[]string{"task:read", "task:delete"}, []string{"ws-a"}, nil, http.StatusBadRequest, [2][]string{}},
		"an action twice":              {[]string{"task:read", "task:read"}, []string{"ws-a"}, nil, http.StatusBadRequest, [2][]string{}},
		"a workspace not offered":      {[]string{"task:read"}, []string{"ws-a", "ws-z"}, nil, http.StatusForbidden, [2][]string{}},
		"not kept":                     {[]string{"task:read"}, []string{"ws-a"}, errors.New("down"), http.StatusInternalServerError, [2][]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			var o outcome
			var issued [2][]string
			req := withActions(newRequest(&o), &issued)
			if tc.fails != nil {
				req.IssueFor = func(_, _ []string) (string, error) { return "", tc.fails }
			}
			h := handlerFor(newTokens(), req)
			page := httptest.NewRecorder()
			h.ServeHTTP(page, authorizeGET())
			w := oauthconsenttest.Post(h, authorizeGET(), url.Values{"consent": {oauthconsenttest.Token(page.Body.String())}, "decision": {"allow"}, "action": tc.actions, "workspace": tc.workspaces})
			if w.Code != tc.code || !slices.Equal(issued[0], tc.issued[0]) || !slices.Equal(issued[1], tc.issued[1]) {
				t.Errorf("answered %d %q and issued %q; want %d, %q", w.Code, w.Body, issued, tc.code, tc.issued)
			}
			if allowed := len(o.decision) == 1; allowed != (tc.code == http.StatusFound) || o.issued != 0 {
				t.Errorf("recorded %v, and Issue ran %d times", o.decision, o.issued)
			}
		})
	}
}

// The audit log names what was chosen, as of the REST API.
func TestAnAppsConsentIsAudited(t *testing.T) {
	var o outcome
	var issued [2][]string
	h := handlerFor(newTokens(), withActions(newRequest(&o), &issued))
	page := httptest.NewRecorder()
	h.ServeHTTP(page, authorizeGET())
	line := auditLine(t, func() {
		oauthconsenttest.Post(h, authorizeGET(), url.Values{"consent": {oauthconsenttest.Token(page.Body.String())}, "decision": {"allow"}, "action": {"task:read"}, "workspace": {"ws-b"}})
	})
	checkLine(t, line, map[string]any{"request_source": "api", "access": "task:read ws-b"})
}

func TestShownName(t *testing.T) {
	for want, c := range map[string]Client{
		"Dashboard":        {Name: "Dashboard", ID: "https://dash.example.com/c.json", Kind: ClientMetadataDocument},
		"dash.example.com": {ID: "https://dash.example.com/c.json", Kind: ClientMetadataDocument},
		"An unnamed app":   {ID: "https://dash.example.com/c.json", Kind: ClientRegistered},
	} {
		if got := ShownName(c); got != want {
			t.Errorf("%+v is called %q, want %q", c, got, want)
		}
	}
	for _, id := range []string{"http://[::1", "https:///c.json"} {
		if got := ShownName(Client{ID: id, Kind: ClientMetadataDocument}); got != "An unnamed app" {
			t.Errorf("%q is called %q", id, got)
		}
	}
}
