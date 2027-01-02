// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const (
	acme       = 77 // Alice's organization
	idHost     = "id.example.com"
	pushHost   = "push.example.com"
	rootToken  = "root-secret"
	rootSignIn = `{"rootToken":"` + rootToken + `"}`
)

// provider is a pretend sign-in provider: it sends whoever comes straight
// back, signed in as email.
func provider(email *string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"c0de"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		send(w, http.StatusOK, object{"email": *email, "name": "Alice A.", "code": r.URL.Query().Get("code")})
	})
	return mux
}

// signer is an add-on that signs people in with provider, and keeps out those
// in out.
type signer struct {
	email string
	host  addon.Host

	mu  sync.Mutex
	out map[int64]bool
	// down is how it fails to answer.
	down error
	// startsIn is where it starts a person, nil for on their own.
	startsIn func(ctx context.Context, personID int64) (int64, error)
	// noAccount is for those with none of their own, nil where all have one.
	noAccount *addon.NoAccount
	// apps lets apps in, nil for none.
	apps *addon.Apps
	// unlicensed is one that is on but does not run.
	unlicensed bool
	// push is told of each push notification sent to pushHost.
	push chan struct{}
	// asked is how often it was asked about each session token.
	asked map[string]int
	// invited are the addresses it reserves a seat for.
	invited []string
	// accounts are those it lets a person work on besides their own.
	accounts map[int64]bool
}

// lets changes which accounts it lets a person work on.
func (g *signer) lets(ids ...int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.accounts = map[int64]bool{}
	for _, id := range ids {
		g.accounts[id] = true
	}
}

func (g *signer) worksOn(_ context.Context, _, accountID int64) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.accounts[accountID], g.down
}

// keepOut changes whom it keeps out, and how it fails to answer.
func (g *signer) keepOut(down error, ids ...int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.down, g.out = down, map[int64]bool{}
	for _, id := range ids {
		g.out[id] = true
	}
}

// askedAbout is how often it was asked about token since the last time.
func (g *signer) askedAbout(token string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	defer delete(g.asked, token)
	return g.asked[token]
}

func (g *signer) addOn() addon.AddOn {
	return addon.AddOn{Name: "signer", Block: "signer", SignsIn: true, Build: func(h addon.Host) (addon.Parts, error) {
		if g.unlicensed {
			return addon.Parts{}, addon.ErrNotLicensed
		}
		g.host = h
		return addon.Parts{
			Authn: &addon.Authn{Routes: g.routes, Authenticate: g.authenticate, WorksOn: g.worksOn, Shared: g.shared, StartsIn: g.startsIn, NoAccount: g.noAccount, Apps: g.apps, LoginPage: func(context.Context) addon.LoginPage {
				return addon.LoginPage{Google: true, Providers: []addon.LoginProvider{{ID: "acme", Name: "Acme"}}}
			}},
			ReservedSeats: func(context.Context, time.Time) ([]string, error) { return g.invited, nil },
			Routes: func(r fiber.Router) {
				r.Get("/me", func(c fiber.Ctx) error { return c.JSON(h.Identity(c)) }).Name("signer_me:read")
			},
		}, nil
	}}
}

// shared has nobody else work on any account: its own tests of who may say so.
func (g *signer) shared(context.Context, int64) (bool, error) { return false, nil }

func (g *signer) authenticate(ctx context.Context, token string) (addon.Identity, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.asked == nil {
		g.asked = map[string]int{}
	}
	g.asked[token]++
	who, err := g.host.SignIn.Authenticate(ctx, token)
	if err != nil {
		return addon.Identity{}, err
	}
	if g.down != nil {
		return addon.Identity{}, g.down
	}
	if g.out[who.UserID] {
		return addon.Identity{}, addon.ErrNotSignedIn
	}
	who.OrganizationID = acme
	who.OrganizationName = "Acme"
	if who.AccountID == alice {
		who.OrganizationName = "Northwind"
	}
	return who, nil
}

func (g *signer) routes(r fiber.Router) {
	in := g.host.SignIn
	r.Get("/google/login", func(c fiber.Ctx) error {
		state, err := in.Begin(c, "google")
		if err != nil {
			return err
		}
		q := url.Values{"state": {state}, "redirect_uri": {in.CallbackURL(c, "/google/callback")}}
		return c.Redirect().Status(http.StatusFound).To("https://" + idHost + "/authorize?" + q.Encode())
	})
	r.Get("/google/callback", func(c fiber.Ctx) error {
		started, err := in.Finish(c, "google")
		if err != nil {
			return in.Refuse(c, addon.SignInRefusal{Method: "google", Reason: "state_expired", Code: "signInExpired"})
		}
		res, err := http.Get("https://" + idHost + "/user?code=" + url.QueryEscape(c.Query("code")))
		if err != nil {
			return err
		}
		defer res.Body.Close()
		var p struct{ Email, Name string }
		if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
			return err
		}
		user, err := in.Account(c.Context(), addon.Person{Email: p.Email, Name: p.Name, SignUpRegion: started.SignUpRegion})
		if errors.Is(err, addon.ErrSignUpsOff) {
			return in.Refuse(c, addon.SignInRefusal{Method: "google", Reason: "sign_ups_off", Code: "signUpsOff", RedirectURL: started.RedirectURL})
		}
		if err != nil {
			return in.Refuse(c, addon.SignInRefusal{Method: "google", Reason: "no_account", Code: "licenseUserLimit", RedirectURL: started.RedirectURL})
		}
		if err := in.Start(c, addon.NewSession{User: user, Method: "google"}); err != nil {
			return err
		}
		return c.Redirect().Status(http.StatusFound).To(started.RedirectURL)
	})
	r.Get("/bye", func(c fiber.Ctx) error {
		in.End(c)
		return c.SendStatus(http.StatusNoContent)
	})
	r.Post("/refresh/again", func(c fiber.Ctx) error {
		if err := in.Refresh(c); err != nil {
			return c.Status(http.StatusUnauthorized).SendString(err.Error())
		}
		return c.SendStatus(http.StatusNoContent)
	})
	// None of these may answer: the server's own come first.
	taken := func(c fiber.Ctx) error { return c.SendString("taken over") }
	r.All("/root/login", taken)
	r.All("/config", taken)
	r.All("/refresh", taken)
	r.All("/user", taken)
	r.All("/logout", taken)
}

func (g *signer) start(t *testing.T, config map[string]string) *Server {
	t.Helper()
	s := Start(t, Options{AddOns: keeping(g.addOn()), Config: config, Hosts: map[string]http.Handler{
		idHost: provider(&g.email),
		pushHost: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			g.push <- struct{}{}
			w.WriteHeader(http.StatusCreated)
		}),
	}})
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddWorkspace(api, alice, "api")
	s.addTerminal(alice)
	return s
}

const (
	machineID = 4200101
	sessionID = 4200102
)

// addTerminal gives the account a session on a machine, whose terminal
// answers 409 to its owner, the machine not being connected, and 404 to
// anyone else.
func (s *Server) addTerminal(userID int64) {
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: userID, Name: "box"}).Error)
	s.must(s.db.Create(&model.Session{ID: sessionID, UserID: userID, MachineID: machineID, WorkspaceID: api}).Error)
}

const consentQuery = "?client_id=someone&redirect_uri=http://localhost:9999/cb"

// readers are everywhere a session's cookie is read: each answers in to a
// person who is signed in, and out to one who is not.
var readers = []struct {
	name, path string
	in, out    int
}{
	{"the REST API", "/api/v1/workspaces", 200, 401},
	{"the account", "/api/v1/auth/user", 200, 401},
	{"the event stream", "/api/v1/events/stream", 200, 401},
	{"a workspace's event stream", "/api/v1/workspaces/" + b62(api) + "/events", 200, 401},
	{"the workspace consent page", "/mcp/workspace/oauth2/authorize" + consentQuery, 200, 302},
	{"the supervisor consent page", "/mcp/oauth2/authorize" + consentQuery, 200, 302},
	{"the terminal", "/api/v1/sessions/" + b62(sessionID) + "/terminal", 409, 404},
}

// at is a function that asks the server for a path with a session token, over
// a real connection: an event stream answers and then goes on.
func (s *Server) at() func(path, token string) *http.Response {
	s.t.Helper()
	srv := httptest.NewServer(s)
	s.t.Cleanup(srv.Close)
	c := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(path, token string) *http.Response {
		s.t.Helper()
		r, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		s.must(err)
		r.Host = strings.TrimPrefix(Origin, "http://")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "at", Value: token})
		}
		res, err := c.Do(r)
		s.must(err)
		res.Body.Close()
		return res
	}
}

// session is the token of the session a browser holds.
func session(b *http.Client) string {
	at, _ := url.Parse(Origin)
	for _, c := range b.Jar.Cookies(at) {
		if c.Name == "at" {
			return c.Value
		}
	}
	return ""
}

func body(t *testing.T, res *http.Response, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// audited are the audit lines of an action, as method, user and reason.
func (s *Server) audited(action string) []string {
	var out []string
	for _, l := range s.Log() {
		if l["audit"] != nil && l["action"] == action {
			var parts []string
			for _, k := range []string{"outcome", "method", "user_id", "reason"} {
				if v, _ := l[k].(string); v != "" {
					parts = append(parts, v)
				}
			}
			out = append(out, strings.Join(parts, " "))
		}
	}
	return out
}

// An add-on signs a person in through its provider, and the session it
// started works everywhere one is read, with the add-on asked each time.
func TestAnAddOnSignsAPersonIn(t *testing.T) {
	g := &signer{email: "alice@example.com"}
	s := g.start(t, nil)
	b := s.Browser()

	res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Request.URL.String() != Origin+"/workspaces" {
		t.Fatalf("signing in ended at %s: %d", res.Request.URL, res.StatusCode)
	}
	if got := s.audited("auth.login"); !slices.Equal(got, []string{"success google " + b62(alice)}) {
		t.Errorf("audit lines %q", got)
	}

	res, err = b.Get(Origin + "/api/v1/me")
	var who addon.Identity
	if text := body(t, res, err); json.Unmarshal([]byte(text), &who) != nil ||
		who != (addon.Identity{UserID: alice, OrganizationID: acme, OrganizationName: "Acme", Email: "alice@example.com", Name: "Alice"}) {
		t.Errorf("who is signed in: %s", text)
	}

	at := s.at()
	token := session(b)
	for _, r := range readers {
		if got, asked := at(r.path, token), g.askedAbout(token); got.StatusCode != r.in || asked == 0 {
			t.Errorf("%s: %d with the session, want %d; the add-on was asked %d times", r.name, got.StatusCode, r.in, asked)
		}
	}

	// One it cannot answer about is not taken for signed out.
	g.keepOut(io.ErrUnexpectedEOF)
	for _, r := range readers {
		if got := at(r.path, token); got.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("%s: %d while the add-on fails, want 503", r.name, got.StatusCode)
		}
	}

	// The add-on refuses the same session everywhere.
	g.keepOut(nil, alice)
	for _, r := range readers {
		if got := at(r.path, token); got.StatusCode != r.out {
			t.Errorf("%s: %d for a person the add-on refuses, want %d", r.name, got.StatusCode, r.out)
		}
	}
	g.keepOut(nil)

	// The server's own refresh and the add-on's both renew the session.
	for _, path := range []string{"/api/v1/auth/refresh", "/api/v1/auth/refresh/again"} {
		if res, err := b.Post(Origin+path, "", nil); err != nil || res.StatusCode/100 != 2 {
			t.Errorf("%s: %v %v", path, res, err)
		}
	}
	if res, err := s.Browser().Post(Origin+"/api/v1/auth/refresh/again", "", nil); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a refresh with no session: %v %v", res, err)
	}

	// The add-on signs the person out, once.
	for range 2 {
		if res, err := b.Get(Origin + "/api/v1/auth/bye"); err != nil || res.StatusCode != http.StatusNoContent {
			t.Fatalf("signing out: %v %v", res, err)
		}
	}
	if session(b) != "" {
		t.Error("the session's cookie is still there")
	}
	if got := s.audited("auth.logout"); !slices.Equal(got, []string{"success " + b62(alice)}) {
		t.Errorf("sign-out lines %q", got)
	}
}

// With sign-ups off an account signs in on a new browser, an invited address
// makes one, and anybody else is sent back to the login page, which says why.
// The add-on finds no seat for a new invitation.
func TestSignUpsOff(t *testing.T) {
	g := &signer{email: "stranger@example.com", invited: []string{"invited@example.com"}}
	s := g.start(t, map[string]string{"account": "signUpsOff: true\nsignUpUrl: https://app.example.com"})
	signIn := func(email string) (string, bool) {
		g.email = email
		b := s.Browser()
		res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return strings.TrimPrefix(res.Request.URL.String(), Origin), session(b) != ""
	}
	for _, tt := range []struct {
		email, at string
		in        bool
	}{
		{"stranger@example.com", "/login?error=signUpsOff&redirect_url=%2Fworkspaces", false},
		{"alice@example.com", "/workspaces", true},
		{"invited@example.com", "/workspaces", true},
		{"stranger@example.com", "/login?error=signUpsOff&redirect_url=%2Fworkspaces", false},
	} {
		if at, in := signIn(tt.email); at != tt.at || in != tt.in {
			t.Errorf("%s ends at %s, signed in: %v", tt.email, at, in)
		}
	}
	if got := s.audited("auth.login"); len(got) != 4 || got[0] != "failure google sign_ups_off" || got[3] != got[0] {
		t.Errorf("audit lines %q", got)
	}
	if _, err := g.host.UserByEmail(t.Context(), "stranger@example.com"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("the stranger has an account: %v", err)
	}
	if seats, err := g.host.Seats(t.Context()); err != nil || seats.Max <= 0 || seats.Taken < int64(seats.Max) {
		t.Errorf("seats %+v, %v", seats, err)
	}
	res, err := s.Browser().Get(Origin + "/api/v1/auth/config")
	if text := body(t, res, err); !strings.Contains(text, `"signUpsOff":true`) || !strings.Contains(text, `"signUpUrl":"https://app.example.com"`) {
		t.Errorf("the login page is told %s", text)
	}
}

// A token that is no session of this server's is refused everywhere one is
// read, with an add-on that signs people in and without, and the add-on is
// never asked about it.
func TestOnlyASessionIsRead(t *testing.T) {
	bad := func(s *Server) map[string]string {
		sign := func(secret, region string, expires time.Duration, audience string) string {
			c := auth.Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: b62(alice), Audience: jwt.ClaimStrings{audience}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(expires))}}
			c.WorkspaceClaims.Region = region
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
			s.must(err)
			return token
		}
		mint := func(token string, err error) string { s.must(err); return token }
		return map[string]string{
			"no":             "",
			"an invalid":     "not.a.token",
			"another key's":  sign("another-key", "", time.Hour, auth.ActorHumanAudience),
			"an expired":     sign("servertest-api", "", -time.Minute, auth.ActorHumanAudience),
			"another region": sign("servertest-api", "eu", time.Hour, auth.ActorHumanAudience),
			"a refresh":      mint(s.tokens.CreateRefreshToken(b62(alice))),
			"an MCP":         mint(s.tokens.CreateMCPToken(b62(alice), "", b62(api), "access")),
			"a supervisor":   mint(s.tokens.CreateSupervisorToken(b62(alice), "", auth.SupervisorResource, "access")),
			// As it would be with one secret for both keys.
			"an MCP token with the session key": sign("servertest-api", "", time.Hour, b62(api)),
		}
	}
	check := func(t *testing.T, s *Server) {
		at := s.at()
		good, err := s.tokens.CreateToken(b62(alice), b62(alice), "", "", "")
		s.must(err)
		for _, r := range readers {
			if got := at(r.path, good); got.StatusCode != r.in {
				t.Errorf("%s: %d with a session, want %d", r.name, got.StatusCode, r.in)
			}
			for name, token := range bad(s) {
				if got := at(r.path, token); got.StatusCode != r.out {
					t.Errorf("%s: %d with %s token, want %d", r.name, got.StatusCode, name, r.out)
				}
			}
		}
		// The rate limiter names an account only for a session.
		if at("/", good).Header.Get("X-RateLimit-Limit-User") == "" {
			t.Error("the rate limiter does not count a session as its account")
		}
		for name, token := range bad(s) {
			if at("/", token).Header.Get("X-RateLimit-Limit-User") != "" {
				t.Errorf("the rate limiter counts %s token as an account", name)
			}
		}
	}
	limited := map[string]string{"ratelimit": "enabled: true"}
	t.Run("with the add-on", func(t *testing.T) {
		g := &signer{}
		s := g.start(t, limited)
		check(t, s)
		at := s.at()
		for name, token := range bad(s) {
			at("/api/v1/auth/user", token)
			if g.askedAbout(token) != 0 {
				t.Errorf("the add-on was asked about %s token", name)
			}
		}
		good, err := s.tokens.CreateToken(b62(alice), b62(alice), "", "", "")
		s.must(err)
		// The rate limiter runs on every request, so it asks the server alone.
		g.askedAbout(good)
		if at("/", good).Header.Get("X-RateLimit-Limit-User") == "" || g.askedAbout(good) != 0 {
			t.Error("a page anyone may open waits on the add-on")
		}
	})
	t.Run("without it", func(t *testing.T) {
		s := Start(t, Options{AddOns: keeping(addontest.SignInAddOn()), Config: limited})
		s.AddUser(alice, "Alice")
		s.AddWorkspace(api, alice, "api")
		s.addTerminal(alice)
		check(t, s)
	})
}

// A session the test server makes for root is root's: it holds with no add-on
// signing anyone in, as nobody else's does.
func TestTheSessionMadeForRootIsRoots(t *testing.T) {
	s := Start(t, Options{AddOns: keeping()})
	s.AddUser(addon.RootAccountID, "Root")
	s.AddUser(alice, "Alice")
	for id, want := range map[int64]int{addon.RootAccountID: http.StatusOK, alice: http.StatusUnauthorized} {
		if status, body := s.Call(id, http.MethodGet, "/auth/user", ""); status != want {
			t.Errorf("account %d: %d %s", id, status, body)
		}
	}
}

// Root signs in with its token whatever an add-on does: always without one, and
// as long as root login is on with one. The add-on is not asked about root's
// session.
func TestRootLoginStaysTheServers(t *testing.T) {
	login := func(t *testing.T, s *Server, sent string) (int, *http.Client) {
		b := s.Browser()
		res, err := b.Post(Origin+"/api/v1/auth/root/login", "application/json", strings.NewReader(sent))
		body(t, res, err)
		return res.StatusCode, b
	}
	config := func(on string) map[string]string {
		return map[string]string{"auth": "rootAccessToken: " + rootToken + "\nrootLoginEnabled: " + on}
	}
	for name, start := range map[string]func(t *testing.T, on string) (*Server, *signer){
		"with the add-on": func(t *testing.T, on string) (*Server, *signer) {
			g := &signer{}
			return g.start(t, config(on)), g
		},
		"without it": func(t *testing.T, on string) (*Server, *signer) {
			return Start(t, Options{Config: config(on)}), &signer{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, g := start(t, "true")
			status, b := login(t, s, rootSignIn)
			if status != http.StatusOK {
				t.Fatalf("root login: %d", status)
			}
			// Kept out by the add-on, were it asked.
			g.keepOut(nil, rootaccount.ID)
			for range 2 { // before and after a refresh
				if got, asked := s.at()("/api/v1/auth/user", session(b)), g.askedAbout(session(b)); got.StatusCode != http.StatusOK || asked != 0 {
					t.Errorf("root's session: %d, the add-on asked %d times", got.StatusCode, asked)
				}
				if res, err := b.Post(Origin+"/api/v1/auth/refresh", "", nil); err != nil || res.StatusCode != http.StatusOK {
					t.Fatalf("root's refresh: %v %v", res, err)
				}
			}
			if res, err := b.Post(Origin+"/api/v1/auth/logout", "", nil); err != nil || res.StatusCode != http.StatusNoContent || session(b) != "" {
				t.Errorf("root's sign-out: %v %v", res, err)
			}
			// Last: a wrong token uses up the client's one try.
			for _, want := range []int{http.StatusUnauthorized, http.StatusTooManyRequests} {
				if status, b := login(t, s, `{"rootToken":"wrong"}`); status != want || session(b) != "" {
					t.Errorf("a wrong root token: %d, want %d", status, want)
				}
			}
		})
		t.Run(name+", off", func(t *testing.T) {
			s, _ := start(t, "false")
			want := http.StatusOK
			if name == "with the add-on" {
				want = http.StatusForbidden
			}
			if status, b := login(t, s, rootSignIn); status != want || (session(b) != "") != (want == http.StatusOK) {
				t.Errorf("root login with it turned off: %d, want %d", status, want)
			}
		})
	}
}

// An account made through the add-on is audited as its person's doing, from
// their address, like one made through the server's own sign-in.
func TestASignUpThroughAnAddOnIsAuditedAsThePersons(t *testing.T) {
	s := (&signer{email: "new@example.com"}).start(t, nil)
	b := s.Browser()
	res, err := b.Get(Origin + "/api/v1/auth/google/login")
	body(t, res, err)
	if session(b) == "" {
		t.Fatal("the new person is not signed in")
	}
	made := 0
	for _, l := range s.Log() {
		if l["audit"] == nil || l["action"] == "auth.login" {
			continue
		}
		made++
		if l["actor"] != "user" || l["request_source"] != "api" || l["ip"] == nil || l["ip"] == "" {
			t.Errorf("audited as %v from %v at %v: %v", l["actor"], l["request_source"], l["ip"], l)
		}
	}
	if made == 0 {
		t.Error("nothing the sign-up made was audited")
	}
}

// A person the add-on keeps out loses their session at its next refresh. One
// it cannot answer about keeps it, and either can sign out.
func TestAPersonKeptOutLosesTheirSession(t *testing.T) {
	g := &signer{email: "alice@example.com"}
	s := g.start(t, nil)
	post := func(b *http.Client, path string) int {
		t.Helper()
		res, err := b.Post(Origin+"/api/v1/auth"+path, "", nil)
		body(t, res, err)
		return res.StatusCode
	}
	signIn := func() *http.Client {
		t.Helper()
		g.keepOut(nil)
		b := s.Browser()
		res, err := b.Get(Origin + "/api/v1/auth/google/login")
		body(t, res, err)
		return b
	}

	b := signIn()
	g.keepOut(io.ErrUnexpectedEOF)
	if got := post(b, "/refresh"); got != http.StatusServiceUnavailable || session(b) == "" {
		t.Errorf("a refresh while the add-on fails: %d, session %q", got, session(b))
	}
	g.keepOut(nil)
	if got := post(b, "/refresh"); got != http.StatusOK {
		t.Errorf("a refresh once it answers again: %d", got)
	}
	g.keepOut(nil, alice)
	for range 2 {
		if got := post(b, "/refresh"); got != http.StatusUnauthorized || session(b) != "" {
			t.Errorf("a refresh of a person kept out: %d, session %q", got, session(b))
		}
	}
	g.keepOut(nil)
	if got := post(b, "/refresh"); got != http.StatusUnauthorized {
		t.Errorf("the ended session was renewed: %d", got)
	}

	for name, keep := range map[string]func(){
		"kept out": func() { g.keepOut(nil, alice) },
		"failing":  func() { g.keepOut(io.ErrUnexpectedEOF) },
	} {
		b := signIn()
		keep()
		if got := post(b, "/logout"); got != http.StatusNoContent || session(b) != "" {
			t.Errorf("%s: signing out answered %d, session %q", name, got, session(b))
		}
		if got := post(b, "/logout"); got != http.StatusNoContent {
			t.Errorf("%s: signing out twice answered %d", name, got)
		}
	}

	// Signing out ends a session whose access token has expired: its refresh
	// cookie goes with it.
	b = signIn()
	origin, _ := url.Parse(Origin)
	b.Jar.SetCookies(origin, []*http.Cookie{{Name: "at", MaxAge: -1, Path: "/"}})
	if got := post(b, "/logout"); got != http.StatusNoContent {
		t.Errorf("signing out with no access token answered %d", got)
	}
	if got := post(b, "/refresh"); got != http.StatusUnauthorized {
		t.Errorf("a refresh after it: %d", got)
	}
}

// Another site's form sends none of the session's cookies, and must not remove
// them either. The person's own request does, whatever headers a browser adds
// and whether it carries a cookie or not.
func TestAnotherSitesFormSignsNobodyOut(t *testing.T) {
	const formType = "application/x-www-form-urlencoded"
	for name, tc := range map[string]struct {
		start func(t *testing.T) *Server
		who   int64
		name  string
	}{
		"only root signs in": {func(t *testing.T) *Server {
			return Start(t, Options{Config: map[string]string{"auth": "rootAccessToken: " + rootToken}})
		}, rootaccount.ID, "Root"},
		"an add-on signs in": {func(t *testing.T) *Server { return (&signer{}).start(t, nil) }, 7700101, "Carol"},
	} {
		t.Run(name, func(t *testing.T) {
			s, carol := tc.start(t), tc.who
			s.AddUser(carol, tc.name)
			email := strings.ToLower(tc.name) + "@example.com"
			if carol == rootaccount.ID {
				email = rootaccount.Email
			}
			at, err := s.tokens.CreateToken(b62(carol), b62(carol), email, "", "")
			s.must(err)
			rt, err := s.tokens.CreateRefreshToken(b62(carol))
			s.must(err)
			post := func(path string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodPost, Origin+"/api/v1"+path, nil)
				r.Header.Set("Content-Type", formType)
				for k, v := range headers {
					r.Header.Set(k, v)
				}
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				return w
			}

			paths := []string{"/auth/refresh", "/auth/logout"}
			if name == "an add-on signs in" {
				paths = append(paths, "/auth/refresh/again") // the add-on's own
			}
			for _, path := range paths {
				for _, from := range []map[string]string{
					{"Origin": "https://evil.test", "Sec-Fetch-Site": "cross-site"},
					{"Origin": "http://evil.test"}, // over plain HTTP
					{"Origin": "null"},
				} {
					if w := post(path, from); w.Header().Get("Set-Cookie") != "" {
						t.Errorf("%s from another site, %v: %d %v", path, from, w.Code, w.Header())
					}
				}
			}

			if w := post("/auth/refresh", nil, &http.Cookie{Name: "rt", Value: rt}); w.Code != http.StatusOK {
				t.Errorf("the person's own refresh: %d", w.Code)
			}
			if w := post("/auth/logout", nil, &http.Cookie{Name: "at", Value: at}); w.Code != http.StatusNoContent || w.Header().Get("Set-Cookie") == "" {
				t.Errorf("the person's own sign-out: %d %v", w.Code, w.Header())
			}
			for _, from := range []map[string]string{
				{"Origin": Origin, "Sec-Fetch-Site": "same-origin"},
				{"Origin": Origin},
				{"Origin": "http://proxied.test", "X-Requested-With": "fetch"},
				{"Origin": "tauri://localhost", "Sec-Fetch-Site": "cross-site", "X-Requested-With": "fetch"},
			} {
				if w := post("/auth/logout", from); w.Header().Get("Set-Cookie") == "" {
					t.Errorf("signing out with no access token left, %v: %d %v", from, w.Code, w.Header())
				}
			}
		})
	}
}

// An add-on's sign-out may run on the way back from its provider, another
// site, once the access token has expired: it removes the cookies all the same.
func TestAnAddOnsSignOutBackFromAnotherSiteEndsTheSession(t *testing.T) {
	s := (&signer{}).start(t, nil)
	r := httptest.NewRequest(http.MethodGet, Origin+"/api/v1/auth/bye", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	removed := map[string]bool{}
	for _, c := range w.Result().Cookies() {
		removed[c.Name] = c.Value == ""
	}
	if !removed["at"] || !removed["rt"] {
		t.Errorf("signed out through the add-on: %d, removed %v", w.Code, removed)
	}
}

// What a person has open is closed once the add-on keeps them out, and not
// while it only fails: an event stream, a terminal and the Chrome extension.
func TestAPersonKeptOutLosesWhatTheyHaveOpen(t *testing.T) {
	losesWhatTheyHaveOpen(t, &signer{email: "alice@example.com"}, func(g *signer) { g.keepOut(nil, alice) })
}

// So does somebody whose own account is no longer one to work in.
func TestAPersonWithNoAccountLosesWhatTheyHaveOpen(t *testing.T) {
	var none atomic.Bool
	losesWhatTheyHaveOpen(t, &signer{email: "alice@example.com", noAccount: &addon.NoAccount{
		Is:    func(context.Context, int64) (bool, error) { return none.Load(), nil },
		Pages: []string{"/none"},
	}}, func(g *signer) { g.keepOut(nil); none.Store(true) })
}

func losesWhatTheyHaveOpen(t *testing.T, g *signer, lose func(*signer)) {
	const daemon = "machine-token"
	s := g.start(t, nil)
	s.must(s.db.Model(&model.Machine{}).Where("id = ?", machineID).Update("token_hash", machine.HashSecret(daemon)).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close) // after the streams are closed, which it waits for
	cookie, err := s.tokens.CreateToken(b62(alice), b62(alice), "alice@example.com", "Alice", "")
	s.must(err)
	ticket := func(path string) string {
		t.Helper()
		_, text := s.Call(alice, http.MethodPost, path, "")
		var got struct{ Ticket string }
		if json.Unmarshal([]byte(text), &got) != nil || got.Ticket == "" {
			t.Fatalf("%s: %s", path, text)
		}
		return url.QueryEscape(got.Ticket)
	}
	dial := func(path string, h http.Header) *websocket.Conn {
		t.Helper()
		ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1"+path, h)
		if err != nil {
			t.Fatalf("%s: %v %v", path, res, err)
		}
		t.Cleanup(func() { ws.Close() })
		return ws
	}
	// ended is closed when next fails: the connection is over.
	ended := func(next func() error) <-chan struct{} {
		over := make(chan struct{})
		go func() {
			defer close(over)
			for next() == nil {
			}
		}()
		return over
	}
	reads := func(ws *websocket.Conn) func() error {
		return func() error { _, _, err := ws.ReadMessage(); return err }
	}

	// The dial returns before the server has registered the machine, and a
	// terminal is refused until it has. A pong comes only afterwards.
	agentrqd := dial("/daemon/connect", http.Header{"Authorization": {"Bearer " + daemon}})
	registered := make(chan struct{})
	agentrqd.SetPongHandler(func(string) error { close(registered); return nil })
	ended(reads(agentrqd))
	s.must(agentrqd.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)))
	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never registered the machine")
	}
	terminal := "/sessions/" + b62(sessionID) + "/terminal"
	stream := func(path string) <-chan struct{} {
		t.Helper()
		r, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1"+path, nil)
		s.must(err)
		r.AddCookie(&http.Cookie{Name: "at", Value: cookie})
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		s.must(err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		return ended(func() error { _, err := res.Body.Read(make([]byte, 1<<10)); return err })
	}
	events := "/workspaces/" + b62(api) + "/events"
	open := map[string]<-chan struct{}{
		"the event stream":  stream("/events/stream"),
		"a workspace's":     stream(events),
		"the one Fiber has": stream(events + "/"),
		"the terminal":      ended(reads(dial(terminal+"?ticket="+ticket(terminal+"/ticket"), nil))),
		"the extension":     ended(reads(dial("/browser/connect?browser=b1&ticket="+ticket("/browser/ticket"), nil))),
	}

	g.keepOut(io.ErrUnexpectedEOF)
	time.Sleep(300 * time.Millisecond) // it is asked every 50 ms
	for name, over := range open {
		select {
		case <-over:
			t.Errorf("%s closed while the add-on failed", name)
		default:
		}
	}
	lose(g)
	for name, over := range open {
		select {
		case <-over:
		case <-time.After(5 * time.Second):
			t.Errorf("%s is still open for a person kept out", name)
		}
	}
}

// A person kept out is told nothing more of what their agents do, by push or by
// email, and still is while the add-on only fails.
func TestAPersonKeptOutIsSentNothing(t *testing.T) {
	g := &signer{email: "alice@example.com"}
	told := g.telling(t)
	if mailed, pushed := told("first", 10*time.Second); !mailed || !pushed {
		t.Fatalf("someone signed in: mailed %v, pushed %v", mailed, pushed)
	}
	g.keepOut(nil, alice)
	if mailed, pushed := told("second", time.Second); mailed || pushed {
		t.Errorf("someone kept out: mailed %v, pushed %v", mailed, pushed)
	}
	g.keepOut(io.ErrUnexpectedEOF)
	if mailed, pushed := told("third", 10*time.Second); !mailed || !pushed {
		t.Errorf("while the add-on fails: mailed %v, pushed %v", mailed, pushed)
	}
}

// An add-on on but not running has kept nobody out: agents that wait on their
// owners still say so.
func TestAnUnlicensedSignInAddOnSilencesNobody(t *testing.T) {
	told := (&signer{unlicensed: true}).telling(t)
	if mailed, pushed := told("approve this", 10*time.Second); !mailed || !pushed {
		t.Errorf("mailed %v, pushed %v", mailed, pushed)
	}
}

// telling starts a server that emails and pushes to Alice, and answers whether
// a task Alice's agent makes reaches Alice, each way.
func (g *signer) telling(t *testing.T) func(title string, wait time.Duration) (mailed, pushed bool) {
	t.Helper()
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	mails, port := mailbox(t)
	g.push = make(chan struct{}, 10)
	s := g.start(t, map[string]string{
		"smtp":    fmt.Sprintf("{enabled: true, host: 127.0.0.1, port: %d, username: u, password: p, from: hi@example.com}", port),
		"webPush": fmt.Sprintf("{vapidPublicKey: %s, vapidPrivateKey: %s, subscriber: hi@example.com}", public, private),
	})
	s.must(s.db.Model(&model.Workspace{}).Where("id = ?", api).Update("notification_settings", `{"taskCreated":true,"channels":["email"]}`).Error)
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	s.must(err)
	s.must(s.db.Create(&model.PushSubscription{
		ID: 1, UserID: alice, WorkspaceID: api, Endpoint: "https://" + pushHost + "/alice", Types: "task_create",
		P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	}).Error)

	agent := s.Agent(alice, api)
	return func(title string, wait time.Duration) (mailed, pushed bool) {
		t.Helper()
		if text, refused := agent.Tool("task", "create", map[string]any{"title": title, "body": "b"}); refused {
			t.Fatalf("%s: %s", title, text)
		}
		over := time.After(wait)
		for !mailed || !pushed {
			select {
			case m := <-mails:
				mailed = mailed || strings.Contains(m, title)
			case <-g.push:
				pushed = true
			case <-over:
				return mailed, pushed
			}
		}
		return mailed, pushed
	}
}

// mailbox is a mail server that takes whatever is sent to it.
func mailbox(t *testing.T) (mails <-chan string, port int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 10)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				c := textproto.NewConn(conn)
				_ = c.PrintfLine("220 ready")
				for {
					line, err := c.ReadLine()
					if err != nil {
						return
					}
					switch strings.ToUpper(strings.Fields(line + " x")[0]) {
					case "EHLO":
						_ = c.PrintfLine("250-here\r\n250 AUTH PLAIN")
					case "AUTH":
						_ = c.PrintfLine("235 ok")
					case "DATA":
						_ = c.PrintfLine("354 go on")
						text, _ := c.ReadDotBytes()
						got <- string(text)
						_ = c.PrintfLine("250 ok")
					case "QUIT":
						_ = c.PrintfLine("221 bye")
						return
					default:
						_ = c.PrintfLine("250 ok")
					}
				}
			}()
		}
	}()
	return got, l.Addr().(*net.TCPAddr).Port
}

// While the add-on that signs people in is on but unlicensed, the server's own
// providers do not come back: only root is let in, whatever rootLoginEnabled
// says.
func TestAnUnlicensedSignInAddOnLetsRootInAlone(t *testing.T) {
	sso := (&signer{unlicensed: true}).addOn()
	s := Start(t, Options{AddOns: keeping(sso), Config: map[string]string{
		"auth": "github: {clientId: own-id, clientSecret: own-secret}\nrootAccessToken: " + rootToken + "\nrootLoginEnabled: false",
	}})
	s.AddUser(alice, "Alice")
	if status, text := s.Call(alice, http.MethodGet, "/auth/user", ""); status != http.StatusServiceUnavailable {
		t.Errorf("a person: %d %s", status, text)
	}
	// Their session is kept for when the add-on runs again.
	rt, err := s.tokens.CreateRefreshToken(b62(alice))
	s.must(err)
	r := httptest.NewRequest(http.MethodPost, Origin+"/api/v1/auth/refresh", nil)
	r.AddCookie(&http.Cookie{Name: "rt", Value: rt})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("a person's refresh: %d %v", w.Code, w.Header())
	}
	if status, _ := s.Call(0, http.MethodGet, "/auth/github/login", ""); status != http.StatusUnauthorized {
		t.Errorf("the server's own provider: %d", status)
	}
	if _, text := s.Call(0, http.MethodGet, "/auth/config", ""); !strings.Contains(text, `"githubLoginEnabled":false`) || !strings.Contains(text, `"rootLoginEnabled":true`) || !strings.Contains(text, `"addOnSignInOff":true`) {
		t.Errorf("the login page is told %s", text)
	}
	// The start log says why, and what to do.
	var license, root bool
	for _, l := range s.Log() {
		msg, _ := l["message"].(string)
		license = license || l["addon"] == sso.Name && strings.Contains(msg, "the server's license does not cover it")
		root = root || l["addon"] == sso.Name && strings.Contains(msg, "only root can sign in")
	}
	if !license || !root {
		t.Errorf("the start log names the license: %v, and that only root signs in: %v", license, root)
	}
	b := s.Browser()
	res, err := b.Post(Origin+"/api/v1/auth/root/login", "application/json", strings.NewReader(rootSignIn))
	body(t, res, err)
	if got := s.at()("/api/v1/auth/user", session(b)); got.StatusCode != http.StatusOK {
		t.Errorf("root: %d", got.StatusCode)
	}
}

// The login page is told what the add-on offers, whatever providers the
// server's own config has, and those providers' routes are gone.
func TestTheLoginPageOffersTheAddOnsProviders(t *testing.T) {
	const own = "google: {clientId: ''}\ngithub: {clientId: own-id, clientSecret: own-secret}\nrootAccessToken: " + rootToken + "\nrootLoginEnabled: true"
	s := (&signer{}).start(t, map[string]string{"auth": own})
	var page struct {
		Root   bool `json:"rootLoginEnabled"`
		Google bool `json:"googleLoginEnabled"`
		AddOn  bool `json:"addOnSignIn"`
		Off    bool `json:"addOnSignInOff"`
		GitHub bool `json:"githubLoginEnabled"`
		Others []struct {
			ID, Name, IconURL string
		} `json:"oauth2Providers"`
	}
	if _, text := s.Call(0, http.MethodGet, "/auth/config", ""); json.Unmarshal([]byte(text), &page) != nil ||
		!page.Root || !page.Google || !page.AddOn || page.Off || page.GitHub || len(page.Others) != 1 || page.Others[0].ID != "acme" {
		t.Errorf("the login page is told %s", text)
	}
	for _, path := range []string{"/auth/github/login", "/auth/github/callback", "/auth/oauth2/acme/login"} {
		if status, text := s.Call(0, http.MethodGet, path, ""); status != http.StatusUnauthorized {
			t.Errorf("%s: %d %s, want no such public route", path, status, text)
		}
	}
	if status, text := s.Call(0, http.MethodGet, "/auth/user", ""); status != http.StatusUnauthorized {
		t.Errorf("/auth/user of nobody: %d %s", status, text)
	}
	if status, text := s.Call(alice, http.MethodGet, "/auth/user", ""); status != http.StatusOK || strings.Contains(text, "taken") {
		t.Errorf("/auth/user: %d %s", status, text)
	}
}

// What the add-on cannot do: finish a sign-in another browser started, or
// make itself root.
func TestWhatAnAddOnsSignInRefuses(t *testing.T) {
	audit.ResetRefusalLimits()
	g := &signer{email: "alice@example.com"}
	s := g.start(t, nil)

	// Alice's callback link, opened in Mallory's browser.
	b := s.Browser()
	b.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if strings.HasSuffix(r.URL.Path, "/callback") {
			return http.ErrUseLastResponse
		}
		return nil
	}
	res, err := b.Get(Origin + "/api/v1/auth/google/login")
	if err != nil {
		t.Fatal(err)
	}
	other := s.Browser()
	res, err = other.Get(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Request.URL.String(); got != Origin+"/login?error=signInExpired" || session(other) != "" {
		t.Errorf("another browser's sign-in ended at %s", got)
	}
	if got := s.audited("auth.login"); !slices.Equal(got, []string{"failure google state_expired"}) {
		t.Errorf("audit lines %q", got)
	}

	// Root's address, however the provider writes it. Root's account is there,
	// for a sign-in that did not refuse it to find.
	s.AddUser(addon.RootAccountID, "Root")
	in := s.Host("signer").SignIn
	if who, err := in.Authenticate(context.Background(), "not.a.token"); err == nil || who != (addon.Identity{}) {
		t.Errorf("an invalid token is %+v, %v", who, err)
	}
	if to := in.RedirectURL("https://evil.test/"); to != "/" {
		t.Errorf("a person may be sent to %q", to)
	}
	for _, email := range []string{rootaccount.Email, " Root@AgentRQ.local "} {
		if _, err := in.Account(context.Background(), addon.Person{Email: email}); err != addon.ErrRootAccount {
			t.Errorf("the account of %q: %v", email, err)
		}
	}
	g.email = rootaccount.Email
	b = s.Browser()
	if res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces"); err != nil || session(b) != "" ||
		res.Request.URL.Query().Get("redirect_url") != "/workspaces" {
		t.Errorf("signing in as root: %v %v", res, err)
	}
}

// Over the server's own routes and the add-on's sign-in: the switch, and what
// keeps the account through a renewal and another sign-in.
func TestAnAddOnsPersonWorksOnAnotherAccount(t *testing.T) {
	g := &signer{email: "alice@example.com"}
	s := g.start(t, nil)
	b := s.Browser()
	signIn := func() {
		res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces")
		body(t, res, err)
	}
	// ask answers the status and the account the answer names, for a page
	// loaded for page.
	ask := func(method, path, page, sent string) (int, string) {
		req, err := http.NewRequest(method, Origin+path, strings.NewReader(sent))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "AgentRQ")
		if page != "" {
			req.Header.Set("X-AgentRQ-Page-Account", page)
		}
		res, err := b.Do(req)
		var out struct {
			AccountID string `json:"accountId"`
		}
		_ = json.Unmarshal([]byte(body(t, res, err)), &out)
		return res.StatusCode, out.AccountID
	}
	check := func(what, method, path, page, sent string, status int, account string) {
		t.Helper()
		if got, on := ask(method, path, page, sent); got != status || on != account {
			t.Errorf("%s: %d on %q, want %d on %q", what, got, on, status, account)
		}
	}
	other := b62(bob)
	to := func(account string) string { return `{"accountId":"` + account + `"}` }

	signIn()
	check("to one not let in", "POST", "/api/v1/auth/refresh/account", "", to(other), 403, "")
	g.lets(bob)
	check("to one let in", "POST", "/api/v1/auth/refresh/account", "", to(other), 200, other)
	check("the account", "GET", "/api/v1/auth/user", "", "", 200, other)
	check("a page of it", "GET", "/api/v1/workspaces", other, "", 200, "")
	check("a page of their own", "GET", "/api/v1/workspaces", "", "", 409, "")
	check("a renewal", "POST", "/api/v1/auth/refresh", "", "", 200, other)

	check("signing out", "POST", "/api/v1/auth/logout", "", "", 204, "")
	signIn()
	check("signing in again", "GET", "/api/v1/auth/user", "", "", 200, other)

	g.lets()
	check("no longer let in", "GET", "/api/v1/workspaces", other, "", 403, "")
	check("nor renewed", "POST", "/api/v1/auth/refresh", "", "", 403, "")
	check("back to their own", "POST", "/api/v1/auth/refresh/account", "", to(""), 200, "")
	check("their own", "GET", "/api/v1/workspaces", "", "", 200, "")

	// Removed while signed out: the sign-in is their own, and so is what follows.
	g.lets(bob)
	check("to it again", "POST", "/api/v1/auth/refresh/account", "", to(other), 200, other)
	check("signing out", "POST", "/api/v1/auth/logout", "", "", 204, "")
	g.lets()
	signIn()
	check("signing in without it", "GET", "/api/v1/auth/user", "", "", 200, "")
	check("the renewal after", "POST", "/api/v1/auth/refresh", "", "", 200, "")
}

// A sign-in of a browser that keeps no choice starts where the add-on says. A
// renewal keeps that and asks nothing.
func TestAnAddOnSaysWhereAPersonStarts(t *testing.T) {
	var (
		mu     sync.Mutex
		where  int64
		failed error
		asked  int
	)
	g := &signer{email: "alice@example.com", startsIn: func(context.Context, int64) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		return where, failed
	}}
	starts := func(account int64, err error) {
		mu.Lock()
		defer mu.Unlock()
		where, failed, asked = account, err, 0
	}
	s := g.start(t, nil)
	g.lets(bob)
	b := s.Browser()
	// check asks method of path, and what the answer's account and the number
	// of questions are.
	check := func(what, method, path string, status int, account string, askedTimes int) {
		t.Helper()
		req, err := http.NewRequest(method, Origin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Requested-With", "AgentRQ")
		res, err := b.Do(req)
		var out struct {
			AccountID string `json:"accountId"`
		}
		_ = json.Unmarshal([]byte(body(t, res, err)), &out)
		mu.Lock()
		defer mu.Unlock()
		if res.StatusCode != status || out.AccountID != account || asked != askedTimes {
			t.Errorf("%s: %d on %q, asked %d times; want %d on %q, %d", what, res.StatusCode, out.AccountID, asked, status, account, askedTimes)
		}
		asked = 0
	}
	signIn := func() {
		res, err := b.Get(Origin + "/api/v1/auth/google/login?redirect_url=/workspaces")
		body(t, res, err)
	}
	other := b62(bob)

	starts(bob, nil)
	signIn()
	check("signed in where it says", "GET", "/api/v1/auth/user", 200, other, 1)
	starts(0, errors.New("down"))
	check("renewed where it is kept", "POST", "/api/v1/auth/refresh", 200, other, 0)
	signIn()
	check("signed in again where it is kept", "GET", "/api/v1/auth/user", 200, other, 0)

	// Another browser, and no answer: no session at all.
	b = s.Browser()
	starts(0, errors.New("down"))
	signIn()
	check("no answer", "GET", "/api/v1/auth/user", 401, "", 1)
	starts(alice, nil)
	signIn()
	check("their own", "GET", "/api/v1/auth/user", 200, "", 1)
	starts(bob, nil)
	signIn()
	check("their own is kept", "GET", "/api/v1/auth/user", 200, "", 0)
}
