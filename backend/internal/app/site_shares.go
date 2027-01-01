// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net/http"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// browserTicketAuth authenticates the browser socket by its ?ticket=, never
// the cookie, which the extension's origin does not receive.
func browserTicketAuth(tokens auth.TokenService) func(*http.Request) (int64, int64, error) {
	return func(r *http.Request) (int64, int64, error) {
		claims, err := tokens.ValidateBrowserTicket(r.URL.Query().Get("ticket"))
		if err != nil {
			return 0, 0, err
		}
		personID := monoflake.IDFromBase62(claims.Subject).Int64()
		accountID := monoflake.IDFromBase62(claims.AccountID()).Int64()
		if personID == 0 || accountID == 0 {
			return 0, 0, fmt.Errorf("app: unreadable subject")
		}
		// No server makes such a ticket: the extension does not yet work on an
		// account not the person's own.
		if accountID != personID {
			return 0, 0, auth.ErrOwnAccountOnly
		}
		return personID, accountID, nil
	}
}

type siteShareCounter interface {
	RecordSiteShare(context.Context, entity.RecordSiteShareRequest)
}

// countSiteShare builds the socket's OnShare (shared) or OnUnshare hook.
func countSiteShare(rec siteShareCounter, shared bool) func(userID, workspaceID int64, origin string) {
	return func(userID, workspaceID int64, _ string) {
		rec.RecordSiteShare(context.Background(), entity.RecordSiteShareRequest{
			UserID: userID, WorkspaceID: workspaceID, Shared: shared,
		})
	}
}
