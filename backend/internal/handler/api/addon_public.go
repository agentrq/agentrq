// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/valyala/fasthttp"

	"github.com/agentrq/agentrq/backend/audit"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// The add-ons' routes that need no sign-in, for requests from outside that
// prove themselves, such as by a signature.

const (
	// _publicPath is where they are, under the API's base path.
	_publicPath = "/public"
	// _maxPublicBody is the largest body one takes: more than a signed
	// notice needs, and little for a sender nobody knows yet to make the
	// server work through.
	_maxPublicBody = 1 << 20
	_bodyTooLarge  = "request body too large"
)

// _publicBodyWait is how long a sender has to send a public route's body: a
// test shortens it.
var _publicBodyWait = 30 * time.Second

// registerAddOnPublicRoutes adds them, each add-on's under its own name. It
// runs before the sign-in middleware, which is what makes them public.
func (h *handler) registerAddOnPublicRoutes(routes []AddOnRoutes) {
	for _, r := range routes {
		r.Add(h.router.Group(_publicPath+"/addons/"+r.AddOn, h.publicRequest))
	}
	// Past here a request needs a session: what no add-on answers is not
	// found, whether it is off or was never there.
	h.router.Use(_publicPath, func(c fiber.Ctx) error {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Not Found"})
	})
}

// underPublic is whether a route's path, the base path included, is the public
// one or under it, as Fiber matches it: in any letter case.
func underPublic(path string) bool {
	path = strings.ToLower(path) + "/"
	return strings.HasPrefix(path, _routeBasePath+_publicPath+"/")
}

// publicRequest hands a public route a request with nothing of a session, its
// body as it was sent and no larger than _maxPublicBody. The route's answer
// starts no session either, and a panic in it is a 500.
func (h *handler) publicRequest(c fiber.Ctx) (err error) {
	c.Request().Header.DelAllCookies()
	for _, v := range c.Request().Header.PeekAll(fiber.HeaderAuthorization) {
		if h.ownCredential(string(v)) {
			c.Request().Header.Del(fiber.HeaderAuthorization)
			break
		}
	}
	c.Locals(_localAuditActor, audit.ActorService)
	c.SetContext(audit.ContextWithClient(c.Context(), auditClient(c)))
	// Unpacked, an encoded body could pass the limit many times over. Every
	// line of the header is read, as c.Body reads them all, and it is then
	// removed, so that c.Body answers what was sent.
	for _, enc := range c.Request().Header.PeekAll(fiber.HeaderContentEncoding) {
		if len(enc) != 0 && !strings.EqualFold(string(enc), "identity") {
			return publicRefusal(c, fiber.StatusUnsupportedMediaType, "send the body unencoded")
		}
	}
	c.Request().Header.Del(fiber.HeaderContentEncoding)
	if len(c.Request().Body()) > _maxPublicBody {
		return publicRefusal(c, fiber.StatusRequestEntityTooLarge, _bodyTooLarge)
	}
	// What the earlier middleware set on the answer, kept over a panic.
	before := &fasthttp.ResponseHeader{}
	c.Response().Header.CopyTo(before)
	defer func() {
		if v := recover(); v != nil {
			before.CopyTo(&c.Response().Header)
			err = publicPanic(c, v)
		}
		c.Response().Header.Del(fiber.HeaderSetCookie)
		c.Response().Header.DelAllCookies()
	}()
	return c.Next()
}

// ownCredential is whether an Authorization value holds a token this server
// takes: the root access token, or a session, refresh, agent or admin token it
// signed. Any other is the sender's own, and the route reads it.
func (h *handler) ownCredential(value string) bool {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return false
	}
	token := fields[len(fields)-1]
	if h.rootToken != "" {
		if security.SecureCompare(token, h.rootToken) {
			return true
		}
		if _, err := h.adminTokenClaims(token); err == nil {
			return true
		}
	}
	// Whether this server signed it, not whether its person may still come in.
	if _, err := auth.NewAuthenticator(h.tokenSvc).Authenticate(context.Background(), token); err == nil {
		return true
	}
	if _, err := h.tokenSvc.ValidateRefreshToken(token); err == nil {
		return true
	}
	_, err := h.tokenSvc.ValidateToken(token)
	return err == nil
}

// publicPanic answers a route that panicked. Its panic may quote the request,
// so only its type is reported, but for Go's own errors, which quote none.
func publicPanic(c fiber.Ctx, v any) error {
	if _, ok := v.(runtime.Error); !ok {
		v = fmt.Sprintf("a %T, its text left out: it may quote the request", v)
	}
	recovery.Report("a public add-on route", v)
	c.Response().ResetBody()
	return publicRefusal(c, fiber.StatusInternalServerError, "Internal Server Error")
}

func publicRefusal(c fiber.Ctx, status int, message string) error {
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(mapper.FromMessageToHTTPResponse(message, status))
}

// The two below run in front of Fiber, which reads a body whole, up to its own
// larger limit and for as long as the sender takes, before any route sees it.

// mayBePublic is whether Fiber may route p to a public route.
func mayBePublic(p string) bool {
	// Fiber resolves "." and "..", percent-encoded ones too, which net/http
	// leaves in place: with one, it may be any route.
	for _, segment := range strings.Split(p, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return underPublic(path.Clean(p))
}

// PublicDeadline limits how long the body of a public route's request is read
// for, whoever reads it: the route, or net/http after a throttle's refusal.
// net/http lifts the limit once the body has been read.
func PublicDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 && mayBePublic(r.URL.Path) {
			// Fails only on a writer with no connection behind it.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(_publicBodyWait))
		}
		next.ServeHTTP(w, r)
	})
}

// PublicBody reads the body of a public route's request, and refuses one that
// is too large as soon as that shows.
func PublicBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength == 0 || !mayBePublic(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if r.ContentLength > _maxPublicBody {
			refuseBody(w, http.StatusRequestEntityTooLarge, _bodyTooLarge)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, _maxPublicBody))
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			refuseBody(w, http.StatusRequestEntityTooLarge, _bodyTooLarge)
		case errors.Is(err, os.ErrDeadlineExceeded):
			refuseBody(w, http.StatusRequestTimeout, "the request body took too long")
		case err != nil:
			refuseBody(w, http.StatusBadRequest, "the request body was cut short")
		default:
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			next.ServeHTTP(w, r)
		}
	})
}

// refuseBody answers and gives up the connection, the rest of the body unread.
func refuseBody(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Connection", "close")
	w.Header().Set(_headerContentType, _mimeJSON)
	w.WriteHeader(status)
	_, _ = w.Write(mapper.FromMessageToHTTPResponse(message, status))
}
