// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/closedaccounts"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/repository/closedmarks"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// checkAddOnClosed refuses an add-on's ClosedAccounts that would leave a
// closed account with nowhere to go, or a second one.
func checkAddOnClosed(name string, c *addon.ClosedAccounts, before []builtAddOn) error {
	if c == nil {
		return nil
	}
	if c.List == nil || c.Message == "" || len(c.Pages) == 0 {
		return fmt.Errorf("add-on %s: ClosedAccounts needs List, Message and Pages", name)
	}
	for _, p := range c.Pages {
		if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
			return fmt.Errorf("add-on %s: ClosedAccounts names the page %q, which is not a path of the web app", name, p)
		}
	}
	for _, b := range before {
		if b.parts.ClosedAccounts != nil {
			return fmt.Errorf("add-on %s: %s closes accounts already", name, b.name)
		}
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

// newClosedAccounts holds c's list; nil, closing nobody, without it. A test
// does not wait for people's pace.
func newClosedAccounts(c *addon.ClosedAccounts, db dbconn.DBConn, ids idgen.Service, inTest bool) *closedaccounts.Accounts {
	if c == nil {
		return nil
	}
	p := closedaccounts.Params{List: c.List, Marks: closedmarks.New(db), NextMark: ids.NextID}
	if inTest {
		p.MarkEvery, p.ReadEvery = 20*time.Millisecond, 100*time.Millisecond
	}
	return closedaccounts.New(p)
}

// apiClosed is what the REST handler and the live events are told of c; nil
// without it.
func apiClosed(c *addon.ClosedAccounts, held *closedaccounts.Accounts) *handlerapi.Closed {
	if c == nil {
		return nil
	}
	return &handlerapi.Closed{Is: held.Closed, Watch: held.Watch, Pages: c.Pages, Message: c.Message, Open: c.Open}
}

// mcpClosed is what the MCP servers' handlers are told of c; nil without it.
func mcpClosed(c *addon.ClosedAccounts, held *closedaccounts.Accounts) *oauthconsent.Closed {
	if c == nil {
		return nil
	}
	return &oauthconsent.Closed{Is: held.Closed, Message: c.Message}
}

// closedMessage is what a closed account is told; empty without c.
func closedMessage(c *addon.ClosedAccounts) string {
	if c == nil {
		return ""
	}
	return c.Message
}
