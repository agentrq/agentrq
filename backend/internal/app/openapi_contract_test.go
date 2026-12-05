// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The API as openapi.yaml describes it, checked against the real server: each
// call below goes to the app main builds, and its request and its answer are
// validated against the document — the status among the documented ones, the
// body against its schema. A field renamed, dropped or retyped on either side
// fails here, in CI, rather than in a client generated from the document.
//
// TestOpenAPIDocumentsEveryRoute keeps the document's routes and the server's
// in step; this keeps what they say in step.

// contractHost is where the document's server is put, so its router matches.
const contractHost = "http://localhost"

type contractClient struct {
	t       *testing.T
	handler http.Handler
	router  routers.Router
	doc     *openapi3.T
	cookie  string
	seen    map[string]bool
}

func newContractClient(t *testing.T) *contractClient {
	t.Helper()
	a := newTestApp(t)
	// newTestApp works from cmd/server.
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../openapi.yaml")
	if err != nil {
		t.Fatalf("openapi.yaml: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("openapi.yaml is not a valid document: %v", err)
	}
	doc.Servers = openapi3.Servers{{URL: contractHost + "/api/v1"}}
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}

	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	const userID = int64(482467435371298817)
	if err := db.Create(&model.User{ID: userID, Email: "contract@example.com", Name: "Contract"}).Error; err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(userID).String(), "contract@example.com", "Contract", "")
	if err != nil {
		t.Fatal(err)
	}
	return &contractClient{t: t, handler: a.server.(http.Handler), router: router, doc: doc, cookie: token, seen: map[string]bool{}}
}

// call sends method path (under /api/v1) with body as JSON, validates both
// ends against the document, and returns the answer's status and body.
func (c *contractClient) call(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, contractHost+"/api/v1"+path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: "at", Value: c.cookie})

	route, params, err := c.router.FindRoute(req)
	if err != nil {
		c.t.Errorf("%s %s: not in openapi.yaml: %v", method, path, err)
		return 0, nil
	}
	c.seen[method+" "+route.Path] = true
	in := &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, MultiError: true}}
	if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
		c.t.Errorf("%s %s: the request does not match openapi.yaml: %v", method, path, err)
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))

	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := rec.Result()
	got, _ := io.ReadAll(res.Body)
	out := &openapi3filter.ResponseValidationInput{RequestValidationInput: in, Status: res.StatusCode, Header: res.Header,
		Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true}}
	out.SetBodyBytes(got)
	if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
		c.t.Errorf("%s %s answered %d, which does not match openapi.yaml: %v\nbody: %s", method, path, res.StatusCode, err, clip(got))
	}
	return res.StatusCode, got
}

// expect is call, failing the test unless the status is want.
func (c *contractClient) expect(want int, method, path string, body any) []byte {
	c.t.Helper()
	status, got := c.call(method, path, body)
	if status != want {
		c.t.Errorf("%s %s answered %d, want %d: %s", method, path, status, want, clip(got))
	}
	return got
}

func clip(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "…"
	}
	return string(b)
}

// field reads a string at a dotted path of a JSON object, such as "task.id".
func field(t *testing.T, raw []byte, path string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("no %s in %s", path, clip(raw))
		}
		v = m[k]
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s is not a string in %s", path, clip(raw))
	}
	return s
}

// contractSkippedGets are listed GETs this test does not call: a redirect to
// a provider that is not configured here, or a stream that never ends.
var contractSkippedGets = map[string]string{
	"/auth/google/login":    "redirects to a provider",
	"/auth/google/callback": "a provider's callback",
	"/auth/github/login":    "redirects to a provider",
	"/auth/github/callback": "a provider's callback",
	"/browser/connect":      "a WebSocket",
	"/events/stream":        "an endless stream",
	"/push/subscription":    "needs a push endpoint registered first",
}

func TestOpenAPIContract(t *testing.T) {
	c := newContractClient(t)

	// Every GET that takes no path parameter, as a signed-in account with
	// nothing yet.
	var gets []string
	for path, item := range c.doc.Paths.Map() {
		if item.Get != nil && !strings.Contains(path, "{") {
			gets = append(gets, path)
		}
	}
	sort.Strings(gets)
	for _, path := range gets {
		if _, skip := contractSkippedGets[path]; skip {
			continue
		}
		c.call(http.MethodGet, path, nil)
	}

	// A workspace, from its creation to its deletion.
	ws := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces", map[string]any{
		"workspace": map[string]any{"name": "contract", "description": "openapi contract"},
	}), "workspace.id")
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws, nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/token", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/stats/latency", nil)

	// A task, through the calls the web app makes on one.
	task := field(t, c.expect(http.StatusCreated, http.MethodPost, "/workspaces/"+ws+"/tasks", map[string]any{
		"task": map[string]any{"title": "Contract task", "body": "check the document", "createdBy": "human", "assignee": "agent", "status": "notstarted"},
	}), "task.id")
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/counts", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task, nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/tool-calls", nil)
	c.expect(http.StatusOK, http.MethodGet, "/workspaces/"+ws+"/tasks/"+task+"/plan", nil)
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/title", map[string]any{"title": map[string]any{"value": "Contract task, renamed"}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "ongoing"}})
	c.expect(http.StatusOK, http.MethodPost, "/workspaces/"+ws+"/tasks/"+task+"/reply", map[string]any{"reply": map[string]any{"text": "a reply"}})
	c.expect(http.StatusOK, http.MethodPatch, "/workspaces/"+ws+"/tasks/"+task+"/status", map[string]any{"status": map[string]any{"value": "completed"}})
	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws+"/tasks/"+task, nil)

	c.expect(http.StatusNoContent, http.MethodDelete, "/workspaces/"+ws, nil)

	t.Logf("exercised %d operations of openapi.yaml", len(c.seen))
}
