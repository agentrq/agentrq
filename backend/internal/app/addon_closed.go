// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/closedaccounts"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	handlercoremcp "github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/repository/closedmarks"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// closedParams are c's, as the controller takes them.
func closedParams(c *addon.ClosedAccounts) closedaccounts.Params {
	return closedaccounts.Params{List: c.List, Message: c.Message, Pages: c.Pages, Open: c.Open}
}

// checkAddOnClosed asks the controller whether an add-on's ClosedAccounts can
// stand.
func checkAddOnClosed(name string, c *addon.ClosedAccounts, before []builtAddOn) error {
	if c == nil {
		return nil
	}
	first := ""
	for _, b := range before {
		if b.parts.ClosedAccounts != nil {
			first = b.name
		}
	}
	if err := closedaccounts.Check(closedParams(c), first); err != nil {
		return fmt.Errorf("add-on %s: %w", name, err)
	}
	return nil
}

// addOnClosedAccounts is the add-on's that closes accounts; nil without one.
func addOnClosedAccounts(built []builtAddOn) *addon.ClosedAccounts {
	for _, b := range built {
		if b.parts.ClosedAccounts != nil {
			return b.parts.ClosedAccounts
		}
	}
	return nil
}

// closedWelcome is what c's welcome email says; nothing without it.
func closedWelcome(c *addon.ClosedAccounts) string {
	if c == nil {
		return ""
	}
	return c.Welcome
}

// newClosedAccounts holds c's list; nil, closing nobody, without it. A test
// does not wait for people's pace.
func newClosedAccounts(c *addon.ClosedAccounts, db dbconn.DBConn, ids idgen.Service, inTest bool) *closedaccounts.Accounts {
	if c == nil {
		return nil
	}
	p := closedParams(c)
	p.Marks, p.NextMark = closedmarks.New(db), ids.NextID
	if inTest {
		p.MarkEvery, p.ReadEvery = 20*time.Millisecond, 100*time.Millisecond
	}
	return closedaccounts.New(p)
}

// Each of these is the closed accounts as one server asks of them, and no
// value at all, rather than a nil one, where none are closed.

func apiClosed(c *closedaccounts.Accounts) handlerapi.ClosedAccounts {
	if c == nil {
		return nil
	}
	return c
}

func coreClosed(c *closedaccounts.Accounts) handlercoremcp.ClosedAccounts {
	if c == nil {
		return nil
	}
	return c
}

func consentClosed(c *closedaccounts.Accounts) oauthconsent.Closed {
	if c == nil {
		return nil
	}
	return c
}
