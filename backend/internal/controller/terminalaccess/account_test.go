// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package terminalaccess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// onAccount signs a person in who works on another account than their own.
type onAccount struct {
	auth.Authenticator
	person, account string
}

func (o onAccount) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{PersonID: o.person, Account: o.account}, nil
}

// The session and its machine are the account's; who watches, and who an
// add-on is asked about, is the person. By ticket and by cookie.
func TestLookupOnAnotherAccount(t *testing.T) {
	const personID, accountID int64 = 5, 9
	person, account := monoflake.ID(personID).String(), monoflake.ID(accountID).String()
	tokens := newTestTokenService(t)
	ticket, err := tokens.CreateTerminalTicket(person, account, "500")
	if err != nil {
		t.Fatal(err)
	}
	byTicket := httptest.NewRequest(http.MethodGet, "/x?ticket="+ticket, nil)
	// A cookie's page says which account it shows.
	byCookie := httptest.NewRequest(http.MethodGet, "/x?"+auth.PageAccountParam+"="+account, nil)
	byCookie.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, person)})

	for name, r := range map[string]*http.Request{"ticket": byTicket, "cookie": byCookie} {
		repo := mock_repository.NewMockRepository(gomock.NewController(t))
		repo.EXPECT().GetSession(gomock.Any(), int64(500), accountID).
			Return(model.Session{ID: 500, UserID: accountID, MachineID: 11, WorkspaceID: 70}, nil)
		repo.EXPECT().GetMachine(gomock.Any(), int64(11), accountID).Return(model.Machine{ID: 11, UserID: accountID}, nil)
		repo.EXPECT().SystemGetUser(gomock.Any(), personID).Return(model.User{ID: personID, Name: "Ada"}, nil)
		var askedAbout string
		l := Lookup{Repo: repo, Tokens: tokens, Authn: onAccount{auth.NewAuthenticator(tokens), person, account},
			Allowed: func(_ *http.Request, who auth.Identity, _, _ int64) (machine.Watch, error) {
				askedAbout = who.PersonID
				return nil, nil
			}}

		at, err := l.LookupSession(r, 500)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if at.PersonID != personID || at.AccountID != accountID || at.ViewerName != "Ada" || askedAbout != person {
			t.Errorf("%s: attach %+v, asked about %q", name, at, askedAbout)
		}
	}
}

// A page that names no account, or another than the session's, opens nothing.
func TestLookupRefusesAPageOfAnotherAccount(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	for _, query := range []string{"", "?pageAccount=" + person} {
		r := httptest.NewRequest(http.MethodGet, "/x"+query, nil)
		r.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, person)})
		l := Lookup{Tokens: tokens, Authn: onAccount{auth.NewAuthenticator(tokens), person, account}}
		if _, err := l.LookupSession(r, 500); !errors.Is(err, auth.ErrPageAccount) {
			t.Errorf("%q: %v", query, err)
		}
	}
}
