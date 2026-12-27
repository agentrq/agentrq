// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
)

const publicBase = "/api/v1/public/addons/outside"

// outsideAddOn takes requests from outside: its routes answer with what they
// were given of the request.
func outsideAddOn() addon.AddOn {
	return addon.AddOn{
		Name: "outside", Block: "outside", Defaults: []byte("enabled: false\n"),
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{
				PublicRoutes: func(r fiber.Router) {
					r.Post("/events", func(c fiber.Ctx) error {
						h.Audit(c, "outside.event.receive").Msg("taken")
						c.Set("X-Cookie", c.Get(fiber.HeaderCookie)+c.Cookies("at")+c.Cookies("rt"))
						c.Set("X-Signature", c.Get("Authorization"))
						c.Set("X-User", h.UserID(c))
						c.Set("X-Length", strconv.Itoa(len(c.Body())))
						return c.Send(c.BodyRaw())
					})
					r.Get("/ping", func(c fiber.Ctx) error { return c.SendString("pong") })
					r.Post("/next", func(c fiber.Ctx) error { return c.Next() })
				},
				Routes: func(r fiber.Router) {
					r.Get("/outside/mine", func(c fiber.Ctx) error { return c.SendString("mine") }).Name("outside:read")
				},
			}, nil
		},
	}
}

// send is a request with no session but what headers give it.
func sendPublic(s *Server, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestAPublicRouteTakesARequestWithNoSignIn(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})

	// The body's bytes as they were sent, which a signature is made over.
	body := "{\"id\": \"evt_1\",  \"x\":\"\x00é\"}\r\n"
	w := sendPublic(s, "POST", publicBase+"/events", body, "Content-Type", "application/json", "Authorization", "Signature abc")
	if w.Code != http.StatusOK || w.Body.String() != body {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-Signature"); got != "Signature abc" {
		t.Errorf("the sender's own credential: %q", got)
	}

	// Nothing of a session, whoever's cookies come along.
	signedIn := httptest.NewRequest("POST", "http://localhost"+publicBase+"/events", nil)
	s.SignIn(signedIn, alice)
	signedIn.AddCookie(&http.Cookie{Name: "rt", Value: "refresh"})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, signedIn)
	if rec.Code != http.StatusOK {
		t.Fatalf("with cookies: %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("X-Cookie"); got != "" {
		t.Errorf("the route read the cookies %q", got)
	}
	if got := rec.Header().Get("X-User"); got != "" {
		t.Errorf("the route read the user %q", got)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("the answer sets %q", got)
	}

	// An outside service did it, and no user.
	var lines int
	for _, l := range s.Log() {
		if l["audit"] != nil && l["action"] == "outside.event.receive" {
			lines++
			if user, _ := l["user_id"].(string); l["actor"] != audit.ActorService || user != "" {
				t.Errorf("the audit line: %v", l)
			}
		}
	}
	if lines != 2 {
		t.Errorf("%d audit lines, want 2", lines)
	}

	if w := sendPublic(s, "GET", publicBase+"/ping", ""); w.Code != http.StatusOK || w.Body.String() != "pong" {
		t.Errorf("a GET: %d %s", w.Code, w.Body)
	}

	// The add-on's signed-in routes still need a session.
	if status, _ := s.Call(0, "GET", "/outside/mine", ""); status != http.StatusUnauthorized {
		t.Errorf("a signed-in route with no session: %d", status)
	}
	if status, body := s.Call(alice, "GET", "/outside/mine", ""); status != http.StatusOK || body != "mine" {
		t.Errorf("a signed-in route: %d %s", status, body)
	}
}

func TestAPublicRouteLimitsItsBody(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	most := strings.Repeat("a", 1<<20)

	if w := sendPublic(s, "POST", publicBase+"/events", most); w.Code != http.StatusOK || w.Body.Len() != len(most) {
		t.Errorf("the largest body: %d, %d bytes", w.Code, w.Body.Len())
	}
	if w := sendPublic(s, "POST", publicBase+"/events", most+"a"); w.Code != http.StatusRequestEntityTooLarge || w.Header().Get("X-Length") != "" {
		t.Errorf("a byte over: %d %s", w.Code, w.Body)
	}
	// An encoded body is refused: unpacked, it could pass the limit many
	// times over.
	if w := sendPublic(s, "POST", publicBase+"/events", "not really gzip", "Content-Encoding", "gzip"); w.Code != http.StatusUnsupportedMediaType || w.Header().Get("X-Length") != "" {
		t.Errorf("an encoded body: %d %s", w.Code, w.Body)
	}
	// Every line of it counts, not the first alone.
	if w := sendPublic(s, "POST", publicBase+"/events", "not really gzip", "Content-Encoding", "identity", "Content-Encoding", "gzip"); w.Code != http.StatusUnsupportedMediaType || w.Header().Get("X-Length") != "" {
		t.Errorf("a second encoding: %d %s", w.Code, w.Body)
	}
	if w := sendPublic(s, "POST", publicBase+"/events", "plain", "Content-Encoding", "identity"); w.Code != http.StatusOK || w.Body.String() != "plain" {
		t.Errorf("an identity body: %d %s", w.Code, w.Body)
	}
}

func TestAPublicRouteIsNotFoundUnlessItsAddOnIsOn(t *testing.T) {
	notFound := func(t *testing.T, s *Server, paths ...string) {
		t.Helper()
		for _, path := range paths {
			for _, method := range []string{"GET", "POST", "DELETE"} {
				w := sendPublic(s, method, path, "")
				if body, _ := io.ReadAll(w.Body); w.Code != http.StatusNotFound || string(body) != `{"error":"Not Found"}` {
					t.Errorf("%s %s: %d %s", method, path, w.Code, body)
				}
			}
		}
	}
	all := []string{
		publicBase + "/events", publicBase + "/ping", publicBase, publicBase + "x/ping",
		"/api/v1/public", "/api/v1/public/", "/api/v1/public/addons/nobody/events",
		"/API/V1/Public/addons/outside/events",
	}

	t.Run("off", func(t *testing.T) {
		notFound(t, start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}, Config: map[string]string{"outside": "enabled: false"}}), all...)
	})
	t.Run("not linked", func(t *testing.T) {
		notFound(t, start(t, Options{}), all...)
	})
	t.Run("on", func(t *testing.T) {
		s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
		notFound(t, s, publicBase+"/missing", publicBase+"x/ping", "/api/v1/public", "/api/v1/public/addons/nobody/events")
		// A route that passes a request on passes it to no other.
		if w := sendPublic(s, "POST", publicBase+"/next", ""); w.Code != http.StatusNotFound {
			t.Errorf("passed on: %d %s", w.Code, w.Body)
		}
		// A path that only starts like the public one still needs a session.
		if w := sendPublic(s, "GET", "/api/v1/publicity", ""); w.Code != http.StatusUnauthorized {
			t.Errorf("/api/v1/publicity: %d %s", w.Code, w.Body)
		}
	})
}

func TestAPublicRouteIsRateLimitedAsAnyOther(t *testing.T) {
	s := start(t, Options{
		AddOns: []addon.AddOn{outsideAddOn()},
		Config: map[string]string{"ratelimit": "{enabled: true, maxPerIP: 2, maxPerUser: 100, window: 1h}"},
	})
	for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
		if w := sendPublic(s, "GET", publicBase+"/ping", ""); w.Code != want {
			t.Errorf("request %d: %d, want %d", i+1, w.Code, want)
		}
	}
}
