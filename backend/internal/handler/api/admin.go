// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

const (
	// _adminCookie is the operator's session, apart from any user's: it is
	// scoped to /admin/v1 and is never accepted as a user session.
	_adminCookie     = "adm"
	_adminSessionTTL = 30 * time.Minute
	// _adminAudience marks an admin token, so no other token of the server's
	// could pass for one even if it shared the key.
	_adminAudience = "agentrq-admin"
	// _adminLoginWindow is how often one client may try the root token at each
	// of the two places that accept it, here and rootLogin. Here every try
	// counts, right or wrong; there the right token gives its try back.
	_adminLoginWindow = 10 * time.Minute
	_errOtherSite     = "sign-in from another site refused: reload the page and try again"
)

// loginAttempts remembers each client's last try of the root token at one
// sign-in. The zero value is ready to use.
type loginAttempts struct {
	mu        sync.Mutex
	last      map[string]time.Time
	nextPrune time.Time
}

// allow records an attempt from key at now, and reports whether it is the
// first in the window. Entries are pruned at most once a window, so a flood
// of addresses costs one sweep per window, not one per attempt.
func (l *loginAttempts) allow(key string, now time.Time, window time.Duration) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = make(map[string]time.Time)
	}
	if !now.Before(l.nextPrune) {
		for k, t := range l.last {
			if now.Sub(t) >= window {
				delete(l.last, k)
			}
		}
		l.nextPrune = now.Add(window)
	}
	if t, ok := l.last[key]; ok && now.Sub(t) < window {
		return false, window - now.Sub(t)
	}
	l.last[key] = now
	return true, 0
}

// giveBack forgets key's last attempt.
func (l *loginAttempts) giveBack(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.last, key)
}

// clientIP names the client the sign-in throttle counts tries for: the peer,
// which clientip's middleware has already replaced with the client a trusted
// proxy names. No header is read here.
func clientIP(c fiber.Ctx) string {
	return c.RequestCtx().RemoteIP().String()
}

// fromAnotherSite reports whether another site's page sent the request, for the
// two sign-ins that take the root token and for signing out. Browsers send Sec-Fetch-Site to HTTPS
// and localhost only; without it the Origin must be the server's own. Behind a
// proxy that changes the Host the server may not know its own, so its page can
// also say so with X-Requested-With, which CORS lets no other site send. A
// request with neither header, as from a script, is from no site.
func (h *handler) fromAnotherSite(c fiber.Ctx) bool {
	site, origin := c.Get("Sec-Fetch-Site"), c.Get(fiber.HeaderOrigin)
	switch {
	case site == "same-origin", site == "none", site == "" && origin == "":
		return false
	case site == "" && c.Get(fiber.HeaderXRequestedWith) != "":
		return false
	}
	return !h.isOwnOrigin(c, origin)
}

// isOwnOrigin reports whether origin is the one c was addressed at, or one the
// web app is configured at.
func (h *handler) isOwnOrigin(c fiber.Ctx, origin string) bool {
	origin = strings.ToLower(origin)
	_, host, ok := strings.Cut(origin, "://")
	return ok && (host == strings.ToLower(c.Host()) || slices.Contains(h.deployment.AppOrigins(), origin))
}

// registerAdminRoutes adds the operator's routes, apart from the users' API:
// the sign-in under /auth/admin, and everything else under /admin/v1 behind
// the admin session. The user session middleware is on /api/v1 alone, so
// neither ever reaches it. An add-on's are under a prefix of its own, so none
// of its paths or middleware reaches the server's.
func (h *handler) registerAdminRoutes(root fiber.Router, addOns ...AddOnRoutes) {
	login := root.Group("/auth/admin")
	login.Post("/login", h.adminLogin())
	login.Post("/logout", h.adminLogout())
	h.registerAdminOIDCLoginRoutes(login)

	r := root.Group("/admin/v1", h.adminMiddleware())
	h.registerAdminUserRoutes(r)
	h.registerAdminHookRoutes(r)
	h.registerAdminConfigRoutes(r)
	h.registerAdminClusterRoutes(r)
	h.registerAdminMailRoutes(r)
	h.registerAdminMaintenanceRoutes(r)
	h.registerAdminMailingRoutes(r)
	for _, a := range addOns {
		a.Add(r.Group("/addons/" + a.AddOn))
	}
}

// adminMiddleware refuses a request without an admin session, and names the
// admin to the audit trail: actor is the role, user_id the id.
func (h *handler) adminMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		id, err := h.adminSession(c)
		if err != nil {
			zlog.Error().Err(err).Msg("admin session")
			return sendError(c, err)
		}
		if id == 0 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "admin session required"})
		}
		setAdmin(c, id)
		c.SetContext(audit.ContextWithClient(c.Context(), auditClient(c)))
		return c.Next()
	}
}

// adminRole is the role of the admin id, as the audit trail names it.
func adminRole(id int64) string {
	if id == entity.SuperAdminID {
		return audit.ActorSysSuperAdmin
	}
	return audit.ActorSysAdmin
}

// setAdmin makes id who the request's audit lines are from.
func setAdmin(c fiber.Ctx, id int64) {
	c.Locals(_localAuditActor, adminRole(id))
	// An admin is a person who works on no account.
	signedin.Set(c, monoflake.ID(id).String(), "")
	// What an admin does is written in maintenance too.
	c.SetContext(writepass.WithAdmin(c.Context()))
}

// superAdminOnly refuses action to every admin but the superadmin.
func superAdminOnly(action audit.Action) fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Locals(_localAuditActor) == audit.ActorSysSuperAdmin {
			return c.Next()
		}
		auditFailedAs(c, action, audit.ActorSysAdmin, "sys_superadmin_required").Msg("admin change refused")
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusForbidden).Send(mapper.FromMessageToHTTPResponse("Only the superadmin can do this.", fiber.StatusForbidden))
	}
}

func (h *handler) adminCookiePath() string {
	return h.basePath + "/admin/v1"
}

// ownRootToken is the root access token, or empty when it is not the operator's
// own: everything it opens or signs is then closed, as with none set.
func ownRootToken(token string) string {
	if security.UsableRootToken(token) {
		return token
	}
	return ""
}

// adminKey signs admin tokens. Derived from the root access token rather than
// the JWT secrets, so a user token can never verify as an admin one, and
// rotating the root token ends every admin session. Stateless, so any
// instance can check a token another issued. The region is in it because
// regions may share the root token, and a session is for one of them.
func (h *handler) adminKey() []byte {
	mac := hmac.New(sha256.New, []byte(h.rootToken))
	mac.Write([]byte(_adminAudience + h.deployment.Region))
	return mac.Sum(nil)
}

// adminClaims are an admin token's: the subject is the admin's id.
type adminClaims struct {
	jwt.RegisteredClaims
	// SignInID is the provider's, see entity.AdminSession.
	SignInID string `json:"signInId"`
}

// adminToken mints a short-lived admin JWT for the session, expiring at
// expiresAt.
func (h *handler) adminToken(s entity.AdminSession, expiresAt time.Time) string {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, adminClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   monoflake.ID(s.ID).String(),
			Audience:  jwt.ClaimStrings{_adminAudience},
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
		SignInID: monoflake.ID(s.SignInID).String(),
	})
	// HS256 with a byte key cannot fail to sign.
	signed, _ := token.SignedString(h.adminKey())
	return signed
}

// adminSession is the id of the admin whose unexpired token the request
// carries, as a bearer or as the admin cookie; 0 for none, and always when no
// root token is configured. An admin other than the superadmin is looked up
// at every request, so deleting one, or turning off or replacing the provider,
// ends the sessions at once.
func (h *handler) adminSession(c fiber.Ctx) (int64, error) {
	if h.rootToken == "" {
		return 0, nil
	}
	verified := func(token string) (claims adminClaims, err error) {
		_, err = jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return h.adminKey(), nil },
			jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithAudience(_adminAudience),
			jwt.WithExpirationRequired(),
		)
		return claims, err
	}
	token, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
	if !ok {
		token = auth.OwnCookie(cookieValues(c, _adminCookie), verified)
	}
	claims, err := verified(token)
	if err != nil {
		return 0, nil
	}
	id := monoflake.IDFromBase62(claims.Subject).Int64()
	if id == entity.SuperAdminID {
		return id, nil
	}
	if h.appAdmins == nil {
		return 0, nil
	}
	if active, err := h.appAdmins.Active(c.Context(), entity.AdminSession{ID: id, SignInID: monoflake.IDFromBase62(claims.SignInID).Int64()}); err != nil || !active {
		return 0, err
	}
	return id, nil
}

// startAdminSession opens the session s, by method, and returns the token it
// also set as the admin cookie.
func (h *handler) startAdminSession(c fiber.Ctx, s entity.AdminSession, method string) string {
	expiresAt := time.Now().Add(_adminSessionTTL)
	token := h.adminToken(s, expiresAt)
	h.setSession(c, _adminCookie, token, expiresAt, h.adminCookiePath())
	setAdmin(c, s.ID)
	auditAdmin(c, audit.AdminLogin).Str("method", method).Msg("admin signed in")
	return token
}

// adminLogin exchanges the root access token for the superadmin's JWT, set
// as the admin cookie and returned for scripts to send as a bearer.
func (h *handler) adminLogin() fiber.Handler {
	return func(c fiber.Ctx) error {
		// Another site's page could otherwise use up its visitor's try.
		if h.fromAnotherSite(c) {
			auditFailedAs(c, audit.AdminLogin, audit.ActorSysSuperAdmin, "cross_site").Msg("admin sign-in refused")
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": _errOtherSite})
		}
		if ok, wait := h.adminLogins.allow(audit.ClientKey(clientIP(c)), time.Now(), _adminLoginWindow); !ok {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(wait.Seconds())+1))
			auditFailedAs(c, audit.AdminLogin, audit.ActorSysSuperAdmin, "rate_limited").Msg("admin sign-in refused")
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "too many attempts"})
		}
		var req struct {
			RootToken string `json:"rootToken"`
		}
		if err := c.Bind().Body(&req); err != nil {
			auditFailedAs(c, audit.AdminLogin, audit.ActorSysSuperAdmin, "invalid_payload").Msg("admin sign-in refused")
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid payload"})
		}
		if h.rootToken == "" || !security.SecureCompare(req.RootToken, h.rootToken) {
			auditFailedAs(c, audit.AdminLogin, audit.ActorSysSuperAdmin, "invalid_token").Msg("admin sign-in refused")
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid root token"})
		}
		return c.JSON(fiber.Map{"token": h.startAdminSession(c, entity.AdminSession{ID: entity.SuperAdminID}, _methodRoot)})
	}
}

// adminLogout ends the admin session in this browser.
func (h *handler) adminLogout() fiber.Handler {
	return func(c fiber.Ctx) error {
		// Only a session that was there ends: the route is public, so anyone
		// could otherwise write admin sign-outs into the trail.
		if id, _ := h.adminSession(c); id != 0 {
			setAdmin(c, id)
			auditAdmin(c, audit.AdminLogout).Msg("admin signed out")
		}
		h.setSession(c, _adminCookie, "", time.Now().Add(-time.Hour), h.adminCookiePath())
		return c.JSON(fiber.Map{"status": "ok"})
	}
}

// sendError answers with the generic mapping of err.
func sendError(c fiber.Ctx, err error) error {
	c.Set(_headerContentType, _mimeJSON)
	e, status := mapper.FromErrorToHTTPResponse(err)
	return c.Status(status).Send(e)
}
