// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// rootCrud refuses root's address as the crud controller does: unless the
// caller says it is root's own sign-in.
type rootCrud struct{ authPathCrud }

func (m *rootCrud) FindOrCreateUser(ctx context.Context, req entity.FindOrCreateUserRequest) (*entity.FindOrCreateUserResponse, error) {
	if rootaccount.IsEmail(req.Email) && !req.Root {
		return nil, entity.ErrRootAccountEmail
	}
	return m.authPathCrud.FindOrCreateUser(ctx, req)
}

// Whichever provider says a verified person has root's address, it is
// refused with the reason and sets no session; root's token still signs in.
func TestNoProviderSignsAnyoneInAsRoot(t *testing.T) {
	asRoot := &mockAuthService{exchangeFunc: func(context.Context, string) (*auth.User, error) {
		return &auth.User{Sub: "s1", Email: rootaccount.Email, Name: "Mallory"}, nil
	}}
	h := &handler{tokenSvc: &authPathTokens{}, crud: &rootCrud{}, auth: asRoot, githubAuth: asRoot, rootLoginEnabled: true, rootToken: "let-root-in",
		oauth2Logins: []OAuth2Login{{ID: "gitlab", Name: "GitLab", Service: asRoot}}}
	app := authPathApp(h)
	for path, started := range map[string]string{
		"/auth/google/callback":        "google",
		"/auth/github/callback":        "github",
		"/auth/oauth2/gitlab/callback": "oauth2:gitlab",
	} {
		resp, body := errPathDo(t, app, http.MethodGet, path+"?code=c1&state="+url.QueryEscape(startedHere(started)+":/"), "")
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "root access token") {
			t.Errorf("%s = %d %s, want 403 with the reason", path, resp.StatusCode, body)
		}
		if cookies := setCookies(resp); strings.Contains(cookies, "at=") || strings.Contains(cookies, "rt=") {
			t.Errorf("%s set a session: %s", path, cookies)
		}
	}
	resp, body := errPathDo(t, app, http.MethodPost, "/auth/root/login", `{"rootToken":"let-root-in"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(setCookies(resp), "at=") {
		t.Errorf("root's own sign-in = %d %s", resp.StatusCode, body)
	}
}
