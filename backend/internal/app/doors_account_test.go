// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// onAccount signs a person in who works on another account than their own, and
// says who each open stream is watched for.
type onAccount struct {
	auth.Authenticator
	person, account string
	watched         chan string
}

func (o onAccount) Watch(ctx context.Context, load func(context.Context) (auth.Identity, error)) <-chan struct{} {
	if who, err := load(ctx); err == nil && o.watched != nil {
		o.watched <- who.PersonID
	}
	return o.Authenticator.Watch(ctx, load)
}

func (o onAccount) Authenticate(ctx context.Context, token string) (auth.Identity, error) {
	who, err := o.Authenticator.Authenticate(ctx, token)
	who.PersonID, who.Account = o.person, o.account
	return who, err
}

type accessOf struct {
	crud.Controller
	asked chan string
}

func (a accessOf) CheckWorkspaceAccess(_ context.Context, _ int64, userID string) (bool, error) {
	a.asked <- userID
	return true, nil
}

// A stream is the account's, and whether it may open is asked about the person.
func TestAStreamListensToTheAccountAPersonWorksOn(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	askedAbout := make(chan int64, 8)
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		askedAbout <- r.UserID
		return true, nil
	}}, time.Hour)
	ctrl := accessOf{asked: make(chan string, 1)}
	bus := eventbus.New()
	authn := onAccount{auth.NewAuthenticator(tokens), person, account, make(chan string, 2)}
	handler := eventsHandler(ctrl, bus, authn, tokens, checker)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", monoflake.ID(70).String())
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	resp, cancel, _ := connect(t, srv, "/?pageAccount="+account, newTestToken(t, tokens, person), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	if got := <-askedAbout; got != 5 {
		t.Errorf("the add-on was asked about %d, want the person", got)
	}
	if got := <-ctrl.asked; got != account {
		t.Errorf("the workspace was checked against %q, want the account", got)
	}
	if got := <-authn.watched; got != person {
		t.Errorf("the sign-out watch is on %q, want the person", got)
	}

	// The stream of everything, which the bus keys by whose it is.
	all := httptest.NewServer(handler)
	defer all.Close()
	resp, cancel, _ = connect(t, all, "/?pageAccount="+account, newTestToken(t, tokens, person), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()
	bus.Publish(0, account, eventbus.Event{Type: "task.created"})
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.Contains(line, "task.created") {
		t.Errorf("the account's event did not arrive: %q %v", line, err)
	}
	// A closed stream leaves nobody listening to the account.
	cancel()
	for until := time.Now().Add(5 * time.Second); bus.UserSubscribed(account); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the account's stream is still subscribed")
		}
	}
}

// Deleting the person ends their stream of another account, though the account
// stays.
func TestAStreamOfAnotherAccountEndsWithThePerson(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	bus := eventbus.New()
	srv := httptest.NewServer(eventsHandler(nil, bus, onAccount{auth.NewAuthenticator(tokens), person, account, nil}, tokens))
	defer srv.Close()
	resp, cancel, _ := connect(t, srv, "/?pageAccount="+account, newTestToken(t, tokens, person), 5*time.Second)
	defer cancel()
	defer resp.Body.Close()
	for until := time.Now().Add(5 * time.Second); !bus.UserSubscribed(account); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("never subscribed")
		}
	}
	bus.CloseUser(person)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Errorf("the stream did not end: %v", err)
	}
}

// A stream refused to a person on another account is audited as the person's,
// naming the account.
func TestARefusedStreamIsThePersons(t *testing.T) {
	audit.ResetRefusalLimits()
	old := zlog.Logger
	var logged bytes.Buffer
	zlog.Logger = zerolog.New(&logged)
	t.Cleanup(func() { zlog.Logger = old })
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	checker := authz.New(&addon.Authz{Check: func(context.Context, addon.AuthzRequest) (bool, error) { return false, nil }}, 0)
	handler := eventsHandler(nil, eventbus.New(), onAccount{auth.NewAuthenticator(tokens), person, account, nil}, tokens, checker)

	req := httptest.NewRequest(http.MethodGet, "/?pageAccount="+account, nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, person)})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden || !strings.Contains(logged.String(), `"user_id":"`+person+`","account_id":"`+account+`"`) {
		t.Errorf("answered %d and logged %s, want the person and the account", w.Code, logged.String())
	}
}

// A stream of a page that shows another account than the session's is refused,
// as is one its person may no longer work on.
func TestAStreamRefusedForItsAccount(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	on := onAccount{auth.NewAuthenticator(tokens), person, account, nil}
	for name, tc := range map[string]struct {
		authn   auth.Authenticator
		path    string
		status  int
		refusal error
		named   string
	}{
		"names none":        {on, "/", http.StatusConflict, auth.ErrPageAccount, account},
		"names the person":  {on, "/?pageAccount=" + person, http.StatusConflict, auth.ErrPageAccount, account},
		"not allowed there": {notAllowed{on.Authenticator}, "/", http.StatusForbidden, auth.ErrAccountNotAllowed, ""},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, person)})
		w := httptest.NewRecorder()
		eventsHandler(nil, eventbus.New(), tc.authn, tokens).ServeHTTP(w, req)
		if w.Code != tc.status || w.Header().Get(auth.RefusalHeader) != tc.refusal.Error() || w.Header().Get(auth.PageAccountHeader) != tc.named {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
	}
}

// notAllowed is a session on an account its person may not work on.
type notAllowed struct{ auth.Authenticator }

func (notAllowed) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrAccountNotAllowed
}
