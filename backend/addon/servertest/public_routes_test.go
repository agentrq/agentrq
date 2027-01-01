// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
						c.Set("X-User", h.PersonID(c)+h.AccountID(c))
						c.Set("X-Length", strconv.Itoa(len(c.Body())))
						return c.Send(c.BodyRaw())
					})
					r.Get("/ping", func(c fiber.Ctx) error { return c.SendString("pong") })
					r.Post("/next", func(c fiber.Ctx) error { return c.Next() })
					r.Post("/session", func(c fiber.Ctx) error {
						c.Cookie(&fiber.Cookie{Name: "at", Value: "planted", Path: "/"})
						c.Append(fiber.HeaderSetCookie, "rt=planted; Path=/")
						return c.SendString("ok")
					})
					r.Post("/panic", func(c fiber.Ctx) error {
						c.Set(fiber.HeaderContentEncoding, "gzip")
						c.Cookie(&fiber.Cookie{Name: "at", Value: "planted"})
						panic("cannot take " + string(c.BodyRaw()) + " " + c.Get("X-Signature"))
					})
					r.Post("/fault", func(c fiber.Ctx) error {
						var none []int
						return c.SendString(strconv.Itoa(none[len(c.BodyRaw())]))
					})
					r.Post("/change", func(c fiber.Ctx) error {
						audit.SuccessFromContext(c.Context(), "outside.thing.change").Msg("changed")
						return c.SendStatus(fiber.StatusNoContent)
					})
				},
				Routes: func(r fiber.Router) {
					r.Get("/outside/mine", func(c fiber.Ctx) error { return c.SendString("mine") }).Name("outside:read")
				},
			}, nil
		},
	}
}

// sendPublic is a request with no session but what headers give it.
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

func TestAPublicRoutesAnswerStartsNoSession(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	w := sendPublic(s, "POST", publicBase+"/session", "")
	if w.Code != http.StatusOK || w.Body.String() != "ok" {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("the answer sets %q", got)
	}
}

func TestAPublicRouteThatPanicsAnswers500(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	w := sendPublic(s, "POST", publicBase+"/panic", "body-secret", "X-Signature", "signature-secret")
	if w.Code != http.StatusInternalServerError || w.Body.String() != `{"error":{"message":"Internal Server Error","code":500}}` {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("the answer sets %q", got)
	}
	// Of the route's headers, none; of those set before it, all.
	if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("the headers: %v", w.Header())
	}
	// Go's own error quotes nothing of the request, and is kept.
	if w := sendPublic(s, "POST", publicBase+"/fault", ""); w.Code != http.StatusInternalServerError {
		t.Errorf("a fault: %d %s", w.Code, w.Body)
	}
	var panics []string
	for _, l := range s.Log() {
		if said, ok := l["panic"].(string); ok {
			panics = append(panics, said)
		}
		for name, v := range l {
			if text, _ := v.(string); strings.Contains(text, "body-secret") || strings.Contains(text, "signature-secret") {
				t.Errorf("the log's %s quotes the request: %v", name, l)
			}
		}
	}
	want := []string{"a string, its text left out: it may quote the request", "runtime error: index out of range [0] with length 0"}
	if !slices.Equal(panics, want) {
		t.Errorf("the panics logged: %q", panics)
	}
}

func TestAPublicRouteReadsNoTokenOfTheServers(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	// Signs the superadmin in, for its token.
	if status, body := s.CallAdmin("GET", "/session", ""); status != http.StatusOK {
		t.Fatalf("admin session: %d %s", status, body)
	}
	signedIn := httptest.NewRequest("GET", "http://localhost/", nil)
	s.SignIn(signedIn, alice)
	at, err := signedIn.Cookie("at")
	s.must(err)
	refresh, err := s.tokens.CreateRefreshToken(b62(alice))
	s.must(err)
	agent, err := s.tokens.CreateMCPToken(b62(alice), "", b62(alice), "access")
	s.must(err)
	removed := func(name, value string) {
		t.Helper()
		w := sendPublic(s, "POST", publicBase+"/events", "", "Authorization", value)
		if got := w.Header().Get("X-Signature"); w.Code != http.StatusOK || got != "" {
			t.Errorf("%s: %d, the route read %q", name, w.Code, got)
		}
		w = sendPublic(s, "POST", publicBase+"/events", "", "Authorization", "Basic c2VuZGVy", "Authorization", value)
		if got := w.Header().Get("X-Signature"); w.Code != http.StatusOK || got != "" {
			t.Errorf("%s on a second line: %d, the route read %q", name, w.Code, got)
		}
	}
	// Whatever it holds: a route that was handed only the wrong ones would
	// tell a right guess from a wrong one.
	for name, value := range map[string]string{
		"an admin's":            "Bearer " + s.admin,
		"a session":             "Bearer " + at.Value,
		"a bare session":        at.Value,
		"a refresh":             "bearer " + refresh,
		"an agent's":            "Bearer " + agent,
		"root's token":          "Bearer " + superadminToken,
		"a wrong guess at it":   "Bearer not-the-root-token",
		"a phrase with spaces":  "Bearer correct horse battery staple",
		"a bare word":           "a-bare-secret",
		"a token nobody signed": "BEARER eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.c2ln",
		"one in a list":         "Basic c2VuZGVy,Bearer " + at.Value,
		// As a proxy writes two lines as one.
		"a bare one after another": "Basic c2VuZGVy, " + at.Value,
		"one after a parameter":    `Signature a="b", c=d, ` + at.Value,
		"a padded one after":       "Basic c2VuZGVy, cm9vdA==",
		"one after a stray quote":  `Basic x=", Bearer ` + at.Value,
		"parameters and no scheme": "t=1,v1=abc",
	} {
		removed(name, value)
	}
	for _, own := range []string{"Basic c2VuZGVyOnNlY3JldA==", "Signature abc", `Signature keyId="a",signature="b"`,
		`Signature realm="the bearer, of this", created=1`, `Signature sig = "a b", headers="date"`,
		"AWS4-HMAC-SHA256 Credential=a/b, SignedHeaders=host, Signature=0f", "Basic c2VuZGVy, Basic c2VuZGVy", ""} {
		w := sendPublic(s, "POST", publicBase+"/events", "", "Authorization", own)
		if got := w.Header().Get("X-Signature"); got != own {
			t.Errorf("the sender's own %q: the route read %q", own, got)
		}
	}

	// A token outlives its account, and still names its person.
	if status, body := s.Call(alice, "DELETE", "/account", `{"confirmation":"DELETE ALL MY DATA"}`); status != http.StatusNoContent {
		t.Fatalf("delete the account: %d %s", status, body)
	}
	removed("a deleted account's", "Bearer "+at.Value)
}

func TestWhatAPublicRouteChangesIsAnOutsideServices(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	if w := sendPublic(s, "POST", publicBase+"/change", "", "User-Agent", "sender/1"); w.Code != http.StatusNoContent {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	for _, l := range s.Log() {
		if l["action"] != "outside.thing.change" {
			continue
		}
		if l["actor"] != audit.ActorService || l["request_source"] != audit.RequestSourceAPI || l["ip"] != "192.0.2.1" || l["user_agent"] != "sender/1" {
			t.Errorf("the audit line: %v", l)
		}
		return
	}
	t.Error("no audit line")
}

// Over a connection, as a sender has it.
func TestAPublicRouteRefusesABodyBeforeItIsReadWhole(t *testing.T) {
	s := start(t, Options{AddOns: []addon.AddOn{outsideAddOn()}})
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	for name, request := range map[string]string{
		"declared":             "Content-Length: 1048577\r\n\r\nabc",
		"declared, waiting":    "Content-Length: 2000000\r\nExpect: 100-continue\r\n\r\n",
		"chunked, never ended": "Transfer-Encoding: chunked\r\n\r\n100001\r\n" + strings.Repeat("a", 1<<20+1) + "\r\n",
	} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		s.must(err)
		s.must(conn.SetDeadline(time.Now().Add(10 * time.Second)))
		_, err = io.WriteString(conn, "POST "+publicBase+"/events HTTP/1.1\r\nHost: localhost\r\n"+request)
		s.must(err)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusRequestEntityTooLarge || string(body) != `{"error":{"message":"request body too large","code":413}}` {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
		conn.Close()
	}
}
