// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"

	"github.com/gofiber/fiber/v3"
)

const (
	// ErrNotSignedIn is a session that is not there, or no longer holds.
	ErrNotSignedIn err = "not signed in"
	// ErrSignInExpired is what SignIn.Finish answers for a sign-in that took
	// too long, or did not start in this browser.
	ErrSignInExpired err = "sign-in expired"
	// ErrNoAccountInRegion is what SignIn.Account answers for a person with
	// no account in this server's region who did not choose to sign up in it.
	ErrNoAccountInRegion err = "no account in this region"
	// ErrLicenseUserLimit is what SignIn.Account answers when the server's
	// license has no room for another account.
	ErrLicenseUserLimit err = "the license's user limit is reached"
	// ErrSignUpsOff is what SignIn.Account answers for a person with no
	// account and no reserved seat while the admin takes no new ones.
	ErrSignUpsOff err = "the server takes no new accounts"
	// ErrRootAccount is what SignIn answers for root's account, which signs
	// in with the root access token alone.
	ErrRootAccount err = "root signs in with the root access token only"
)

// Authn signs people in. The server itself signs root in alone: without one,
// a session that is not root's is refused. All three functions are needed, and
// AddOn.SignsIn.
//
// Signing in with the root access token stays the server's, and a root
// session holds whatever the add-on answers. So do the sessions themselves:
// the add-on starts one with Host.SignIn, and never sees the signing key.
type Authn struct {
	// Routes registers the add-on's public routes under /api/v1/auth, such as
	// /google/login. Nobody is signed in there: Host.PersonID and AccountID are empty. They come
	// after the server's own, config, root/login, refresh, user and logout,
	// which they cannot take over.
	Routes func(r fiber.Router)
	// Authenticate says who a session's token stands for, on every request
	// that carries one: it runs several times in some, so it should be quick.
	// The server has checked the token first, as Host.SignIn.Authenticate
	// does, and never asks about root's. The answer names the same account and
	// its OrganizationID and OrganizationName, or refuses the
	// session with an error.
	// ErrNotSignedIn keeps the person out: their session is not renewed, and
	// what they have open, such as event streams and terminals, is closed
	// within a minute, and their workspaces send them no push or email
	// notifications. Any other refuses this request alone, with a 503, as
	// when the add-on's own database is down; so does no answer in 10 s, when
	// ctx ends. It is asked about open connections too, with a token made for
	// the question.
	Authenticate func(ctx context.Context, token string) (Identity, error)
	// WorksOn says whether the account accountID, which differs from personID,
	// is personID's own: answer yes for no other, as whoever works on an
	// account may do all its person may, including what outlives their access,
	// such as enrolling a machine. It is asked at every request of a session on another
	// account, and about its open connections, so it should be quick: an
	// error is no yes, and is answered with a 503. Nil lets nobody.
	WorksOn func(ctx context.Context, personID, accountID int64) (bool, error)
	// StartsIn is the account a sign-in puts personID on, in a browser that
	// keeps no choice for them, or one that no longer holds: personID for their
	// own, or another, which WorksOn must then say yes to. The answer is kept in
	// the browser. A renewal asks only about somebody NoAccount.Is says yes to,
	// who can work nowhere, so it moves nobody mid-use. An error refuses the
	// sign-in, and so does 0: never their own instead. It is not asked about
	// root. Nil starts everyone on their own.
	StartsIn func(ctx context.Context, personID int64) (accountID int64, err error)
	// Shared says whether anyone besides the account accountID itself can work
	// on it. While someone can, the paused work report also lists what agents
	// made. It is asked when the report is read.
	Shared func(ctx context.Context, accountID int64) (bool, error)
	// Admin says whether personID, who works on the account accountID and is
	// not its own person, may start again what somebody who left had waiting
	// there. An error is neither yes nor no, answered with a 503. Nil, only the
	// account's own person may.
	Admin func(ctx context.Context, personID, accountID int64) (bool, error)
	// NoAccount is for people with no account of their own to work in; nil,
	// everyone has one.
	NoAccount *NoAccount
	// LoginPage is what the login page offers besides the root access token,
	// read each time the page opens. ctx ends after 5 s: answer what there is
	// then, since root signs in on the same page.
	LoginPage func(ctx context.Context) LoginPage
	// Apps lets other apps use the REST API as a person; nil lets none.
	Apps *Apps
}

// NoAccount is what a person with no account of their own to work in still
// reaches: who they are, their export, deleting their account, signing out, and
// what is named here. Every other route, server, stream and file refuses them.
type NoAccount struct {
	// Is says whether personID has none, or one they no longer work in. It is
	// asked after Authenticate, at every request of a session on the person's own account, and
	// about its open connections, so it should be quick; never about root, or
	// a session on another account. An error is neither yes nor no, and is
	// answered with a 503.
	Is func(ctx context.Context, personID int64) (bool, error)
	// Pages are the web app's paths they can use, such as "/no-account"; they
	// are sent to the first.
	Pages []string
	// Open are the names of the add-ons' signed-in routes that stay open to
	// them, such as those the pages call. The server's log warns of one no
	// running add-on has.
	Open []string
}

// Identity is who a session stands for.
type Identity struct {
	UserID int64
	// AccountID is the session's selected account, zero for the default.
	// Only the signed token sets it. WorksOn must still authorize it.
	AccountID int64
	// OrganizationID is the organization the person works in, as the add-on
	// that signs people in answers it; 0 without one, and for root.
	OrganizationID int64
	// OrganizationName labels the selected account on the OAuth consent page.
	OrganizationName string
	Email            string
	Name             string
	Picture          string
}

// LoginPage is the providers the login page has a button for.
type LoginPage struct {
	// Google and GitHub show their buttons, which open /google/login and
	// /github/login under /api/v1/auth.
	Google bool
	GitHub bool
	// Providers are the others, in order.
	Providers []LoginProvider
}

// LoginProvider is a button of the login page, which opens
// /api/v1/auth/oauth2/<ID>/login.
type LoginProvider struct {
	ID   string
	Name string
	// IconURL is its icon; empty shows none.
	IconURL string
}

// SignIn is what the server keeps of signing people in, for the add-on whose
// Parts.Authn does it. A sign-in through a provider is Begin, then in the
// provider's callback Finish, Account and Start, and a redirect to where
// Finish says the person was going; Refuse answers one that fails.
type SignIn struct {
	// Authenticate is the server's own check of a session's token: signed by
	// this server for a session, in this region, not expired, of an account
	// that was not deleted. It answers no organization.
	// Use AccountID to look up the organization. Routes use Host.AccountID
	// after the server has checked access.
	Authenticate func(ctx context.Context, token string) (Identity, error)
	// Begin starts a sign-in with provider, a name of the add-on's own, and
	// answers the state to send to it. It binds the sign-in to this browser
	// with a cookie, and keeps the request's redirect_url, when it is safe,
	// and its region, when the person signs up in this server's.
	Begin func(c fiber.Ctx, provider string) (state string, err error)
	// Finish is the sign-in a provider's callback ends, from the request's
	// state; ErrSignInExpired unless Begin made it for provider in this
	// browser, a few minutes ago at most. A sign-in finishes once.
	Finish func(c fiber.Ctx, provider string) (StartedSignIn, error)
	// RedirectURL is raw when a person may be sent there after signing in,
	// and the web app's first page when not: it must be on this server, or on
	// a host its admin allowed. Finish has checked its own already.
	RedirectURL func(raw string) string
	// CallbackURL is the full address of the add-on's route at path, such as
	// /google/callback, for a provider to send this sign-in back to: under the
	// host the request came to, when that is one of the server's. Give the same
	// one when exchanging the code.
	CallbackURL func(c fiber.Ctx, path string) string
	// Account is the account with an address the provider verified, made when
	// there is none, by the server's own rules: ErrNoAccountInRegion,
	// ErrLicenseUserLimit, ErrSignUpsOff, and ErrRootAccount for root's.
	Account func(ctx context.Context, p Person) (User, error)
	// Start signs a person in: it sets the session's cookies on the answer,
	// counts the sign-in and writes its audit line. ErrNotFound when there is
	// no such account, ErrRootAccount for root's.
	Start func(c fiber.Ctx, s NewSession) error
	// Refresh renews the session of the request's refresh cookie, with the
	// account as it is now, as the server's own /auth/refresh does: most
	// add-ons leave it to that. The browser sends the cookie only there and to
	// paths under it, such as /auth/refresh/other. ErrNotSignedIn, with the
	// cookies removed, when there is none that holds.
	Refresh func(c fiber.Ctx) error
	// End signs the person out: it removes the session's cookies and, when
	// someone was signed in, counts it and writes its audit line. It does so for
	// any request, another site's too: a route that calls it checks first that
	// the person asked, as by a state on the way back from a provider.
	End func(c fiber.Ctx)
	// Refuse writes the audit line of a sign-in that failed and sends the
	// person back to the login page, which says why.
	Refuse func(c fiber.Ctx, r SignInRefusal) error
}

// StartedSignIn is what a sign-in was started with.
type StartedSignIn struct {
	// RedirectURL is where to send the person once signed in, checked.
	RedirectURL string
	// SignUpRegion is the server's region when the person chose to sign up in
	// it: give it to Account.
	SignUpRegion string
}

// Person is who a provider says signs in.
type Person struct {
	// Email is the address the provider verified: whoever has it gets the
	// account.
	Email   string
	Name    string
	Picture string
	// SignUpRegion is StartedSignIn's.
	SignUpRegion string
}

// NewSession is a session SignIn.Start starts.
type NewSession struct {
	// User is the account, its Name and Email as the session is to show them.
	User User
	// Method is how the person signed in, for the audit line: google, github
	// or oauth2, whose Provider is the provider's id. Both are fixed names,
	// never anything the person sent.
	Method   string
	Provider string
}

// SignInRefusal is a sign-in that failed.
type SignInRefusal struct {
	// Method and Provider are NewSession's.
	Method   string
	Provider string
	// Reason is a fixed code for the audit line, such as email_unverified.
	Reason string
	// Code is what the login page says, one of its own: signInExpired,
	// signInFailed (any other failure), licenseUserLimit, signUpsOff, noAccountInRegion, googleEmailUnverified,
	// githubEmailUnverified or oauth2EmailUnverified. It says nothing for
	// another.
	Code string
	// RedirectURL is where the person was going, kept for another try; empty
	// keeps none.
	RedirectURL string
}
