// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A token of another region is refused with that region's URL, and not
// challenged: signing in again here would not make it the right URL.
func TestATokenOfAnotherRegionIsToldItsURL(t *testing.T) {
	const want = "this token is from another region (eu): use https://eu.mcp.example.com/mcp/workspace"
	tokens := func(r auth.Region) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: "region-api", MCPSecret: "region-mcp", Region: r})
	}
	eu := tokens(auth.Region{ID: "eu"})
	us := tokens(auth.Region{ID: "us", Others: map[string]auth.RegionURLs{"eu": {WorkspaceMCP: "https://eu.mcp.example.com/mcp/workspace"}}})
	mint := func(kind string) string {
		t.Helper()
		token, err := eu.CreateMCPToken(streamUser, "", streamWorkspaceID, kind)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	mux, served := streamRouter(t, us, &accessCrud{allowed: true})

	w := serveStatic(mux, "http://localhost"+staticPath, mint("access"), initializeBody)
	var got struct{ Error struct{ Message string } }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusForbidden || got.Error.Message != want || w.Header().Get("WWW-Authenticate") != "" {
		t.Errorf("%d %s, challenge %q", w.Code, w.Body, w.Header().Get("WWW-Authenticate"))
	}

	w = exchange(mux, staticPath+"/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {mint("refresh")}})
	var grant map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &grant); err != nil || w.Code != http.StatusUnauthorized || grant["error"] != "invalid_grant" || grant["error_description"] != want {
		t.Errorf("refresh = %d %s", w.Code, w.Body)
	}
	if served.Load() != 0 {
		t.Error("a workspace server was opened for a token of another region")
	}
}

// With no URL to name, signing in again here is the remedy: a challenge.
func TestATokenOfAnUnknownRegionIsChallenged(t *testing.T) {
	tokens := func(id string) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: "region-api", MCPSecret: "region-mcp", Region: auth.Region{ID: id}})
	}
	token, err := tokens("eu").CreateMCPToken(streamUser, "", streamWorkspaceID, "access")
	if err != nil {
		t.Fatal(err)
	}
	mux, served := streamRouter(t, tokens("us"), &accessCrud{allowed: true})
	w := serveStatic(mux, "http://localhost"+staticPath, token, initializeBody)
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" || served.Load() != 0 {
		t.Errorf("= %d %s, want a challenge", w.Code, w.Body)
	}
}
