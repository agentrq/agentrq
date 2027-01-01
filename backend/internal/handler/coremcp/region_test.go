// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A supervisor token of another region is refused with that region's URL, and
// not challenged: signing in again here would not make it the right URL.
func TestASupervisorTokenOfAnotherRegionIsToldItsURL(t *testing.T) {
	const want = "this token is from another region (eu): use https://eu.mcp.example.com/mcp"
	tokens := func(r auth.Region) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: "region-api", MCPSecret: "region-mcp", Region: r})
	}
	eu := tokens(auth.Region{ID: "eu"})
	h := supervisorStreamHandler()
	h.tokenSvc = tokens(auth.Region{ID: "us", Others: map[string]auth.RegionURLs{"eu": {CoreMCP: "https://eu.mcp.example.com/mcp"}}})
	mint := func(kind string) string {
		t.Helper()
		token, err := eu.CreateSupervisorToken("user-1", "", resourceSupervisor, kind)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	w := httptest.NewRecorder()
	h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(mint("access")))
	var got struct{ Error struct{ Message string } }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusForbidden || got.Error.Message != want || w.Header().Get("WWW-Authenticate") != "" {
		t.Errorf("call = %d %s, challenge %q", w.Code, w.Body, w.Header().Get("WWW-Authenticate"))
	}

	w = supervisorTokenRequest(h, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {mint("refresh")}}.Encode())
	var grant map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &grant); err != nil || w.Code != http.StatusUnauthorized || grant["error"] != "invalid_grant" || grant["error_description"] != want {
		t.Errorf("refresh = %d %s", w.Code, w.Body)
	}
}

// With no URL to name, signing in again here is the remedy: a challenge.
func TestASupervisorTokenOfAnUnknownRegionIsChallenged(t *testing.T) {
	tokens := func(id string) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: "region-api", MCPSecret: "region-mcp", Region: auth.Region{ID: id}})
	}
	token, err := tokens("eu").CreateSupervisorToken("user-1", "", resourceSupervisor, "access")
	if err != nil {
		t.Fatal(err)
	}
	h := supervisorStreamHandler()
	h.tokenSvc = tokens("us")
	w := httptest.NewRecorder()
	h.streamableHandler().ServeHTTP(w, supervisorStreamRequest(token))
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("= %d %s, want a challenge", w.Code, w.Body)
	}
}
