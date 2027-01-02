// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"strings"

	"github.com/mustafaturan/monoflake"
)

// AppTokenPrefix starts every access token of Apps: the REST API reads no
// other Authorization header, which a proxy in front may add for itself.
const AppTokenPrefix = "arq_app_"

// base62Width is the most characters an id has in base62.
const base62Width = 11

// NewAppToken is an access token for accountID holding secret. It names the
// account, for a proxy to send a request to the instance that holds it.
func NewAppToken(accountID int64, secret string) string {
	return AppTokenPrefix + monoflake.ID(accountID).String() + "_" + secret
}

// AppTokenAccount is the account an access token names, which proves nothing
// until Apps.Authenticate has answered; 0 for any other token.
func AppTokenAccount(token string) int64 {
	rest, ok := strings.CutPrefix(token, AppTokenPrefix)
	account, secret, _ := strings.Cut(rest, "_")
	if !ok || secret == "" {
		return 0
	}
	id := monoflake.IDFromBase62(account).Int64()
	// IDFromBase62 reads any text as some number, and a proxy only an id.
	if id <= 0 || len(account) > base62Width || strings.TrimLeft(monoflake.ID(id).String(), "0") != strings.TrimLeft(account, "0") {
		return 0
	}
	return id
}

// ErrAppRefused is what Apps answers for a code or a refresh token that does
// not hold: unknown, used, expired, another client's, or of ended access.
const ErrAppRefused err = "the app's code or token does not hold"

// Apps lets other apps use the REST API as a person, with OAuth, to do what
// that person allowed them. The server has the pages and the protocol: who
// asks, where the answer may go, and the person's choice. The add-on keeps what was
// allowed, and the codes and tokens made for it.
//
// It works only beside an add-on with Parts.Authz, which is asked about every
// request of an app, AuthzRequest.App set: without one no app gets in. Root
// lets none in.
type Apps struct {
	// Actions are what an app may be allowed, in the consent page's order.
	Actions []AppActionGroup
	// Allow keeps what a person allowed, beside what they allowed that client
	// before, and answers the authorization code.
	Allow func(ctx context.Context, g AppGrant) (code string, err error)
	// Redeem answers the first tokens, once, for a code; ErrAppRefused.
	Redeem func(ctx context.Context, r AppRedemption) (AppTokens, error)
	// Refresh answers new tokens for a refresh token of clientID;
	// ErrAppRefused.
	Refresh func(ctx context.Context, refreshToken, clientID string) (AppTokens, error)
	// Authenticate is the app an access token is of, at every request of
	// one, so it should be quick; ErrNotSignedIn for a token that does not
	// hold. The server then asks about the person, as about a session's.
	Authenticate func(ctx context.Context, token string) (App, error)
}

// AppActionGroup is the actions on one kind of thing, such as tasks.
type AppActionGroup struct {
	Name string
	// Account says the actions reach the whole account, not only the
	// workspaces the person chooses.
	Account bool
	Actions []AppAction
}

// AppAction is one thing a person may allow an app.
type AppAction struct {
	// Scope names it in OAuth, such as task:create.
	Scope string
	// Label is what the page says, such as "Create tasks".
	Label string
	// Warning is what allowing it can lead to; "" for most.
	Warning string
}

// AppGrant is what a person allowed an app.
type AppGrant struct {
	UserID, AccountID int64
	ClientID          string
	// ClientName is what the page called it. Destination is where its answer
	// goes, in the page's words: mostly a host.
	ClientName  string
	Destination string
	// RedirectURI and CodeChallenge, an S256 one, are for Redeem to check.
	RedirectURI   string
	CodeChallenge string
	Scopes        []string
	WorkspaceIDs  []int64
}

// AppRedemption is a request for a code's tokens. The code holds only when
// ClientID and RedirectURI are its grant's, and Challenge, made of the
// verifier the client sent, is its CodeChallenge.
type AppRedemption struct {
	Code, ClientID, RedirectURI, Challenge string
}

// AppTokens are the tokens an app gets.
type AppTokens struct {
	UserID, AppID int64
	// Access is a NewAppToken of the grant's account.
	Access, Refresh string
	// ExpiresIn is how long Access holds, in seconds.
	ExpiresIn int
	Scopes    []string
}

// App is an app a person let in, with what they allowed it.
type App struct {
	ID                int64
	UserID, AccountID int64
	Scopes            []string
	// WorkspaceIDs are the workspaces it may work in, and in their forks.
	WorkspaceIDs []int64
}
