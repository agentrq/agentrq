// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	errNotRefreshToken           err = "not a refresh token"
	errInvalidClientRegistration err = "invalid client registration token"
	errConsentForAnotherRequest  err = "consent token was issued for a different authorization request"
	errNotTerminalTicket         err = "not a terminal ticket"
	errTicketForAnotherSession   err = "terminal ticket is for another session"
	errNotBrowserTicket          err = "not a browser ticket"
	errInvalidStateToken         err = "invalid state token"
	errNotSessionToken           err = "not a session token"
	errInvalidToken              err = "invalid token"
)

// ErrConnectStateExpired is a connect state that was good and is too old now.
const ErrConnectStateExpired err = "connect state expired"

type ctxKey uint8

const (
	CtxKeyMCPClaims ctxKey = 1
	// accountAudience ends the audience of a token that names another account.
	accountAudience    = ":account"
	ActorHumanAudience = "actor:human"

	// RefreshHumanAudience marks a browser/desktop refresh token. Deliberately
	// distinct from the MCP flow's "refresh": that one is an agent credential
	// for one workspace, this one stands for a signed-in person, and a token
	// minted for either must never satisfy the other's check.
	RefreshHumanAudience = "refresh:human"

	// TerminalTicketAudience marks a credential minted for one terminal
	// socket, and nothing else.
	//
	// The terminal WebSocket cannot authenticate the way the rest of the API
	// does. Every other call is a same-origin relative URL carrying the `at`
	// cookie; the socket is necessarily an absolute URL, because Electron's
	// app:// handler forwards HTTP and not WebSocket upgrades — so on the
	// desktop app it is a cross-site request, and a SameSite=Lax cookie is
	// withheld from it by the browser. A ticket is a credential the page can
	// hold and present explicitly, which works from either build.
	TerminalTicketAudience = "terminal_ticket"

	// BrowserTicketAudience marks a credential for the Chrome extension's
	// browser socket. The extension's origin never receives the `at` cookie.
	BrowserTicketAudience = "browser_ticket"

	// OAuthConsentAudience marks the token the OAuth consent page posts back
	// when the person approves an app. Only a page rendered for that person
	// holds one, which is what stops another site submitting the approval.
	OAuthConsentAudience = "oauth_consent"
)

// OAuthConsentTTL is how long the consent page can stay open before Allow
// stops working and the app has to start over.
const OAuthConsentTTL = 10 * time.Minute

// BrowserTicketTTL is short for the terminal ticket's reason: it travels in a
// URL, and every connect mints a new one.
const BrowserTicketTTL = time.Minute

// ConnectStateTTL is how long a connect may take from the click to the return,
// signing in to the other service included.
const ConnectStateTTL = 15 * time.Minute

// TerminalTicketTTL is how long a terminal ticket is worth presenting.
//
// Short, because it travels in a URL query string: it is minted immediately
// before a socket is opened and has no other use. A reconnect mints another
// rather than replaying this one, which is what lets the lifetime be this
// short — see `useTerminalSession.js`, where every connection attempt calls
// back for a fresh URL.
const TerminalTicketTTL = time.Minute

// RefreshTokenTTL is how long a session survives without being used at all.
//
// Every refresh mints a new one, so someone who opens the app at least this
// often is never signed out; this is the idle window, not a session cap.
//
// Two days, kept deliberately short because these tokens are stateless: there
// is no way to revoke one before it expires, so its lifetime *is* the blast
// radius if it leaks -- and on desktop it is stored unencrypted on disk.
const RefreshTokenTTL = 2 * 24 * time.Hour

// WorkspaceMCPTokenTTL is how long a workspace MCP token lasts.
const WorkspaceMCPTokenTTL = 365 * 24 * time.Hour

// A supervisor token reaches every workspace on the account, so it is short
// lived. Every refresh mints a new refresh token too, so a client used at
// least once a week stays signed in.
const (
	SupervisorAccessTokenTTL  = 8 * time.Hour
	SupervisorRefreshTokenTTL = 7 * 24 * time.Hour
	// SupervisorLaunchTokenTTL is the token agentrqd writes for a launched
	// supervisor agent. An agent reads it only when it starts, so it has to
	// outlast the longest run: 30 days.
	SupervisorLaunchTokenTTL = 30 * 24 * time.Hour
)

// SupervisorResource is the supervisor's audience, and
// SupervisorResourceReadOnly its reads alone. SupervisorLaunchToken is
// the token type of a launch token, the one that may outlive an access token.
// A launch token also names its supervisor workspace, as
// launchWorkspacePrefix and the workspace's base62 id: resetting that id
// revokes it. The ':' keeps it from ever reading as a workspace's audience.
const (
	SupervisorResource         = "coremcp"
	SupervisorResourceReadOnly = "coremcp:read"
	SupervisorLaunchToken      = "launch"
	launchWorkspacePrefix      = "workspace:"
)

// IsSupervisor reports whether a token is the supervisor's, of any type.
func IsSupervisor(claims *Claims) bool {
	return HasAudience(claims, SupervisorResource) || HasAudience(claims, SupervisorResourceReadOnly)
}

// LaunchWorkspaceID is the base62 workspace id a launch token names, "" when
// it names none.
func LaunchWorkspaceID(claims *Claims) string {
	for _, aud := range claims.Audience {
		if id, ok := strings.CutPrefix(aud, launchWorkspacePrefix); ok {
			return id
		}
	}
	return ""
}

// TokenConfig holds the two signing keys: APISecret for a person's session,
// tickets and sign-in state, MCPSecret for everything an agent or MCP client
// holds. Neither kind of token verifies with the other's key.
type TokenConfig struct {
	APISecret string
	MCPSecret string
	Region    Region
	// AccountDeleted reports whether the account a token names, by its
	// base62 id, was deleted: every token of it is then refused, whatever
	// its kind, though it has not expired. Nil refuses none.
	AccountDeleted func(userID string) bool
	// CurrentAccount is the id now, in base62, of the account a token
	// names: a token root got before its id became the fixed one names the
	// former, and goes on working. Any other id is answered as it is. Nil
	// reads every id as it is.
	CurrentAccount func(userID string) string
	// Members answers for members' agent tokens; nil refuses them all.
	Members Members
	// Numbers ends launched agents' tokens; nil ends none.
	Numbers Numbers
}

type Claims struct {
	jwt.RegisteredClaims
	WorkspaceClaims
	Email   string `json:"email,omitempty"`
	Name    string `json:"name,omitempty"`
	Picture string `json:"picture,omitempty"`
	// CodeChallenge is the PKCE challenge an authorization code was issued
	// for; the token endpoint redeems the code only with its verifier.
	CodeChallenge string `json:"cch,omitempty"`
	// Account is the account the person of a session or a ticket works on,
	// when it is not their own. AccountID reads it.
	Account string `json:"acc,omitempty"`
	// Member is who an agent's token is made for on an account not theirs.
	// Only a token signed with the members' key carries it.
	Member string `json:"mbr,omitempty"`
	// Number is the account's number a launched agent's token was made under.
	Number int64 `json:"num,omitempty"`
	// Session is the machine session, base62, whose agent a launch token is for.
	Session string `json:"ses,omitempty"`
	// ByHand marks a token a person was given, which no number ends. One from
	// before the mark has none, and counts as launched.
	ByHand bool `json:"hnd,omitempty"`
	// Devices is a device token's: who works on which account in one browser.
	Devices []DeviceAccount `json:"devs,omitempty"`
}

// DeviceAccount is the account a person last chose to work on in a browser.
type DeviceAccount struct {
	Person  string `json:"p"`
	Account string `json:"a"`
}

// A device token keeps that choice for as long as a browser keeps a cookie.
const (
	DeviceAudience = "device"
	DeviceTokenTTL = 400 * 24 * time.Hour
)

func (s *tokenService) CreateDeviceToken(accounts []DeviceAccount) (string, error) {
	claims := Claims{
		Devices: accounts,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(DeviceTokenTTL)),
			Audience:  jwt.ClaimStrings{DeviceAudience},
		},
		WorkspaceClaims: WorkspaceClaims{Region: s.region.ID},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.apiSecret)
}

// ValidateDeviceToken accepts only a token minted by CreateDeviceToken. It is
// no credential: it says which account to renew a session for, once the person
// is signed in by their own.
func (s *tokenService) ValidateDeviceToken(tokenStr string) ([]DeviceAccount, error) {
	claims, err := s.validate(s.apiSecret, tokenStr)
	if err != nil {
		return nil, err
	}
	if !HasAudience(claims, DeviceAudience) {
		return nil, errInvalidToken
	}
	// Ids from before a server's root moved name it still.
	if s.current != nil {
		for i, d := range claims.Devices {
			claims.Devices[i] = DeviceAccount{s.current(d.Person), s.current(d.Account)}
		}
	}
	return claims.Devices, nil
}

// deviceTokenKeeps is how old a device token gets before a renewal writes it
// again. Not at each: one answered after a switch would put the old choice back.
const deviceTokenKeeps = 30 * 24 * time.Hour

// DeviceTokenAged reports whether a token ValidateDeviceToken takes is due to
// be written again, long before it ends.
func (s *tokenService) DeviceTokenAged(tokenStr string) bool {
	claims, err := s.validate(s.apiSecret, tokenStr)
	return err == nil && HasAudience(claims, DeviceAudience) && time.Until(claims.ExpiresAt.Time) < DeviceTokenTTL-deviceTokenKeeps
}

// audienceFor is the audience of a token of kind aud: its own when it names
// another account than the person's, so a server that does not know `acc`
// refuses it instead of serving the person's own account.
func audienceFor(aud, account string) string {
	if account == "" {
		return aud
	}
	return aud + accountAudience
}

// AccountID is the account whose things the ticket's subject works on.
func (c *Claims) AccountID() string {
	return cmp.Or(c.Account, c.Subject)
}

// otherAccount is accountID when it is not the person's own: a token says
// nothing of an account then, as before there could be another.
func otherAccount(personID, accountID string) string {
	if accountID == personID {
		return ""
	}
	return accountID
}

type StateClaims struct {
	jwt.RegisteredClaims
	RedirectURL string `json:"rurl,omitempty"`
	Region      string `json:"rgn,omitempty"`
}

// ConnectState is who started connecting a workspace to another service, and
// which workspace. ID is the state's own, for it to count once.
type ConnectState struct {
	ID          string
	UserID      string
	WorkspaceID string
}

type connectStateClaims struct {
	jwt.RegisteredClaims
	WorkspaceID string `json:"ws"`
	Region      string `json:"rgn,omitempty"`
}

// DynamicClientAudience marks a token minted by the RFC 7591 dynamic client
// registration endpoint. The token itself IS the client_id: it carries the
// client's registered redirect_uris so /oauth2/authorize can validate a
// redirect_uri against the specific client that requested it, without
// needing a database to persist registrations.
const DynamicClientAudience = "dynamic_client"

type ClientRegistrationClaims struct {
	jwt.RegisteredClaims
	RedirectURIs []string `json:"redirect_uris,omitempty"`
	// ClientName is what the client called itself when it registered. Nobody
	// checks it, so the consent page labels it as unverified.
	ClientName string `json:"client_name,omitempty"`
}

// OAuthConsent is the authorization request a consent token approves. Every
// field must match when Allow is posted, so an approval for one app, redirect
// or workspace cannot be spent on another.
type OAuthConsent struct {
	// Resource is the base62 workspace ID, "coremcp" for the supervisor, or
	// "mcp/workspace" where the person chooses the workspace.
	Resource    string `json:"res"`
	ClientID    string `json:"cid"`
	RedirectURI string `json:"ruri"`
	State       string `json:"st"`
	// Account is the account access is given to, when it is not the
	// person's own.
	Account string `json:"acc,omitempty"`
}

type OAuthConsentClaims struct {
	jwt.RegisteredClaims
	OAuthConsent
	Region string `json:"rgn,omitempty"`
}

// MCPSession is what an MCP session id records: the revision the client asked
// for in its handshake and the name it gave, so the session can be served
// after the process that opened it is gone.
type MCPSession struct {
	ProtocolVersion string
	ClientName      string
	ClientVersion   string
}

type TokenService interface {
	CreateDeviceToken(accounts []DeviceAccount) (string, error)
	ValidateDeviceToken(token string) ([]DeviceAccount, error)
	DeviceTokenAged(token string) bool
	CreateToken(personID, accountID, email, name, picture string) (string, error)
	CreateRefreshToken(userID string) (string, error)
	ValidateRefreshToken(tokenStr string) (*Claims, error)
	CreateMCPToken(userID string, by Member, workspaceID, tokenType string) (string, error)
	CreateSupervisorToken(userID string, by Member, resource, tokenType string) (string, error)
	CreateSupervisorLaunchToken(userID string, by Member, workspaceID string, number int64) (string, error)
	CreateLaunchToken(userID, workspaceID, sessionID string, number int64) (string, error)
	CreateOAuthCodeToken(userID string, by Member, workspaceID, codeChallenge string) (string, error)
	ValidateAgentToken(ctx context.Context, tokenStr string) (*Claims, error)
	AgentClaimsUnasked(tokenStr string) (*Claims, error)
	MemberGone(ctx context.Context, claims *Claims) <-chan struct{}
	CreateTerminalTicket(personID, accountID, sessionID string) (string, error)
	ValidateTerminalTicket(tokenStr, sessionID string) (*Claims, error)
	CreateBrowserTicket(personID, accountID string) (string, error)
	ValidateBrowserTicket(tokenStr string) (*Claims, error)
	CreateOAuthStateToken(redirectURL, provider string) (string, error)
	CreateConnectStateToken(userID, workspaceID, provider string) (string, error)
	CreateClientRegistrationToken(redirectURIs []string, clientName string) (string, error)
	CreateOAuthConsentToken(userID string, consent OAuthConsent) (string, error)
	ValidateOAuthConsentToken(tokenStr, userID string, consent OAuthConsent) error
	ValidateToken(tokenStr string) (*Claims, error)
	ValidateSessionToken(tokenStr string) (*Claims, error)
	ValidateOAuthStateToken(tokenStr, provider string) (redirectURL string, err error)
	ValidateConnectStateToken(tokenStr, provider string) (ConnectState, error)
	ValidateClientRegistrationToken(tokenStr string) (*ClientRegistrationClaims, error)
	CreateMCPSessionToken(ctx context.Context, userID, workspaceID string, session MCPSession) (string, error)
	ValidateMCPSessionToken(ctx context.Context, tokenStr, userID, workspaceID string) (*MCPSession, error)
}

type tokenService struct {
	apiSecret []byte
	mcpSecret []byte
	// sessionKey signs MCP session ids. It is derived from the MCP secret
	// rather than being it, so a session id never verifies as a token and no
	// token verifies as a session id.
	sessionKey []byte
	// memberKey signs a member's agent tokens and the numbered ones, derived
	// likewise.
	memberKey []byte
	numbers   Numbers
	members   Members
	region    Region
	deleted   func(userID string) bool
	current   func(userID string) string
}

func NewTokenService(cfg TokenConfig) TokenService {
	if cfg.APISecret == "" || cfg.MCPSecret == "" {
		// Critical: fallback to an empty secret is not allowed.
		// In production, the app should fail to start if a secret is missing.
		panic("situational security: JWT secrets are required but not provided in configuration")
	}
	return &tokenService{
		apiSecret:  []byte(cfg.APISecret),
		mcpSecret:  []byte(cfg.MCPSecret),
		sessionKey: deriveKey([]byte(cfg.MCPSecret), mcpSessionKeyLabel),
		memberKey:  deriveKey([]byte(cfg.MCPSecret), memberKeyLabel),
		numbers:    cfg.Numbers,
		members:    cfg.Members,
		region:     cfg.Region,
		deleted:    cfg.AccountDeleted,
		current:    cfg.CurrentAccount,
	}
}

// readSubject is where a verified token's subject is read: its account's id
// now (validate does the same for a ticket's other account). Call it only once
// the signature holds.
func (s *tokenService) readSubject(claims *jwt.RegisteredClaims) {
	if s.current != nil {
		claims.Subject = s.current(claims.Subject)
	}
}

func (s *tokenService) CreateToken(personID, accountID, email, name, picture string) (string, error) {
	other := otherAccount(personID, accountID)
	claims := Claims{
		Account: other,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
			Audience:  jwt.ClaimStrings{audienceFor(ActorHumanAudience, other)},
		},
		WorkspaceClaims: WorkspaceClaims{Region: s.region.ID},
		Email:           email,
		Name:            name,
		Picture:         picture,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.apiSecret)
}

// CreateRefreshToken mints the long-lived half of a session.
//
// It carries no email, name or picture: those go stale, and a refresh token is
// only ever exchanged for an access token that is minted from the database at
// that moment. Carrying them would mean a month-old name reappearing after a
// refresh.
func (s *tokenService) CreateRefreshToken(userID string) (string, error) {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(RefreshTokenTTL)),
			Audience:  jwt.ClaimStrings{RefreshHumanAudience},
		},
		WorkspaceClaims: WorkspaceClaims{Region: s.region.ID},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.apiSecret)
}

// ValidateRefreshToken accepts only a token minted by CreateRefreshToken.
//
// The audience check is the point: without it an access token would be
// accepted here, and a stolen 24-hour access token could be walked forward
// indefinitely into fresh sessions.
func (s *tokenService) ValidateRefreshToken(tokenStr string) (*Claims, error) {
	claims, err := s.validate(s.apiSecret, tokenStr)
	if err != nil {
		return nil, err
	}
	if !HasAudience(claims, RefreshHumanAudience) {
		return nil, errNotRefreshToken
	}
	return claims, nil
}

func (s *tokenService) CreateMCPToken(userID string, by Member, workspaceID, tokenType string) (string, error) {
	return s.createMCPToken(userID, by, workspaceID, tokenType, WorkspaceMCPTokenTTL)
}

// CreateSupervisorToken mints a supervisor (CoreMCP) token for resource: a
// refresh token lasts SupervisorRefreshTokenTTL, any other
// SupervisorAccessTokenTTL.
func (s *tokenService) CreateSupervisorToken(userID string, by Member, resource, tokenType string) (string, error) {
	ttl := SupervisorAccessTokenTTL
	if tokenType == "refresh" {
		ttl = SupervisorRefreshTokenTTL
	}
	return s.createMCPToken(userID, by, resource, tokenType, ttl)
}

// CreateSupervisorLaunchToken mints the supervisor token agentrqd writes for
// the agent it launches in workspaceID (base62), the supervisor workspace.
func (s *tokenService) CreateSupervisorLaunchToken(userID string, by Member, workspaceID string, number int64) (string, error) {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(SupervisorLaunchTokenTTL)),
			Audience:  jwt.ClaimStrings{SupervisorResource, SupervisorLaunchToken, launchWorkspacePrefix + workspaceID},
		},
		WorkspaceClaims: s.workspaceClaims(workspaceID),
		Number:          number,
	}
	return s.signAgent(claims, by)
}

// CreateLaunchToken mints the workspace token agentrqd writes for an agent it
// launches as session sessionID (base62), under the account's number.
func (s *tokenService) CreateLaunchToken(userID, workspaceID, sessionID string, number int64) (string, error) {
	claims := s.mcpClaims(userID, workspaceID, "access", WorkspaceMCPTokenTTL)
	claims.Number, claims.Session = number, sessionID
	return s.signAgent(claims, "")
}

// createMCPToken mints a token a person is given, which no number ends.
func (s *tokenService) createMCPToken(userID string, by Member, workspaceID, tokenType string, ttl time.Duration) (string, error) {
	claims := s.mcpClaims(userID, workspaceID, tokenType, ttl)
	claims.ByHand = true
	return s.signAgent(claims, by)
}

func (s *tokenService) mcpClaims(userID, workspaceID, tokenType string, ttl time.Duration) Claims {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
		},
		WorkspaceClaims: s.workspaceClaims(workspaceID),
	}

	if workspaceID != "" {
		claims.Audience = jwt.ClaimStrings{workspaceID}
	}
	if tokenType != "" {
		claims.Audience = append(claims.Audience, tokenType)
	}
	return claims
}

func HasAudience(claims *Claims, audience string) bool {
	if claims == nil {
		return false
	}
	for _, aud := range claims.Audience {
		if aud == audience {
			return true
		}
	}
	return false
}

func ContextHasAudience(ctx context.Context, audience string) bool {
	if ctx == nil {
		return false
	}
	claims, _ := ctx.Value(CtxKeyMCPClaims).(*Claims)
	return HasAudience(claims, audience)
}

// CreateClientRegistrationToken mints the client_id returned by the RFC 7591
// dynamic client registration endpoint. The client_id IS the token: it's a
// signed, stateless credential carrying the client's registered
// redirect_uris, so /oauth2/authorize can later validate a redirect_uri
// against the specific client that registered it without persisting
// anything server-side.
func (s *tokenService) CreateClientRegistrationToken(redirectURIs []string, clientName string) (string, error) {
	claims := ClientRegistrationClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "dynamic_client",
			Audience:  jwt.ClaimStrings{DynamicClientAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(10 * 365 * 24 * time.Hour)), // effectively long-lived
		},
		RedirectURIs: redirectURIs,
		ClientName:   clientName,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.mcpSecret)
}

// ValidateClientRegistrationToken parses a client_id minted by
// CreateClientRegistrationToken. It returns an error for any client_id that
// wasn't issued by this server's DCR endpoint (e.g. a legacy or third-party
// client_id), which callers should treat as "not a recognized dynamic
// client" rather than a hard authentication failure.
func (s *tokenService) ValidateClientRegistrationToken(tokenStr string) (*ClientRegistrationClaims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &ClientRegistrationClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.mcpSecret, nil
	}, jwt.WithAudience(DynamicClientAudience))
	if err != nil {
		return nil, err
	}

	claims, ok := token.Claims.(*ClientRegistrationClaims)
	if !ok || !token.Valid {
		return nil, errInvalidClientRegistration
	}
	return claims, nil
}

// CreateOAuthConsentToken mints the token the consent page posts back with
// Allow, bound to the person it was shown to and to the request it describes.
func (s *tokenService) CreateOAuthConsentToken(personID string, consent OAuthConsent) (string, error) {
	claims := OAuthConsentClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personID,
			Audience:  jwt.ClaimStrings{OAuthConsentAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(OAuthConsentTTL)),
		},
		OAuthConsent: consent,
		Region:       s.region.ID,
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.mcpSecret)
}

// ValidateOAuthConsentToken accepts only a token minted by
// CreateOAuthConsentToken for this person and exactly this request.
func (s *tokenService) ValidateOAuthConsentToken(tokenStr, userID string, consent OAuthConsent) error {
	token, err := jwt.ParseWithClaims(tokenStr, &OAuthConsentClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.mcpSecret, nil
	}, jwt.WithAudience(OAuthConsentAudience))
	if err != nil {
		return err
	}

	claims := token.Claims.(*OAuthConsentClaims)
	if s.readSubject(&claims.RegisteredClaims); claims.Subject != userID {
		return jwt.ErrTokenInvalidSubject
	}
	if claims.OAuthConsent != consent || !s.region.accepts(claims.Region) {
		return errConsentForAnotherRequest
	}
	return nil
}

// CreateOAuthCodeToken mints an authorization code. Its ID is how the token
// endpoints tell that it was redeemed already.
func (s *tokenService) CreateOAuthCodeToken(userID string, by Member, workspaceID, codeChallenge string) (string, error) {
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        rand.Text(),
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(2 * time.Minute)), // 2 minutes short lived
		},
		WorkspaceClaims: s.workspaceClaims(workspaceID),
		CodeChallenge:   codeChallenge,
		ByHand:          true,
	}

	if workspaceID != "" {
		claims.Audience = jwt.ClaimStrings{workspaceID}
	}
	claims.Audience = append(claims.Audience, "authorization_code")

	return s.signAgent(claims, by)
}

// CreateTerminalTicket mints the credential a browser presents when it opens
// a session's terminal socket.
//
// Scoped to one session as well as one person: the audience carries the
// session id, so a ticket for a terminal somebody may watch cannot be replayed
// against a different one. `sessionID` is the numeric form, because that is
// what the socket handler has in its hand — it is given a uint64 by the router
// and never sees the base62 spelling.
func (s *tokenService) CreateTerminalTicket(personID, accountID, sessionID string) (string, error) {
	other := otherAccount(personID, accountID)
	claims := Claims{
		Account: other,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(TerminalTicketTTL)),
			Audience:  jwt.ClaimStrings{sessionID, audienceFor(TerminalTicketAudience, other)},
		},
		WorkspaceClaims: WorkspaceClaims{Region: s.region.ID},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.apiSecret)
}

// ValidateTerminalTicket accepts only a ticket minted by CreateTerminalTicket
// for this exact session.
//
// Both audience checks are load-bearing and for different reasons. Without the
// marker, the 24-hour `at` access token would satisfy this too, and a
// credential that belongs in a cookie would become one that works in a URL —
// so it could be logged by a proxy, land in somebody's shell history and still
// open every terminal on the account. Without the session id, one ticket would
// open any session its holder can reach, for a full minute after it was minted
// for one of them.
func (s *tokenService) ValidateTerminalTicket(tokenStr, sessionID string) (*Claims, error) {
	claims, err := s.validate(s.apiSecret, tokenStr)
	if err != nil {
		return nil, err
	}
	if !HasAudience(claims, audienceFor(TerminalTicketAudience, claims.Account)) {
		return nil, errNotTerminalTicket
	}
	if sessionID == "" || !HasAudience(claims, sessionID) {
		return nil, errTicketForAnotherSession
	}
	return claims, nil
}

// CreateBrowserTicket mints the credential the extension presents when it
// opens the browser socket.
func (s *tokenService) CreateBrowserTicket(personID, accountID string) (string, error) {
	other := otherAccount(personID, accountID)
	claims := Claims{
		Account: other,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(BrowserTicketTTL)),
			Audience:  jwt.ClaimStrings{audienceFor(BrowserTicketAudience, other)},
		},
		WorkspaceClaims: WorkspaceClaims{Region: s.region.ID},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.apiSecret)
}

// ValidateBrowserTicket accepts only a ticket minted by CreateBrowserTicket;
// without the audience check the 24-hour access token would work in a URL.
func (s *tokenService) ValidateBrowserTicket(tokenStr string) (*Claims, error) {
	claims, err := s.validate(s.apiSecret, tokenStr)
	if err != nil {
		return nil, err
	}
	if !HasAudience(claims, audienceFor(BrowserTicketAudience, claims.Account)) {
		return nil, errNotBrowserTicket
	}
	return claims, nil
}

func (s *tokenService) CreateOAuthStateToken(redirectURL, provider string) (string, error) {
	now := time.Now()
	claims := StateClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "oauth_state",
			Audience:  jwt.ClaimStrings{provider},
			ExpiresAt: jwt.NewNumericDate(now.Add(3 * time.Minute)),
			NotBefore: jwt.NewNumericDate(now.Add(-2 * time.Second)),
		},
		RedirectURL: redirectURL,
		Region:      s.region.ID,
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.apiSecret)
}

func (s *tokenService) ValidateOAuthStateToken(tokenStr, provider string) (string, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &StateClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.apiSecret, nil
	}, jwt.WithAudience(provider))
	if err != nil {
		return "", err
	}

	claims, ok := token.Claims.(*StateClaims)
	if !ok || !token.Valid || !s.region.accepts(claims.Region) {
		return "", errInvalidStateToken
	}
	return claims.RedirectURL, nil
}

// connectAudience keeps a connect's state apart from a sign-in's.
func connectAudience(provider string) string { return "connect:" + provider }

// CreateConnectStateToken mints the state a person leaves for provider with, to
// connect a workspace.
func (s *tokenService) CreateConnectStateToken(userID, workspaceID, provider string) (string, error) {
	claims := connectStateClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        rand.Text(),
			Subject:   userID,
			Audience:  jwt.ClaimStrings{connectAudience(provider)},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ConnectStateTTL)),
		},
		WorkspaceID: workspaceID,
		Region:      s.region.ID,
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.apiSecret)
}

// ValidateConnectStateToken reads a state CreateConnectStateToken minted for
// provider. One that is only too old is answered with ErrConnectStateExpired
// and what it says, so that the person can be sent back to their workspace.
func (s *tokenService) ValidateConnectStateToken(tokenStr, provider string) (ConnectState, error) {
	claims := &connectStateClaims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errInvalidStateToken
		}
		return s.apiSecret, nil
	}, jwt.WithAudience(connectAudience(provider)))
	expired := errors.Is(err, jwt.ErrTokenExpired) && !errors.Is(err, jwt.ErrTokenInvalidAudience)
	if err != nil && !expired {
		return ConnectState{}, err
	}
	if !s.region.accepts(claims.Region) {
		return ConnectState{}, errInvalidStateToken
	}
	s.readSubject(&claims.RegisteredClaims)
	state := ConnectState{ID: claims.ID, UserID: claims.Subject, WorkspaceID: claims.WorkspaceID}
	if expired {
		return state, ErrConnectStateExpired
	}
	return state, nil
}

// ValidateSessionToken accepts only a signed-in person's access token, the
// `at` cookie that CreateToken mints. Refresh tokens and tickets share its
// secret, so without the audience check either would pass for the whole account.
func (s *tokenService) ValidateSessionToken(tokenStr string) (*Claims, error) {
	claims, err := s.validate(s.apiSecret, tokenStr)
	if err != nil {
		return nil, err
	}
	if !HasAudience(claims, audienceFor(ActorHumanAudience, claims.Account)) {
		return nil, errNotSessionToken
	}
	return claims, nil
}

// ValidateToken checks a token signed with the MCP secret: a workspace or
// supervisor token, or an OAuth code. Callers check its audience.
func (s *tokenService) ValidateToken(tokenStr string) (*Claims, error) {
	claims, err := s.validate(s.mcpSecret, tokenStr)
	if err == nil && claims.Member != "" {
		return nil, errInvalidToken
	}
	return claims, err
}

// validate checks a token's signature, its region and that its account was not
// deleted, so every kind of token is refused in another region, and with its
// account.
func (s *tokenService) validate(secret []byte, tokenStr string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		// Validate the signing method to prevent algorithm confusion attacks
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return secret, nil
	})

	if errors.Is(err, jwt.ErrTokenSignatureInvalid) {
		if hint := s.region.hint(tokenStr); hint != nil {
			return nil, hint
		}
	}
	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		if err := s.region.check(claims); err != nil {
			return nil, err
		}
		s.readSubject(&claims.RegisteredClaims)
		if claims.Account != "" && s.current != nil {
			claims.Account = s.current(claims.Account)
		}
		if claims.Member != "" && s.current != nil {
			claims.Member = s.current(claims.Member)
		}
		if s.deleted != nil && (s.deleted(claims.Subject) || claims.Account != "" && s.deleted(claims.Account) ||
			claims.Member != "" && s.deleted(claims.Member)) {
			return nil, ErrAccountDeleted
		}
		return claims, nil
	}

	return nil, errInvalidToken
}
