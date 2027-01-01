// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromAccountClosedEntityToView maps a closed account's notice.
func FromAccountClosedEntityToView(e entity.AccountClosed) view.ClosedAccount {
	return view.ClosedAccount{Message: e.Message, Pages: e.Pages}
}

// FromAccountClosedEntityToHTTPResponse is the body a closed account is
// refused with, its first page where to go.
func FromAccountClosedEntityToHTTPResponse(e entity.AccountClosed) []byte {
	page := ""
	if len(e.Pages) > 0 {
		page = e.Pages[0]
	}
	payload, _ := json.Marshal(view.ClosedAccountError{Error: view.ClosedAccountRefusal{
		Code: http.StatusForbidden, Message: e.Message, Page: page, Reason: "account_closed",
	}})
	return payload
}
