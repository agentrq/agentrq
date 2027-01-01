// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
)

// seenCrud records the workspace each access check was for.
type seenCrud struct {
	accessCrud
	seen []int64
}

func (c *seenCrud) CheckWorkspaceAccess(ctx context.Context, id int64, userID string) (bool, error) {
	c.seen = append(c.seen, id)
	return c.accessCrud.CheckWorkspaceAccess(ctx, id, userID)
}

func serveStatic(mux http.Handler, url, token, body string) *httptest.ResponseRecorder {
	req := streamRequest(http.MethodPost, url, body)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// The workspace checked is the token's, and never "workspace" read as an id.
func TestStatic_TheWorkspaceIsTheTokens(t *testing.T) {
	crud := &seenCrud{}
	mux := http.NewServeMux()
	New(Params{TokenSvc: streamTokens, Crud: crud, CIMD: &fakeCIMD{}, Mux: mux, CoreMCPHosts: []string{"mcp.example.com"}})

	for _, url := range []string{"http://localhost/mcp/workspace", "http://localhost/mcp/workspace/", "http://mcp.example.com/mcp/workspace", "http://mcp.example.com/mcp/workspace/"} {
		crud.seen = nil
		if w := serveStatic(mux, url, mintWorkspaceToken(t, streamWorkspaceID, "access"), initializeBody); w.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want the refused access check's 401", url, w.Code)
		}
		if len(crud.seen) != 1 || crud.seen[0] != streamWorkspace {
			t.Errorf("%s checked access to %v, want only %d", url, crud.seen, streamWorkspace)
		}
	}
}

// A client whose workspace is gone is sent to sign in again, where the person
// can choose another; a failed check says nothing about the workspace.
func TestStatic_AGoneWorkspaceIsAChallenge(t *testing.T) {
	for name, c := range map[string]struct {
		crud      *accessCrud
		says      string
		status    int
		challenge bool
	}{
		"gone":           {&accessCrud{}, msgWorkspaceGone, http.StatusUnauthorized, true},
		"a failed check": {&accessCrud{err: errors.New("no such table")}, "internal server error", http.StatusInternalServerError, false},
		"no database":    {&accessCrud{err: driver.ErrBadConn}, "could not reach its database", http.StatusServiceUnavailable, false},
	} {
		mux, _ := streamRouter(t, streamTokens, c.crud)
		w := serveStatic(mux, "http://localhost/mcp/workspace", mintWorkspaceToken(t, streamWorkspaceID, "access"), initializeBody)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.says) || (w.Header().Get("WWW-Authenticate") != "") != c.challenge {
			t.Errorf("%s: = %d %s, challenge %q", name, w.Code, w.Body, w.Header().Get("WWW-Authenticate"))
		}
	}
}

func TestStatic_Refusals(t *testing.T) {
	mux, _ := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	mint := func(token string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	other := auth.NewTokenService(auth.TokenConfig{APISecret: "another-secret", MCPSecret: "another-secret"})
	expired := mint(jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject: streamUser, Audience: jwt.ClaimStrings{streamWorkspaceID, "access"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
	}}).SignedString([]byte("streamable-test-secret")))
	signed := func(subject string, audience ...string) string {
		return mint(jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{RegisteredClaims: jwt.RegisteredClaims{
			Subject: subject, Audience: audience, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		}}).SignedString([]byte("streamable-test-secret")))
	}
	for name, c := range map[string]struct {
		token, says string
		status      int
	}{
		"no token":                         {"", msgTokenRequired, http.StatusUnauthorized},
		"nonsense":                         {"not.a.token", msgUnauthorized, http.StatusUnauthorized},
		"an expired token":                 {expired, msgUnauthorized, http.StatusUnauthorized},
		"a token signed by another server": {mint(other.CreateMCPToken(streamUser, "", streamWorkspaceID, "access")), msgUnauthorized, http.StatusUnauthorized},
		"a refresh token":                  {mintWorkspaceToken(t, streamWorkspaceID, "refresh"), msgUnauthorized, http.StatusUnauthorized},
		"an authorization code":            {mint(streamTokens.CreateOAuthCodeToken(streamUser, "", streamWorkspaceID, "")), msgUnauthorized, http.StatusUnauthorized},
		"a person's session":               {mint(streamTokens.CreateToken(streamUser, streamUser, "a@b.com", "A", "")), msgUnauthorized, http.StatusUnauthorized},
		"a token with no workspace":        {signed(streamUser, "access"), msgUnauthorized, http.StatusUnauthorized},
		"a token with no user":             {signed("", streamWorkspaceID, "access"), msgUnauthorized, http.StatusUnauthorized},
		"a supervisor token":               {mint(streamTokens.CreateSupervisorToken(streamUser, "", auth.SupervisorResource, "access")), msgUseSupervisor, http.StatusForbidden},
		"a read-only supervisor token":     {mint(streamTokens.CreateSupervisorToken(streamUser, "", auth.SupervisorResourceReadOnly, "access")), msgUseSupervisor, http.StatusForbidden},
		"a launch token":                   {mint(streamTokens.CreateSupervisorLaunchToken(streamUser, "", streamWorkspaceID, 0)), msgUseSupervisor, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			w := serveStatic(mux, "http://localhost/mcp/workspace", c.token, initializeBody)
			if w.Code != c.status || !strings.Contains(w.Body.String(), c.says) {
				t.Errorf("= %d %s, want %d %q", w.Code, w.Body, c.status, c.says)
			}
			want := ""
			if c.status == http.StatusUnauthorized {
				want = `Bearer realm="http://localhost/mcp/workspace", resource_metadata="http://localhost/.well-known/oauth-protected-resource/mcp/workspace", scope="mcp"`
			}
			if got := w.Header().Get("WWW-Authenticate"); got != want {
				t.Errorf("challenge = %q, want %q", got, want)
			}
		})
	}
}

// The permission relay works, and so does a token minted before the workspace
// had a claim of its own.
func TestStatic_AnOlderTokenRelaysAPermissionRequest(t *testing.T) {
	mux, lookups := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	older, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject: streamUser, Audience: jwt.ClaimStrings{streamWorkspaceID, "access"}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}}).SignedString([]byte("streamable-test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	w := serveStatic(mux, "http://localhost/mcp/workspace?token="+older, "",
		`{"jsonrpc":"2.0","method":"notifications/claude/channel/permission_request","params":{"request_id":"r1","tool_name":"Bash"}}`)
	if w.Code != http.StatusOK || w.Body.Len() != 0 || lookups.Load() == 0 {
		t.Errorf("= %d %q after %d lookups, want an empty 200 and a lookup", w.Code, w.Body, lookups.Load())
	}
}

// refusingTokens reads every token and refuses it.
type refusingTokens struct{ auth.TokenService }

func (r refusingTokens) ValidateToken(token string) (*auth.Claims, error) {
	claims, err := r.TokenService.ValidateToken(token)
	if err != nil {
		return nil, err
	}
	return claims, jwt.ErrTokenExpired
}

func (r refusingTokens) ValidateAgentToken(_ context.Context, token string) (*auth.Claims, error) {
	return r.ValidateToken(token)
}

// The validator's error alone refuses a token, whatever claims come with it.
func TestStatic_ARefusedTokensClaimsAreNotUsed(t *testing.T) {
	mux, _ := streamRouter(t, refusingTokens{streamTokens}, &accessCrud{allowed: true})
	w := serveStatic(mux, "http://localhost/mcp/workspace", mintWorkspaceToken(t, streamWorkspaceID, "access"), initializeBody)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("= %d %s, want 401", w.Code, w.Body)
	}
}

// An agent still calling its workspace's old URL is told where to go, on every
// host, whatever it asks for and with a token that would have opened it.
func TestAWorkspacesOwnURLIsGone(t *testing.T) {
	crud := &seenCrud{accessCrud: accessCrud{allowed: true}}
	mux := http.NewServeMux()
	mux.Handle("mcp.example.com/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	New(Params{TokenSvc: streamTokens, Crud: crud, CIMD: &fakeCIMD{}, Mux: mux, CoreMCPHosts: []string{"mcp.example.com"}})

	token := mintWorkspaceToken(t, streamWorkspaceID, "access")
	for _, host := range []string{"mcp.example.com", "app.example.com", "localhost"} {
		own := "/mcp/" + streamWorkspaceID
		for _, path := range []string{
			own, own + "/", own + "/oauth2/token", own + "/oauth2/authorize", own + "/.well-known/oauth-protected-resource",
			"/.well-known/oauth-protected-resource" + own, "/.well-known/oauth-authorization-server" + own,
		} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				req := streamRequest(method, "http://"+host+path, initializeBody)
				req.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "/mcp/workspace") || w.Header().Get("WWW-Authenticate") != "" {
					t.Errorf("%s %s = %d %s, want 410 naming /mcp/workspace", method, req.URL, w.Code, w.Body)
				}
			}
		}
	}
	if len(crud.seen) != 0 {
		t.Errorf("a gone URL checked access to %v", crud.seen)
	}
}

func TestOversizedNotificationStopsBeforeDispatch(t *testing.T) {
	mux, lookups := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	for _, member := range []auth.Member{"", "member"} {
		token, err := streamTokens.CreateMCPToken(streamUser, member, streamWorkspaceID, "access")
		if err != nil {
			t.Fatal(err)
		}
		r := streamRequest(http.MethodPost, "http://localhost/mcp/workspace", askBody+strings.Repeat(" ", entity.AttachmentRequestMaxBytes()+1-len(askBody)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.ContentLength = -1
		r.TransferEncoding = []string{"chunked"}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusRequestEntityTooLarge || lookups.Load() != 0 {
			t.Errorf("member %q: got %d and %d lookups, want 413 and none", member, w.Code, lookups.Load())
		}
	}
}

// While another's large call is worked on, one waits, and is then told to try
// again.
func TestALargeCallWaitsForItsTurn(t *testing.T) {
	mux, lookups := streamRouter(t, streamTokens, &accessCrud{allowed: true})
	token, err := streamTokens.CreateMCPToken(streamUser, "", streamWorkspaceID, "access")
	if err != nil {
		t.Fatal(err)
	}
	other, err := requestbody.Hold(strings.NewReader(strings.Repeat(" ", entity.RequestMaxBytes+1)), entity.AttachmentRequestMaxBytes())
	if err != nil {
		t.Fatal(err)
	}
	_, leave, err := other.Turn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	r := streamRequest(http.MethodPost, "http://localhost/mcp/workspace", askBody+strings.Repeat(" ", entity.RequestMaxBytes)).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "15" || !strings.Contains(w.Body.String(), entity.ErrLargeFilesBusy.Error()) || lookups.Load() != 0 {
		t.Errorf("answered %d %s after %d lookups", w.Code, w.Body, lookups.Load())
	}
}

type pingMembers struct {
	auth.Members
	deadline bool
}

func (m *pingMembers) Check(ctx context.Context, member, account string) error {
	_, m.deadline = ctx.Deadline()
	return auth.ErrUnavailable
}

func TestMemberPingStillBoundsTheMembershipCheck(t *testing.T) {
	members := &pingMembers{}
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "ping-test", MCPSecret: "ping-test", Members: members})
	token, err := tokens.CreateMCPToken(streamUser, "member", streamWorkspaceID, "access")
	if err != nil {
		t.Fatal(err)
	}
	mux, _ := streamRouter(t, tokens, &accessCrud{})
	w := serveStatic(mux, "http://localhost/mcp/workspace", token, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	if !members.deadline || w.Code != http.StatusServiceUnavailable {
		t.Fatalf("membership deadline=%t, status %d", members.deadline, w.Code)
	}
}
