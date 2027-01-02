// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/appadmin"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	"github.com/agentrq/agentrq/backend/internal/controller/loginicon"
	"github.com/agentrq/agentrq/backend/internal/controller/maildelivery"
	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/licenselock"

	zlog "github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/access"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	"github.com/agentrq/agentrq/backend/internal/controller/acpregistry"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/clusterstatus"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	hookctrl "github.com/agentrq/agentrq/backend/internal/controller/hook"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/controller/terminaltext"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/storedlink"
)

type (
	Params struct {
		Crud     crud.Controller
		TokenSvc auth.TokenService
		// Authn says who a session stands for; nil, the server's own check
		// of TokenSvc's tokens.
		Authn auth.Authenticator
		// AddOnAuthn is the add-on that signs people in; nil, only root signs
		// in.
		AddOnAuthn *addon.Authn
		// AddOnSignInOff is that add-on on but not running: only root signs in,
		// and the login page says why.
		AddOnSignInOff bool
		// NoProviders is a server with accounts no add-on signs in: the login
		// page says that there is no sign-in with a provider.
		NoProviders bool
		// Authz asks the add-on that decides what a signed-in person may do;
		// nil without one.
		Authz      *authz.Checker
		MCPManager *mcpctrl.Manager
		// AppAuthn says who an app's access token stands for; nil lets no app
		// in.
		AppAuthn access.AppAuthenticator
		// ClusterStatus is cluster mode as it is in effect here, for the
		// admin; nil unless cluster mode is on, when its route is absent.
		ClusterStatus clusterstatus.Controller
		// MachineRegistry is the daemon sockets this process holds. Needed here
		// because revoking a machine has to close its socket, and only the
		// process holding it can do that — the database change alone leaves a
		// connected daemon running until it next tries to authenticate.
		MachineRegistry *machinectrl.Registry
		// TerminalTexts is what agents' terminals showed, as held here; nil
		// holds none.
		TerminalTexts *terminaltext.Store
		EventBus      *eventbus.Bus
		// ForkMerger merges a fork back, stopping its agent first; CoreMCP
		// shares it.
		ForkMerger forkMerger
		// Launcher starts an agent on a machine; CoreMCP's launchAgent runs
		// the same one.
		Launcher agentLauncher
		// TaskForks gives a task written in a fork when its agent is busy.
		TaskForks taskForker
		// ACPModeAsks says whether a session mode an agent lists, by its id
		// and name, still asks before a tool runs: the native ACP engine's
		// rule, which only app may import. Nil keeps every mode.
		ACPModeAsks func(id, name string) bool
		BaseURL     string
		// Deployment builds the MCP server URLs, and has the hosts a sign-in
		// may always return to.
		Deployment   hosts.Deployment
		Domain       string
		CookieSecure bool
		BasePath     string
		// RootLoginEnabled counts only while an add-on signs people in.
		RootLoginEnabled bool
		RootToken        string
		// RedirectDomains are the hosts besides BaseURL's a sign-in may return to.
		RedirectDomains []string
		// TermsURL and PrivacyURL are the operator's, "" for none.
		TermsURL   string
		PrivacyURL string
		// SignUpsOff is whether the server takes no new accounts, and SignUpURL
		// where people are sent instead, "" for nowhere.
		SignUpsOff bool
		SignUpURL  string
		Router     fiber.Router
		// Root is the router outside Router's prefix, for the public file routes.
		Root      fiber.Router
		SlackCtrl slackctrl.Controller // optional; nil = Slack disabled
		PushCtrl  pushctrl.Controller  // optional; nil = push disabled
		Hooks     hookctrl.Controller
		// AddOns are the add-ons that are on, which the web app shows.
		AddOns []string
		// LinkedAddOns are every add-on linked into the server, on or off:
		// the web app tells of a feature the server does not have, never of
		// one an admin turned off.
		LinkedAddOns []string
		// AddOnRoutes are their routes, added after every core route so
		// none of an add-on's paths or middleware takes one over.
		AddOnRoutes []AddOnRoutes
		// AddOnAdminRoutes are those for their admin pages.
		AddOnAdminRoutes []AddOnRoutes
		// AddOnPublicRoutes are those that need no sign-in.
		AddOnPublicRoutes []AddOnRoutes
		// Closed are the closed accounts; nil, without an add-on that closes
		// any.
		Closed ClosedAccounts
		// AppConfig is the stored config, for the admin pages; nil, they have
		// no config page.
		AppConfig appconfig.Controller
		// License is the server's license, which the admin pages show; nil,
		// they show none.
		License license.Service
		// Regions are those a person can choose; nil, there are none.
		Regions regionctrl.Controller
		// LoginIcons keeps sign-in providers' icons; nil, the admin page
		// cannot upload one.
		LoginIcons loginicon.Controller
		// AppAdmins are the admins besides the superadmin and the provider
		// they sign in with; nil, there are none.
		AppAdmins appadmin.Controller
		// Mail is the server's mail sender, nil for no email pages.
		Mail maildelivery.Controller
		// Mailing writes to every account, nil for no such page.
		Mailing mailing.Controller
		// Maintenance is maintenance mode, nil for none.
		Maintenance Maintenance
		// Imports bring an account's data export into an account, and Uploads
		// holds those uploads back from Fiber; nil, Fiber reads them.
		Imports accountimport.Controller
		Uploads *Uploads
		// Sentry is where the web app reports its errors; zero, nowhere.
		Sentry Sentry
		// Version is the build the server runs, as its log names it.
		Version string
	}

	Handler interface{}

	// agentLauncher is agentlaunch.Launcher, the one launch REST and CoreMCP
	// share.
	agentLauncher interface {
		Launch(ctx context.Context, rq agentlaunch.Request) (*entity.CreateSessionResponse, error)
		Restart(ctx context.Context, rq agentlaunch.RestartRequest) (*entity.CreateSessionResponse, error)
		SetClaudeOption(ctx context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error)
		SignInWays(ctx context.Context, rq agentlaunch.SignInWaysRequest) (*entity.AgentSignIn, error)
		SaveAgentKey(ctx context.Context, rq agentlaunch.SaveAgentKeyRequest) (*entity.AgentSignIn, error)
		SignIn(ctx context.Context, rq agentlaunch.SignInRequest) (*entity.CreateSessionResponse, error)
	}

	// forkMerger is forkmerge.Merger, the one merge REST and CoreMCP share.
	forkMerger interface {
		Merge(ctx context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error)
	}

	// taskForker is autofork.Forker, which REST and Slack share.
	taskForker interface {
		Arriving(taskID int64) (arrived func())
		Take(ctx context.Context, userID string, t entity.Task, resumed bool) (entity.Task, bool)
	}

	handler struct {
		crud     crud.Controller
		tokenSvc auth.TokenService
		authn    auth.Authenticator
		// loginPageWait is the constant's in a test, which need not wait.
		loginPageWait  time.Duration
		addOnAuthn     *addon.Authn
		addOnSignInOff bool
		// startsIn is where a browser that keeps no choice starts a person, nil
		// with no add-on that says: then on their own account.
		startsIn         func(ctx context.Context, personID string) (string, error)
		noProviders      bool
		authz            *authz.Checker
		appAuthn         access.AppAuthenticator
		closed           ClosedAccounts
		addOnRoutes      map[string]bool // "GET /api/v1/..." of the add-ons' own
		mcpManager       mcpManager
		clusterStatus    clusterstatus.Controller
		machineRegistry  *machinectrl.Registry
		terminalTexts    terminalReader
		acpLookups       *machinectrl.LookupCache
		acpRegistry      acpregistry.Controller
		bus              *eventbus.Bus
		forks            forkMerger
		launcher         agentLauncher
		taskForks        taskForker
		acpModeAsks      func(id, name string) bool
		baseURL          string
		deployment       hosts.Deployment
		domain           string
		cookieSecure     bool
		basePath         string
		rootLoginEnabled bool
		rootToken        string
		adminLogins      loginAttempts
		rootLogins       loginAttempts
		redirectDomains  []string
		redirectHosts    map[string]struct{}
		termsURL         string
		privacyURL       string
		signUpsOff       bool
		signUpURL        string
		router           fiber.Router
		slackCtrl        slackctrl.Controller
		pushCtrl         pushctrl.Controller
		hooks            hookctrl.Controller
		addOns           []string
		linkedAddOns     []string
		appConfig        appconfig.Controller
		license          license.Service
		regions          regionctrl.Controller
		loginIcons       loginicon.Controller
		appAdmins        appadmin.Controller
		mail             maildelivery.Controller
		mailing          mailing.Controller
		maintenance      Maintenance
		imports          accountimport.Controller
		exports          *exportFiles
		uploads          *Uploads
		sentry           sentryRelay
		version          string
	}
)

const (
	_routeBasePath = "/api/v1"

	// Cookie names. `at` is sent with every request; `rt` is scoped to the one
	// route that consumes it, so the long-lived credential is not attached to
	// every API call the app makes.
	_accessCookie  = "at"
	_refreshCookie = "rt"
	// _deviceCookie keeps the account a browser works on, for sign-ins and
	// renewals. Only a switch writes it, and signing out leaves it.
	_deviceCookie = "dev"
	// _deviceAccounts bounds the people it keeps a choice for, the oldest out.
	_deviceAccounts = 10

	_accessTokenTTL = 24 * time.Hour

	_headerContentType = fiber.HeaderContentType
	_mimeJSON          = fiber.MIMEApplicationJSON
	_mimeEventStream   = "text/event-stream"
	_routeNameAuthUser = "auth_user:read"
)

var _invalidPayload = []byte(`{"error":{"message":"invalid request payload","code":400}}`)

func New(p Params) (Handler, error) {
	h := &handler{
		crud:             p.Crud,
		tokenSvc:         p.TokenSvc,
		authn:            p.Authn,
		addOnAuthn:       p.AddOnAuthn,
		addOnSignInOff:   p.AddOnSignInOff,
		startsIn:         access.StartsIn(p.AddOnAuthn),
		noProviders:      p.NoProviders,
		authz:            p.Authz,
		appAuthn:         p.AppAuthn,
		closed:           p.Closed,
		mcpManager:       liveMCPManager{p.MCPManager},
		clusterStatus:    p.ClusterStatus,
		machineRegistry:  p.MachineRegistry,
		terminalTexts:    p.TerminalTexts,
		acpLookups:       machinectrl.NewLookupCache(machinectrl.LookupCacheTTL),
		acpRegistry:      acpregistry.New(acpregistry.URL, http.DefaultClient, mapper.FromAcpRegistryAgentsEntityToHTTPResponse),
		bus:              p.EventBus,
		forks:            p.ForkMerger,
		launcher:         p.Launcher,
		taskForks:        p.TaskForks,
		acpModeAsks:      p.ACPModeAsks,
		baseURL:          p.BaseURL,
		deployment:       p.Deployment,
		domain:           p.Domain,
		cookieSecure:     p.CookieSecure,
		basePath:         p.BasePath,
		rootLoginEnabled: access.RootSignInOn(p.RootLoginEnabled, p.AddOnAuthn != nil, p.AddOnSignInOff),
		rootToken:        ownRootToken(p.RootToken),
		redirectDomains:  withOwnHosts(p.RedirectDomains, p.Deployment),
		termsURL:         p.TermsURL,
		privacyURL:       p.PrivacyURL,
		signUpsOff:       p.SignUpsOff,
		signUpURL:        p.SignUpURL,
		router:           p.Router,
		slackCtrl:        p.SlackCtrl,
		pushCtrl:         p.PushCtrl,
		hooks:            p.Hooks,
		addOns:           p.AddOns,
		linkedAddOns:     p.LinkedAddOns,
		appConfig:        p.AppConfig,
		license:          p.License,
		regions:          p.Regions,
		loginIcons:       p.LoginIcons,
		appAdmins:        p.AppAdmins,
		mail:             p.Mail,
		mailing:          p.Mailing,
		maintenance:      p.Maintenance,
		imports:          p.Imports,
		exports:          newExportFiles(),
		uploads:          p.Uploads,
		sentry:           newSentryRelay(p.Sentry),
		version:          p.Version,
	}
	var err error
	if h.redirectHosts, err = redirectHosts(h.redirectDomains); err != nil {
		return nil, err
	}

	h.router.Use(tryAgainSoon)
	h.registerPublicAuthRoutes()
	h.registerMaintenanceRoute()
	// Enrolment cannot be authenticated: a daemon enrolling for the first time
	// has only its code. Registered here, before the middleware below, because
	// registration order is what makes a route public.
	h.registerPublicMachineRoutes()
	// A hook URL carries its own credential, its token; see registerPublicHookRoutes.
	h.registerPublicHookRoutes()
	// An unsubscribe link carries its own credential, its token.
	h.registerPublicMailRoutes()
	// A public link carries its own credential; see registerPublicFileRoutes.
	if p.Root != nil {
		h.registerPublicFileRoutes(p.Root)
		h.registerAdminRoutes(p.Root, p.AddOnAdminRoutes...)
	}
	h.registerAddOnPublicRoutes(p.AddOnPublicRoutes)

	// Protected routes
	h.router.Use(h.authMiddleware())
	if h.closed != nil {
		h.router.Use(h.closedMiddleware())
	}
	if h.authz != nil {
		h.router.Use(h.authzMiddleware())
	}

	if err := h.registerSignedInRoutes(); err != nil {
		return nil, err
	}
	app, _ := p.Root.(*fiber.App)
	if err := h.addAddOnRoutes(app, p.AddOnRoutes); err != nil {
		return nil, err
	}
	h.checkNoAccountRoutes(app)

	return h, nil
}

// registerSignedInRoutes adds the server's own routes behind the sign-in.
func (h *handler) registerSignedInRoutes() error {
	h.registerProtectedAuthRoutes()
	h.registerSentryRoutes()
	h.registerVersionRoutes()

	if err := h.registerWorkspaceRoutes(); err != nil {
		return err
	}
	if err := h.registerTaskRoutes(); err != nil {
		return err
	}
	h.registerEventRoutes()
	h.registerMachineRoutes()
	h.registerPanoRoutes()
	h.registerAccountRoutes()
	h.registerDataFileRoutes()
	h.registerHookRoutes()
	h.registerSessionRoutes()
	h.registerAgentLaunchRoutes()
	h.registerAgentSignInRoutes()
	h.registerBrowserRoutes()
	h.registerWorkflowRoutes()
	if err := h.registerTelemetryRoutes(); err != nil {
		return err
	}
	if h.pushCtrl != nil {
		h.registerPushRoutes(h.pushCtrl)
	}
	return nil
}

func newContext(c fiber.Ctx) (context.Context, context.CancelFunc) {
	withLocals := func(ctx context.Context) context.Context {
		if claims, ok := c.Locals("claims").(*auth.Claims); ok && claims != nil {
			ctx = context.WithValue(ctx, auth.CtxKeyMCPClaims, claims)
		}
		client, ok := audit.ClientFromContext(c.Context())
		if !ok {
			client = auditClient(c)
		}
		ctx = writepass.Copy(audit.ContextWithClient(ctx, client), c.Context())
		// Who is signed in, for what the request writes: an admin's is 0.
		if signedin.AccountID(c) != "" {
			ctx = entity.WithPerson(ctx, monoflake.IDFromBase62(signedin.PersonID(c)).Int64())
		}
		return ctx
	}
	deadline, ok := c.RequestCtx().Deadline()
	if ok {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		return withLocals(ctx), cancel
	}
	ctx, cancel := context.WithCancel(context.Background())
	return withLocals(ctx), cancel
}

func (h *handler) mcpURL() string {
	return h.deployment.WorkspaceMCPURL()
}

// coreMCPURL is the account-wide server, given to the supervisor's agent.
func (h *handler) coreMCPURL() string {
	return h.deployment.CoreMCPURL()
}

// ── Auth ──────────────────────────────────────────────────────────────────────

func (h *handler) registerPublicAuthRoutes() {
	r := h.router.Group("/auth")
	r.Get("/config", h.authConfig())
	r.Post("/root/login", h.rootLogin())
	// Public on purpose: the whole point is that the access token has expired,
	// so this route cannot sit behind the middleware that checks it. It
	// authenticates with the refresh cookie instead.
	r.Post("/refresh", h.refreshSession())
	// Under the refresh cookie's path, which says who asks: it holds while the
	// access token has expired, and while the account the session is on is no
	// longer the person's.
	r.Post("/refresh/account", h.changeAccount())
	// Public too, so the cookies always go: of a person whose access token has
	// expired, and of one a sign-in add-on refuses or cannot answer about.
	r.Post("/logout", h.logout())
	if h.addOnAuthn != nil {
		h.registerAddOnAuthRoutes(r)
	}
}

func (h *handler) registerProtectedAuthRoutes() {
	r := h.router.Group("/auth")
	r.Get("/user", h.getAuthenticatedUser()).Name(_routeNameAuthUser)
}

// refreshCookiePath scopes the refresh cookie to the route that reads it.
//
// Derived from the same base path the routes are mounted under, plus the SPA
// base path a reverse-proxied deployment adds in front. Getting this wrong
// fails silently — the browser simply never sends the cookie, and sessions
// expire exactly as they did before the refresh flow existed — so there is a
// test asserting it matches where the route actually lives.
func (h *handler) refreshCookiePath() string {
	return h.basePath + _routeBasePath + "/auth/refresh"
}

// sessionCookie applies the settings every session cookie shares, for the
// host c was addressed at. In a region it is that host's alone: every region
// is under the domain, and each would be sent the others' sessions.
func (h *handler) sessionCookie(c fiber.Ctx, name, value string, expires time.Time, path string) *fiber.Cookie {
	cookie := &fiber.Cookie{
		Name:     name,
		Value:    value,
		Expires:  expires,
		HTTPOnly: true,
		Secure:   h.cookieSecure,
		SameSite: "Lax",
		Path:     path,
	}
	// An IP or a host:port is no cookie domain, and Fiber drops a cookie that
	// names one, so the sign-in would never stick: those get a host-only cookie.
	if h.deployment.Region == "" && h.cookieDomain() && h.cookieHostInDomain(c) {
		cookie.Domain = "." + h.domain
	}
	return cookie
}

// cookieDomain reports whether the domain can be a cookie's.
func (h *handler) cookieDomain() bool {
	return h.domain != "" && !strings.HasPrefix(h.domain, "localhost") && !strings.Contains(h.domain, ":") && net.ParseIP(h.domain) == nil
}

// setSession sets a session cookie, and removes the one of the other scope: the
// whole domain's in a region, this host's alone with none. A server that gained
// or left a region set that one before, and a browser would send both.
func (h *handler) setSession(c fiber.Ctx, name, value string, expires time.Time, path string) {
	c.Cookie(h.sessionCookie(c, name, value, expires, path))
	if h.cookieDomain() && h.cookieHostInDomain(c) {
		var domain string
		if h.deployment.Region != "" {
			domain = h.domain
		}
		// Added, as Fiber keeps one cookie of each name.
		c.Response().Header.Add(fiber.HeaderSetCookie, (&http.Cookie{
			Name: name, Path: path, Domain: domain, MaxAge: -1, HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteLaxMode,
		}).String())
	}
}

// cookieHostInDomain reports whether a cookie for the domain sticks on the
// host c was addressed at. A browser refuses one for another domain, so on a
// host outside it, such as an allowed host, the sign-in gets a host-only
// cookie. A loopback host keeps the domain: a proxy may forward to
// localhost while the browser is on the domain.
func (h *handler) cookieHostInDomain(c fiber.Ctx) bool {
	host := strings.ToLower(c.Host())
	if col := strings.IndexByte(host, ':'); col != -1 {
		host = host[:col]
	}
	domain := strings.ToLower(h.domain)
	return host == domain || strings.HasSuffix(host, "."+domain) || host == "localhost" || host == "127.0.0.1"
}

// issueSession sets both halves of a session.
//
// One function rather than a block copied into each sign-in path: three of
// those already existed, and a fourth that set only the access cookie would
// leave that provider's users signed out after a day with nothing to show why.
func (h *handler) issueSession(c fiber.Ctx, accessToken, userID string) {
	now := time.Now()
	h.setSession(c, _accessCookie, accessToken, now.Add(_accessTokenTTL), "/")

	refreshToken, err := h.tokenSvc.CreateRefreshToken(userID)
	if err != nil {
		// Deliberately not fatal. The person is signed in either way; without
		// this they simply have the session they would have had before refresh
		// tokens existed, which is a far better outcome than refusing a login
		// that otherwise succeeded.
		zlog.Error().Err(err).Msg("Failed to mint refresh token; session will not survive expiry")
		return
	}
	h.setSession(c, _refreshCookie, refreshToken, now.Add(auth.RefreshTokenTTL), h.refreshCookiePath())
}

// signIn starts the session of a person who has just signed in, counts the
// sign-in and audits it. method is how they signed in, and provider names an
// OAuth2 provider, "" for the others. A refresh calls issueSession alone:
// renewing is no sign-in.
func (h *handler) signIn(c fiber.Ctx, accessToken string, userID int64, method, provider string) {
	id := monoflake.ID(userID).String()
	h.issueSession(c, accessToken, id)
	h.rememberRegion(c)
	h.crud.RecordSignIn(c.Context(), entity.RecordSignInRequest{UserID: userID})
	e := auditOK(c, audit.AuthLogin).Str("user_id", id).Str("method", method)
	if provider != "" {
		e = e.Str("provider", provider)
	}
	e.Msg("signed in")
}

// clearSession expires both halves. The refresh cookie has to be cleared at the
// path it was set on; a deletion at "/" would not match it and would leave the
// session renewable after signing out.
func (h *handler) clearSession(c fiber.Ctx) {
	expired := time.Now().Add(-1 * time.Hour)
	h.setSession(c, _accessCookie, "", expired, "/")
	h.setSession(c, _refreshCookie, "", expired, h.refreshCookiePath())
}

// anotherSitesForm reports whether another site's page posted to a refresh or
// to /logout: it carries neither cookie of this server, and answering it by
// removing them would sign the person out. Their own request may carry none
// either, as the refresh cookie is not sent to /logout, but the app's names
// itself with a header no other site can send.
func (h *handler) anotherSitesForm(c fiber.Ctx) bool {
	if c.Get(fiber.HeaderXRequestedWith) != "" || !h.fromAnotherSite(c) {
		return false
	}
	// Checked even when alone: a server on a parent domain is another site too.
	if token := h.accessToken(c); token != "" {
		if _, err := auth.NewAuthenticator(h.tokenSvc).Authenticate(c.Context(), token); err == nil {
			return false
		}
	}
	if token := h.refreshToken(c); token != "" {
		if _, err := h.tokenSvc.ValidateRefreshToken(token); err == nil {
			return false
		}
	}
	return true
}

// accessToken is the session token of the `at` cookie, "" with none.
func (h *handler) accessToken(c fiber.Ctx) string {
	return auth.SessionCookie(h.tokenSvc, cookieValues(c, _accessCookie))
}

// refreshToken is the token of the `rt` cookie, "" with none.
func (h *handler) refreshToken(c fiber.Ctx) string {
	return auth.OwnCookie(cookieValues(c, _refreshCookie), func(token string) (*auth.Claims, error) { return h.tokenSvc.ValidateRefreshToken(token) })
}

// keptAccounts is what this browser's device cookie holds, and the token it is
// in, "" with none: the first this server signed, as a parent domain's comes
// first.
func (h *handler) keptAccounts(c fiber.Ctx) ([]auth.DeviceAccount, string) {
	for _, token := range cookieValues(c, _deviceCookie) {
		if kept, err := h.tokenSvc.ValidateDeviceToken(token); err == nil {
			return kept, token
		}
	}
	return nil, ""
}

// chosenAccount is the account this browser keeps personID working on, and
// whether it keeps one at all: their own with none.
func (h *handler) chosenAccount(c fiber.Ctx, personID string) (string, bool) {
	kept, _ := h.keptAccounts(c)
	for _, d := range kept {
		if d.Person == personID {
			return cmp.Or(d.Account, personID), true
		}
	}
	return personID, false
}

// refreshSession answers the web app's refresh of its session.
func (h *handler) refreshSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		person, account, err := h.renew(c)
		if err != nil {
			// Refused its account, the cookies are kept: a renewal never turns
			// to another one.
			return renewalRefused(c, err)
		}
		return renewed(c, person, account)
	}
}

// changeAccount puts the browser's session on another account the person may
// work on, or back on their own, and keeps the choice. A refresh cookie is not
// reissued: it names the person alone.
func (h *handler) changeAccount() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		if h.fromAnotherSite(c) {
			auditFailed(c, audit.AuthAccountSwitch, "cross_site").Msg("account not switched")
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
		}
		var req view.ChangeAccountRequest
		if err := c.Bind().Body(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
		}
		person, account, err := h.renewOn(c, func(person string) string {
			if req.AccountID == "" {
				return person
			}
			// As the server writes ids, or one's own could pass for another's.
			return monoflake.ID(monoflake.IDFromBase62(req.AccountID).Int64()).String()
		}, func(token, person, account string) error {
			if err := h.keepAccount(c, person, account); err != nil {
				return err
			}
			h.setSession(c, _accessCookie, token, time.Now().Add(_accessTokenTTL), "/")
			return nil
		})
		if err != nil {
			if errors.Is(err, auth.ErrAccountNotAllowed) {
				auditFailed(c, audit.AuthAccountSwitch, err.Error()).Str("user_id", person).Str("account_id", account).Msg("account not switched")
			}
			return renewalRefused(c, err)
		}
		auditOK(c, audit.AuthAccountSwitch).Str("user_id", person).Str("account_id", account).Msg("account switched")
		return renewed(c, person, account)
	}
}

// keepAccount writes in the device cookie the account personID works on. Their
// own is no entry, unless the add-on says where to start: then one is what
// stops it being asked again.
func (h *handler) keepAccount(c fiber.Ctx, personID, account string) error {
	kept, _ := h.keptAccounts(c)
	kept = slices.DeleteFunc(kept, func(d auth.DeviceAccount) bool { return d.Person == personID })
	if account != personID || h.startsIn != nil {
		kept = append(kept, auth.DeviceAccount{Person: personID, Account: account})
	}
	kept = kept[max(0, len(kept)-_deviceAccounts):]
	path := h.basePath + _routeBasePath + "/auth"
	if len(kept) == 0 {
		h.setSession(c, _deviceCookie, "", time.Now().Add(-time.Hour), path)
		return nil
	}
	token, err := h.tokenSvc.CreateDeviceToken(kept)
	if err != nil {
		return err
	}
	h.setSession(c, _deviceCookie, token, time.Now().Add(auth.DeviceTokenTTL), path)
	return nil
}

func renewed(c fiber.Ctx, person, account string) error {
	out := fiber.Map{"status": "ok"}
	if account != person {
		out["accountId"] = account
	}
	return c.JSON(out)
}

func renewalRefused(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, auth.ErrAccountNotAllowed):
		return refuseAccount(c, http.StatusForbidden, auth.ErrAccountNotAllowed.Error())
	case errors.Is(err, addon.ErrNotSignedIn):
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "session expired"})
	case dberr.Away(err):
		return notChecked(c, err, "")
	case errors.Is(err, auth.ErrUnavailable):
		zlog.Error().Err(err).Msg("the add-on that signs people in did not answer")
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": auth.ErrUnavailable.Error()})
	}
	zlog.Error().Err(err).Msg("Failed to refresh session")
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "could not refresh session"})
}

// renewSession exchanges a valid refresh cookie for a fresh session;
// addon.ErrNotSignedIn when there is none.
//
// Both cookies are reissued, so a session in regular use never reaches the idle
// limit while one that is genuinely abandoned still expires.
func (h *handler) renewSession(c fiber.Ctx) error {
	_, _, err := h.renew(c)
	return err
}

// renew is renewSession, answering who was renewed and on which account: the
// one the browser works on. Only somebody with no account of their own is asked
// about where to start, so nobody is moved while they are using the app.
func (h *handler) renew(c fiber.Ctx) (string, string, error) {
	chosen, kept := "", false
	return h.renewOn(c, func(person string) string {
		chosen, kept = h.chosenAccount(c, person)
		return chosen
	}, func(token, person, account string) error {
		// Written again now and then, or it ends by itself while the session
		// goes on.
		_, device := h.keptAccounts(c)
		if account != chosen || kept && h.tokenSvc.DeviceTokenAged(device) {
			if err := h.keepAccount(c, person, account); err != nil {
				return err
			}
		}
		h.issueSession(c, token, person)
		return nil
	})
}

// renewOn signs the person of the refresh cookie in again, on the account
// choose names for them, and has issue set the session's cookies. Refused that
// account, it still says who asked for which.
func (h *handler) renewOn(c fiber.Ctx, choose func(person string) string, issue func(token, person, account string) error) (string, string, error) {
	claims, err := h.tokenSvc.ValidateRefreshToken(h.refreshToken(c))
	if err != nil || claims == nil {
		// Missing or expired is the ordinary end of a session, not a fault.
		// Clearing both cookies stops the client retrying with a credential
		// that will never work again.
		if !h.anotherSitesForm(c) {
			h.clearSession(c)
		}
		return "", "", addon.ErrNotSignedIn
	}

	ctx, cancel := newContext(c)
	defer cancel()

	user, err := h.crud.FindUserByID(ctx, monoflake.IDFromBase62(claims.Subject).Int64())
	if errors.Is(err, entity.ErrNotFound) {
		// With the add-on that signs people in not running, nobody but root can
		// be read, so the session is not over: it holds again once that runs.
		if h.addOnSignInOff {
			return "", "", auth.ErrUnavailable
		}
		// A token that outlived the account it names.
		h.clearSession(c)
		return "", "", addon.ErrNotSignedIn
	}
	// A database that could not answer has not ended the session.
	if err != nil {
		return "", "", err
	}
	// Closed root sign-in is closed to a session from before it, too.
	if h.rootToken == "" && rootaccount.IsEmail(user.Email) {
		h.clearSession(c)
		return "", "", addon.ErrNotSignedIn
	}

	personID := monoflake.ID(user.ID).String()
	who := auth.Identity{PersonID: personID, Email: user.Email, Name: user.Name, Picture: user.Picture}
	// Another account than their own is asked about again, every time.
	account := choose(personID)
	if account != personID {
		// Root works on its own account alone.
		if rootaccount.IsEmail(user.Email) {
			return personID, account, auth.ErrAccountNotAllowed
		}
		_, err := h.crud.FindUserByID(ctx, monoflake.IDFromBase62(account).Int64())
		if errors.Is(err, entity.ErrNotFound) {
			return personID, account, auth.ErrAccountNotAllowed
		}
		if err != nil {
			return "", "", err
		}
		who.Account = account
	}
	// A session is not renewed for a person kept out. Only a clear refusal ends
	// it: an add-on that fails to answer leaves the cookies for another try.
	err = auth.AuthenticatorOr(h.authn, h.tokenSvc).Recheck(ctx, who)
	if errors.Is(err, auth.ErrNoAccount) {
		// They can work nowhere: where they belong, if anywhere, is asked anew.
		// With nowhere, the session is their own still, and as empty.
		account, err = h.startingAccount(ctx, who)
	}
	if errors.Is(err, addon.ErrNotSignedIn) {
		h.clearSession(c)
		return "", "", addon.ErrNotSignedIn
	}
	if err != nil {
		return personID, account, err
	}
	accessToken, err := h.tokenSvc.CreateToken(personID, account, user.Email, user.Name, user.Picture)
	if err != nil {
		return "", "", err
	}

	if err := issue(accessToken, personID, account); err != nil {
		return "", "", err
	}
	return personID, account, nil
}

func (h *handler) logout() fiber.Handler {
	return func(c fiber.Ctx) error {
		if !h.anotherSitesForm(c) {
			h.endSession(c)
		}
		return c.SendStatus(fiber.StatusNoContent)
	}
}

// overLimitMessage is what every user is told of a server with more accounts
// than its license allows: no numbers and no names, which are the admin's.
const overLimitMessage = "This server has more people than its license allows. Ask the server's admin."

// licenseNotice is what every user is told of a licensed edition: that its
// key does not hold, or else that it has more accounts than the key allows.
// Nil when there is nothing to tell.
func (h *handler) licenseNotice(c fiber.Ctx) *view.LicenseNotice {
	if h.license == nil {
		return nil
	}
	ctx, cancel := newContext(c)
	defer cancel()
	st := h.license.State(ctx)
	if !st.Edition.Licensed() {
		return nil
	}
	if st.Status == license.StatusOK {
		seats, err := h.crud.LicenseSeats(ctx, false)
		if err != nil {
			zlog.Warn().Err(err).Msg("[license] failed to count the accounts")
		}
		if !seats.Over() {
			return nil
		}
		return &view.LicenseNotice{Message: overLimitMessage}
	}
	n := &view.LicenseNotice{Locked: st.Locked, Message: licenselock.Message(st)}
	if !st.Locked && !st.GraceEnds.IsZero() {
		t := st.GraceEnds.UTC()
		n.LocksAt = &t
	}
	return n
}

func (h *handler) getAuthenticatedUser() fiber.Handler {
	return func(c fiber.Ctx) error {
		getLocalString := func(key string) string {
			if v := c.Locals(key); v != nil {
				if s, ok := v.(string); ok {
					return s
				}
			}
			return ""
		}

		userID := signedin.PersonID(c)
		if userID == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "not authenticated"})
		}
		// Return full user info from locals
		addOns := h.addOns
		if addOns == nil {
			addOns = []string{}
		}
		linked := h.linkedAddOns
		if linked == nil {
			linked = []string{}
		}
		out := fiber.Map{
			"id":      userID,
			"email":   getLocalString("user_email"),
			"name":    getLocalString("user_name"),
			"picture": getLocalString("user_picture"),
			"addons":  addOns,
			// Every add-on the server has, on or off.
			"linkedAddons": linked,
			// A link at any of them is to this server, the app's own page.
			"appOrigins": h.appOrigins(),
			// The kinds of file nobody may export here.
			"exportsOff": entity.ExportsOff.Files(),
			// What a file of a task, a message or a Pano doc may be, and a request
			// with all that are sent together, in base64.
			"attachmentLimits": fiber.Map{"fileBytes": entity.AttachmentMaxBytes(), "requestBytes": entity.AttachmentRequestMaxBytes()},
		}
		if none := noAccountOf(c); none != nil {
			out["noAccount"] = fiber.Map{"pages": none.Pages}
		}
		// The account worked on, only when it is not the person's own.
		if accountID := signedin.AccountID(c); accountID != userID {
			out["accountId"] = accountID
			if name := organizationWorkedOn(c); name != "" {
				out["organizationName"] = name
			}
		}
		// Root has one id on every server, and one browser may be used with
		// several: only the id it had before names its cache.
		if id := monoflake.IDFromBase62(userID).Int64(); id == rootaccount.ID {
			name := h.crud.AccountName(id)
			if name == userID {
				name = ""
			}
			out["cacheKey"] = name
		}
		if h.closed != nil && noAccountOf(c) == nil {
			if no := h.closed.Notice(accountWorkedOn(c)); no != nil {
				out["closed"] = mapper.FromAccountClosedEntityToView(*no)
			}
		}
		if r := h.accountRegion(); r != nil {
			out["region"] = r
		}
		// A licensed edition whose key does not hold: the app warns through
		// the grace, and shows the lock after it.
		if l := h.licenseNotice(c); l != nil {
			out["license"] = l
		}
		return c.JSON(out)
	}
}

// auth middleware and token generation now use internal/service/auth common logic

func (h *handler) authMiddleware() fiber.Handler {
	authn := auth.AuthenticatorOr(h.authn, h.tokenSvc)
	return func(c fiber.Ctx) error {
		// An app that names itself is asked about as one, whatever cookie
		// comes along.
		authenticate, tokenStr := access.AppAuthenticator(authn.Authenticate), h.accessToken(c)
		if token := auth.AppToken(c.Get(fiber.HeaderAuthorization)); token != "" {
			if h.appAuthn == nil {
				// Not served by the cookie: a proxy sent it to the instance of
				// the token's account.
				return h.unauthorized(c)
			}
			authenticate, tokenStr = h.appAuthn, token
		}
		if tokenStr == "" {
			return h.unauthorized(c)
		}

		who, err := authenticate(c.Context(), tokenStr)
		if errors.Is(err, auth.ErrOtherRegion) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": err.Error()})
		}
		if dberr.Away(err) {
			return notChecked(c, err, "")
		}
		if errors.Is(err, auth.ErrUnavailable) {
			// Not a 401, which the web app takes for signed out.
			zlog.Error().Err(err).Msg("the add-on that signs people in did not answer")
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": auth.ErrUnavailable.Error()})
		}
		none := errors.Is(err, auth.ErrNoAccount)
		if reason := auth.AccountRefused(err); reason != "" && !(none && h.openWithNoAccount(c)) {
			return refuseAccount(c, fiber.StatusForbidden, reason)
		}
		if err != nil && !none {
			return h.unauthorized(c)
		}
		if who.App == nil && !pageMayAsk(c, who) {
			c.Set(auth.PageAccountHeader, who.AccountID())
			return refuseAccount(c, fiber.StatusConflict, auth.ErrPageAccount.Error())
		}

		// A picture saved at a bucket that is private now reads at the server.
		who.Picture = storedlink.Read(who.Picture)
		c.Locals(_localIdentity, who)
		signedin.Set(c, who.PersonID, who.AccountID())
		c.Locals("user_email", who.Email)
		c.Locals("user_name", who.Name)
		c.Locals("user_picture", who.Picture)
		c.Locals("claims", who.Claims())
		if none {
			c.Locals(_localNoAccount, h.addOnAuthn.NoAccount)
		}
		c.SetContext(audit.ContextWithClient(c.Context(), auditClient(c)))
		return c.Next()
	}
}

// refuseAccount answers a refusal about the account, which its header marks
// apart from every other answer of the status.
func refuseAccount(c fiber.Ctx, status int, reason string) error {
	c.Set(auth.RefusalHeader, reason)
	return c.Status(status).JSON(fiber.Map{"error": reason})
}

// personsRoutes are the server's routes for somebody with no account of their
// own: what is the person's alone. The add-on names its own.
var personsRoutes = map[string]bool{_routeNameAuthUser: true, "account:export": true, "account:delete": true}

// openWithNoAccount reports whether the route about to run is one of those.
func (h *handler) openWithNoAccount(c fiber.Ctx) bool {
	route := c.Endpoint()
	if route == nil || route.Name == "" {
		return false
	}
	return personsRoutes[route.Name] || h.addOnRoutes[route.Method+" "+route.Path] && slices.Contains(h.addOnAuthn.NoAccount.Open, route.Name)
}

// noAccountOf is what is open to whoever asks when they have no account of
// their own, nil when they have one.
func noAccountOf(c fiber.Ctx) *addon.NoAccount {
	none, _ := c.Locals(_localNoAccount).(*addon.NoAccount)
	return none
}

// pageMayAsk keeps a page loaded for one account out of another's: a session on
// another account answers only a request that names it, and no session answers
// one that names another. /auth/user says which account the session is on, and
// a file opened by its address names none.
func pageMayAsk(c fiber.Ctx, who auth.Identity) bool {
	var route string
	if e := c.Endpoint(); e != nil {
		route = e.Name
	}
	if route == _routeNameAuthUser {
		return true
	}
	named := c.Get(auth.PageAccountHeader)
	if named == "" && c.Method() == fiber.MethodGet {
		named = c.Query(auth.PageAccountParam)
		if named == "" && (strings.HasSuffix(route, "_file:read") || strings.HasSuffix(route, "_attachment:read")) {
			return true
		}
	}
	return who.ShowsAccount(named)
}

func (h *handler) authConfig() fiber.Handler {
	return func(c fiber.Ctx) error {
		regions := h.currentRegions()
		page := h.loginPage(c.Context())
		out := fiber.Map{
			"rootLoginEnabled":   h.rootLoginEnabled && h.rootToken != "",
			"githubLoginEnabled": page.GitHub,
			"googleLoginEnabled": page.Google,
			"oauth2Providers":    oauth2LoginViews(page.Providers),
			// Whether an add-on signs people in, running or not.
			"addOnSignIn":    h.addOnAuthn != nil,
			"addOnSignInOff": h.addOnSignInOff,
			"basePath":       h.basePath,
			// Never null, so the login page can read it as a list.
			"allowedRedirectDomains": append([]string{}, h.redirectDomains...),
			// The regions there are, and this server's own: [] and "" with none.
			"regions": mapper.FromRegionEntitiesToViews(regions.List, h.deployment.RegionAppURL),
			"region":  regions.Current,
			// What going on agrees to; "" where the operator names none.
			"termsUrl":   h.termsURL,
			"privacyUrl": h.privacyURL,
			// No new accounts, and where to sign up instead; "" names nowhere.
			"signUpsOff": h.signUpsOff,
			"signUpUrl":  h.signUpURL,
		}
		// Said to anybody: no number or name of an account goes with it.
		out["providerSignInUnavailable"] = h.noProviders
		// The page then says so in place of the form.
		if h.rootLoginEnabled && h.rootToken == "" {
			out["rootLoginClosed"] = true
		}
		return c.JSON(out)
	}
}

func (h *handler) rootLogin() fiber.Handler {
	// Spaces around the token never count, as the login page drops them.
	rootToken := strings.TrimSpace(h.rootToken)
	return func(c fiber.Ctx) error {
		if !h.rootLoginEnabled {
			signInFailed(c, _methodRoot, "", "disabled")
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "root login disabled"})
		}

		// Another site's page could otherwise use up its visitor's tries.
		if h.fromAnotherSite(c) {
			signInFailed(c, _methodRoot, "", "cross_site")
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
		}

		// The admin sign-in's rule, on a count of its own: neither uses up the
		// other's. An IPv6 client is its /64, which it can pick addresses from.
		client := audit.ClientKey(clientIP(c))
		if ok, wait := h.rootLogins.allow(client, time.Now(), _adminLoginWindow); !ok {
			signInFailed(c, _methodRoot, "", "rate_limited")
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(wait.Seconds())+1))
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "too many attempts"})
		}

		type RootLoginRequest struct {
			RootToken string `json:"rootToken"`
		}
		var req RootLoginRequest
		if err := c.Bind().Body(&req); err != nil {
			signInFailed(c, _methodRoot, "", "invalid_payload")
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
		}

		if rootToken == "" || !security.SecureCompare(strings.TrimSpace(req.RootToken), rootToken) {
			signInFailed(c, _methodRoot, "", "invalid_token")
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid root token"})
		}
		// The right token is no guess, even if the server fails below.
		h.rootLogins.giveBack(client)

		// Issue JWT for root user
		dbUser, err := h.crud.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{
			Email: rootaccount.Email,
			Name:  "Root Administrator",
			Root:  true,
		})
		if err != nil {
			signInFailed(c, _methodRoot, "", "user_sync_failed")
			zlog.Error().Err(err).Msg("Failed to sync root user")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		userID := monoflake.ID(dbUser.User.ID).String()

		tokenString, err := h.tokenSvc.CreateToken(userID, userID, rootaccount.Email, "Root Administrator", "")
		if err != nil {
			signInFailed(c, _methodRoot, "", "token_sign_failed")
			zlog.Error().Err(err).Msg("Failed to sign root token")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		h.signIn(c, tokenString, dbUser.User.ID, _methodRoot, "")

		return c.JSON(fiber.Map{"status": "ok"})
	}
}

// sanitizeRedirectURL validates a redirect URL to prevent open redirect attacks.
// Only same-origin relative paths (starting with /), absolute URLs matching
// the configured baseURL, or http(s) URLs whose host is exactly one of
// auth.allowedRedirectDomains are accepted; everything else falls back to /.
// The host is compared, not the text, so app.example.com.evil.com is not
// let through by app.example.com. A browser drops tabs and newlines from a
// Location and reads a backslash as a slash, so "/\t/evil.com" goes to
// evil.com: a URL with any of them is refused whole.
func (h *handler) sanitizeRedirectURL(raw string) string {
	if strings.ContainsFunc(raw, browserRewrites) {
		raw = ""
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return raw
	}
	if pRedirect, err := url.Parse(raw); err == nil && pRedirect.IsAbs() {
		if pBase, err := url.Parse(h.baseURL); err == nil {
			if pRedirect.Host == pBase.Host && pRedirect.Scheme == pBase.Scheme {
				return raw
			}
		}
		if pRedirect.Scheme == "http" || pRedirect.Scheme == "https" {
			if _, ok := h.redirectHosts[strings.ToLower(pRedirect.Host)]; ok {
				return raw
			}
		}
	}
	if h.basePath != "" {
		return h.basePath + "/"
	}
	return "/"
}

// browserRewrites is whether a browser reads r in a URL as something else, or
// not at all: a backslash, or a control character such as a tab or newline.
func browserRewrites(r rune) bool {
	return r == '\\' || r < 0x20 || r == 0x7f
}

// ── Workspaces ──────────────────────────────────────────────────────────────────

func (h *handler) registerWorkspaceRoutes() error {
	// Account-wide statistics are not under /workspaces: they are not scoped to
	// one, and hanging them off the collection would read as "stats about the
	// list of workspaces".
	h.router.Get("/stats", h.getUserStats()).Name("stats:read")
	h.router.Get("/stats/latency", h.getTaskLatencyStats(false)).Name("stats_latency:read")

	r := h.router.Group("/workspaces")
	r.Post("", h.createWorkspace()).Name("workspace:create")
	r.Get("", h.listWorkspaces()).Name("workspace:list")
	r.Post("/supervisor", h.ensureSupervisorWorkspace()).Name("workspace:create")
	r.Get("/:id", h.getWorkspace()).Name("workspace:read")
	r.Get("/:id/token", h.getWorkspaceToken()).Name("workspace_token:read")
	r.Delete("/:id", h.deleteWorkspace()).Name("workspace:delete")
	r.Patch("/:id", h.updateWorkspace()).Name("workspace:update")
	r.Post("/:id/archive", h.archiveWorkspace()).Name("workspace:archive")
	r.Post("/:id/forks", h.forkWorkspace()).Name("workspace_fork:create")
	r.Post("/:id/merge", h.mergeFork()).Name("workspace_fork:merge")
	r.Post("/:id/unarchive", h.unarchiveWorkspace()).Name("workspace:unarchive")
	r.Post("/:id/reset-id", h.resetWorkspaceID()).Name("workspace_id:reset")
	r.Get("/:id/stats", h.getWorkspaceStats()).Name("workspace_stats:read")
	r.Get("/:id/terminal-text", h.getTerminalText()).Name("workspace_terminal_text:read")
	r.Get("/:id/stats/latency", h.getTaskLatencyStats(true)).Name("workspace_stats_latency:read")
	r.Get("/:id/memories", h.listWorkspaceMemories()).Name("workspace_memory:list")
	r.Get("/:id/memories/:name", h.getWorkspaceMemory()).Name("workspace_memory:read")
	r.Get("/:id/presets", h.listWorkspacePresets()).Name("workspace_preset:list")
	r.Post("/:id/presets", h.createWorkspacePreset()).Name("workspace_preset:create")
	r.Put("/:id/presets/:name", h.updateWorkspacePreset()).Name("workspace_preset:update")
	r.Delete("/:id/presets/:name", h.deleteWorkspacePreset()).Name("workspace_preset:delete")
	h.registerSkillRoutes(r)
	h.registerGitSyncRoutes(r)
	r.Put("/:id/slack", h.setWorkspaceSlackChannel()).Name("workspace_slack:update")
	r.Post("/:id/slack", h.connectWorkspaceSlack()).Name("workspace_slack:update")
	r.Delete("/:id/slack", h.removeWorkspaceSlackChannel()).Name("workspace_slack:delete")
	r.Post("/:id/agent/model", h.setAgentModel()).Name("workspace_agent_model:update")
	r.Post("/:id/agent/effort", h.setAgentEffort()).Name("workspace_agent_effort:update")
	r.Post("/:id/agent/mode", h.setAgentMode()).Name("workspace_agent_mode:update")
	return nil
}

// setAgentModel asks the workspace's connected agent to switch model.
//
// Under /workspaces rather than under a task: the models are a standing fact
// about the agent attached to the workspace, and the session that offers them
// serves every task in it. Hanging this off one task would imply a choice that
// applied only there.
//
// It refuses with a reason worth reading, the way stopTask does. "Failed" is
// useless to someone whose picker just did nothing; which of "nothing connected
// can do this" and "that model is not on offer" it was, is the whole content of
// the answer.
func (h *handler) setAgentModel() fiber.Handler {
	return func(c fiber.Ctx) error {
		var rq view.SetAgentModelRequest
		if err := c.Bind().Body(&rq); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request payload"})
		}
		if strings.TrimSpace(rq.ModelID) == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "modelId is required"})
		}

		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		switch err := srv.SetAgentModel(c.Context(), strings.TrimSpace(rq.Agent), rq.ModelID); {
		case errors.Is(err, mcpctrl.ErrModelSelectUnsupported):
			// An agent that cannot switch itself may be Claude Code in a
			// terminal, which switches when /model is typed into it.
			if answered, err := h.switchClaudeInTerminal(ctx, c, err, agentlaunch.ClaudeOptionRequest{
				UserID: userID, WorkspaceID: c.Params("id"), Model: rq.ModelID,
			}); answered {
				return err
			}
		case errors.Is(err, mcpctrl.ErrModelNotOffered):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		case errors.Is(err, mcpctrl.ErrModelSetNotDelivered):
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
		case err != nil:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "failed to select the model"})
		}

		// Counted on the asking, not on the agent's confirmation: what is worth
		// knowing is how often people reach for this, and an agent that then
		// refuses is a different question.
		//
		// A failure here is logged and no more. The agent has already been
		// asked, so refusing the request now would report a switch as failed
		// that in fact happened — and the count is not what the caller came
		// for.
		if err := h.crud.RecordTelemetry(ctx, entity.RecordTelemetryRequest{
			Action:      entity.ActionAgentModelSelect,
			WorkspaceID: workspaceID,
			UserID:      userID,
		}); err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", workspaceID).
				Msg("model selection was made but not counted")
		}

		// Accepted, not OK, and carrying no model: the agent has been asked,
		// and only its own next models notification says whether it switched.
		// Answering with the chosen model here would invite a client to render
		// it as settled — the one thing this flow must not claim.
		return c.Status(http.StatusAccepted).JSON(fiber.Map{"requested": rq.ModelID})
	}
}

// switchClaudeInTerminal types a switch into the workspace's Claude Code
// terminal, for an agent that cannot switch itself. With none running, the
// agent's own refusal stands. answered is false only when the switch was
// typed, and the caller goes on to accept it.
func (h *handler) switchClaudeInTerminal(ctx context.Context, c fiber.Ctx, refusal error, rq agentlaunch.ClaudeOptionRequest) (answered bool, err error) {
	if h.launcher == nil {
		return true, c.Status(http.StatusConflict).JSON(fiber.Map{"error": refusal.Error()})
	}
	switch _, serr := h.launcher.SetClaudeOption(ctx, rq); {
	case errors.Is(serr, agentlaunch.ErrNoClaudeTerminal):
		return true, c.Status(http.StatusConflict).JSON(fiber.Map{"error": refusal.Error()})
	case serr != nil:
		return true, sendError(c, serr)
	}
	return false, nil
}

// setAgentMode asks an agent attached to the workspace to switch its session
// to one of the modes it offers.
func (h *handler) setAgentMode() fiber.Handler {
	return func(c fiber.Ctx) error {
		var rq view.SetAgentModeRequest
		if err := c.Bind().Body(&rq); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request payload"})
		}
		if strings.TrimSpace(rq.Mode) == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "mode is required"})
		}

		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		switch err := srv.SetAgentMode(c.Context(), strings.TrimSpace(rq.Agent), rq.Mode); {
		case errors.Is(err, mcpctrl.ErrModeSetNotDelivered):
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
		case errors.Is(err, mcpctrl.ErrModeNotOffered), errors.Is(err, mcpctrl.ErrModeSelectUnsupported):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		case err != nil:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "failed to select the mode"})
		}

		if err := h.crud.RecordTelemetry(ctx, entity.RecordTelemetryRequest{
			Action:      entity.ActionAgentModeSelect,
			WorkspaceID: workspaceID,
			UserID:      userID,
		}); err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", workspaceID).
				Msg("mode selection was made but not counted")
		}

		// Accepted: only the agent's next report says whether it switched.
		return c.Status(http.StatusAccepted).JSON(fiber.Map{"requested": rq.Mode})
	}
}

// setAgentEffort asks the workspace's connected agent to switch reasoning
// level, refusing with the same reasons setAgentModel gives.
func (h *handler) setAgentEffort() fiber.Handler {
	return func(c fiber.Ctx) error {
		var rq view.SetAgentEffortRequest
		if err := c.Bind().Body(&rq); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid request payload"})
		}
		if strings.TrimSpace(rq.Effort) == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "effort is required"})
		}

		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if ok, err := h.crud.CheckWorkspaceAccess(ctx, workspaceID, userID); err != nil || !ok {
			return notChecked(c, err, "forbidden")
		}

		srv := h.mcpManager.Get(workspaceID, userID)
		if srv == nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "mcp server not found"})
		}

		switch err := srv.SetAgentEffort(c.Context(), strings.TrimSpace(rq.Agent), rq.Effort); {
		case errors.Is(err, mcpctrl.ErrEffortSelectUnsupported):
			// Likewise Claude Code in a terminal, which takes /effort.
			if answered, err := h.switchClaudeInTerminal(ctx, c, err, agentlaunch.ClaudeOptionRequest{
				UserID: userID, WorkspaceID: c.Params("id"), Effort: rq.Effort,
			}); answered {
				return err
			}
		case errors.Is(err, mcpctrl.ErrEffortSetNotDelivered):
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
		case errors.Is(err, mcpctrl.ErrEffortNotOffered):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		case err != nil:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "failed to select the reasoning level"})
		}

		if err := h.crud.RecordTelemetry(ctx, entity.RecordTelemetryRequest{
			Action:      entity.ActionAgentEffortSelect,
			WorkspaceID: workspaceID,
			UserID:      userID,
		}); err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", workspaceID).
				Msg("reasoning level selection was made but not counted")
		}

		// Accepted: only the agent's next report says whether it switched.
		return c.Status(http.StatusAccepted).JSON(fiber.Map{"requested": rq.Effort})
	}
}

func (h *handler) createWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToCreateWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.CreateWorkspace(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to create workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		rs.Workspace.AgentConnected = h.mcpManager.IsAgentConnected(rs.Workspace.ID)
		rs.Workspace.AgentSupportsStop = h.mcpManager.SupportsStop(rs.Workspace.ID)
		rs.Workspace.AgentEndsTurns = h.mcpManager.EndsTurns(rs.Workspace.ID)
		rs.Workspace.AgentModels = agentModelsEntity(h.mcpManager.AgentModels(rs.Workspace.ID))
		rs.Workspace.AgentEffort = agentEffortEntity(h.mcpManager.AgentEffort(rs.Workspace.ID))
		rs.Workspace.AgentCommands = agentCommandsEntity(h.mcpManager.AgentCommands(rs.Workspace.ID))
		rs.Workspace.AgentClient = agentClientEntity(h.mcpManager.AgentClient(rs.Workspace.ID))
		rs.Workspace.Agents = agentClientEntities(h.mcpManager.Agents(rs.Workspace.ID))
		h.enrichWorkspaceSlack(ctx, &rs.Workspace, signedin.AccountID(c))

		c.Status(http.StatusCreated)
		return c.Send(mapper.FromCreateWorkspaceResponseEntityToHTTPResponse(rs, h.mcpURL()))
	}
}

func (h *handler) getWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetWorkspace(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to get workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		rs.Workspace.AgentConnected = h.mcpManager.IsAgentConnected(rs.Workspace.ID)
		rs.Workspace.AgentSupportsStop = h.mcpManager.SupportsStop(rs.Workspace.ID)
		rs.Workspace.AgentEndsTurns = h.mcpManager.EndsTurns(rs.Workspace.ID)
		rs.Workspace.AgentModels = agentModelsEntity(h.mcpManager.AgentModels(rs.Workspace.ID))
		rs.Workspace.AgentEffort = agentEffortEntity(h.mcpManager.AgentEffort(rs.Workspace.ID))
		rs.Workspace.AgentCommands = agentCommandsEntity(h.mcpManager.AgentCommands(rs.Workspace.ID))
		rs.Workspace.AgentClient = agentClientEntity(h.mcpManager.AgentClient(rs.Workspace.ID))
		rs.Workspace.Agents = agentClientEntities(h.mcpManager.Agents(rs.Workspace.ID))
		h.enrichWorkspaceSlack(ctx, &rs.Workspace, signedin.AccountID(c))

		c.Status(http.StatusOK)
		return c.Send(mapper.FromGetWorkspaceResponseEntityToHTTPResponse(rs, h.mcpURL()))
	}
}

// ensureSupervisorWorkspace answers with the account's supervisor workspace,
// made with signup's defaults if there is none, so the Pano's chat always has
// somebody to talk to.
func (h *handler) ensureSupervisorWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.EnsureSupervisorWorkspace(ctx, entity.EnsureSupervisorWorkspaceRequest{
			UserID: signedin.AccountID(c),
		})
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to ensure the supervisor workspace")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		rs.Workspace.AgentConnected = h.mcpManager.IsAgentConnected(rs.Workspace.ID)

		c.Status(http.StatusOK)
		return c.Send(mapper.FromGetWorkspaceResponseEntityToHTTPResponse(rs, h.mcpURL()))
	}
}

func (h *handler) listWorkspaces() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		archived := c.Query("archived") == "true"
		rs, err := h.crud.ListWorkspaces(ctx, entity.ListWorkspacesRequest{
			UserID:          signedin.AccountID(c),
			IncludeArchived: archived,
		})
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to list workspaces")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		rs.Workspaces = seenByApp(appOf(c), rs.Workspaces)
		for i := range rs.Workspaces {
			rs.Workspaces[i].AgentConnected = h.mcpManager.IsAgentConnected(rs.Workspaces[i].ID)
			rs.Workspaces[i].AgentSupportsStop = h.mcpManager.SupportsStop(rs.Workspaces[i].ID)
			rs.Workspaces[i].AgentEndsTurns = h.mcpManager.EndsTurns(rs.Workspaces[i].ID)
			rs.Workspaces[i].AgentModels = agentModelsEntity(h.mcpManager.AgentModels(rs.Workspaces[i].ID))
			rs.Workspaces[i].AgentEffort = agentEffortEntity(h.mcpManager.AgentEffort(rs.Workspaces[i].ID))
			rs.Workspaces[i].AgentCommands = agentCommandsEntity(h.mcpManager.AgentCommands(rs.Workspaces[i].ID))
			rs.Workspaces[i].AgentClient = agentClientEntity(h.mcpManager.AgentClient(rs.Workspaces[i].ID))
			rs.Workspaces[i].Agents = agentClientEntities(h.mcpManager.Agents(rs.Workspaces[i].ID))
			h.enrichWorkspaceSlack(ctx, &rs.Workspaces[i], signedin.AccountID(c))
		}

		c.Status(http.StatusOK)
		return c.Send(mapper.FromListWorkspacesResponseEntityToHTTPResponse(rs, h.mcpURL()))
	}
}

func (h *handler) deleteWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeleteWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeleteWorkspace(ctx, *rq); err != nil {
			zlog.Error().Err(err).Msg("Failed to delete workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		h.mcpManager.Delete(rq.ID)
		auditOK(c, audit.WorkspaceDelete).Str("workspace_id", c.Params("id")).Msg("workspace deleted")
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}

// resetWorkspaceID gives a workspace a new id, revoking every MCP token issued
// for the old one. The servers held for it and its forks go: they read its
// content under the old id.
func (h *handler) resetWorkspaceID() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToResetWorkspaceIDRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ResetWorkspaceID(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to reset workspace id")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		h.mcpManager.Remove(rq.ID)
		for _, id := range rs.ForkIDs {
			h.mcpManager.Remove(id)
		}
		auditOK(c, audit.WorkspaceIDReset).Str("workspace_id", c.Params("id")).Int("forks", len(rs.ForkIDs)).Bool("skip_uncopied_files", rq.SkipUncopiedFiles).Msg("workspace id reset")
		c.Status(http.StatusOK)
		return c.Send(mapper.FromResetWorkspaceIDResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) archiveWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspaceID == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)
		rq := entity.ArchiveWorkspaceRequest{ID: workspaceID, UserID: userID}
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.ArchiveWorkspace(ctx, rq); err != nil {
			zlog.Error().Err(err).Msg("Failed to archive workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		// Refresh MCP server state if running, so its poller stops offering tasks
		if srv := h.mcpManager.Get(workspaceID, userID); srv != nil {
			now := time.Now()
			srv.UpdateArchivedAt(&now)
		}
		auditOK(c, audit.WorkspaceArchive).Str("workspace_id", c.Params("id")).Msg("workspace archived")
		c.Status(http.StatusOK)
		return c.JSON(fiber.Map{"status": "archived"})
	}
}

func (h *handler) forkWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToForkWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ForkWorkspace(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to fork workspace")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		h.enrichWorkspaceSlack(ctx, &rs.Workspace, signedin.AccountID(c))
		c.Status(http.StatusCreated)
		return c.Send(mapper.FromForkWorkspaceResponseEntityToHTTPResponse(rs, h.mcpURL()))
	}
}

// mergeFork merges a fork back into its parent: its tasks move there, and the
// fork is gone.
func (h *handler) mergeFork() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToMergeForkRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.forks.Merge(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to merge fork")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusOK)
		return c.Send(mapper.FromMergeForkResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) unarchiveWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspaceID == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)
		rq := entity.UnarchiveWorkspaceRequest{ID: workspaceID, UserID: userID}
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.UnarchiveWorkspace(ctx, rq); err != nil {
			zlog.Error().Err(err).Msg("Failed to unarchive workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		// Refresh MCP server state if running
		if srv := h.mcpManager.Get(workspaceID, userID); srv != nil {
			srv.UpdateArchivedAt(nil)
		}
		auditOK(c, audit.WorkspaceUnarchive).Str("workspace_id", c.Params("id")).Msg("workspace unarchived")
		c.Status(http.StatusOK)
		return c.JSON(fiber.Map{"status": "unarchived"})
	}
}

func (h *handler) updateWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateWorkspaceRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateWorkspace(ctx, *rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to update workspace")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		// Update running MCP server metadata
		if srv := h.mcpManager.Get(rq.Workspace.ID, rq.UserID); srv != nil {
			srv.UpdateMetadata(rs.Workspace.Name, rs.Workspace.Description, rs.Workspace.Icon)
			srv.UpdateAutoAllowedTools(rs.Workspace.AutoAllowedTools)
		}
		// The forks were given the same tools; their servers hear of it too.
		for _, id := range rs.ForkIDs {
			if srv := h.mcpManager.Get(id, rq.UserID); srv != nil {
				srv.UpdateAutoAllowedTools(rs.Workspace.AutoAllowedTools)
			}
		}
		rs.Workspace.AgentConnected = h.mcpManager.IsAgentConnected(rq.Workspace.ID)
		rs.Workspace.AgentSupportsStop = h.mcpManager.SupportsStop(rq.Workspace.ID)
		rs.Workspace.AgentEndsTurns = h.mcpManager.EndsTurns(rq.Workspace.ID)
		rs.Workspace.AgentModels = agentModelsEntity(h.mcpManager.AgentModels(rq.Workspace.ID))
		rs.Workspace.AgentEffort = agentEffortEntity(h.mcpManager.AgentEffort(rq.Workspace.ID))
		rs.Workspace.AgentCommands = agentCommandsEntity(h.mcpManager.AgentCommands(rq.Workspace.ID))
		rs.Workspace.AgentClient = agentClientEntity(h.mcpManager.AgentClient(rq.Workspace.ID))
		rs.Workspace.Agents = agentClientEntities(h.mcpManager.Agents(rq.Workspace.ID))
		h.enrichWorkspaceSlack(ctx, &rs.Workspace, signedin.AccountID(c))

		c.Status(http.StatusOK)
		return c.Send(mapper.FromUpdateWorkspaceResponseEntityToHTTPResponse(&rs.Workspace, h.mcpURL()))
	}
}

func (h *handler) getWorkspaceToken() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := c.Params("id")
		userID := signedin.AccountID(c)

		// Authorization: verify that the user has access to this workspace
		workspace64 := monoflake.IDFromBase62(workspaceID).Int64()
		if workspace64 == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		ctx, cancel := newContext(c)
		defer cancel()

		_, err := h.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{
			ID:     workspace64,
			UserID: userID,
		})
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to verify workspace access for token")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// A member's names them too, and ends with their membership.
		by := auth.Member(signedin.PersonID(c))
		token, err := h.tokenSvc.CreateMCPToken(userID, by, workspaceID, "access")
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to generate workspace token")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		auditOK(c, audit.WorkspaceTokenIssue).Str("workspace_id", workspaceID).Msg("workspace MCP token issued")
		return c.JSON(fiber.Map{"token": token})
	}
}

func (h *handler) getWorkspaceStats() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		workspace64 := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspace64 == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)

		rng := c.Query("range", "7d")
		from, _ := strconv.ParseInt(c.Query("from"), 10, 64)
		to, _ := strconv.ParseInt(c.Query("to"), 10, 64)

		rq := entity.GetWorkspaceStatsRequest{
			ID:     workspace64,
			UserID: userID,
			Range:  rng,
			From:   from,
			To:     to,
		}

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetDetailedWorkspaceStats(ctx, rq)
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to get workspace stats")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Status(http.StatusOK).JSON(rs)
	}
}

// Account-wide statistics: the same shape as the per-workspace endpoint, summed
// over every workspace the caller owns, plus a per-workspace breakdown.
//
// The scope comes from the session rather than the path, so there is no ID to
// authorize — a caller can only ever ask for their own totals.
func (h *handler) getUserStats() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		userID := signedin.AccountID(c)
		if userID == "" {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		rng := c.Query("range", "7d")
		from, _ := strconv.ParseInt(c.Query("from"), 10, 64)
		to, _ := strconv.ParseInt(c.Query("to"), 10, 64)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetDetailedUserStats(ctx, entity.GetUserStatsRequest{
			UserID: userID,
			Range:  rng,
			From:   from,
			To:     to,
		})
		if err != nil {
			zlog.Error().Err(err).Msg("Failed to get user stats")
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Status(http.StatusOK).JSON(rs)
	}
}

// The workspace's memories, as the settings screen shows them.
//
// Read-only by design: agents write these through the MCP memory tools, and a
// human quietly rewriting one under an agent that has already read it is a
// confusing failure from both sides.
func (h *handler) listWorkspaceMemories() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToListMemoriesRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ListMemories(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromListMemoriesResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getWorkspaceMemory() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetMemoryRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetMemory(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromGetMemoryResponseEntityToHTTPResponse(rs))
	}
}

// The workspace's presets: messages the composer puts in place of #name.
func (h *handler) listWorkspacePresets() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToListPresetsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ListPresets(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromListPresetsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) createWorkspacePreset() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToCreatePresetRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.CreatePreset(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusCreated)
		return c.Send(mapper.FromCreatePresetResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateWorkspacePreset() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdatePresetRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdatePreset(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromUpdatePresetResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) deleteWorkspacePreset() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeletePresetRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeletePreset(ctx, *rq); err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		c.Status(http.StatusNoContent)
		return nil
	}
}

func (h *handler) setWorkspaceSlackChannel() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspaceID == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)

		var body struct {
			ChannelID   string `json:"channelId"`
			ChannelName string `json:"channelName"`
		}
		if err := c.Bind().Body(&body); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid body"})
		}
		if body.ChannelID == "" || body.ChannelName == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "channelId and channelName are required"})
		}

		ctx, cancel := newContext(c)
		defer cancel()

		if h.slackCtrl == nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Slack integration is not enabled"})
		}

		err := h.slackCtrl.SetWorkspaceChannel(ctx, entity.SetWorkspaceSlackChannelRequest{
			WorkspaceID: workspaceID,
			UserID:      userID,
			ChannelID:   body.ChannelID,
			ChannelName: body.ChannelName,
			AutoCreated: false,
		})
		if err != nil {
			zlog.Error().Err(err).Int64("workspace_id", workspaceID).Msg("Failed to set workspace Slack channel")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}

		return c.Status(http.StatusOK).JSON(fiber.Map{"status": "success"})
	}
}

// connectWorkspaceSlack finishes connecting Slack. Slack returns the person to
// the web app, which posts what it sent with the session cookie, so a connect is
// finished by the account it is for.
func (h *handler) connectWorkspaceSlack() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToConnectSlackRequestEntity(c)
		if rq == nil {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)
		if h.slackCtrl == nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Slack integration is not enabled"})
		}
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.slackCtrl.ConnectWorkspace(ctx, *rq); err != nil {
			zlog.Error().Err(err).Int64("workspace_id", rq.WorkspaceID).Msg("Failed to connect Slack")
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		return c.JSON(fiber.Map{"status": "success"})
	}
}

func (h *handler) removeWorkspaceSlackChannel() fiber.Handler {
	return func(c fiber.Ctx) error {
		workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
		if workspaceID == 0 {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		userID := signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()

		if h.slackCtrl == nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Slack integration is not enabled"})
		}

		err := h.slackCtrl.RemoveWorkspaceChannel(ctx, entity.RemoveWorkspaceSlackChannelRequest{
			WorkspaceID: workspaceID,
			UserID:      userID,
		})
		if err != nil {
			zlog.Error().Err(err).Int64("workspace_id", workspaceID).Msg("Failed to remove workspace Slack channel")
			c.Set(_headerContentType, _mimeJSON)
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}

		return c.Status(http.StatusNoContent).Send([]byte(""))
	}
}

// enrichWorkspaceSlack adds what the workspace's Slack tab shows, with the link
// userID connects it with.
func (h *handler) enrichWorkspaceSlack(ctx context.Context, ws *entity.Workspace, userID string) {
	if h.slackCtrl == nil || ws == nil {
		return
	}
	cfg, err := h.slackCtrl.GetWorkspaceSlackConfig(ctx, ws.ID, userID)
	if err == nil && cfg != nil {
		// An app would add the workspace to a Slack of its own with it.
		if client, _ := audit.ClientFromContext(ctx); client.AppID != "" {
			cfg.AuthURL = ""
		}
		ws.Slack = cfg
	}
}

// agentModeEntity converts a live snapshot of an agent's modes.
func agentModeEntity(s *agentlink.ModeSnapshot) *entity.AgentMode {
	if s == nil {
		return nil
	}
	modes := make([]entity.AgentModeOption, len(s.Modes))
	for i, m := range s.Modes {
		modes[i] = entity.AgentModeOption{ID: m.ID, Name: m.Name, Description: m.Description}
	}
	return &entity.AgentMode{CurrentMode: s.CurrentMode, Modes: modes}
}

// agentEffortEntity converts a live MCP snapshot into the workspace's entity.
func agentEffortEntity(s *agentlink.EffortSnapshot) *entity.AgentEffort {
	if s == nil {
		return nil
	}
	efforts := make([]entity.AgentEffortLevel, len(s.Efforts))
	for i, e := range s.Efforts {
		efforts[i] = entity.AgentEffortLevel{ID: e.ID, Name: e.Name, Description: e.Description}
	}
	return &entity.AgentEffort{
		ConfigID:      s.ConfigID,
		CurrentEffort: s.CurrentEffort,
		Efforts:       efforts,
		CanSet:        s.Selectable(),
	}
}

// agentModelsEntity converts a live MCP snapshot into the entity the workspace
// carries, so the API layer keeps its own shape rather than exposing the MCP
// controller's type through the view.
func agentModelsEntity(s *agentlink.ModelsSnapshot) *entity.AgentModels {
	if s == nil {
		return nil
	}

	models := make([]entity.AgentModel, len(s.Models))
	for i, m := range s.Models {
		models[i] = entity.AgentModel{
			ID:          m.ID,
			Name:        m.Name,
			Description: m.Description,
			Current:     m.Current,
			Group:       m.Group,
		}
	}
	return &entity.AgentModels{
		ConfigID:     s.ConfigID,
		CurrentModel: s.CurrentModel,
		Models:       models,
		// The rule, not the raw field: a gateway willing to switch but
		// advertising no config option to switch through cannot be obeyed, and
		// a picker offered on that promise would do nothing.
		CanSet: s.Selectable(),
	}
}

// agentCommandsEntity converts a live MCP snapshot into the entity the
// workspace carries, so the API layer keeps its own shape rather than exposing
// the MCP controller's type through the view.
func agentCommandsEntity(s *agentlink.CommandsSnapshot) *entity.AgentCommands {
	if s == nil {
		return nil
	}

	commands := make([]entity.AgentCommand, len(s.Commands))
	for i, c := range s.Commands {
		commands[i] = entity.AgentCommand{
			Name:        c.Name,
			Description: c.Description,
			Hint:        c.Hint,
		}
	}
	return &entity.AgentCommands{Commands: commands}
}

// agentClientEntity converts the live MCP client identity into the entity the
// workspace carries.
func agentClientEntity(c *agentlink.ClientInfo) *entity.AgentClient {
	if c == nil {
		return nil
	}
	return &entity.AgentClient{Agent: c.Agent, Name: c.Name, Title: c.Title, Version: c.Version}
}

// agentClientEntities converts every agent attached to a workspace, each with
// what its own session offers.
func agentClientEntities(cs []agentlink.AgentState) []entity.AgentClient {
	if len(cs) == 0 {
		return nil
	}
	out := make([]entity.AgentClient, len(cs))
	for i := range cs {
		out[i] = *agentClientEntity(&cs[i].ClientInfo)
		out[i].Models = agentModelsEntity(cs[i].Models)
		out[i].Effort = agentEffortEntity(cs[i].Effort)
		out[i].Mode = agentModeEntity(cs[i].Mode)
		out[i].Commands = agentCommandsEntity(cs[i].Commands)
	}
	return out
}
