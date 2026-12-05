// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// GitLab's OAuth callback is answered only with both its code and its state.
func TestFromHTTPRequestToConnectGitLabRequestEntity(t *testing.T) {
	checkRequest(t, "/", FromHTTPRequestToConnectGitLabRequestEntity, []requestCase[entity.ConnectGitLabRequest]{
		{name: "code and state", target: "/", body: `{"code":"c1","state":"s1"}`, want: &entity.ConnectGitLabRequest{Code: "c1", State: "s1"}},
		{name: "no state", target: "/", body: `{"code":"c1"}`},
		{name: "no code", target: "/", body: `{"state":"s1"}`},
		{name: "not JSON", target: "/", body: `{`},
	})
}

// The connection's state, in camelCase, every field carried.
func TestFromGitLabConnectionResponseEntityToHTTPResponse(t *testing.T) {
	raw := FromGitLabConnectionResponseEntityToHTTPResponse(&entity.GitLabConnectionResponse{
		Host: "gitlab.test", Enabled: true, AuthorizeURL: "https://gitlab.test/oauth", Username: "ada", CanWrite: true, WriteAuthorizeURL: "https://gitlab.test/oauth?write",
	})
	checkResponse(t, raw, view.GitLabConnectionResponse{
		Host: "gitlab.test", Enabled: true, AuthorizeURL: "https://gitlab.test/oauth", Username: "ada", CanWrite: true, WriteAuthorizeURL: "https://gitlab.test/oauth?write",
	})
}
