// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

var errSigningKeyUnavailable = errors.New("signing key unavailable")

// consentTokens signs consent tokens for real; failMint makes minting one
// fail the way a broken signer would.
type consentTokens struct {
	auth.TokenService
	failMint bool
}

func (c consentTokens) CreateOAuthConsentToken(userID string, consent auth.OAuthConsent) (string, error) {
	if c.failMint {
		return "", errSigningKeyUnavailable
	}
	return c.TokenService.CreateOAuthConsentToken(userID, consent)
}

func newTokens() consentTokens {
	return consentTokens{TokenService: auth.NewTokenService(auth.TokenConfig{APISecret: "consent-test-secret", MCPSecret: "consent-test-secret"})}
}

// outcome is what the authorize handler was told to do.
type outcome struct {
	issued   int
	decision []bool
}

func newRequest(o *outcome) Request {
	return Request{
		PersonID:    "user-1",
		AccountID:   "user-1",
		Email:       "ada@example.com",
		Client:      Client{ID: "client-1", Name: "Claude Code", Kind: ClientRegistered},
		RedirectURI: "http://localhost:3118/callback",
		State:       "state-1",
		Resource:    "ws1",
		Access:      "Work as the agent of the workspace “Release notes”.",
		Issue: func(string) (string, error) {
			o.issued++
			return "code-1", nil
		},
		Decided: func(allowed bool, _ string) { o.decision = append(o.decision, allowed) },
	}
}

// handlerFor serves req as an authorize handler would once it has validated
// the request.
func handlerFor(tokens auth.TokenService, req Request) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Serve(w, r, tokens, &accounts{user: entity.User{Email: "grace@example.com"}}, req)
	})
}

func authorizeGET() *http.Request {
	return httptest.NewRequest(http.MethodGet, "/mcp/oauth2/authorize?client_id=client-1&state=state-1", nil)
}

func showPage(t *testing.T, tokens auth.TokenService, req Request) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	handlerFor(tokens, req).ServeHTTP(w, authorizeGET())
	if w.Code != http.StatusOK {
		t.Fatalf("the consent page answered %d, want 200: %s", w.Code, w.Body.String())
	}
	return w
}

func TestConsentPageShowsWhoIsAskingAndForWhat(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	w := showPage(t, newTokens(), req)
	body := w.Body.String()

	for _, want := range []string{
		`data-test="consent-client">Claude Code<`,
		"Unverified name",
		"Work as the agent of the workspace “Release notes”.",
		"an app on this computer (localhost:3118)",
		"ada@example.com",
		`value="allow"`,
		`value="deny"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the consent page does not show %q", want)
		}
	}
	if o.issued != 0 || len(o.decision) != 0 {
		t.Errorf("showing the page issued %d codes and recorded %v, want neither", o.issued, o.decision)
	}

	token := oauthconsenttest.Token(body)
	if err := newTokens().ValidateOAuthConsentToken(token, "user-1", auth.OAuthConsent{
		Resource: "ws1", ClientID: "client-1", RedirectURI: req.RedirectURI, State: "state-1",
	}); err != nil {
		t.Errorf("the page carries a consent token that does not approve this request: %v", err)
	}
}

func TestConsentPageCannotBeFramedCachedOrScripted(t *testing.T) {
	var o outcome
	w := showPage(t, newTokens(), newRequest(&o))

	for header, want := range map[string]string{
		"Content-Type":           "text/html; charset=utf-8",
		"Cache-Control":          "no-store",
		"Pragma":                 "no-cache",
		"X-Frame-Options":        "DENY",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s is %q, want %q", header, got, want)
		}
	}

	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the Content-Security-Policy %q lacks %q", csp, want)
		}
	}
	// form-action would also govern the redirect Allow answers with, and the
	// client's redirect_uri is on another origin, so it must stay unset.
	if strings.Contains(csp, "form-action") {
		t.Errorf("the Content-Security-Policy %q restricts form-action, which would block the redirect back to the app", csp)
	}

	nonce := regexp.MustCompile(`script-src 'nonce-([^']+)'`).FindStringSubmatch(csp)
	if nonce == nil {
		t.Fatalf("the Content-Security-Policy %q allows no script by nonce", csp)
	}
	if !strings.Contains(w.Body.String(), `<script nonce="`+nonce[1]+`">`) {
		t.Errorf("the theme script does not carry the nonce %q the policy allows", nonce[1])
	}

	again := showPage(t, newTokens(), newRequest(&o))
	if again.Header().Get("Content-Security-Policy") == csp {
		t.Error("two renders of the page used the same script nonce")
	}
}

func TestConsentPageEscapesTheClientName(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Client.Name = `<img src=x onerror=alert(1)>`
	body := showPage(t, newTokens(), req).Body.String()

	if strings.Contains(body, "<img src=x") {
		t.Fatal("the client's name reached the page as markup")
	}
	if !strings.Contains(body, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Error("the client's name is not shown as text")
	}
}

func TestConsentPageSaysHowMuchIsKnownAboutTheClient(t *testing.T) {
	cases := []struct {
		name   string
		client Client
		title  string
		badge  string
	}{
		{
			name:   "a metadata document names its host as checked",
			client: Client{ID: "https://claude.ai/oauth/claude-code-client-metadata", Name: "Claude Code", Kind: ClientMetadataDocument},
			title:  "Claude Code",
			badge:  "published by <strong>claude.ai</strong>",
		},
		{
			name:   "a metadata document without a name is called by its host",
			client: Client{ID: "https://tools.example.com/client.json", Kind: ClientMetadataDocument},
			title:  "tools.example.com",
			badge:  "published by <strong>tools.example.com</strong>",
		},
		{
			name:   "a lookalike host is shown in its ASCII form",
			client: Client{ID: "https://g\u043e\u043egle.com/client.json", Name: "Google", Kind: ClientMetadataDocument},
			title:  "Google",
			badge:  "published by <strong>xn--ggle-55da.com</strong>",
		},
		{
			name:   "a host the page cannot show makes the client unknown",
			client: Client{ID: "https://exa_mple.com/client.json", Name: "Example", Kind: ClientMetadataDocument},
			title:  "Example",
			badge:  "Unknown app",
		},
		{
			name:   "a registered client without a name",
			client: Client{ID: "client-1", Kind: ClientRegistered},
			title:  "An unnamed app",
			badge:  "Unverified name",
		},
		{
			name:   "a client this server never heard of",
			client: Client{ID: "who-knows"},
			title:  "An unnamed app",
			badge:  "Unknown app",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var o outcome
			req := newRequest(&o)
			req.Client = tc.client
			body := showPage(t, newTokens(), req).Body.String()
			if !strings.Contains(body, `data-test="consent-client">`+tc.title+`<`) {
				t.Errorf("the page does not title the client %q", tc.title)
			}
			if !strings.Contains(body, tc.badge) {
				t.Errorf("the page does not say %q", tc.badge)
			}
		})
	}
}

func TestConsentPageLeavesOutAnUnknownAccount(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Email = ""
	if body := showPage(t, newTokens(), req).Body.String(); strings.Contains(body, "Signed in as") {
		t.Error("the page shows a 'Signed in as' row with no account in it")
	}
}

func TestDestination(t *testing.T) {
	for redirectURI, want := range map[string]string{
		"http://localhost:3118/callback":  "an app on this computer (localhost:3118)",
		"http://127.0.0.1/callback":       "an app on this computer (127.0.0.1)",
		"http://[::1]:9000/callback":      "an app on this computer ([::1]:9000)",
		"https://client.example.com/cb":   "client.example.com",
		"https://Client.Example.COM/cb":   "client.example.com",
		"https://localhost.evil.com/cb":   "localhost.evil.com",
		"https://g\u043e\u043egle.com/cb": "xn--ggle-55da.com",
		"cursor://anysphere.cursor/oauth": "the app that opens cursor: links",
		"/settings/callback":              "this AgentRQ server",
	} {
		if got := destination(redirectURI); got != want {
			t.Errorf("destination(%q) returned %q, want %q", redirectURI, got, want)
		}
	}
}

// Serve is the last stop before the code leaves, so it checks the address
// itself instead of trusting that its caller did.
func TestServeRefusesAnAddressItCannotValidate(t *testing.T) {
	for name, redirectURI := range map[string]string{
		"another site":             "https://evil.example.com/callback",
		"an unknown custom scheme": "evilapp://callback",
		"no address at all":        "",
	} {
		t.Run(name, func(t *testing.T) {
			var o outcome
			req := newRequest(&o)
			req.RedirectURI = redirectURI
			req.BaseURL = "https://agentrq.com"

			page := httptest.NewRecorder()
			handlerFor(newTokens(), req).ServeHTTP(page, authorizeGET())
			if page.Code != http.StatusBadRequest {
				t.Errorf("the page for %q answered %d, want 400", redirectURI, page.Code)
			}

			post := oauthconsenttest.Post(handlerFor(newTokens(), req), authorizeGET(), url.Values{"decision": {DecisionAllow}})
			if post.Code != http.StatusBadRequest || post.Header().Get("Location") != "" {
				t.Errorf("Allow for %q answered %d to %q, want 400 and no redirect", redirectURI, post.Code, post.Header().Get("Location"))
			}
			if o.issued != 0 || len(o.decision) != 0 {
				t.Errorf("an unvalidated address issued %d codes and recorded %v", o.issued, o.decision)
			}
		})
	}
}

// The page re-checks against the same registration the caller used.
func TestServeAcceptsARegisteredAddress(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.RedirectURI = "https://client.example.com/callback"
	req.RegisteredRedirectURIs = []string{"https://client.example.com/callback"}
	if w := oauthconsenttest.Allow(handlerFor(newTokens(), req), authorizeGET()); w.Code != http.StatusFound {
		t.Fatalf("Allow for a registered address answered %d, want 302: %s", w.Code, w.Body.String())
	}
}

func TestAllowIssuesACodeAndSendsItBack(t *testing.T) {
	var o outcome
	w := oauthconsenttest.Allow(handlerFor(newTokens(), newRequest(&o)), authorizeGET())

	if w.Code != http.StatusFound {
		t.Fatalf("Allow answered %d, want 302: %s", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Host != "localhost:3118" || loc.Path != "/callback" {
		t.Errorf("Allow sent the person to %q, want the app's callback", loc)
	}
	if loc.Query().Get("code") != "code-1" || loc.Query().Get("state") != "state-1" {
		t.Errorf("Allow sent back %q, want code code-1 and state state-1", loc.RawQuery)
	}
	if o.issued != 1 || len(o.decision) != 1 || !o.decision[0] {
		t.Errorf("Allow issued %d codes and recorded %v, want one code and one allow", o.issued, o.decision)
	}
}

func TestAllowWithoutADecidedCallback(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Decided = nil
	if w := oauthconsenttest.Allow(handlerFor(newTokens(), req), authorizeGET()); w.Code != http.StatusFound {
		t.Fatalf("Allow answered %d with no Decided callback, want 302", w.Code)
	}
}

func TestDenyTellsTheAppNo(t *testing.T) {
	var o outcome
	w := oauthconsenttest.Deny(handlerFor(newTokens(), newRequest(&o)), authorizeGET())

	if w.Code != http.StatusFound {
		t.Fatalf("Deny answered %d, want 302: %s", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Query().Get("error") != "access_denied" || loc.Query().Get("state") != "state-1" || loc.Query().Has("code") {
		t.Errorf("Deny sent back %q, want error=access_denied with the state and no code", loc.RawQuery)
	}
	if o.issued != 0 || len(o.decision) != 1 || o.decision[0] {
		t.Errorf("Deny issued %d codes and recorded %v, want no code and one deny", o.issued, o.decision)
	}
}

func TestAPostWithoutAValidConsentTokenIssuesNothing(t *testing.T) {
	tokens := newTokens()
	var o outcome
	req := newRequest(&o)

	otherPerson := req
	otherPerson.PersonID, otherPerson.AccountID = "user-2", "user-2"
	otherPersonsToken := oauthconsenttest.Token(showPage(t, tokens, otherPerson).Body.String())

	otherState := req
	otherState.State = "state-2"
	otherStatesToken := oauthconsenttest.Token(showPage(t, tokens, otherState).Body.String())

	for name, token := range map[string]string{
		"no token":                          "",
		"a made-up token":                   "not-a-token",
		"the token shown to someone else":   otherPersonsToken,
		"the token shown for another state": otherStatesToken,
	} {
		t.Run(name, func(t *testing.T) {
			w := oauthconsenttest.Post(handlerFor(tokens, req), authorizeGET(), url.Values{"consent": {token}, "decision": {DecisionAllow}})
			if w.Code != http.StatusBadRequest {
				t.Errorf("Allow with %s answered %d, want 400", name, w.Code)
			}
			if !strings.Contains(w.Body.String(), "connect again") {
				t.Errorf("the refusal %q does not tell the person what to do", w.Body.String())
			}
		})
	}
	if o.issued != 0 || len(o.decision) != 0 {
		t.Errorf("refused posts issued %d codes and recorded %v, want neither", o.issued, o.decision)
	}
}

func TestAnUnknownDecisionIsRefused(t *testing.T) {
	var o outcome
	w := oauthconsenttest.Decide(handlerFor(newTokens(), newRequest(&o)), authorizeGET(), "maybe")
	if w.Code != http.StatusBadRequest {
		t.Errorf("the decision 'maybe' answered %d, want 400", w.Code)
	}
	if o.issued != 0 || len(o.decision) != 0 {
		t.Errorf("an unknown decision issued %d codes and recorded %v, want neither", o.issued, o.decision)
	}
}

func TestAMalformedFormIsRefused(t *testing.T) {
	var o outcome
	post := httptest.NewRequest(http.MethodPost, "/mcp/oauth2/authorize", strings.NewReader("consent=%zz"))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handlerFor(newTokens(), newRequest(&o)).ServeHTTP(w, post)
	if w.Code != http.StatusBadRequest {
		t.Errorf("a malformed form answered %d, want 400", w.Code)
	}
}

func TestOtherMethodsAreNotAllowed(t *testing.T) {
	var o outcome
	w := httptest.NewRecorder()
	handlerFor(newTokens(), newRequest(&o)).ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/mcp/oauth2/authorize", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT answered %d, want 405", w.Code)
	}
	if got := w.Header().Get("Allow"); got != "GET, HEAD, POST" {
		t.Errorf("Allow header is %q, want GET, HEAD, POST", got)
	}
}

func TestHeadShowsThePageToo(t *testing.T) {
	var o outcome
	w := httptest.NewRecorder()
	handlerFor(newTokens(), newRequest(&o)).ServeHTTP(w, httptest.NewRequest(http.MethodHead, "/mcp/oauth2/authorize", nil))
	if w.Code != http.StatusOK {
		t.Errorf("HEAD answered %d, want 200", w.Code)
	}
}

func TestAFailedConsentTokenShowsNoPage(t *testing.T) {
	var o outcome
	tokens := newTokens()
	tokens.failMint = true
	w := httptest.NewRecorder()
	handlerFor(tokens, newRequest(&o)).ServeHTTP(w, authorizeGET())
	if w.Code != http.StatusInternalServerError {
		t.Errorf("a failed consent token answered %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "consent-allow") {
		t.Error("the page was shown without a consent token")
	}
}

func TestAFailedCodeIsNotCountedAsAllowed(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Issue = func(string) (string, error) { return "", errSigningKeyUnavailable }
	w := oauthconsenttest.Allow(handlerFor(newTokens(), req), authorizeGET())
	if w.Code != http.StatusInternalServerError {
		t.Errorf("a failed code answered %d, want 500", w.Code)
	}
	if len(o.decision) != 0 {
		t.Errorf("a failed code recorded %v, want nothing", o.decision)
	}
}

// brokenWriter fails every write, as a connection the person closed does.
type brokenWriter struct{ *httptest.ResponseRecorder }

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("socket closed") }

func TestAPageThatCannotBeWrittenDoesNotPanic(t *testing.T) {
	var o outcome
	w := brokenWriter{httptest.NewRecorder()}
	Serve(w, authorizeGET(), newTokens(), nil, newRequest(&o))
	if w.Code != http.StatusOK {
		t.Errorf("the status before the failed write was %d, want 200", w.Code)
	}
}

func TestRedirectURL(t *testing.T) {
	for redirectURI, want := range map[string]string{
		"http://localhost:3118/callback":      "http://localhost:3118/callback?code=c&state=s",
		"https://app.example.com/cb?tenant=7": "https://app.example.com/cb?tenant=7&code=c&state=s",
		"cursor://anysphere.cursor/oauth?x=1": "cursor://anysphere.cursor/oauth?x=1&code=c&state=s",
	} {
		if got := RedirectURL(redirectURI, url.Values{"code": {"c"}, "state": {"s"}}); got != want {
			t.Errorf("RedirectURL(%q) returned %q, want %q", redirectURI, got, want)
		}
	}
}

func withLevels(req Request, issuedAt *string, decidedAt *string) Request {
	req.Levels = []Level{
		{Value: "rw", Label: "Read and write", Access: "Change everything."},
		{Value: "ro", Label: "Read only", Access: "See everything."},
	}
	issue := req.Issue
	req.Issue = func(level string) (string, error) {
		*issuedAt = level
		return issue(level)
	}
	decided := req.Decided
	req.Decided = func(allowed bool, level string) {
		*decidedAt = level
		decided(allowed, level)
	}
	return req
}

// A page with levels offers each as a choice in place of the one access
// sentence, the first chosen unless Selected names another.
func TestConsentPageOffersTheLevels(t *testing.T) {
	var o outcome
	var issued, decided string
	for _, tc := range []struct{ selected, want string }{{"", "rw"}, {"ro", "ro"}, {"nonsense", "rw"}} {
		req := withLevels(newRequest(&o), &issued, &decided)
		req.Selected = tc.selected
		body := showPage(t, newTokens(), req).Body.String()

		if got := oauthconsenttest.Checked(body); got != tc.want {
			t.Errorf("Selected %q: the page chose %q, want %q", tc.selected, got, tc.want)
		}
		for _, want := range []string{`data-test="consent-levels"`, "Read and write", "Change everything.", "Read only", "See everything."} {
			if !strings.Contains(body, want) {
				t.Errorf("the page does not show %q", want)
			}
		}
		if strings.Contains(body, `data-test="consent-access"`) {
			t.Error("the page shows the single access sentence beside its levels")
		}
	}
}

func TestConsentPageWithoutLevelsOffersNoChoice(t *testing.T) {
	var o outcome
	if body := showPage(t, newTokens(), newRequest(&o)).Body.String(); strings.Contains(body, `name="access"`) {
		t.Error("a page with no levels offers a choice")
	}
}

// Allow issues the code at the level chosen, and says which.
func TestAllowIssuesAtTheChosenLevel(t *testing.T) {
	for _, level := range []string{"rw", "ro"} {
		var o outcome
		var issued, decided string
		w := oauthconsenttest.AllowAs(handlerFor(newTokens(), withLevels(newRequest(&o), &issued, &decided)), authorizeGET(), level)
		if w.Code != http.StatusFound {
			t.Fatalf("Allow as %s answered %d: %s", level, w.Code, w.Body.String())
		}
		if issued != level || decided != level {
			t.Errorf("Allow as %s issued at %q and recorded %q", level, issued, decided)
		}
	}
}

// A level the page did not offer, or none, issues nothing.
func TestAllowRefusesALevelNotOffered(t *testing.T) {
	for _, level := range []string{"", "admin"} {
		var o outcome
		var issued, decided string
		h := handlerFor(newTokens(), withLevels(newRequest(&o), &issued, &decided))
		page := httptest.NewRecorder()
		h.ServeHTTP(page, authorizeGET())
		form := url.Values{"consent": {oauthconsenttest.Token(page.Body.String())}, "decision": {"allow"}}
		if level != "" {
			form.Set("access", level)
		}
		w := oauthconsenttest.Post(h, authorizeGET(), form)
		if w.Code != http.StatusBadRequest || o.issued != 0 || len(o.decision) != 0 {
			t.Errorf("access %q answered %d, issued %d codes and recorded %v, want 400 and nothing", level, w.Code, o.issued, o.decision)
		}
	}
}

func withWorkspaces(req Request, issuedFor *string, n int) Request {
	req.PickWorkspace = true
	for _, ws := range []Workspace{
		{ID: "ws-a", Name: "Docs", Labels: "Acme"}, {ID: "ws-b", Name: "Docs", ShowID: true}, {ID: "ws-c", Name: "<b>Site</b>"},
		{ID: "ws-d", Name: "D"}, {ID: "ws-e", Name: "E"}, {ID: "ws-f", Name: "F"},
	}[:n] {
		req.Workspaces = append(req.Workspaces, ws)
	}
	req.Issue = func(choice string) (string, error) {
		*issuedFor = choice
		return "code-1", nil
	}
	return req
}

func TestConsentPagePicksAWorkspace(t *testing.T) {
	var o outcome
	var issued string
	body := showPage(t, newTokens(), withWorkspaces(newRequest(&o), &issued, 3)).Body.String()
	for _, want := range []string{
		`data-test="consent-access"`,
		`value="ws-a" required><strong>Docs</strong><small>Acme</small>`,
		`value="ws-b" required><strong>Docs</strong><small>ws-b</small>`,
		`&lt;b&gt;Site&lt;/b&gt;`,
		`formnovalidate`,
		`data-test="consent-allow"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
	if strings.Contains(body, "consent-find") {
		t.Error("a short list has a search field")
	}

	if w := oauthconsenttest.AllowWorkspace(handlerFor(newTokens(), withWorkspaces(newRequest(&o), &issued, 3)), authorizeGET(), "ws-b"); w.Code != http.StatusFound || issued != "ws-b" {
		t.Errorf("choosing ws-b answered %d and issued for %q", w.Code, issued)
	}
}

// The ID comes first: a long team name is cut at its end, and two workspaces
// of one name are told apart by the ID alone.
func TestConsentPageShowsTheIDBeforeTheTeams(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.PickWorkspace = true
	req.Workspaces = []Workspace{{ID: "ws-a", Name: "Docs", Labels: "Acme", ShowID: true}}
	body := showPage(t, newTokens(), req).Body.String()
	for _, want := range []string{`<small>ws-a · Acme</small>`, `title="Docs · ws-a · Acme"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q", want)
		}
	}
}

func TestConsentPageSearchesALongList(t *testing.T) {
	var o outcome
	var issued string
	req := withWorkspaces(newRequest(&o), &issued, 6)
	req.Find = []string{"team"}
	if body := showPage(t, newTokens(), req).Body.String(); !strings.Contains(body, "consent-find") ||
		!strings.Contains(body, `placeholder="Find a workspace or team" aria-label="Find a workspace or team"`) {
		t.Error("a long list has no search field for workspaces and teams")
	}
}

// The search names what the workspaces' labels name, each add-on's.
func TestFindText(t *testing.T) {
	for _, tc := range []struct {
		find []string
		want string
	}{
		{nil, "Find a workspace"},
		{[]string{"team"}, "Find a workspace or team"},
		{[]string{"team", "project", "board"}, "Find a workspace, team, project or board"},
	} {
		if got := findText(tc.find); got != tc.want {
			t.Errorf("findText(%q) = %q, want %q", tc.find, got, tc.want)
		}
	}
}

// With one workspace there is nothing to choose between.
func TestConsentPageChoosesTheOnlyWorkspace(t *testing.T) {
	var o outcome
	var issued string
	if body := showPage(t, newTokens(), withWorkspaces(newRequest(&o), &issued, 1)).Body.String(); !strings.Contains(body, `value="ws-a" required checked`) {
		t.Error("the only workspace is not chosen")
	}
}

func TestConsentPageWithNoWorkspaceOffersOnlyDeny(t *testing.T) {
	var o outcome
	var issued string
	req := withWorkspaces(newRequest(&o), &issued, 0)
	req.BaseURL = "https://app.example.com"
	body := showPage(t, newTokens(), req).Body.String()
	if !strings.Contains(body, `href="https://app.example.com"`) || !strings.Contains(body, "consent-deny") || strings.Contains(body, "consent-allow") {
		t.Errorf("the page with no workspace shows %s", body)
	}
}

func TestConsentRefusesAWorkspaceNotOffered(t *testing.T) {
	for _, pick := range []string{"", "ws-z", "ws-a "} {
		var o outcome
		issued := "nothing"
		w := oauthconsenttest.AllowWorkspace(handlerFor(newTokens(), withWorkspaces(newRequest(&o), &issued, 2)), authorizeGET(), pick)
		if w.Code != http.StatusBadRequest || issued != "nothing" || len(o.decision) != 0 {
			t.Errorf("choosing %q answered %d, issued for %q, recorded %v", pick, w.Code, issued, o.decision)
		}
	}
}

func TestConsentSaysWhenAWorkspaceIsRefused(t *testing.T) {
	var o outcome
	var issued string
	req := withWorkspaces(newRequest(&o), &issued, 2)
	req.Issue = func(string) (string, error) { return "", ErrWorkspaceRefused }
	w := oauthconsenttest.AllowWorkspace(handlerFor(newTokens(), req), authorizeGET(), "ws-a")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), ErrWorkspaceRefused.Error()) || len(o.decision) != 0 {
		t.Errorf("answered %d %q, recorded %v", w.Code, w.Body.String(), o.decision)
	}
}

// With an add-on that decides, a workspace refused is answered as one that is
// not there, the add-on failing is too, and one not offered is never given.
func TestAWorkspaceRefusedIsAnsweredAsNone(t *testing.T) {
	var o outcome
	var issued string
	var no error
	req := withWorkspaces(newRequest(&o), &issued, 2)
	req.MayPick = func(string) error { return no }
	choose := func(workspace string) (int, string) {
		w := oauthconsenttest.AllowWorkspace(handlerFor(newTokens(), req), authorizeGET(), workspace)
		return w.Code, w.Body.String()
	}
	for _, tc := range []struct {
		no        error
		workspace string
		code      int
	}{
		{ErrWorkspaceRefused, "ws-a", http.StatusNotFound},
		{ErrWorkspaceRefused, "ws-gone", http.StatusNotFound},
		{nil, "ws-gone", http.StatusNotFound},
		{authz.ErrUnavailable, "ws-a", http.StatusServiceUnavailable},
		{authz.ErrUnavailable, "ws-gone", http.StatusServiceUnavailable},
		{errors.New("down"), "ws-a", http.StatusInternalServerError},
		{ErrWorkspaceRefused, "", http.StatusBadRequest},
	} {
		no = tc.no
		code, body := choose(tc.workspace)
		if code != tc.code || code == http.StatusNotFound && body != ErrWorkspaceRefused.Error()+"\n" || len(o.decision) != 0 {
			t.Errorf("%q with %v: %d %q, recorded %v", tc.workspace, tc.no, code, body, o.decision)
		}
	}
	no = nil
	if code, body := choose("ws-a"); code != http.StatusFound {
		t.Errorf("allowed: %d %s", code, body)
	}
}

// An add-on that cannot answer whether the app may be let in is no error of
// the server's.
func TestAllowUnanswered(t *testing.T) {
	var o outcome
	req := newRequest(&o)
	req.Issue = func(string) (string, error) { return "", fmt.Errorf("%w: down", authz.ErrUnavailable) }
	if w := oauthconsenttest.Allow(handlerFor(newTokens(), req), authorizeGET()); w.Code != http.StatusServiceUnavailable {
		t.Errorf("answered %d, want 503: %s", w.Code, w.Body)
	}
}

// A page shown to a person working on one account does not allow another.
func TestAConsentIsForTheAccountItWasShownFor(t *testing.T) {
	tokens := newTokens()
	var o outcome
	req := newRequest(&o)
	req.AccountID = "account-1"
	token := oauthconsenttest.Token(showPage(t, tokens, req).Body.String())

	switched := req
	switched.AccountID = "account-2"
	if w := oauthconsenttest.Post(handlerFor(tokens, switched), authorizeGET(), url.Values{"consent": {token}, "decision": {DecisionAllow}}); w.Code != http.StatusBadRequest || o.issued != 0 {
		t.Errorf("another account: %d, %d codes", w.Code, o.issued)
	}
	if w := oauthconsenttest.Post(handlerFor(tokens, req), authorizeGET(), url.Values{"consent": {token}, "decision": {DecisionAllow}}); w.Code != http.StatusFound || o.issued != 1 {
		t.Errorf("the same account: %d, %d codes", w.Code, o.issued)
	}
}
