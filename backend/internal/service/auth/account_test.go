// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import "testing"

// A ticket names the account only when it is not the person's own, and either
// way says which one is worked on.
func TestATicketNamesTheAccountWorkedOn(t *testing.T) {
	s := NewTokenService(TokenConfig{APISecret: "account-test", MCPSecret: "account-test"})
	for account, named := range map[string]string{"person": "", "account": "account"} {
		terminal, err := s.CreateTerminalTicket("person", account, "7")
		if err != nil {
			t.Fatal(err)
		}
		browser, err := s.CreateBrowserTicket("person", account)
		if err != nil {
			t.Fatal(err)
		}
		for kind, read := range map[string]func() (*Claims, error){
			"terminal": func() (*Claims, error) { return s.ValidateTerminalTicket(terminal, "7") },
			"browser":  func() (*Claims, error) { return s.ValidateBrowserTicket(browser) },
		} {
			claims, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if claims.Subject != "person" || claims.Account != named || claims.AccountID() != account {
				t.Errorf("%s ticket on %s: %q, %q", kind, account, claims.Subject, claims.Account)
			}
		}
	}
	if got := (Identity{PersonID: "p"}).AccountID(); got != "p" {
		t.Errorf("a person's own account is %q", got)
	}
}
