// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"errors"
	"net/http"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// staticResource names this page in a consent token, as CoreMCP's names its own.
const staticResource = "mcp/workspace"

// mountStaticOAuth serves the static URL's metadata and OAuth endpoints. On
// each of coreMCPHosts CoreMCP answers every path not named here, so they are
// registered for those hosts too.
func (h *handler) mountStaticOAuth(mux *http.ServeMux, coreMCPHosts []string) {
	resource := corsWrapper(h.staticProtectedResourceHandler())
	metadata := corsWrapper(h.staticMetadataHandler())
	routes := map[string]http.Handler{
		"/.well-known/oauth-protected-resource" + staticPath:   resource,
		staticPath + "/.well-known/oauth-protected-resource":   resource,
		"/.well-known/oauth-authorization-server" + staticPath: metadata,
		staticPath + "/.well-known/oauth-authorization-server": metadata,
		staticPath + "/oauth2/authorize":                       h.staticAuthorizeHandler(),
		staticPath + "/oauth2/token":                           corsWrapper(h.oauthTokenHandler()),
		staticPath + "/oauth2/register":                        corsWrapper(h.oauthRegisterHandler()),
	}
	for path, handler := range routes {
		for _, host := range append([]string{""}, coreMCPHosts...) {
			mux.Handle(host+path, handler)
		}
	}
}

// staticIdentity is the identity of the static URL on the host r came to.
func (h *handler) staticIdentity(r *http.Request) oauthIdentity {
	return pathIdentity(h.requestOrigin(r), staticPath)
}

func (h *handler) staticProtectedResourceHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		writeProtectedResource(w, h.staticIdentity(r), oauthScope)
	})
}

func (h *handler) staticMetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		h.writeServerMetadata(w, h.staticIdentity(r), oauthScope)
	})
}

// scopeWorkspaceToken is what allowing an app into a workspace is asked as.
const scopeWorkspaceToken = "workspace_token:read"

// staticAuthorizeHandler shows the consent page with the person's workspaces
// to choose from, and issues the code for the one they chose.
func (h *handler) staticAuthorizeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, codeChallenge, who, ok := h.authorizeRequest(w, r)
		if !ok {
			return
		}

		consent, err := h.crud.ListConsentWorkspaces(r.Context(), req.AccountID)
		if err != nil {
			zlog.Error().Err(err).Msg("could not list the workspaces for the OAuth consent page")
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		req.Resource = staticResource
		req.Access = consentAccess("the workspace you choose")
		req.PickWorkspace = true
		req.Workspaces = consentWorkspaces(consent.Workspaces)
		req.Find = consent.Find
		if h.authz != nil {
			// The app is given the workspace's token, so it is asked as the REST
			// route that reads it is.
			req.MayPick = func(workspaceID string) error {
				refused, err := h.authz.Allow(r.Context(), who, scopeWorkspaceToken, authz.Object{Type: addon.ObjectWorkspace, ID: monoflake.IDFromBase62(workspaceID).Int64()})
				if errors.Is(err, authz.ErrForbidden) {
					authz.Refused(r, audit.RequestSourceMCP, req.PersonID, req.AccountID, scopeWorkspaceToken, refused)
					return oauthconsent.ErrWorkspaceRefused
				}
				if err != nil {
					zlog.Error().Err(err).Msg("the add-on that decides what a person may do did not answer")
				}
				return err
			}
		}
		req.Issue = func(workspaceID string) (string, error) {
			allowed, err := h.crud.CheckWorkspaceAccess(r.Context(), monoflake.IDFromBase62(workspaceID).Int64(), req.AccountID)
			if err != nil {
				return "", err
			}
			if !allowed {
				return "", oauthconsent.ErrWorkspaceRefused
			}
			return h.tokenSvc.CreateOAuthCodeToken(req.AccountID, auth.Member(req.PersonID), workspaceID, codeChallenge)
		}
		req.Decided = func(allowed bool, workspaceID string) {
			h.crud.RecordOAuthConsent(r.Context(), entity.RecordOAuthConsentRequest{
				UserID:      monoflake.IDFromBase62(req.AccountID).Int64(),
				WorkspaceID: monoflake.IDFromBase62(workspaceID).Int64(),
				Allowed:     allowed,
			})
		}
		oauthconsent.Serve(w, r, h.tokenSvc, req)
	})
}

// consentWorkspaces is how the picker shows each workspace: by its name and
// the labels add-ons write beside it, and by its ID too when that is all that tells
// two of them apart. A name that could mislead is replaced: a supervisor agent
// can name workspaces.
func consentWorkspaces(workspaces []entity.ConsentWorkspace) []oauthconsent.Workspace {
	shown := make([]oauthconsent.Workspace, len(workspaces))
	named := make(map[string]int, len(workspaces))
	for i, ws := range workspaces {
		id := monoflake.ID(ws.ID).String()
		shown[i] = oauthconsent.Workspace{
			ID:     id,
			Name:   displayName(ws.Name, "Workspace "+id),
			Labels: labelNames(ws.Labels),
		}
		named[strings.ToLower(shown[i].Name)]++
	}
	for i := range shown {
		shown[i].ShowID = named[strings.ToLower(shown[i].Name)] > 1
	}
	return shown
}

func labelNames(labels []entity.ConsentLabel) string {
	shown := make([]string, len(labels))
	for i, l := range labels {
		shown[i] = displayName(l.Name, l.Unnamed)
	}
	return strings.Join(shown, ", ")
}

// joiners are invisible, and ordinary in names: they build some emoji, and
// Persian and Indic words. They reorder nothing, so they are dropped rather
// than have the whole name refused.
var joiners = strings.NewReplacer("\u200c", "", "\u200d", "")

// displayName is name if the consent page may show it, cut if too long, else
// instead.
func displayName(name, instead string) string {
	name = joiners.Replace(name)
	if runes := []rune(name); len(runes) > auth.DisplayNameMaxRunes {
		name = string(runes[:auth.DisplayNameMaxRunes-1]) + "…"
	}
	if valid, err := auth.ValidateDisplayName(name); err == nil && valid != "" {
		return valid
	}
	return instead
}
