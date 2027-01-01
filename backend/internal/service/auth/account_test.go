// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"errors"
	"testing"
)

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

// The account a ticket names is read as its subject is: its id now, and
// refused once that account is deleted.
func TestATicketOfAnotherAccountFollowsThatAccount(t *testing.T) {
	gone := ""
	s := NewTokenService(TokenConfig{APISecret: "account-test", MCPSecret: "account-test",
		AccountDeleted: func(id string) bool { return id == gone },
		CurrentAccount: func(id string) string {
			if id == "former" {
				return "now"
			}
			return id
		}})
	ticket, err := s.CreateBrowserTicket("person", "former")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := s.ValidateBrowserTicket(ticket)
	if err != nil || claims.AccountID() != "now" {
		t.Fatalf("read %+v %v, want the account's id now", claims, err)
	}
	gone = "now"
	if _, err := s.ValidateBrowserTicket(ticket); !errors.Is(err, ErrAccountDeleted) {
		t.Errorf("a deleted account's ticket: %v", err)
	}
}
