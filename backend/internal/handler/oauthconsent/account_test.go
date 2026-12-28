// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// accounts answers for one account, and records who was asked about.
type accounts struct {
	user  entity.User
	err   error
	asked []int64
}

func (a *accounts) FindUserByID(_ context.Context, id int64) (entity.User, error) {
	a.asked = append(a.asked, id)
	return a.user, a.err
}

// onAccountRequest is a request of somebody who works on another account.
func onAccountRequest(o *outcome) Request {
	req := newRequest(o)
	req.PersonID, req.AccountID = monoflake.ID(7).String(), monoflake.ID(9).String()
	return req
}

func showAccountPage(t *testing.T, of *accounts, req Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	Serve(w, authorizeGET(), newTokens(), of, req)
	return w
}

func TestConsentPageNamesAnAccountThatIsNotThePersonsOwn(t *testing.T) {
	var o outcome
	of := &accounts{user: entity.User{Name: "Grace Hopper", Email: "grace@example.com"}}
	body := showAccountPage(t, of, onAccountRequest(&o)).Body.String()

	for _, want := range []string{
		`data-test="consent-owner">grace@example.com (Grace Hopper)<`,
		"wants to connect to another account, not your own.",
		// The person is still named apart from the account.
		`data-test="consent-account">ada@example.com<`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the consent page does not show %q", want)
		}
	}
	if strings.Contains(body, "your AgentRQ account") {
		t.Error("the page calls another person's account yours")
	}
	if len(of.asked) != 1 || of.asked[0] != 9 {
		t.Errorf("asked about %v, want the account", of.asked)
	}
}

func TestConsentPageOnOnesOwnAccountNamesNoOther(t *testing.T) {
	var o outcome
	of := &accounts{err: errors.New("not to be asked")}
	body := showAccountPage(t, of, newRequest(&o)).Body.String()

	if !strings.Contains(body, "wants to connect to your AgentRQ account.") || strings.Contains(body, "consent-owner") {
		t.Error("one's own account is shown as another")
	}
	if len(of.asked) != 0 {
		t.Errorf("asked about %v on one's own account", of.asked)
	}
}

// A name a provider chose is shown only when it cannot mislead; the address
// was verified, and tells the account apart on its own.
func TestConsentPageNamesAnAccountByItsAddressWhenTheNameCannotBeShown(t *testing.T) {
	for name, given := range map[string]string{
		"no name":              "",
		"a name that reorders": "Ada\u202eecarG",
		"a name too long":      strings.Repeat("a", 200),
	} {
		var o outcome
		of := &accounts{user: entity.User{Name: given, Email: "grace@example.com"}}
		body := showAccountPage(t, of, onAccountRequest(&o)).Body.String()
		if !strings.Contains(body, `data-test="consent-owner">grace@example.com<`) {
			t.Errorf("%s: the account is not shown by its address alone", name)
		}
	}
}

func TestConsentPageEscapesTheAccountsName(t *testing.T) {
	var o outcome
	of := &accounts{user: entity.User{Name: `<img src=x>`, Email: "grace@example.com"}}
	body := showAccountPage(t, of, onAccountRequest(&o)).Body.String()

	if strings.Contains(body, "<img src=x>") {
		t.Fatal("the account's name reached the page as markup")
	}
	if !strings.Contains(body, "grace@example.com (&lt;img src=x&gt;)") {
		t.Error("the account's name is not shown as text")
	}
}

// A name may look like an address: the verified one comes first.
func TestAnAccountIsNamedByItsAddressFirst(t *testing.T) {
	var o outcome
	of := &accounts{user: entity.User{Name: "ada@example.com", Email: "grace@example.com"}}
	body := showAccountPage(t, of, onAccountRequest(&o)).Body.String()
	if !strings.Contains(body, `data-test="consent-owner">grace@example.com (ada@example.com)<`) {
		t.Error("the account's name comes before its address")
	}
}

// With nothing to name it by it would read as one's own account, and an
// address that reorders or hides text as another one.
func TestNoConsentPageForAnAccountWithNoAddressToShow(t *testing.T) {
	for name, address := range map[string]string{
		"no address":           "",
		"one that reorders":    "grace@\u202emoc.elpmaxe",
		"one that hides":       "gra\u200bce@example.com",
		"one of two lines":     "grace@example.com\u2028you@example.com",
		"one with a tab in it": "grace\t@example.com",
	} {
		var o outcome
		of := &accounts{user: entity.User{Name: "Grace Hopper", Email: address}}
		w := showAccountPage(t, of, onAccountRequest(&o))
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), `name="consent"`) {
			t.Errorf("%s: answered %d %s, want 500 and no form", name, w.Code, w.Body.String())
		}
	}
}

// Nobody is asked to allow an account the page cannot name.
func TestNoConsentPageWithoutTheAccountsName(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"it cannot be read":    {errors.New("broken"), http.StatusInternalServerError},
		"the database is away": {driver.ErrBadConn, http.StatusServiceUnavailable},
	} {
		var o outcome
		w := showAccountPage(t, &accounts{err: tc.err}, onAccountRequest(&o))
		if w.Code != tc.want || strings.Contains(w.Body.String(), `name="consent"`) {
			t.Errorf("%s: answered %d %s, want %d and no form", name, w.Code, w.Body.String(), tc.want)
		}
	}
}

// The picker's empty state speaks of the account the workspaces are read from.
func TestAnEmptyPickerSaysWhoseWorkspacesAreMissing(t *testing.T) {
	var o outcome
	req := onAccountRequest(&o)
	req.PickWorkspace = true
	of := &accounts{user: entity.User{Email: "grace@example.com"}}
	body := showAccountPage(t, of, req).Body.String()

	if !strings.Contains(body, "This account has no workspace for this app to work in.") || strings.Contains(body, "You have no workspace") {
		t.Error("another account's empty picker speaks of the person's own workspaces")
	}
}
