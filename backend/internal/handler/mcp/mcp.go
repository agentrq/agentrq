// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mcp serves the per-workspace MCP endpoint and its OAuth endpoints
// on the stdlib mux.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"

	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

// customNotificationMethods are the channel notifications the mcp package rejects
// as unsupported methods, so they are recognised here and handed to the
// workspace server directly instead of reaching its middleware.
//
// Only Claude Code's own: acp-gateway speaks native ACP v1, never MCP.
var customNotificationMethods = []string{
	"notifications/claude/channel/permission_request",
}

// customNotificationMethod reports which of those a request body declares.
//
// The decision comes from the parsed `method` field, never from the raw bytes.
// Matching the whole body as a substring meant any request that merely
// *mentioned* one of these names — in a tool argument, in a reply's prose, in a
// task body — was intercepted, answered with an empty 200 and never executed,
// with no error on either side. Explaining this subsystem to a human is an
// ordinary thing for an agent here to do, and it silently cost them the
// message.
//
// A body that is not a single JSON-RPC object — malformed, or a batch array —
// declares no method and so is not one of these. It falls through to the mcp
// package, which handled it before this interception existed and knows how to
// report what is wrong with it. Answering it here with an empty 200 would turn a bad
// request into a lost one.
func customNotificationMethod(body []byte) (string, bool) {
	var msg struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return "", false
	}
	if slices.Contains(customNotificationMethods, msg.Method) {
		return msg.Method, true
	}
	return "", false
}

type Params struct {
	MCPManager *mcpctrl.Manager
	Crud       crud.Controller
	TokenSvc   auth.TokenService
	// CIMD resolves Client ID Metadata Document URLs. Optional: a default
	// network-backed resolver is used when nil.
	CIMD    auth.CIMDResolver
	BaseURL string
	// CoreMCPHosts are the hosts CoreMCP answers on at every path but
	// /mcp/workspace; none on a local domain.
	CoreMCPHosts []string
	Mux          *http.ServeMux
}

type Handler interface{}

type handler struct {
	mcpManager *mcpctrl.Manager
	crud       crud.Controller
	tokenSvc   auth.TokenService
	cimd       auth.CIMDResolver
	baseURL    string
}

func corsWrapper(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS, DELETE")
		w.Header().Set("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID")
		w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id, Mcp-Protocol-Version")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func New(p Params) (Handler, error) {
	cimd := p.CIMD
	if cimd == nil {
		cimd = auth.NewCIMDResolver()
	}

	h := &handler{
		mcpManager: p.MCPManager,
		crud:       p.Crud,
		tokenSvc:   p.TokenSvc,
		cimd:       cimd,
		baseURL:    p.BaseURL,
	}

	// Mount the unified Streamable HTTP endpoint natively.
	// We handle both exact and trailing slash versions to be robust.
	p.Mux.Handle("/mcp/{workspaceID}", corsWrapper(h.streamableHandler()))

	h.mountStatic(p.Mux, p.CoreMCPHosts)

	// discovery endpoints (path-based)
	p.Mux.Handle("/mcp/{workspaceID}/.well-known/oauth-authorization-server", corsWrapper(h.oauthMetadataHandler()))
	// RFC 8414 §3.1: the well-known suffix MUST be inserted between the host
	// and any path component of the issuer, not appended after it. This
	// server's issuer for a given workspace is {baseURL}/mcp/{workspaceID},
	// so the discovery URL a strictly-compliant client actually computes is
	// this one — the path-suffixed route above exists only for backward
	// compatibility with clients that resolve it via oauth-protected-resource.
	p.Mux.Handle("/.well-known/oauth-authorization-server/mcp/{workspaceID}", corsWrapper(h.oauthMetadataHandler()))
	p.Mux.Handle("/mcp/{workspaceID}/.well-known/oauth-protected-resource", corsWrapper(h.oauthProtectedResourceHandler()))
	p.Mux.Handle("/.well-known/oauth-protected-resource/mcp/{workspaceID}", corsWrapper(h.oauthProtectedResourceHandler()))

	// OAuth2 endpoints (path-based)
	p.Mux.Handle("/mcp/{workspaceID}/oauth2/authorize", h.oauthAuthorizeHandler())
	p.Mux.Handle("/mcp/{workspaceID}/oauth2/token", corsWrapper(h.oauthTokenHandler(workspaceIDFromParam)))
	p.Mux.Handle("/mcp/{workspaceID}/oauth2/register", corsWrapper(h.oauthRegisterHandler()))

	h.mountStaticOAuth(p.Mux, p.CoreMCPHosts)

	return h, nil
}

// workspaceIDFromParam parses the base62 workspace ID from the route or base36 from host.
func workspaceIDFromParam(r *http.Request) int64 {
	idStr := r.PathValue("workspaceID")
	if idStr == staticSegment {
		// It reads as base62, but names the URL every workspace shares.
		return 0
	}
	if idStr != "" {
		return monoflake.IDFromBase62(idStr).Int64()
	}

	return hosts.WorkspaceID(r.Host)
}

func getTokenVal(r *http.Request) string {
	if token := r.URL.Query().Get("token"); token != "" {
		return token
	}
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}
	return ""
}

// oauthIdentity holds the URLs that identify this workspace's OAuth resource
// and authorization server. Every handler derives them here so the issuer that
// oauthMetadataHandler publishes can never drift from the one
// oauthProtectedResourceHandler points clients at.
type oauthIdentity struct {
	baseURL string
	// issuer is the authorization server's issuer identifier (RFC 8414 §2).
	issuer string
	// resource is the protected resource identifier (RFC 9728 §2).
	resource string
	// prmURL is the RFC 9728 §3.1 metadata URL for resource.
	prmURL string
}

// requestOrigin is the origin r was addressed at.
func requestOrigin(r *http.Request) string {
	return hosts.Origin(r.Host, r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https")
}

func oauthIdentityFor(r *http.Request, workspaceID int64) oauthIdentity {
	baseURL := requestOrigin(r)

	// On a workspace subdomain the workspace *is* the origin, so both the
	// issuer and the resource sit at the root and the well-known suffixes
	// need no path component.
	if hosts.IsWorkspaceMCP(r.Host) {
		return oauthIdentity{
			baseURL:  baseURL,
			issuer:   baseURL,
			resource: baseURL,
			prmURL:   baseURL + "/.well-known/oauth-protected-resource",
		}
	}

	// Path-based routing: every workspace shares one host, so the workspace
	// path segment has to be part of both identifiers or all workspaces would
	// claim the same identity. RFC 8414 §3.1 and RFC 9728 §3.1 both insert the
	// well-known suffix between the host and that path component.
	return pathIdentity(baseURL, "/mcp/"+monoflake.ID(workspaceID).String())
}

// pathIdentity is the identity of the MCP endpoint at path on baseURL.
func pathIdentity(baseURL, path string) oauthIdentity {
	return oauthIdentity{
		baseURL:  baseURL,
		issuer:   baseURL + path,
		resource: baseURL + path,
		prmURL:   baseURL + "/.well-known/oauth-protected-resource" + path,
	}
}

// oauthScope is the only scope: everything a workspace's MCP server offers. Whatever scope a
// client asks for, it is granted this one and told so in the token response
// (RFC 6749 §3.3); refusing others would break clients that send a default
// scope such as openid or offline_access without reading ours.
const oauthScope = "mcp"

const (
	msgTokenRequired = "situational security: mission token required"
	msgUnauthorized  = "situational security: unauthorized"
)

// challengeUnauthorized writes the RFC 9728 §5.1 challenge that tells an
// unauthenticated client exactly where to find our metadata, instead of making
// it guess well-known paths.
func challengeUnauthorized(w http.ResponseWriter, id oauthIdentity, message string) {
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		`Bearer realm=%q, resource_metadata=%q, scope=%q`, id.resource, id.prmURL, oauthScope))
	sendJSONRPCError(w, message, jsonrpc.CodeInvalidRequest, http.StatusUnauthorized)
}

func sendJSONRPCError(w http.ResponseWriter, message string, code int, httpStatus int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(httpStatus)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      nil,
		"error": map[string]interface{}{
			"code":    code,
			"message": message,
		},
	})
}

// registrationError writes an RFC 7591 §3.2.2 client registration error
// response.
func registrationError(w http.ResponseWriter, errorCode, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"error":             errorCode,
		"error_description": description,
	})
}

// parseRegisteredRedirectURIs extracts and validates the RFC 7591 §2
// "redirect_uris" client metadata field. A client that doesn't declare any
// redirect_uris is allowed through (ok=true, empty slice) so registration
// stays permissive; a malformed field is rejected outright.
func parseRegisteredRedirectURIs(payload map[string]interface{}) (uris []string, ok bool) {
	raw, present := payload["redirect_uris"]
	if !present {
		return nil, true
	}
	items, isArray := raw.([]interface{})
	if !isArray {
		return nil, false
	}
	for _, item := range items {
		s, isString := item.(string)
		if !isString || s == "" {
			return nil, false
		}
		if _, err := url.Parse(s); err != nil {
			return nil, false
		}
		uris = append(uris, s)
	}
	return uris, true
}

func (h *handler) oauthRegisterHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var payload map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			registrationError(w, "invalid_client_metadata", "request body must be a JSON object")
			return
		}

		if payload == nil {
			payload = make(map[string]interface{})
		}

		redirectURIs, ok := parseRegisteredRedirectURIs(payload)
		if !ok {
			registrationError(w, "invalid_redirect_uri", "redirect_uris must be an array of non-empty URI strings")
			return
		}

		// The consent page shows this name to the person, so a name that
		// could disguise itself is refused here, not rendered later.
		clientName, err := auth.ValidateDisplayName(payload["client_name"])
		if err != nil {
			registrationError(w, "invalid_client_metadata", "client_name: "+err.Error())
			return
		}
		if clientName != "" {
			payload["client_name"] = clientName
		}

		// The client_id IS a signed credential carrying the client's
		// registered redirect_uris, so /oauth2/authorize can later bind the
		// authorization request's redirect_uri to what this client actually
		// registered (RFC 6749 §3.1.2.3) instead of accepting any value.
		clientID, err := h.tokenSvc.CreateClientRegistrationToken(redirectURIs, clientName)
		if err != nil {
			registrationError(w, "invalid_client_metadata", "failed to register client")
			return
		}
		payload["client_id"] = clientID
		payload["client_id_issued_at"] = time.Now().Unix()
		// These are always public clients (no client_secret is ever issued),
		// per RFC 7591 §2's token_endpoint_auth_method metadata field.
		if _, hasAuthMethod := payload["token_endpoint_auth_method"]; !hasAuthMethod {
			payload["token_endpoint_auth_method"] = "none"
		}
		payload["client_secret_expires_at"] = 0

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(payload)
	})
}

// streamableHandler serves the workspace the path or the host names.
func (h *handler) streamableHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workspaceID := workspaceIDFromParam(r)
		if workspaceID == 0 {
			sendJSONRPCError(w, "invalid workspace id", jsonrpc.CodeInvalidParams, http.StatusBadRequest)
			return
		}
		logCall(r)

		token := getTokenVal(r)
		if token == "" {
			challengeUnauthorized(w, oauthIdentityFor(r, workspaceID), msgTokenRequired)
			return
		}
		userID := h.identifyUser(r.Context(), workspaceID, token)
		if userID == "" {
			if _, err := h.tokenSvc.ValidateToken(token); refuseOtherRegion(w, err) {
				return
			}
			challengeUnauthorized(w, oauthIdentityFor(r, workspaceID), msgUnauthorized)
			return
		}
		claims, err := h.tokenSvc.ValidateToken(token)
		if err != nil || claims == nil {
			// It lapsed since the check above, which did identify the user.
			claims = &auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: userID}}
		}
		h.serveWorkspace(w, r, workspaceID, claims, refuseForbidden)
	})
}

// logCall logs an MCP call with its headers, the credentials left out: a browser
// sends its session cookie here too.
func logCall(r *http.Request) {
	ev := zlog.Debug().Str("method", r.Method).Str("path", r.URL.Path).Str("remote", r.RemoteAddr)
	for k, v := range r.Header {
		if k == "Authorization" || k == "Cookie" {
			ev = ev.Str("h_"+strings.ToLower(k), "[REDACTED]")
			continue
		}
		ev = ev.Str("h_"+strings.ToLower(k), strings.Join(v, ", "))
	}
	ev.Msg("MCP call")
}

func refuseForbidden(w http.ResponseWriter) {
	sendJSONRPCError(w, "situational security: forbidden", jsonrpc.CodeInvalidRequest, http.StatusForbidden)
}

// refuseOtherRegion answers a token of another region with that region's URL,
// and reports whether it did. Not a challenge: signing in again here would not
// make it the right URL.
func refuseOtherRegion(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, auth.ErrOtherRegion) {
		return false
	}
	sendJSONRPCError(w, err.Error(), jsonrpc.CodeInvalidRequest, http.StatusForbidden)
	return true
}

// serveWorkspace hands a request whose token was checked to the workspace
// server, once its user is found to still reach the workspace: GET (the push
// stream), POST (messages) and DELETE, through its Streamable HTTP handler.
// noAccess answers a user who no longer does.
func (h *handler) serveWorkspace(w http.ResponseWriter, r *http.Request, workspaceID int64, claims *auth.Claims, noAccess func(http.ResponseWriter)) {
	userID := claims.Subject
	ok, err := h.crud.CheckWorkspaceAccess(r.Context(), workspaceID, userID)
	if err != nil {
		refuseForbidden(w)
		return
	}
	if !ok {
		noAccess(w)
		return
	}

	srv := h.mcpManager.Get(workspaceID, userID)
	zlog.Debug().Int64("workspace_id", workspaceID).Str("user_id", userID).Str("method", r.Method).Msg("MCP streamable handler")
	ctx := context.WithValue(r.Context(), auth.CtxKeyMCPClaims, claims)

	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		// The channel notifications the mcp package does not know about: it
		// rejects them as unsupported methods before any middleware sees them.
		if method, ok := customNotificationMethod(body); ok {
			sessionID := r.Header.Get("Mcp-Session-Id")
			zlog.Debug().Str("session_id", sessionID).Str("method", method).Msg("Handling custom channel notification")
			srv.HandleCustomNotification(ctx, sessionID, body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	srv.Handler().ServeHTTP(w, r.WithContext(ctx))
}

func (h *handler) identifyUser(ctx context.Context, workspaceID int64, tokenStr string) string {
	if tokenStr == "" {
		return ""
	}

	// Only an access token minted for this workspace. Every MCP token is
	// signed with the same secret, so the audience is what tells a workspace's
	// agent apart from another workspace's, the supervisor or a refresh token.
	claims, err := h.tokenSvc.ValidateToken(tokenStr)
	if err != nil {
		return ""
	}
	if !auth.HasAudience(claims, monoflake.ID(workspaceID).String()) || !auth.HasAudience(claims, "access") {
		return ""
	}
	return claims.Subject
}

func (h *handler) oauthProtectedResourceHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		workspaceID := workspaceIDFromParam(r)
		if workspaceID == 0 {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}

		writeProtectedResource(w, oauthIdentityFor(r, workspaceID))
	})
}

// writeProtectedResource answers with id's RFC 9728 metadata.
func writeProtectedResource(w http.ResponseWriter, id oauthIdentity) {
	json.NewEncoder(w).Encode(map[string]interface{}{
		"resource": id.resource,
		// RFC 9728 §2: "authorization_servers" is an ARRAY of issuer
		// identifiers — not metadata document URLs. The client derives the
		// RFC 8414 well-known URL from the issuer itself; handing it the
		// metadata URL made strict clients resolve
		// .../.well-known/oauth-authorization-server/.well-known/oauth-authorization-server.
		"authorization_servers":    []string{id.issuer},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{oauthScope},
	})
}

func (h *handler) oauthMetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		workspaceID := workspaceIDFromParam(r)
		if workspaceID == 0 {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}

		// issuer MUST identify this specific workspace's authorization
		// server (RFC 8414 §3.3: "the issuer value returned MUST be
		// identical to the issuer value... used to construct the URL").
		// Every workspace shares the same baseURL/host in the path-based
		// (non-subdomain) case, so the workspace path segment has to be part
		// of the issuer or every workspace would claim the same identity.
		h.writeServerMetadata(w, oauthIdentityFor(r, workspaceID))
	})
}

// writeServerMetadata answers with id's RFC 8414 metadata.
func (h *handler) writeServerMetadata(w http.ResponseWriter, id oauthIdentity) {
	// The OAuth endpoints hang off the issuer, which already carries the
	// workspace path segment (or is the subdomain root).
	metadata := map[string]interface{}{
		"issuer":                   id.issuer,
		"authorization_endpoint":   id.issuer + "/oauth2/authorize",
		"token_endpoint":           id.issuer + "/oauth2/token",
		"registration_endpoint":    id.issuer + "/oauth2/register",
		"response_types_supported": []string{"code"},
		"scopes_supported":         []string{oauthScope},
		// Deliberately no client_credentials: every token here is bound to
		// a specific user's workspace access, and that grant has no user to
		// bind one to. Clients are also all public (see below), so there
		// would be no secret to authenticate with either — any self-
		// registered client could mint workspace tokens. Headless callers
		// reuse a refresh token obtained once via authorization_code.
		"grant_types_supported": []string{"authorization_code", "refresh_token"},
		// Registered clients are always public (DCR never issues a
		// client_secret); advertise "none" rather than letting clients
		// assume the RFC 8414 default of client_secret_basic.
		"token_endpoint_auth_methods_supported": []string{"none"},
		// See draft-ietf-oauth-client-id-metadata-document §6: a client_id
		// that is itself an https URL is resolved as a client metadata
		// document (oauthAuthorizeHandler's CIMDResolver backs this).
		"client_id_metadata_document_supported": true,
		"code_challenge_methods_supported":      []string{oauthconsent.PKCEMethod},
		"logo_uri":                              h.baseURL + "/agentrq.png",
	}

	importJson := json.NewEncoder(w)
	importJson.Encode(metadata)
}

func (h *handler) oauthAuthorizeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		workspaceID := workspaceIDFromParam(r)

		workspace, err := h.crud.SystemGetWorkspace(r.Context(), workspaceID)
		if err != nil {
			http.Error(w, "workspace not found", http.StatusNotFound)
			return
		}

		// The server strips a workspace host's path prefix on the way in, so
		// the way back leaves it out.
		returnPath := r.URL.Path
		if hosts.IsWorkspaceMCP(r.Host) {
			prefix := "/mcp/" + monoflake.ID(workspaceID).String()
			if strings.HasPrefix(returnPath, prefix) {
				returnPath = strings.TrimPrefix(returnPath, prefix)
				if returnPath == "" {
					returnPath = "/"
				}
			}
		}

		req, codeChallenge, ok := h.authorizeRequest(w, r, returnPath)
		if !ok {
			return
		}

		if monoflake.ID(workspace.UserID).String() != req.UserID {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		// Being signed in is not consent: the person sees who is asking and
		// for what, and the code is issued only when they press Allow.
		workspaceIDBase62 := monoflake.ID(workspaceID).String()
		req.Resource = workspaceIDBase62
		req.Access = consentAccess(consentWorkspaceName(workspace.Name, workspaceIDBase62))
		req.Issue = func(string) (string, error) {
			return h.tokenSvc.CreateOAuthCodeToken(req.UserID, workspaceIDBase62, codeChallenge)
		}
		req.Decided = func(allowed bool, _ string) {
			h.crud.RecordOAuthConsent(r.Context(), entity.RecordOAuthConsentRequest{
				UserID:      workspace.UserID,
				WorkspaceID: workspaceID,
				Allowed:     allowed,
			})
		}
		oauthconsent.Serve(w, r, h.tokenSvc, req)
	})
}

// authorizeRequest checks what an authorize request says about its client, and
// who is signed in, and answers the request itself when that does not hold or
// nobody is: then ok is false. returnPath is where the person comes back to
// after signing in. The caller adds what is being granted.
func (h *handler) authorizeRequest(w http.ResponseWriter, r *http.Request, returnPath string) (req oauthconsent.Request, codeChallenge string, ok bool) {
	// Is the person signed in?
	var userID, email string
	if cookie, err := r.Cookie("at"); err == nil && cookie.Value != "" {
		if claims, err := h.tokenSvc.ValidateSessionToken(cookie.Value); err == nil && claims != nil {
			userID = claims.Subject
			email = claims.Email
		}
	}

	clientID := r.URL.Query().Get("client_id")
	redirectURI := r.URL.Query().Get("redirect_uri")
	state := r.URL.Query().Get("state")

	// Who is asking. A client_id is registered one of two ways: a Client
	// ID Metadata Document URL (draft-ietf-oauth-client-id-metadata-
	// document), or a client_id minted by our own /oauth2/register (RFC
	// 7591 DCR). Either way it carries the redirect_uris it may use.
	var registeredRedirectURIs []string
	client := oauthconsent.Client{ID: clientID}
	switch {
	case clientID != "" && h.cimd.IsClientIDURL(clientID):
		metadata, err := h.cimd.Resolve(r.Context(), clientID)
		if err != nil {
			// The draft requires aborting the authorization request when
			// the client's metadata document can't be fetched/validated.
			zlog.Warn().Err(err).Str("client_id", clientID).Msg("CIMD resolution failed")
			http.Error(w, "invalid_client: could not resolve client_id metadata document", http.StatusBadRequest)
			return oauthconsent.Request{}, "", false
		}
		registeredRedirectURIs = metadata.RedirectURIs
		client.Name, client.Kind = metadata.ClientName, oauthconsent.ClientMetadataDocument
	case clientID != "":
		if claims, err := h.tokenSvc.ValidateClientRegistrationToken(clientID); err == nil {
			registeredRedirectURIs = claims.RedirectURIs
			client.Name, client.Kind = claims.ClientName, oauthconsent.ClientRegistered
		}
	}

	// Bind the redirect_uri to what the client registered (RFC 6749
	// §3.1.2.3) before anything else, so a bad one is refused before the
	// person is sent through a login for nothing.
	redirectURI, err := oauthconsent.CheckRedirectURI(redirectURI, registeredRedirectURIs, h.baseURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return oauthconsent.Request{}, "", false
	}

	codeChallenge = r.URL.Query().Get("code_challenge")
	if err := oauthconsent.CheckCodeChallenge(codeChallenge, r.URL.Query().Get("code_challenge_method")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return oauthconsent.Request{}, "", false
	}

	if userID == "" {
		// Not signed in: to the login page, then back here.
		returnQuery := ""
		if r.URL.RawQuery != "" {
			returnQuery = "?" + r.URL.RawQuery
		}

		returnURL := hosts.ReturnURL(requestOrigin(r), h.baseURL, r.Host, returnPath+returnQuery)
		http.Redirect(w, r, oauthconsent.LoginURL(h.baseURL, returnURL), http.StatusFound)
		return oauthconsent.Request{}, "", false
	}

	return oauthconsent.Request{
		UserID:                 userID,
		Email:                  email,
		Client:                 client,
		RedirectURI:            redirectURI,
		RegisteredRedirectURIs: registeredRedirectURIs,
		BaseURL:                h.baseURL,
		State:                  state,
	}, codeChallenge, true
}

// consentAccess says what an app allowed in workspace will be able to do.
func consentAccess(workspace string) string {
	return "Work as the agent of " + workspace + ": create and update its tasks, message you, change its memory and skills, and use the websites you shared with it."
}

// consentWorkspaceName names the workspace on the consent page. Its name is
// shown only if it passes the same check as a client's: a supervisor agent
// can name workspaces, so the name could otherwise be made to mislead. One
// that fails, or is empty, is named by its ID.
func consentWorkspaceName(name, workspaceIDBase62 string) string {
	if valid := displayName(name, ""); valid != "" {
		return "the workspace “" + valid + "”"
	}
	return "workspace " + workspaceIDBase62
}

// oauthTokenHandler redeems a code or a refresh token for the workspace it was
// issued for, whatever else the request says. bound is the workspace the URL
// names, which the token must be for; nil on the static URL, which names none.
func (h *handler) oauthTokenHandler(bound func(*http.Request) int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// RFC 6749 §5.1: token responses MUST NOT be cached.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")

		err := r.ParseForm()
		if err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}

		grantType := r.Form.Get("grant_type")

		var tokenStr string
		switch grantType {
		case "authorization_code":
			tokenStr = r.Form.Get("code")
		case "refresh_token":
			tokenStr = r.Form.Get("refresh_token")
		default:
			http.Error(w, `{"error": "unsupported_grant_type"}`, http.StatusBadRequest)
			return
		}

		claims, err := h.tokenSvc.ValidateToken(tokenStr)
		if errors.Is(err, auth.ErrOtherRegion) {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": err.Error()})
			return
		}
		if err != nil || claims == nil {
			http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
			return
		}

		if grantType == "authorization_code" {
			hasAuthCode := false
			for _, aud := range claims.Audience {
				if aud == "authorization_code" {
					hasAuthCode = true
					break
				}
			}
			if !hasAuthCode {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
			if !oauthconsent.CodeVerifierMatches(claims.CodeChallenge, r.Form.Get("code_verifier")) {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		if grantType == "refresh_token" {
			hasRefresh := false
			for _, aud := range claims.Audience {
				if aud == "refresh" {
					hasRefresh = true
					break
				}
			}
			if !hasRefresh {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		// A supervisor's token names no workspace, so it is refused here.
		userID := claims.Subject
		workspaceIDBase62, err := auth.WorkspaceOf(claims)
		if err != nil || bound != nil && monoflake.ID(bound(r)).String() != workspaceIDBase62 {
			http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
			return
		}

		// A grant for a workspace the person no longer has is over: the
		// client signs in again, rather than renew a token that opens nothing.
		allowed, err := h.crud.CheckWorkspaceAccess(r.Context(), monoflake.IDFromBase62(workspaceIDBase62).Int64(), userID)
		if err != nil {
			http.Error(w, `{"error": "server_error"}`, http.StatusInternalServerError)
			return
		}
		if !allowed {
			http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
			return
		}

		// RFC 6749 §4.1.2: a code is used once. Last, so that a request refused
		// above does not spend it.
		if grantType == "authorization_code" {
			first, err := h.crud.RedeemOAuthCode(r.Context(), claims.ID)
			if err != nil {
				http.Error(w, `{"error": "server_error"}`, http.StatusInternalServerError)
				return
			}
			if !first {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		accessToken, err := h.tokenSvc.CreateMCPToken(userID, workspaceIDBase62, "access")
		if err != nil {
			http.Error(w, `{"error": "server_error"}`, http.StatusInternalServerError)
			return
		}

		// The refresh token can just be the same token format for our stateless needs
		refreshToken, err := h.tokenSvc.CreateMCPToken(userID, workspaceIDBase62, "refresh")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token":  accessToken,
			"refresh_token": refreshToken,
			"token_type":    "bearer",
			"scope":         oauthScope,
			"expires_in":    2592000, // 30 days
		})
	})
}
