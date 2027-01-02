// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The REST API's OAuth is here beside the workspace server's, as it checks its
// clients and registers them the same way. What a person allows and the tokens
// are the add-on's: see addon.Apps.

// apiPath is the REST API's, and the path of its issuer.
const apiPath = "/api/v1"

// apiResource names the API's page in a consent token.
const apiResource = "api"

const (
	errAppClient    = "invalid_client: register the app first, with its redirect_uris"
	errAppChallenge = "invalid_request: code_challenge is required"
	errAppRedirect  = "invalid_request: redirect_uri is required"
	errAppRoot      = "Apps cannot connect to the root account. Sign in as a person."
)

func (h *handler) mountAPIOAuth(mux *http.ServeMux) {
	if h.apps == nil {
		return
	}
	mux.Handle("/.well-known/oauth-protected-resource"+apiPath, corsWrapper(http.HandlerFunc(h.apiProtectedResource)))
	mux.Handle("/.well-known/oauth-authorization-server"+apiPath, corsWrapper(http.HandlerFunc(h.apiMetadata)))
	mux.Handle(apiPath+"/oauth2/authorize", http.HandlerFunc(h.apiAuthorize))
	mux.Handle(apiPath+"/oauth2/token", corsWrapper(http.HandlerFunc(h.apiToken)))
	mux.Handle(apiPath+"/oauth2/register", corsWrapper(h.oauthRegisterHandler()))
}

// apiIdentity is the same at every address: the API is the web app's host's.
func (h *handler) apiIdentity() oauthIdentity { return pathIdentity(h.baseURL, apiPath) }

func (h *handler) apiScopes() []string {
	var scopes []string
	for _, g := range h.apps.Actions {
		for _, a := range g.Actions {
			scopes = append(scopes, a.Scope)
		}
	}
	return scopes
}

func (h *handler) apiProtectedResource(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	writeProtectedResource(w, h.apiIdentity(), h.apiScopes()...)
}

func (h *handler) apiMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	h.writeServerMetadata(w, h.apiIdentity(), h.apiScopes()...)
}

// askedActions are the actions the page offers an app that asked for scope:
// those it names, ticked, or with none known every one, for the person to tick.
func askedActions(all []addon.AppActionGroup, scope string) []oauthconsent.ActionGroup {
	asked := strings.Fields(scope)
	var named, every []oauthconsent.ActionGroup
	for _, g := range all {
		of := func(actions []oauthconsent.Action) oauthconsent.ActionGroup {
			return oauthconsent.ActionGroup{Name: g.Name, Account: g.Account, Actions: actions}
		}
		var some, each []oauthconsent.Action
		for _, a := range g.Actions {
			shown := oauthconsent.Action{Value: a.Scope, Label: a.Label, Warning: a.Warning}
			each = append(each, shown)
			if slices.Contains(asked, a.Scope) {
				shown.Checked = true
				some = append(some, shown)
			}
		}
		every = append(every, of(each))
		if len(some) > 0 {
			named = append(named, of(some))
		}
	}
	if len(named) > 0 {
		return named
	}
	return every
}

func (h *handler) apiAuthorize(w http.ResponseWriter, r *http.Request) {
	req, codeChallenge, who, ok := h.authorizeRequest(w, r)
	if !ok {
		return
	}
	// A client here is public, so a code is worth nothing without these.
	if req.Client.Kind == oauthconsent.ClientUnregistered || len(req.RegisteredRedirectURIs) == 0 {
		http.Error(w, errAppClient, http.StatusBadRequest)
		return
	}
	// The token request must name the same one, or none if this names none: the
	// add-on could not tell which.
	if r.URL.Query().Get("redirect_uri") == "" {
		http.Error(w, errAppRedirect, http.StatusBadRequest)
		return
	}
	if codeChallenge == "" {
		http.Error(w, errAppChallenge, http.StatusBadRequest)
		return
	}
	if who.IsRoot() {
		http.Error(w, errAppRoot, http.StatusForbidden)
		return
	}
	consent, err := h.crud.ListConsentWorkspaces(r.Context(), req.AccountID)
	if err != nil {
		zlog.Error().Err(err).Msg("could not list the workspaces for the OAuth consent page")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	account := monoflake.IDFromBase62(req.AccountID).Int64()
	req.Resource = apiResource
	req.Workspaces = consentWorkspaces(consent.Workspaces)
	req.Find = consent.Find
	req.Actions = askedActions(h.apps.Actions, r.URL.Query().Get("scope"))
	req.IssueFor = func(scopes, workspaces []string) (string, error) {
		g := addon.AppGrant{
			UserID: monoflake.IDFromBase62(req.PersonID).Int64(), AccountID: account,
			ClientID: req.Client.ID, ClientName: oauthconsent.ShownName(req.Client), Destination: oauthconsent.Destination(req.RedirectURI),
			RedirectURI: req.RedirectURI, CodeChallenge: codeChallenge, Scopes: scopes,
		}
		for _, id := range workspaces {
			g.WorkspaceIDs = append(g.WorkspaceIDs, monoflake.IDFromBase62(id).Int64())
		}
		code, err := auth.AskAddOn(r.Context(), auth.AskWait, func(ctx context.Context) (string, error) { return h.apps.Allow(ctx, g) })
		if err != nil {
			zlog.Error().Err(err).Msg("the add-on that lets apps in could not keep what a person allowed")
		}
		return code, err
	}
	req.Decided = func(allowed bool, _ string) {
		h.crud.RecordOAuthConsent(r.Context(), entity.RecordOAuthConsentRequest{UserID: account, Allowed: allowed})
	}
	oauthconsent.Serve(w, r, h.tokenSvc, req)
}

// apiToken redeems a code or a refresh token. What does not hold is a 400
// (RFC 6749 §5.2), and no answer of the add-on's a 503: the app keeps its
// token and asks again.
func (h *handler) apiToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if r.Method != http.MethodPost {
		refuse(http.StatusMethodNotAllowed, "invalid_request")
		return
	}
	// A token request is short, and nobody is known yet.
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		refuse(http.StatusBadRequest, "invalid_request")
		return
	}
	form := r.PostForm
	grantType := form.Get("grant_type")
	var ask func(ctx context.Context) (addon.AppTokens, error)
	switch grantType {
	case "authorization_code":
		challenge, ok := oauthconsent.ChallengeOf(form.Get("code_verifier"))
		ask = func(ctx context.Context) (addon.AppTokens, error) {
			if !ok {
				return addon.AppTokens{}, addon.ErrAppRefused
			}
			return h.apps.Redeem(ctx, addon.AppRedemption{Code: form.Get("code"), ClientID: form.Get("client_id"), RedirectURI: form.Get("redirect_uri"), Challenge: challenge})
		}
	case "refresh_token":
		ask = func(ctx context.Context) (addon.AppTokens, error) {
			return h.apps.Refresh(ctx, form.Get("refresh_token"), form.Get("client_id"))
		}
	default:
		audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorUser, audit.RequestSourceAPI, "unsupported_grant_type").Msg("OAuth token refused")
		refuse(http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	tokens, err := auth.AskAddOn(r.Context(), auth.AskWait, ask)
	if errors.Is(err, addon.ErrAppRefused) {
		audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorUser, audit.RequestSourceAPI, "invalid_grant").Str("grant_type", grantType).Msg("OAuth token refused")
		refuse(http.StatusBadRequest, "invalid_grant")
		return
	}
	if err != nil {
		zlog.Error().Err(err).Msg("the add-on that lets apps in did not answer for a token")
		refuse(http.StatusServiceUnavailable, "temporarily_unavailable")
		return
	}
	audit.RequestSuccess(r, audit.AuthOAuthTokenIssue, audit.ActorUser, audit.RequestSourceAPI).Str("grant_type", grantType).
		Str("user_id", monoflake.ID(tokens.UserID).String()).Str("app_id", monoflake.ID(tokens.AppID).String()).Msg("OAuth token issued")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": tokens.Access, "refresh_token": tokens.Refresh, "token_type": "Bearer",
		"expires_in": tokens.ExpiresIn, "scope": strings.Join(tokens.Scopes, " "),
	})
}
