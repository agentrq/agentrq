// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/golang-jwt/jwt/v5"
	"github.com/mustafaturan/monoflake"
)

// signSupervisorToken signs a supervisor token for user-1 that expires at exp,
// or never when exp is zero, with the key supervisorTokens verifies.
func signSupervisorToken(t *testing.T, tokenType string, exp time.Time) string {
	t.Helper()
	claims := auth.Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:  "user-1",
		Audience: jwt.ClaimStrings{resourceSupervisor, tokenType},
	}}
	if !exp.IsZero() {
		claims.ExpiresAt = jwt.NewNumericDate(exp)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("supervisor-streamable-secret"))
	if err != nil {
		t.Fatalf("signing a %s token: %v", tokenType, err)
	}
	return tok
}

// expiresIn is how long from now a token supervisorTokens signed has left.
func expiresIn(t *testing.T, token string) time.Duration {
	t.Helper()
	claims, err := supervisorTokens.ValidateToken(token)
	if err != nil {
		t.Fatalf("token does not verify: %v", err)
	}
	return time.Until(claims.ExpiresAt.Time)
}

// within reports whether got is want, give or take the second a test takes.
func within(got, want time.Duration) bool {
	return got <= want && got > want-5*time.Second
}

// A refresh answers a new 8-hour access token and a new 7-day refresh token,
// so a client that keeps refreshing stays signed in, and expires_in says 8h.
func TestSupervisorToken_ARefreshIssuesAnEightHourAccessTokenAndASevenDayRefreshToken(t *testing.T) {
	h := &handler{tokenSvc: supervisorTokens}
	old := signSupervisorToken(t, "refresh", time.Now().Add(time.Hour))

	w := supervisorTokenRequest(h, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old}}.Encode())
	if w.Code != http.StatusOK {
		t.Fatalf("refresh answered %d: %s", w.Code, w.Body.String())
	}
	var got struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	if got.ExpiresIn != 28800 {
		t.Errorf("expires_in = %d, want 28800", got.ExpiresIn)
	}
	if left := expiresIn(t, got.AccessToken); !within(left, 8*time.Hour) {
		t.Errorf("the access token expires in %v, want 8h", left)
	}
	if got.RefreshToken == old {
		t.Error("the refresh answered the refresh token it was given, want a new one")
	}
	if left := expiresIn(t, got.RefreshToken); !within(left, 7*24*time.Hour) {
		t.Errorf("the refresh token expires in %v, want 7 days", left)
	}
}

// A refresh token signed before the lifetimes were shortened, or with no
// expiry at all, is refused, so its client signs in again.
func TestSupervisorToken_RefusesARefreshTokenThatOutlivesSevenDays(t *testing.T) {
	h := &handler{tokenSvc: supervisorTokens}
	for name, refresh := range map[string]string{
		"a 365-day token":    mustMint(t)(supervisorTokens.CreateMCPToken("user-1", "", resourceSupervisor, "refresh")),
		"one past 7 days":    signSupervisorToken(t, "refresh", time.Now().Add(7*24*time.Hour+2*time.Minute)),
		"one with no expiry": signSupervisorToken(t, "refresh", time.Time{}),
	} {
		w := supervisorTokenRequest(h, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}.Encode())
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_grant") {
			t.Errorf("%s: answered %d %q, want 401 invalid_grant", name, w.Code, w.Body.String())
		}
	}
}

// An access token signed before the lifetimes were shortened, or with no
// expiry at all, no longer opens the server.
func TestSupervisorStreamable_ChallengesAnAccessTokenThatOutlivesEightHours(t *testing.T) {
	h := supervisorStreamHandler()
	for name, token := range map[string]string{
		"a 365-day token":    mustMint(t)(supervisorTokens.CreateMCPToken("user-1", "", resourceSupervisor, "access")),
		"one past 8 hours":   signSupervisorToken(t, "access", time.Now().Add(8*time.Hour+2*time.Minute)),
		"one with no expiry": signSupervisorToken(t, "access", time.Time{}),
	} {
		w := httptest.NewRecorder()
		h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(token))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: answered %d, want 401", name, w.Code)
		}
	}
}

// signLaunchToken signs a launch token for user-1 naming workspace, expiring
// at exp, or never when exp is zero.
func signLaunchToken(t *testing.T, workspace string, exp time.Time) string {
	t.Helper()
	claims := auth.Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:  "user-1",
		Audience: jwt.ClaimStrings{resourceSupervisor, auth.SupervisorLaunchToken, "workspace:" + workspace},
	}}
	if !exp.IsZero() {
		claims.ExpiresAt = jwt.NewNumericDate(exp)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("supervisor-streamable-secret"))
	if err != nil {
		t.Fatalf("signing a launch token: %v", err)
	}
	return tok
}

// launchCrud knows which workspaces are user-1's supervisor or a fork of it.
type launchCrud struct {
	crud.Controller
	supervisors map[int64]bool
	err         error
	asked       int
}

func (c *launchCrud) IsSupervisorWorkspace(_ context.Context, id int64, userID string) (bool, error) {
	c.asked++
	return userID == "user-1" && c.supervisors[id], c.err
}

// The token agentrqd writes for a launched supervisor lasts 30 days, and only
// that kind does: an access token as long is still refused. It works while the
// workspace it names is the supervisor or a fork of it.
func TestSupervisorStreamable_ALaunchTokenLastsThirtyDaysWhileItsWorkspaceIsASupervisor(t *testing.T) {
	h := supervisorStreamHandler()
	const workspace, gone = int64(1000), int64(1001)
	h.crud = &launchCrud{supervisors: map[int64]bool{workspace: true}}
	id := monoflake.ID(workspace).String()
	for name, tc := range map[string]struct {
		token string
		want  int
	}{
		"a launch token":              {mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-1", "", id, 0)), http.StatusOK},
		"one for a workspace gone":    {mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-1", "", monoflake.ID(gone).String(), 0)), http.StatusUnauthorized},
		"another account's":           {mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-2", "", id, 0)), http.StatusUnauthorized},
		"one naming no workspace":     {signSupervisorToken(t, auth.SupervisorLaunchToken, time.Now().Add(time.Hour)), http.StatusUnauthorized},
		"one naming an unreadable id": {signLaunchToken(t, "", time.Now().Add(time.Hour)), http.StatusUnauthorized},
		"one past 30 days":            {signLaunchToken(t, id, time.Now().Add(30*24*time.Hour+2*time.Minute)), http.StatusUnauthorized},
		"one with no expiry":          {signLaunchToken(t, id, time.Time{}), http.StatusUnauthorized},
		"an access token for 30 days": {signSupervisorToken(t, "access", time.Now().Add(30*24*time.Hour)), http.StatusUnauthorized},
	} {
		w := httptest.NewRecorder()
		h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(tc.token))
		if w.Code != tc.want {
			t.Errorf("%s: answered %d, want %d", name, w.Code, tc.want)
		}
	}
}

// A launch token is checked at every call, so it ends with its workspace and
// not up to a list's reload later.
func TestSupervisorStreamable_ALaunchTokenEndsAtOnceWithItsWorkspace(t *testing.T) {
	const fork = int64(1002)
	c := &launchCrud{supervisors: map[int64]bool{fork: true}}
	h := supervisorStreamHandler()
	h.crud = c
	token := mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-1", "", monoflake.ID(fork).String(), 0))
	call := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(token))
		return w
	}
	if w := call(); w.Code != http.StatusOK {
		t.Fatalf("before the merge: answered %d: %s", w.Code, w.Body)
	}
	delete(c.supervisors, fork)
	if w := call(); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("after the merge: answered %d, want a 401 challenge", w.Code)
	}
}

// A database that is away is not a token refused: the agent would sign in
// again over it. An OAuth token names no workspace, so nothing is looked up.
func TestSupervisorStreamable_ALaunchTokenThatCannotBeCheckedIsNotChallenged(t *testing.T) {
	c := &launchCrud{err: errors.New("database unavailable")}
	h := supervisorStreamHandler()
	h.crud = c
	w := httptest.NewRecorder()
	h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-1", "", monoflake.ID(1000).String(), 0))))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("WWW-Authenticate") != "" ||
		!strings.Contains(w.Body.String(), msgTokenUnchecked) || strings.Contains(w.Body.String(), "database unavailable") {
		t.Errorf("answered %d %s", w.Code, w.Body)
	}

	c.asked = 0
	w = httptest.NewRecorder()
	h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(signSupervisorToken(t, "access", time.Now().Add(time.Hour))))
	if w.Code != http.StatusOK || c.asked != 0 {
		t.Errorf("an access token answered %d after %d lookups, want 200 and none", w.Code, c.asked)
	}
}

// A token minted by an instance whose clock runs a little ahead still works.
func TestSupervisorStreamable_AllowsAClockAMinuteAhead(t *testing.T) {
	h := supervisorStreamHandler()
	token := signSupervisorToken(t, "access", time.Now().Add(8*time.Hour+30*time.Second))

	w := httptest.NewRecorder()
	h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(token))
	if w.Code != http.StatusOK {
		t.Fatalf("answered %d: %s", w.Code, w.Body.String())
	}
}

func mustMint(t *testing.T) func(string, error) string {
	return func(tok string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatalf("minting: %v", err)
		}
		return tok
	}
}
