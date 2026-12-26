// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// An add-on's no, or no answer, gives an app no workspace.
func TestStaticPickAsksTheAddOn(t *testing.T) {
	var answer error
	allowed := false
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		if r.Scope != scopeWorkspaceToken || r.ObjectType != addon.ObjectWorkspace || r.ObjectID != pickA {
			t.Errorf("asked %+v", r)
		}
		return allowed, answer
	}}, 0)
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: newPickCrud(), CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com", CoreMCPHosts: []string{staticHost}, Mux: mux, Authz: checker})
	for want, say := range map[int]func(){
		http.StatusNotFound:           func() { allowed, answer = false, nil },
		http.StatusServiceUnavailable: func() { allowed, answer = false, errors.New("down") },
		http.StatusFound:              func() { allowed, answer = true, nil },
	} {
		say()
		if w := oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(pickA)); w.Code != want {
			t.Errorf("answered %d, want %d: %s", w.Code, want, w.Body)
		}
	}
}

// downAuthn cannot say who a session stands for.
type downAuthn struct{ auth.Authenticator }

func (downAuthn) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrUnavailable
}

func TestStaticAuthorizeWithoutAnAnswerAboutTheSession(t *testing.T) {
	mux := http.NewServeMux()
	New(Params{TokenSvc: staticTokens, Crud: newPickCrud(), CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com", CoreMCPHosts: []string{staticHost}, Mux: mux, Authn: downAuthn{}})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, staticAuthorize(true))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("answered %d, want 503", w.Code)
	}
}
