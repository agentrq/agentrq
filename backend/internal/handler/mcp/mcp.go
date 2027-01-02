// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mcp serves the workspaces' MCP endpoint, one URL for all of them, and
// its OAuth endpoints on the stdlib mux.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"

	"github.com/agentrq/agentrq/backend/addon"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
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
	// Authz asks the add-on that decides what a signed-in person may do;
	// nil without one.
	Authz *authz.Checker
	// Authn says who a session stands for; nil, the server's own check of
	// TokenSvc's tokens.
	Authn auth.Authenticator
	// CIMD resolves Client ID Metadata Document URLs. Optional: a default
	// network-backed resolver is used when nil.
	CIMD    auth.CIMDResolver
	BaseURL string
	// CoreMCPHosts are the hosts CoreMCP answers on at every path not
	// registered there by name; none on a local domain.
	CoreMCPHosts []string
	// Deployment decides the scheme of the URLs the OAuth metadata names at
	// the deployment's own hosts.
	Deployment hosts.Deployment
	Mux        *http.ServeMux
	// Closed are the closed accounts, which let no app in; nil, none.
	Closed oauthconsent.Closed
	// Apps lets apps use the REST API as a person; nil lets none.
	Apps *addon.Apps
}

type Handler interface{}

type handler struct {
	apps       *addon.Apps
	closed     oauthconsent.Closed
	mcpManager *mcpctrl.Manager
	crud       crud.Controller
	tokenSvc   auth.TokenService
	authn      auth.Authenticator
	authz      *authz.Checker
	cimd       auth.CIMDResolver
	baseURL    string
	deployment hosts.Deployment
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
		authn:      p.Authn,
		authz:      p.Authz,
		cimd:       cimd,
		closed:     p.Closed,
		apps:       p.Apps,
		baseURL:    p.BaseURL,
		deployment: p.Deployment,
	}

	h.mountStatic(p.Mux, p.CoreMCPHosts)
	h.mountStaticOAuth(p.Mux, p.CoreMCPHosts)
	h.mountAPIOAuth(p.Mux)
	mountGone(p.Mux, p.CoreMCPHosts)

	return h, nil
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

// oauthIdentity holds the URLs that identify the OAuth resource and its
// authorization server. Every handler derives them in staticIdentity, so the
// issuer one metadata document publishes can never drift from the one the
// other points clients at.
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
func (h *handler) requestOrigin(r *http.Request) string {
	return h.deployment.Origin(r.Host, r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https")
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

		body, ok := requestbody.Read(w, r)
		if !ok {
			return
		}
		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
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

// logCall logs an MCP call with the headers a log may hold.
func logCall(r *http.Request) {
	ev := zlog.Debug().Str("method", r.Method).Str("path", svclog.Path(r.URL.Path)).Str("remote", r.RemoteAddr)
	svclog.Headers(ev, r.Header).Msg("MCP call")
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
func (h *handler) serveWorkspace(w http.ResponseWriter, r *http.Request, workspaceID int64, claims *auth.Claims, body []byte) {
	userID := claims.Subject
	check := r.Context()
	if isPingAnswer(body) {
		// The server waits only so long for it: a database that hangs must not
		// cost the agent its stream.
		var cancel context.CancelFunc
		check, cancel = context.WithTimeout(check, pingCheckTimeout)
		defer cancel()
	}
	ok, err := h.crud.CheckWorkspaceAccess(check, workspaceID, userID)
	if err != nil {
		if !h.serveUnchecked(w, r, workspaceID, claims, body) {
			// Nobody was refused: a client that is stops trying.
			status, msg := mapper.FromErrorToStatus(err)
			sendJSONRPCError(w, msg, jsonrpc.CodeInternalError, status)
		}
		return
	}
	if !ok {
		// A challenge: signing in again lets the person choose another
		// workspace.
		challengeUnauthorized(w, h.staticIdentity(r), msgWorkspaceGone)
		return
	}

	srv := h.mcpManager.Get(workspaceID, userID)
	zlog.Debug().Int64("workspace_id", workspaceID).Str("user_id", userID).Str("method", r.Method).Msg("MCP streamable handler")
	ctx := agentContext(r, claims)
	// A member's is watched: the push stream stays open, and a call may wait an
	// hour for a person's answer.
	ctx, stop := auth.WhileMember(ctx, h.tokenSvc, claims)
	defer stop()

	if r.Method == http.MethodPost {
		// The channel notifications the mcp package does not know about: it
		// rejects them as unsupported methods before any middleware sees them.
		if method, ok := customNotificationMethod(body); ok {
			sessionID := r.Header.Get("Mcp-Session-Id")
			zlog.Debug().Str("session_id", svclog.Mark(sessionID)).Str("method", method).Msg("Handling custom channel notification")
			srv.HandleCustomNotification(ctx, sessionID, body)
			if sessionID == "" || srv.Reopened(ctx, sessionID) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				return
			}
			// Asked all the same, and told 404 below as any other POST: told OK,
			// its agent would wait on a closed session for an answer.
		}
	}
	srv.Handler().ServeHTTP(w, r.WithContext(ctx))
}

// agentContext is the context a request of a token's agent is served in: every
// write it makes is audited as the agent's, for the token's user.
func agentContext(r *http.Request, claims *auth.Claims) context.Context {
	ctx := context.WithValue(r.Context(), auth.CtxKeyMCPClaims, claims)
	ctx = entity.WithTokensPerson(ctx, claims.Member, claims.Subject, claims.ByHand)
	return audit.ContextWithClient(ctx, audit.ClientFromRequest(r, audit.ActorAgent, audit.RequestSourceMCP, claims.Subject))
}

// pingCheckTimeout is how long the access check of an answer to a ping may
// take, less than a client has to answer one. A test may shorten it.
var pingCheckTimeout = 2 * time.Second

// serveUnchecked serves the two things a connected agent may send while the
// access check cannot be made, and reports whether this was one. A permission
// request is refused, as an agent sends it once and would wait for ever. An answer to the server's ping goes through: refused, the
// server closes the agent's stream, and it does not come back to hear the answer.
func (h *handler) serveUnchecked(w http.ResponseWriter, r *http.Request, workspaceID int64, claims *auth.Claims, body []byte) bool {
	srv := h.mcpManager.Running(workspaceID)
	sessionID := r.Header.Get("Mcp-Session-Id")
	if srv == nil || r.Method != http.MethodPost || !srv.Connected(sessionID) {
		return false
	}
	if isPingAnswer(body) {
		srv.Handler().ServeHTTP(w, r.WithContext(agentContext(r, claims)))
		return true
	}
	taken := srv.RefuseUnchecked(agentContext(r, claims), sessionID, body)
	if taken {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
	}
	return taken
}

// isPingAnswer reports whether a message is an answer to a ping: an id and an
// empty result, which is nothing to act on.
func isPingAnswer(body []byte) bool {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result map[string]any  `json:"result"`
	}
	return json.Unmarshal(body, &msg) == nil && len(msg.ID) > 0 && msg.Method == "" &&
		msg.Result != nil && len(msg.Result) == 0
}

// writeProtectedResource answers with id's RFC 9728 metadata.
func writeProtectedResource(w http.ResponseWriter, id oauthIdentity, scopes ...string) {
	json.NewEncoder(w).Encode(map[string]interface{}{
		"resource": id.resource,
		// RFC 9728 §2: "authorization_servers" is an ARRAY of issuer
		// identifiers — not metadata document URLs. The client derives the
		// RFC 8414 well-known URL from the issuer itself; handing it the
		// metadata URL made strict clients resolve
		// .../.well-known/oauth-authorization-server/.well-known/oauth-authorization-server.
		"authorization_servers":    []string{id.issuer},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         scopes,
	})
}

// writeServerMetadata answers with id's RFC 8414 metadata.
func (h *handler) writeServerMetadata(w http.ResponseWriter, id oauthIdentity, scopes ...string) {
	// The OAuth endpoints hang off the issuer, which carries the path.
	metadata := map[string]interface{}{
		"issuer":                   id.issuer,
		"authorization_endpoint":   id.issuer + "/oauth2/authorize",
		"token_endpoint":           id.issuer + "/oauth2/token",
		"registration_endpoint":    id.issuer + "/oauth2/register",
		"response_types_supported": []string{"code"},
		"scopes_supported":         scopes,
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
		// document (authorizeRequest's CIMDResolver backs this).
		"client_id_metadata_document_supported": true,
		"code_challenge_methods_supported":      []string{oauthconsent.PKCEMethod},
		"logo_uri":                              h.baseURL + "/agentrq.png",
	}

	importJson := json.NewEncoder(w)
	importJson.Encode(metadata)
}

// authorizeRequest checks what an authorize request says about its client, and
// who is signed in, and answers the request itself when that does not hold or
// nobody is: then ok is false. The caller adds what is being granted.
func (h *handler) authorizeRequest(w http.ResponseWriter, r *http.Request) (req oauthconsent.Request, codeChallenge string, who auth.Identity, ok bool) {
	// Is the person signed in?
	var personID, accountID, email string
	if token := auth.SessionCookie(h.tokenSvc, auth.CookieValues(r, "at")); token != "" {
		signedIn, err := auth.AuthenticatorOr(h.authn, h.tokenSvc).Authenticate(r.Context(), token)
		if errors.Is(err, auth.ErrUnavailable) {
			http.Error(w, auth.ErrUnavailable.Error(), http.StatusServiceUnavailable)
			return oauthconsent.Request{}, "", auth.Identity{}, false
		}
		if reason := auth.AccountRefused(err); reason != "" {
			http.Error(w, reason, http.StatusForbidden)
			return oauthconsent.Request{}, "", auth.Identity{}, false
		}
		if err == nil {
			who = signedIn
			personID, accountID = who.PersonID, who.AccountID()
			email = who.Email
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
		metadata, err := h.cimd.Resolve(r.Context(), clientID, clientip.FromRequest(r))
		if err != nil {
			// The draft requires aborting the authorization request when
			// the client's metadata document can't be fetched/validated.
			zlog.Warn().Err(err).Str("client_id", clientID).Msg("CIMD resolution failed")
			if errors.Is(err, auth.ErrCIMDBusy) {
				w.Header().Set("Retry-After", "5")
				http.Error(w, "temporarily_unavailable: the server is busy checking other clients, try again in a moment", http.StatusServiceUnavailable)
				return oauthconsent.Request{}, "", auth.Identity{}, false
			}
			http.Error(w, "invalid_client: could not resolve client_id metadata document", http.StatusBadRequest)
			return oauthconsent.Request{}, "", auth.Identity{}, false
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
		return oauthconsent.Request{}, "", auth.Identity{}, false
	}

	codeChallenge = r.URL.Query().Get("code_challenge")
	if err := oauthconsent.CheckCodeChallenge(codeChallenge, r.URL.Query().Get("code_challenge_method")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return oauthconsent.Request{}, "", auth.Identity{}, false
	}

	if personID == "" {
		// Not signed in: to the login page, then back here.
		returnQuery := ""
		if r.URL.RawQuery != "" {
			returnQuery = "?" + r.URL.RawQuery
		}

		returnURL := hosts.ReturnURL(h.requestOrigin(r), h.baseURL, r.Host, r.URL.Path+returnQuery)
		http.Redirect(w, r, oauthconsent.LoginURL(h.baseURL, returnURL), http.StatusFound)
		return oauthconsent.Request{}, "", auth.Identity{}, false
	}
	if oauthconsent.Refused(w, h.closed, accountID) {
		return oauthconsent.Request{}, "", auth.Identity{}, false
	}

	return oauthconsent.Request{
		PersonID:               personID,
		AccountID:              accountID,
		OrganizationName:       who.OrganizationName,
		Email:                  email,
		Client:                 client,
		RedirectURI:            redirectURI,
		RegisteredRedirectURIs: registeredRedirectURIs,
		BaseURL:                h.baseURL,
		State:                  state,
	}, codeChallenge, who, true
}

// consentAccess says what an app allowed in workspace will be able to do.
func consentAccess(workspace string) string {
	return "Work as the agent of " + workspace + ": create and update its tasks, send messages in them, change its memory and skills, and use the websites shared with it."
}

// oauthTokenHandler redeems a code or a refresh token for the workspace it was
// issued for, whatever else the request says.
func (h *handler) oauthTokenHandler() http.Handler {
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
			audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceMCP, "unsupported_grant_type").Msg("OAuth token refused")
			http.Error(w, `{"error": "unsupported_grant_type"}`, http.StatusBadRequest)
			return
		}
		// refused audits a refusal; the grant type is one of the two above,
		// never the client's own text.
		refused := func(reason, userID string) {
			e := audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceMCP, reason).Str("grant_type", grantType)
			if userID != "" {
				e = e.Str("user_id", userID)
			}
			e.Msg("OAuth token refused")
		}

		claims, err := h.tokenSvc.ValidateAgentToken(r.Context(), tokenStr)
		// Nobody was refused: the client asks again.
		if errors.Is(err, auth.ErrUnavailable) {
			http.Error(w, `{"error": "temporarily_unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, auth.ErrOtherRegion) {
			refused("other_region", "")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": err.Error()})
			return
		}
		if err != nil || claims == nil {
			refused("invalid_token", "")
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
				refused("wrong_audience", claims.Subject)
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
			if !oauthconsent.CodeVerifierMatches(claims.CodeChallenge, r.Form.Get("code_verifier")) {
				refused("pkce_mismatch", claims.Subject)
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
				refused("wrong_audience", claims.Subject)
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		// A supervisor's token names no workspace, so it is refused here.
		userID := claims.Subject
		workspaceIDBase62, err := auth.WorkspaceOf(claims)
		if err != nil {
			refused("no_workspace", userID)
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
			refused("workspace_access_revoked", userID)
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
				refused("code_reused", userID)
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		accessToken, err := h.tokenSvc.CreateMCPToken(userID, auth.Member(claims.Member), workspaceIDBase62, "access")
		if err != nil {
			http.Error(w, `{"error": "server_error"}`, http.StatusInternalServerError)
			return
		}

		// The refresh token can just be the same token format for our stateless needs
		refreshToken, err := h.tokenSvc.CreateMCPToken(userID, auth.Member(claims.Member), workspaceIDBase62, "refresh")

		audit.RequestSuccess(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceMCP).Str("grant_type", grantType).
			Str("user_id", userID).Str("workspace_id", workspaceIDBase62).Msg("OAuth token issued")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token":  accessToken,
			"refresh_token": refreshToken,
			"token_type":    "bearer",
			"scope":         oauthScope,
			"expires_in":    2592000, // 30 days
		})
	})
}
