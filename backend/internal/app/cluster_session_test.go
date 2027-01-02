// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

type noRecord struct{}

func (noRecord) Record(int64) {}

func TestSessionHome(t *testing.T) {
	tokens := newTestTokenService(t)
	person, account := monoflake.ID(5).String(), monoflake.ID(9).String()
	own := newTestToken(t, tokens, person)
	other, err := tokens.CreateToken(person, account, "p@example.com", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	session := monoflake.ID(500).String()
	ticket, _ := tokens.CreateTerminalTicket(person, account, "500")
	mine, _ := tokens.CreateTerminalTicket(person, person, "500")
	never := func() bool { return false }
	served := clusteraccount.New(noRecord{}, func(net.IP) bool { return true }, never, never)(
		sessionHome(tokens, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	for name, tc := range map[string]struct {
		path, token string
		app         string
		stamped     int64
		want        int
	}{
		"the own account, stamped or not":         {"/api/v1/workspaces", own, "", 0, http.StatusNoContent},
		"sent to the account's instance":          {"/api/v1/workspaces", other, "", 9, http.StatusNoContent},
		"sent by the person":                      {"/api/v1/workspaces", other, "", 5, http.StatusServiceUnavailable},
		"not stamped":                             {"/api/v1/workspaces", other, "", 0, http.StatusServiceUnavailable},
		"in another letter case":                  {"/API/v1/Workspaces", other, "", 5, http.StatusServiceUnavailable},
		"a terminal ticket, sent by its account":  {"/api/v1/sessions/" + session + "/terminal?ticket=" + ticket, "", "", 9, http.StatusNoContent},
		"a terminal ticket, sent by its person":   {"/api/v1/sessions/" + session + "/terminal?ticket=" + ticket, "", "", 5, http.StatusServiceUnavailable},
		"a terminal ticket, not stamped":          {"/API/v1/sessions/" + session + "/Terminal?ticket=" + ticket, "", "", 0, http.StatusServiceUnavailable},
		"a ticket of one's own, stamped anywhere": {"/api/v1/sessions/" + session + "/terminal?ticket=" + mine, "", "", 3, http.StatusNoContent},
		"renewing and signing out":                {"/api/v1/auth/refresh", other, "", 5, http.StatusNoContent},
		"the web app's pages":                     {"/workspaces", other, "", 5, http.StatusNoContent},
		"nobody signed in, stamped for none":      {"/api/v1/workspaces", "", "", 0, http.StatusNoContent},
		"an app, sent to its account's instance":  {"/api/v1/workspaces", "", addon.NewAppToken(9, "s"), 9, http.StatusNoContent},
		"an app, sent by a cookie beside it":      {"/api/v1/workspaces", own, addon.NewAppToken(9, "s"), 5, http.StatusServiceUnavailable},
		"an app, not stamped":                     {"/api/v1/workspaces", "", addon.NewAppToken(9, "s"), 0, http.StatusServiceUnavailable},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.token != "" {
			r.AddCookie(&http.Cookie{Name: "at", Value: tc.token})
		}
		if tc.app != "" {
			r.Header.Set("Authorization", "Bearer "+tc.app)
		}
		if tc.stamped != 0 {
			r.Header.Set(clusterauth.HeaderAccount, strconv.FormatInt(tc.stamped, 10))
		}
		w := httptest.NewRecorder()
		served.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: %d, want %d", name, w.Code, tc.want)
		}
	}
}
