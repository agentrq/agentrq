// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// onAccount signs a person in who works on another account than their own.
type onAccount struct {
	auth.Authenticator
	person, account string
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
	authn := onAccount{auth.NewAuthenticator(tokens), person, account}
	handler := eventsHandler(ctrl, bus, authn, tokens, checker)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", monoflake.ID(70).String())
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokens, person), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	if got := <-askedAbout; got != 5 {
		t.Errorf("the add-on was asked about %d, want the person", got)
	}
	if got := <-ctrl.asked; got != account {
		t.Errorf("the workspace was checked against %q, want the account", got)
	}

	// The stream of everything, which the bus keys by whose it is.
	all := httptest.NewServer(handler)
	defer all.Close()
	resp, cancel, _ = connect(t, all, "/", newTestToken(t, tokens, person), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()
	bus.Publish(0, account, eventbus.Event{Type: "task.created"})
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.Contains(line, "task.created") {
		t.Errorf("the account's event did not arrive: %q %v", line, err)
	}
}
