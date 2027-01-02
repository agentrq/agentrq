// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package oauthconsent is the page both MCP servers' /oauth2/authorize show a
// signed-in person before an app gets a code: which app is asking, what it
// will reach, and where it sends them back.
//
// The page is rendered here, not by the Vue app, so that nothing an agent can
// drive — WebMCP tools or the REST API — can press Allow on someone's behalf.
package oauthconsent

import (
	"cmp"
	"crypto/rand"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	zlog "github.com/rs/zerolog/log"
)

// ClientKind is how much the server knows about who is asking.
type ClientKind int

const (
	// ClientUnregistered is a client_id this server never issued and that is
	// not a metadata document URL: nothing about it is known.
	ClientUnregistered ClientKind = iota
	// ClientRegistered registered at this server's /oauth2/register. Its name
	// is whatever it chose to call itself.
	ClientRegistered
	// ClientMetadataDocument is a client_id that is an https URL serving the
	// client's metadata, so its host is the one thing about it that is proven.
	ClientMetadataDocument
)

// Client is the app asking for access.
type Client struct {
	ID   string
	Name string // validated by auth.ValidateDisplayName; "" when it gave none
	Kind ClientKind
}

// Request is one authorization request. The caller has checked that the
// person may grant Resource, and the redirect_uri with CheckRedirectURI;
// Serve checks the redirect_uri again before it sends anything there.
type Request struct {
	// PersonID is who is asked, and whose answer the form carries back;
	// AccountID the account the app is given access to.
	PersonID         string
	AccountID        string
	OrganizationName string
	Email            string
	Client           Client
	// RedirectURI is where the answer goes, as CheckRedirectURI returned it.
	RedirectURI string
	// RegisteredRedirectURIs and BaseURL are what CheckRedirectURI was given.
	RegisteredRedirectURIs []string
	BaseURL                string
	State                  string
	// Resource is the base62 workspace ID, or "coremcp" for the supervisor.
	Resource string
	// Access says, in a sentence, what the app will be able to do.
	Access string
	// Levels, when set, are the kinds of access the person chooses between,
	// in place of Access. Selected is the one chosen when the page opens: the
	// first unless it names another.
	Levels   []Level
	Selected string
	// Actions, when set, are what the app asks to do, each for the person to
	// allow or not, in place of Access, and IssueFor mints the code in place
	// of Issue. Unless every group is of the Account, the person chooses too
	// in which of Workspaces. It excludes Levels and PickWorkspace.
	Actions  []ActionGroup
	IssueFor func(actions, workspaceIDs []string) (string, error)
	// PickWorkspace has the person choose one of Workspaces for the app to
	// work in, along with Access. It excludes Levels. With no Workspaces
	// there is nothing to allow, and the page says so.
	PickWorkspace bool
	// MayPick, with an add-on that decides, is asked about the workspace a
	// POST names, offered or not, before anything else is said of it. It
	// answers ErrWorkspaceRefused for a no. Optional.
	MayPick    func(workspaceID string) error
	Workspaces []Workspace
	// Find is what the workspaces' labels name, for the picker's search,
	// such as "team".
	Find []string
	// Issue mints the authorization code once the person allows the app, for
	// what they chose: the level, or the workspace's ID; "" when the page
	// offers neither.
	Issue func(choice string) (string, error)
	// Decided is told what the person chose, after the redirect is written.
	Decided func(allowed bool, choice string)
}

// Workspace is one workspace the person may choose. Its names have passed
// auth.ValidateDisplayName.
type Workspace struct {
	// ID is the base62 workspace ID, and what the form posts as workspace.
	ID   string
	Name string
	// Labels are the names add-ons write beside it, such as the teams it is
	// shared with; "" when there are none.
	Labels string
	// ShowID is for a workspace whose name alone does not tell it apart.
	ShowID bool
}

// chosenWorkspace is the workspace a POST chose, false when it is none of the
// ones offered.
func chosenWorkspace(req Request, posted string) (string, bool) {
	for _, ws := range req.Workspaces {
		if ws.ID == posted {
			return ws.ID, true
		}
	}
	return "", false
}

// Level is one kind of access the person may grant.
type Level struct {
	// Value is what the form posts as access.
	Value string
	Label string
	// Access says, in a sentence, what the app will be able to do.
	Access string
}

// chosenLevel is the level a POST chose: "" when the page offers none, and
// false when it offers some and the form names none of them.
func chosenLevel(req Request, posted string) (string, bool) {
	if len(req.Levels) == 0 {
		return "", true
	}
	for _, l := range req.Levels {
		if l.Value == posted {
			return posted, true
		}
	}
	return "", false
}

// ActionGroup is the actions on one kind of thing, such as tasks.
type ActionGroup struct {
	Name string
	// Account says they reach the whole account, whichever workspaces are
	// chosen, and the page does.
	Account bool
	Actions []Action
}

// Action is one thing an app may be allowed to do.
type Action struct {
	// Value is what the form posts as action. It has no space.
	Value string
	Label string
	// Warning is what allowing it can lead to; "" for most.
	Warning string
	// Checked is whether it is ticked when the page opens.
	Checked bool
}

// chosenActions is the actions a POST chose, in the page's order, and whether
// any is done in a workspace. It is none when the POST names one that was not
// offered.
func chosenActions(req Request, posted []string) (chosen []string, inWorkspace bool) {
	for _, g := range req.Actions {
		for _, a := range g.Actions {
			if slices.Contains(posted, a.Value) {
				chosen = append(chosen, a.Value)
				inWorkspace = inWorkspace || !g.Account
			}
		}
	}
	if len(chosen) != len(posted) {
		return nil, false
	}
	return chosen, inWorkspace
}

// issueFor mints the code for what a POST chose of Actions and Workspaces, and
// answers the choice for the audit log; a refusal is the text for the person.
func issueFor(req Request, form url.Values) (code, choice, refusal string, err error) {
	actions, inWorkspace := chosenActions(req, form["action"])
	if len(actions) == 0 {
		return "", "", "Choose what the app can do. Go back and choose again.", nil
	}
	var workspaces []string
	if inWorkspace {
		for _, posted := range form["workspace"] {
			id, ok := chosenWorkspace(req, posted)
			if !ok {
				return "", "", "", ErrWorkspaceRefused
			}
			workspaces = append(workspaces, id)
		}
		if len(workspaces) == 0 {
			return "", "", "Choose the workspaces the app can work in. Go back and choose again.", nil
		}
	}
	code, err = req.IssueFor(actions, workspaces)
	return code, strings.Join(append(actions, workspaces...), " "), "", err
}

const (
	DecisionAllow = "allow"
	DecisionDeny  = "deny"
)

// Serve shows the consent page on GET and acts on the person's choice on
// POST. The form posts back to the authorize URL itself, so the request's
// query string arrives again and the caller validates it again.
func Serve(w http.ResponseWriter, r *http.Request, tokens auth.TokenService, req Request) {
	redirectURI := req.RedirectURI
	if !isValidRedirect(redirectURI, req) {
		http.Error(w, ErrRedirectMalformed.Error(), http.StatusBadRequest)
		return
	}

	consent := auth.OAuthConsent{
		Resource:    req.Resource,
		ClientID:    req.Client.ID,
		RedirectURI: redirectURI,
		State:       req.State,
	}
	// A form shown for one account does not allow another.
	if req.AccountID != req.PersonID {
		consent.Account = req.AccountID
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// A name that cannot be shown is "", which only another account needs.
		organization, _ := auth.ValidateDisplayName(req.OrganizationName)
		if organization == "" && req.AccountID != req.PersonID {
			http.Error(w, "cannot identify the organization", http.StatusInternalServerError)
			return
		}
		token, err := tokens.CreateOAuthConsentToken(req.PersonID, consent)
		if err != nil {
			zlog.Error().Err(err).Msg("could not mint an OAuth consent token, so the consent page cannot be shown")
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		p := newPage(req, token)
		p.OrganizationName = organization
		render(w, p)
	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if err := tokens.ValidateOAuthConsentToken(r.PostForm.Get("consent"), req.PersonID, consent); err != nil {
			zlog.Warn().Err(err).Msg("OAuth consent refused: the posted token is expired, forged or for another request")
			audit.RequestFailure(r, audit.AuthOAuthConsentDecide, audit.ActorUser, via(req), "invalid_consent_token").
				Str("user_id", req.PersonID).Str("account_id", req.AccountID).Str("client_id", req.Client.ID).Msg("OAuth consent refused")
			http.Error(w, "This approval has expired or does not match this request. Go back to the app and connect again.", http.StatusBadRequest)
			return
		}
		switch r.PostForm.Get("decision") {
		case DecisionAllow:
			choice, ok := chosenLevel(req, r.PostForm.Get("access"))
			if !ok {
				http.Error(w, "choose the access to allow", http.StatusBadRequest)
				return
			}
			if req.PickWorkspace {
				posted := r.PostForm.Get("workspace")
				asked := req.MayPick != nil && posted != ""
				if asked {
					if err := req.MayPick(posted); err != nil {
						answerNo(w, req, err)
						return
					}
				}
				if choice, ok = chosenWorkspace(req, posted); !ok {
					if asked {
						answerNo(w, req, ErrWorkspaceRefused)
						return
					}
					http.Error(w, "Choose a workspace for the app to work in. Go back and choose again.", http.StatusBadRequest)
					return
				}
			}
			var code, refusal string
			var err error
			if len(req.Actions) > 0 {
				code, choice, refusal, err = issueFor(req, r.PostForm)
			} else {
				code, err = req.Issue(choice)
			}
			if refusal != "" {
				http.Error(w, refusal, http.StatusBadRequest)
				return
			}
			if err != nil {
				answerNo(w, req, err)
				return
			}
			http.Redirect(w, r, RedirectURL(redirectURI, url.Values{"code": {code}, "state": {req.State}}), http.StatusFound)
			decided(r, req, true, choice)
		case DecisionDeny:
			// RFC 6749 §4.1.2.1: the client learns the person said no.
			http.Redirect(w, r, RedirectURL(redirectURI, url.Values{"error": {"access_denied"}, "state": {req.State}}), http.StatusFound)
			decided(r, req, false, "")
		default:
			http.Error(w, "decision must be allow or deny", http.StatusBadRequest)
		}
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// answerNo answers a choice that gives the app nothing. With MayPick, a
// workspace refused is a 404, as one that is not there is.
func answerNo(w http.ResponseWriter, req Request, err error) {
	switch {
	case errors.Is(err, ErrWorkspaceRefused) && req.MayPick != nil:
		http.Error(w, ErrWorkspaceRefused.Error(), http.StatusNotFound)
	case errors.Is(err, ErrWorkspaceRefused):
		http.Error(w, ErrWorkspaceRefused.Error(), http.StatusForbidden)
	case errors.Is(err, authz.ErrUnavailable):
		http.Error(w, authz.ErrUnavailable.Error(), http.StatusServiceUnavailable)
	default:
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

// via is the server req asks access to, for its audit lines.
func via(req Request) string {
	switch {
	case req.Resource == auth.SupervisorResource:
		return audit.RequestSourceCoreMCP
	case len(req.Actions) > 0:
		return audit.RequestSourceAPI
	}
	return audit.RequestSourceMCP
}

// decided audits the person's choice and tells the caller of it. Denying is
// an outcome the person chose, so it is a success with allowed false.
func decided(r *http.Request, req Request, allowed bool, choice string) {
	audit.RequestSuccess(r, audit.AuthOAuthConsentDecide, audit.ActorUser, via(req)).Str("user_id", req.PersonID).Str("account_id", req.AccountID).
		Str("client_id", req.Client.ID).Str("resource", req.Resource).Bool("allowed", allowed).
		Str("access", choice).Msg("OAuth consent decided")
	if req.Decided != nil {
		req.Decided(allowed, choice)
	}
}

// RedirectURL adds params to the client's redirect_uri, keeping any query it
// registered with (RFC 6749 §3.1.2).
func RedirectURL(redirectURI string, params url.Values) string {
	separator := "?"
	if strings.Contains(redirectURI, "?") {
		separator = "&"
	}
	return redirectURI + separator + params.Encode()
}

// LoginURL sends a signed-out person to the web app's login page, which
// offers every sign-in the server has enabled, and back to returnURL after.
// Never a provider's login route: a GitHub or root-token account could not
// sign in from there.
func LoginURL(baseURL, returnURL string) string {
	return baseURL + "/login?" + url.Values{"redirect_url": {returnURL}}.Encode()
}

type page struct {
	ClientName  string
	Named       bool
	Kind        ClientKind
	ClientHost  string
	Destination string
	Access      string
	Levels      []pageLevel
	// Folded closes each group of Actions until the person opens it.
	Actions []pageActions
	Folded  bool
	// Several lets the person choose more than one workspace.
	Several bool
	// Pick shows the workspace picker, and Filter its search field, which
	// FindText names.
	Pick             bool
	Workspaces       []pageWorkspace
	Filter           bool
	FindText         string
	AppURL           string
	OrganizationName string
	Email            string
	Token            string
	Nonce            string
}

// pageLevel is a level as the page shows it.
type pageLevel struct {
	Level
	Checked bool
}

// pageWorkspace is a workspace as the page shows it.
type pageWorkspace struct {
	Workspace
	Checked bool
}

// pageActions is a group of actions as the page shows it.
type pageActions struct {
	ActionGroup
	Checked int
}

// foldFrom is how many actions it takes for their groups to be folded: more
// than a phone shows at once.
const foldFrom = 9

// filterFrom is how many workspaces it takes for the picker to have a search
// field: more than its list shows without scrolling.
const filterFrom = 6

// findText names the picker's search: a workspace, or what its labels name.
func findText(find []string) string {
	switch n := len(find); n {
	case 0:
		return "Find a workspace"
	case 1:
		return "Find a workspace or " + find[0]
	default:
		return "Find a workspace, " + strings.Join(find[:n-1], ", ") + " or " + find[n-1]
	}
}

func newPage(req Request, token string) page {
	p := page{
		ClientName:  req.Client.Name,
		Named:       req.Client.Name != "",
		Kind:        req.Client.Kind,
		Destination: Destination(req.RedirectURI),
		Access:      req.Access,
		Email:       req.Email,
		Token:       token,
	}
	p.Several = slices.ContainsFunc(req.Actions, func(g ActionGroup) bool { return !g.Account })
	if req.PickWorkspace || p.Several {
		p.Pick, p.Filter, p.AppURL = true, len(req.Workspaces) >= filterFrom, req.BaseURL
		p.FindText = findText(req.Find)
		for _, ws := range req.Workspaces {
			// Only a choice of one is made for the person: an app let into
			// the wrong workspace reads all of it.
			p.Workspaces = append(p.Workspaces, pageWorkspace{Workspace: ws, Checked: len(req.Workspaces) == 1})
		}
	}
	actions := 0
	for _, g := range req.Actions {
		shown := pageActions{ActionGroup: g}
		for _, a := range g.Actions {
			actions++
			if a.Checked {
				shown.Checked++
			}
		}
		p.Actions = append(p.Actions, shown)
	}
	p.Folded = actions >= foldFrom
	for _, l := range req.Levels {
		p.Levels = append(p.Levels, pageLevel{Level: l, Checked: l.Value == req.Selected})
	}
	if len(p.Levels) > 0 && !slices.ContainsFunc(p.Levels, func(l pageLevel) bool { return l.Checked }) {
		p.Levels[0].Checked = true
	}
	if req.Client.Kind == ClientMetadataDocument {
		// The host is the one proven thing about such a client. One the page
		// cannot show truthfully proves nothing, so the client is unknown.
		host, ok := "", false
		if u, err := url.Parse(req.Client.ID); err == nil {
			host, ok = displayHost(u)
		}
		if !ok {
			p.Kind = ClientUnregistered
			return p
		}
		p.ClientHost = host
		if !p.Named {
			p.ClientName, p.Named = host, true
		}
	}
	return p
}

// ShownName is what the page calls a client: its name, or with none the host
// its metadata document is at.
func ShownName(c Client) string {
	if c.Name == "" && c.Kind == ClientMetadataDocument {
		if u, err := url.Parse(c.ID); err == nil {
			if host, ok := displayHost(u); ok {
				return host
			}
		}
	}
	return cmp.Or(c.Name, "An unnamed app")
}

// Destination says where the code will go, in the words the page uses. The
// address has passed CheckRedirectURI.
func Destination(redirectURI string) string {
	u, _ := url.Parse(redirectURI)
	switch {
	case !u.IsAbs():
		return "this AgentRQ server"
	case !isWeb(u):
		return "the app that opens " + u.Scheme + ": links"
	}
	host, _ := displayHost(u)
	if isLoopback(u) {
		return "an app on this computer (" + host + ")"
	}
	return host
}

func render(w http.ResponseWriter, p page) {
	nonce := rand.Text()
	p.Nonce = nonce

	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// The page holds a live approval: never cached, never framed (a framed
	// Allow button can be clickjacked), and no scripts but the theme one.
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'")

	if err := pageTemplate.Execute(w, p); err != nil {
		zlog.Error().Err(err).Msg("could not render the OAuth consent page")
	}
}

var pageTemplate = template.Must(template.New("consent").Funcs(template.FuncMap{
	"metadataDocument": func(k ClientKind) bool { return k == ClientMetadataDocument },
	"registered":       func(k ClientKind) bool { return k == ClientRegistered },
}).Parse(pageHTML))
