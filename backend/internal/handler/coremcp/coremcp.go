// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/authmd"
	"github.com/agentrq/agentrq/backend/internal/handler/authzanswer"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	mcpsvc "github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// ClosedAccounts is what the server and its consent page ask of the closed
// accounts.
type ClosedAccounts interface {
	mcpevent.Closing
	oauthconsent.Closed
	Watch(ctx context.Context, userID int64) <-chan struct{}
}

type Params struct {
	Crud crud.Controller
	// Pano is the Pano the supervisor reads and writes; Crud's when nil.
	Pano crud.PanoController
	// ForkMerger merges a fork back, stopping its agent first.
	ForkMerger ForkMerger
	// Launcher starts and stops a workspace's agent on a machine, as the
	// web launch form does.
	Launcher AgentLauncher
	// Agents says whether an agent is attached to a workspace, and its model.
	Agents AgentPresence
	// Terminals is what agents' terminals showed; nil shows none.
	Terminals TerminalTexts
	// Notifier sends a follow-up to an agent working on its task.
	Notifier TaskNotifier
	// Servers are the workspaces' running MCP servers, told of a rename.
	Servers  WorkspaceServers
	TokenSvc auth.TokenService
	// Authz asks the add-on that decides what a signed-in person may do;
	// nil without one.
	Authz *authz.Checker
	// Authn says who a session stands for; nil, the server's own check of
	// TokenSvc's tokens.
	Authn auth.Authenticator
	// CIMD resolves Client ID Metadata Document URLs. Optional: a default
	// network-backed resolver is used when nil.
	CIMD auth.CIMDResolver
	// Deployment is where the server is served.
	Deployment hosts.Deployment
	Mux        *http.ServeMux
	PubSub     pubsub.Service
	// Public is the web build the static handler serves, for its robots.txt
	// on the mcp. host.
	Public fs.FS
	// OpenAIAppsChallenge is OpenAI's domain verification token for a plugin
	// submission; empty serves none.
	OpenAIAppsChallenge string
	// TaskListeners hears of the task changes the supervisor listens to.
	// Optional: the server keeps its own when nil.
	TaskListeners *TaskListeners
	// AddOns are what the add-ons that are on add to the server.
	AddOns AddOns
	// Closed are the closed accounts, whose apps are refused; nil, none.
	Closed ClosedAccounts
}

type Handler interface{}

type handler struct {
	closed        oauthconsent.Closed
	coremcpServer *WorkspaceServer
	crud          crud.Controller
	tokenSvc      auth.TokenService
	authn         auth.Authenticator
	authz         *authz.Checker
	cimd          auth.CIMDResolver
	baseURL       string
	// deployment says which hosts answer MCP at every path, where the OAuth
	// endpoints are at the root.
	deployment hosts.Deployment
	// addOns are the server's, whose tools the setup page lists.
	addOns AddOns
}

// isLocalOrigin reports whether origin is a page on this machine: http or
// https at localhost or 127.0.0.1, on any port. [::1] is not one, as the
// server does not answer there by default either (hosts.Classify).
func isLocalOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "127.0.0.1"
}

func corsWrapper(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The answer names the origin, so a cache keeps one for each.
		w.Header().Add("Vary", "Origin")
		if origin := r.Header.Get("Origin"); isLocalOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}

		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Mcp-Session-Id, Mcp-Protocol-Version, Authorization")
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

	srv := newServer(p.Crud, p.Deployment.AppURL(), p.PubSub, cmp.Or(p.TaskListeners, NewTaskListeners()), p.AddOns)
	srv.setClosed(p.Closed)
	srv.forks = p.ForkMerger
	srv.launcher = p.Launcher
	srv.agents = p.Agents
	srv.terminals = p.Terminals
	srv.notifier = p.Notifier
	srv.servers = p.Servers
	srv.workspaceMCPURL = p.Deployment.WorkspaceMCPURL()
	if p.Pano != nil {
		srv.pano = p.Pano
	}
	h := &handler{
		coremcpServer: srv,
		crud:          p.Crud,
		tokenSvc:      p.TokenSvc,
		authn:         p.Authn,
		authz:         p.Authz,
		cimd:          cimd,
		closed:        p.Closed,
		baseURL:       p.Deployment.AppURL(),
		deployment:    p.Deployment,
		addOns:        p.AddOns,
	}

	p.Mux.Handle("/mcp", corsWrapper(h.streamableHandler()))

	// Localhost distinct paths
	p.Mux.Handle("/.well-known/oauth-authorization-server", corsWrapper(h.oauthMetadataHandler()))
	p.Mux.Handle("/mcp/.well-known/oauth-authorization-server", corsWrapper(h.oauthMetadataHandler()))
	p.Mux.Handle("/.well-known/oauth-protected-resource", corsWrapper(h.oauthProtectedResourceHandler()))
	p.Mux.Handle("/.well-known/oauth-protected-resource/mcp", corsWrapper(h.oauthProtectedResourceHandler()))
	p.Mux.Handle("/mcp/oauth2/authorize", h.oauthAuthorizeHandler())
	p.Mux.Handle("/mcp/oauth2/token", corsWrapper(h.oauthTokenHandler()))
	p.Mux.Handle("/mcp/oauth2/register", corsWrapper(h.oauthRegisterHandler()))
	// Covers the workspace servers too; it lives here because the mcp. host
	// below answers every other path with this server's endpoint.
	authMD := authmd.Handler(p.Deployment.AppURL())
	p.Mux.Handle("/auth.md", authMD)
	manifest := manifestHandler(p.Deployment.CoreMCPURL())
	p.Mux.Handle(manifestPath, manifest)
	openAIChallenge := openAIChallengeHandler(p.OpenAIAppsChallenge)
	p.Mux.Handle(openAIChallengePath, openAIChallenge)

	// Host-based distinct paths
	for _, hostPattern := range p.Deployment.CoreMCPHosts() {
		p.Mux.Handle(hostPattern+"/", corsWrapper(h.streamableHandler()))
		p.Mux.Handle(hostPattern+"/.well-known/oauth-authorization-server", corsWrapper(h.oauthMetadataHandler()))
		p.Mux.Handle(hostPattern+"/.well-known/oauth-protected-resource", corsWrapper(h.oauthProtectedResourceHandler()))
		p.Mux.Handle(hostPattern+"/.well-known/oauth-protected-resource/mcp", corsWrapper(h.oauthProtectedResourceHandler()))
		p.Mux.Handle(hostPattern+"/oauth2/authorize", h.oauthAuthorizeHandler())
		p.Mux.Handle(hostPattern+"/oauth2/token", corsWrapper(h.oauthTokenHandler()))
		p.Mux.Handle(hostPattern+"/oauth2/register", corsWrapper(h.oauthRegisterHandler()))
		p.Mux.Handle(hostPattern+"/auth.md", authMD)
		p.Mux.Handle(hostPattern+manifestPath, manifest)
		p.Mux.Handle(hostPattern+openAIChallengePath, openAIChallenge)
		// Every other path on this host is the MCP endpoint, which would
		// answer robots.txt with a 401.
		p.Mux.Handle(hostPattern+"/robots.txt", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, p.Public, "robots.txt")
		}))
	}

	return h, nil
}

// getTokenVal picks the credential a request is presenting.
//
// The Authorization header comes before the `at` cookie, and the order is the
// whole point: a client that sets the header is naming the credential it means
// to use, while the cookie merely rides along with anything a signed-in browser
// session sends. Reading the cookie first meant a request carrying a perfectly
// good coremcp Bearer token was judged on its session cookie instead — and
// since a session cookie is minted with the "actor:human" audience and never
// "coremcp", it fails the audience check below and the call is refused. That is
// what the desktop app hit: its fetch is session-aware, so the cookie shadowed
// the token it had just been granted.
//
// The cookie is still read last, for a signed-in browser that sends no header.
func getTokenVal(r *http.Request, tokens auth.TokenService) string {
	if token := r.URL.Query().Get("token"); token != "" {
		return token
	}
	authHeader := r.Header.Get("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}
	// Checked as the caller checks what this answers, with the MCP secret.
	return auth.OwnCookie(auth.CookieValues(r, "at"), func(token string) (*auth.Claims, error) { return tokens.ValidateToken(token) })
}

// oauthIdentity holds the URLs identifying the core MCP resource and its
// authorization server. Both metadata handlers derive them here so the issuer
// one publishes can never drift from the one the other points clients at.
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

func (h *handler) oauthIdentityFor(r *http.Request) oauthIdentity {
	baseURL := h.requestOrigin(r)

	// The authorization server is the origin, so its RFC 8414 well-known URL
	// needs no path segment.
	return oauthIdentity{
		baseURL:  baseURL,
		issuer:   baseURL,
		resource: baseURL + "/mcp",
		prmURL:   baseURL + "/.well-known/oauth-protected-resource/mcp",
	}
}

// oauthScope is everything the supervisor MCP server offers, and
// oauthScopeReadOnly its reads alone. The person chooses between them on the
// consent page, so a scope asked for only sets the choice the page opens with:
// it is never refused, and the token response says which was granted (RFC
// 6749 §3.3). Refusing others would break clients that send a default scope
// such as openid or offline_access without reading ours.
const (
	oauthScope         = "supervisor-mcp"
	oauthScopeReadOnly = "supervisor-mcp:read"
)

// requestedLevel is the level a request's scope asks for: read only when it
// names that scope and not the whole server's, else the page's own first
// choice. A client that knows nothing of our scopes asks for every one in
// scopes_supported, and that is not a request for read only.
func requestedLevel(scope string) string {
	scopes := strings.Fields(scope)
	if slices.Contains(scopes, oauthScopeReadOnly) && !slices.Contains(scopes, oauthScope) {
		return levelReadOnly
	}
	return ""
}

// A supervisor token names its resource as one of its audiences: the
// supervisor, or the supervisor read only. The read-only one is a resource of
// its own, rather than a mark beside "coremcp", so a check that knows nothing of
// it refuses the token instead of granting it everything; and its ':' keeps it
// from ever reading as a base62 workspace ID.
const (
	resourceSupervisor         = auth.SupervisorResource
	resourceSupervisorReadOnly = auth.SupervisorResourceReadOnly
)

// The kinds of access the consent page offers, read and write first: it is
// what connecting has always granted, so it is chosen unless the person
// picks the other.
const (
	levelReadWrite = "rw"
	levelReadOnly  = "ro"
)

var supervisorLevels = []oauthconsent.Level{
	{Value: levelReadWrite, Label: "Read and write", Access: "Act as the supervisor of every workspace on this account: create, change and fork workspaces, and read, create, change and delete their tasks."},
	{Value: levelReadOnly, Label: "Read only", Access: "See every workspace on this account, with its tasks, messages, memory, skills, events, workflows, machines and Pano docs, but change nothing."},
}

// levelResource is the resource a code is issued for at level.
func levelResource(level string) string {
	if level == levelReadOnly {
		return resourceSupervisorReadOnly
	}
	return resourceSupervisor
}

// resourceScope is the scope a token for resource grants.
func resourceScope(resource string) string {
	if resource == resourceSupervisorReadOnly {
		return oauthScopeReadOnly
	}
	return oauthScope
}

// supervisorResource is the supervisor resource among a token's audiences, ""
// when there is none.
func supervisorResource(audience []string) string {
	for _, aud := range audience {
		if aud == resourceSupervisor || aud == resourceSupervisorReadOnly {
			return aud
		}
	}
	return ""
}

// clockSkew allows for the instance that minted a token running its clock
// ahead of this one.
const clockSkew = time.Minute

// outlivesTTL reports whether a token expires later than one minted now with
// ttl would: one signed before the supervisor's lifetimes were shortened, or
// one with no expiry at all.
func outlivesTTL(claims *auth.Claims, ttl time.Duration) bool {
	return claims.ExpiresAt == nil || time.Until(claims.ExpiresAt.Time) > ttl+clockSkew
}

// challengeUnauthorized writes the RFC 9728 §5.1 challenge that tells an
// unauthenticated client exactly where to find our metadata, instead of making
// it guess well-known paths.
func (h *handler) challengeUnauthorized(w http.ResponseWriter, r *http.Request, message string) {
	id := h.oauthIdentityFor(r)
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(
		`Bearer realm=%q, resource_metadata=%q, scope=%q`, id.resource, id.prmURL, oauthScope))
	sendJSONRPCError(w, message, -32000, http.StatusUnauthorized)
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

func (h *handler) streamableHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ev := zlog.Debug().Str("method", r.Method).Str("path", svclog.Path(r.URL.Path)).Str("remote", r.RemoteAddr)
		svclog.Headers(ev, r.Header).Msg("CoreMCP call")

		if wantsSetupPage(r) {
			h.serveSetupPage(w, r)
			return
		}

		queryToken := getTokenVal(r, h.tokenSvc)
		if queryToken == "" {
			h.challengeUnauthorized(w, r, "unauthorized")
			return
		}

		claims, err := h.tokenSvc.ValidateAgentToken(r.Context(), queryToken)
		// Not a challenge: nobody was refused.
		if errors.Is(err, auth.ErrUnavailable) {
			sendJSONRPCError(w, msgTokenUnchecked, jsonrpc.CodeInternalError, http.StatusServiceUnavailable)
			return
		}
		// Not a challenge: signing in again here would not make it the right
		// URL.
		if errors.Is(err, auth.ErrOtherRegion) {
			sendJSONRPCError(w, err.Error(), -32000, http.StatusForbidden)
			return
		}
		if err != nil || claims == nil {
			h.challengeUnauthorized(w, r, "unauthorized")
			return
		}

		// Ensure it's a valid coremcp access token
		resource := supervisorResource(claims.Audience)
		hasRestricted := false
		for _, aud := range claims.Audience {
			if aud == "refresh" || aud == "authorization_code" {
				hasRestricted = true
			}
		}

		ttl := auth.SupervisorAccessTokenTTL
		launch := auth.HasAudience(claims, auth.SupervisorLaunchToken)
		if launch {
			ttl = auth.SupervisorLaunchTokenTTL
		}
		if resource == "" || hasRestricted || claims.Subject == "" || outlivesTTL(claims, ttl) {
			h.challengeUnauthorized(w, r, "unauthorized")
			return
		}

		userID := claims.Subject
		ctx := context.WithValue(r.Context(), "user_id", userID)
		// A launch token is worth what its workspace is now, looked up at every
		// call as a workspace token's is: nothing once that is merged, deleted,
		// given another id, or no longer the supervisor or a fork of it.
		if launch {
			id := monoflake.IDFromBase62(auth.LaunchWorkspaceID(claims)).Int64()
			ok, err := h.crud.IsSupervisorWorkspace(ctx, id, userID)
			if err != nil {
				// Not a challenge, which would have the agent sign in again
				// over a database that is only away.
				zlog.Error().Err(err).Msg("could not look up a launch token's workspace")
				sendJSONRPCError(w, msgTokenUnchecked, jsonrpc.CodeInternalError, http.StatusServiceUnavailable)
				return
			}
			if !ok {
				h.challengeUnauthorized(w, r, "unauthorized")
				return
			}
			ctx = entity.WithCallingSupervisor(ctx, id)
			// Its token names nobody: what it makes is work of its task's people.
			ctx = entity.WithAgentAt(ctx, id, 0, 0)
		}
		// A member's listen stays open, so it is watched.
		ctx, stop := auth.WhileMember(ctx, h.tokenSvc, claims)
		defer stop()
		ctx = context.WithValue(ctx, auth.CtxKeyMCPClaims, claims)
		ctx = entity.WithTokensPerson(ctx, claims.Member, claims.Subject, claims.ByHand)
		ctx = entity.WithAccountServer(ctx)
		// Every write a tool makes is audited as the supervisor's agent's.
		ctx = audit.ContextWithClient(ctx, audit.ClientFromRequest(r, audit.ActorAgent, audit.RequestSourceCoreMCP, userID))
		if resource == resourceSupervisorReadOnly {
			ctx = mcpevent.WithReadOnly(ctx)
		}

		zlog.Debug().Str("user_id", userID).Str("method", r.Method).Msg("CoreMCP streamable handler")

		if r.Method == http.MethodPost {
			held, ok := requestbody.ReadFiles(w, r)
			if !ok {
				return
			}
			defer held.Close()
			body, leave, err := held.Turn(r.Context())
			if err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			defer leave()
			r.Body = mcpsvc.HeldBody(body)
		}

		h.coremcpServer.Handler().ServeHTTP(w, r.WithContext(ctx))
	})
}

// msgTokenUnchecked answers a call whose token could not be checked.
const msgTokenUnchecked = "could not check this token just now: try again"

func (h *handler) oauthMetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := h.oauthIdentityFor(r)
		baseURL := id.baseURL

		// On an MCP host the endpoints are at the root.
		pathPrefix := "/mcp"
		if h.deployment.IsMCPHost(r.Host) {
			pathPrefix = ""
		}

		authEndpoint := baseURL + pathPrefix + "/oauth2/authorize"
		tokenEndpoint := baseURL + pathPrefix + "/oauth2/token"
		regEndpoint := baseURL + pathPrefix + "/oauth2/register"

		metadata := map[string]interface{}{
			"issuer":                   id.issuer,
			"authorization_endpoint":   authEndpoint,
			"token_endpoint":           tokenEndpoint,
			"registration_endpoint":    regEndpoint,
			"response_types_supported": []string{"code"},
			"scopes_supported":         []string{oauthScope, oauthScopeReadOnly},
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

		json.NewEncoder(w).Encode(metadata)
	})
}

func (h *handler) oauthProtectedResourceHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := h.oauthIdentityFor(r)

		json.NewEncoder(w).Encode(map[string]interface{}{
			"resource": id.resource,
			// RFC 9728 §2: "authorization_servers" is an ARRAY of issuer
			// identifiers — not metadata document URLs. The client derives the
			// RFC 8414 well-known URL from the issuer itself; handing it the
			// metadata URL made strict clients resolve
			// .../.well-known/oauth-authorization-server/.well-known/oauth-authorization-server.
			"authorization_servers":    []string{id.issuer},
			"bearer_methods_supported": []string{"header"},
			"scopes_supported":         []string{oauthScope, oauthScopeReadOnly},
		})
	})
}

// scopeSupervisorToken is what allowing an app into the account is asked as.
const scopeSupervisorToken = "supervisor_token:create"

func (h *handler) oauthAuthorizeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var personID, accountID, email string
		var who auth.Identity
		if token := auth.SessionCookie(h.tokenSvc, auth.CookieValues(r, "at")); token != "" {
			signedIn, err := auth.AuthenticatorOr(h.authn, h.tokenSvc).Authenticate(r.Context(), token)
			if errors.Is(err, auth.ErrUnavailable) {
				http.Error(w, auth.ErrUnavailable.Error(), http.StatusServiceUnavailable)
				return
			}
			if reason := auth.AccountRefused(err); reason != "" {
				http.Error(w, reason, http.StatusForbidden)
				return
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
					return
				}
				http.Error(w, "invalid_client: could not resolve client_id metadata document", http.StatusBadRequest)
				return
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
			return
		}

		codeChallenge := r.URL.Query().Get("code_challenge")
		if err := oauthconsent.CheckCodeChallenge(codeChallenge, r.URL.Query().Get("code_challenge_method")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if personID == "" {
			returnURL := hosts.ReturnURL(h.requestOrigin(r), h.baseURL, r.Host, r.URL.Path)
			if r.URL.RawQuery != "" {
				returnURL += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, oauthconsent.LoginURL(h.baseURL, returnURL), http.StatusFound)
			return
		}

		if oauthconsent.Refused(w, h.closed, accountID) {
			return
		}

		// The app is given the whole account, which no REST route does.
		if refused, err := h.authz.Allow(r.Context(), who, scopeSupervisorToken); err != nil {
			authzanswer.Answer(w, r, audit.RequestSourceCoreMCP, personID, accountID, scopeSupervisorToken, refused, err)
			return
		}

		// Being signed in is not consent: the person sees who is asking and
		// for what, and the code is issued only when they press Allow.
		oauthconsent.Serve(w, r, h.tokenSvc, oauthconsent.Request{
			PersonID:               personID,
			AccountID:              accountID,
			OrganizationName:       who.OrganizationName,
			Email:                  email,
			Client:                 client,
			RedirectURI:            redirectURI,
			RegisteredRedirectURIs: registeredRedirectURIs,
			BaseURL:                h.baseURL,
			State:                  state,
			Resource:               resourceSupervisor,
			Levels:                 supervisorLevels,
			Selected:               requestedLevel(r.URL.Query().Get("scope")),
			Issue: func(level string) (string, error) {
				return h.tokenSvc.CreateOAuthCodeToken(accountID, auth.Member(personID), levelResource(level), codeChallenge)
			},
			Decided: func(allowed bool, level string) {
				h.crud.RecordOAuthConsent(r.Context(), entity.RecordOAuthConsentRequest{
					UserID:   monoflake.IDFromBase62(accountID).Int64(),
					Allowed:  allowed,
					ReadOnly: level == levelReadOnly,
				})
			},
		})
	})
}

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
			audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceCoreMCP, "unsupported_grant_type").Msg("OAuth token refused")
			http.Error(w, `{"error": "unsupported_grant_type"}`, http.StatusBadRequest)
			return
		}
		// refused audits a refusal; the grant type is one of the two above,
		// never the client's own text.
		refused := func(reason, userID string) {
			e := audit.RequestFailure(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceCoreMCP, reason).Str("grant_type", grantType).Str("resource", resourceSupervisor)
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

		// Ensure it was issued for CoreMCP. The tokens it mints are for the
		// same resource, so a refresh never turns read-only into read-write.
		resource := supervisorResource(claims.Audience)
		if resource == "" {
			refused("wrong_audience", claims.Subject)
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
			if !hasRefresh || outlivesTTL(claims, auth.SupervisorRefreshTokenTTL) {
				refused("wrong_audience", claims.Subject)
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusUnauthorized)
				return
			}
		}

		userID := claims.Subject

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

		accessToken, err := h.tokenSvc.CreateSupervisorToken(userID, auth.Member(claims.Member), resource, "access")
		if err != nil {
			http.Error(w, `{"error": "server_error"}`, http.StatusInternalServerError)
			return
		}

		refreshToken, err := h.tokenSvc.CreateSupervisorToken(userID, auth.Member(claims.Member), resource, "refresh")

		audit.RequestSuccess(r, audit.AuthOAuthTokenIssue, audit.ActorAgent, audit.RequestSourceCoreMCP).Str("grant_type", grantType).
			Str("user_id", userID).Str("resource", resource).Msg("OAuth token issued")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token":  accessToken,
			"refresh_token": refreshToken,
			"token_type":    "bearer",
			"scope":         resourceScope(resource),
			"expires_in":    int(auth.SupervisorAccessTokenTTL.Seconds()),
		})
	})
}
