// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package apitest checks a REST API against its OpenAPI document in a test:
// each call it makes goes to the real server, and the request and the answer
// are held to what the document says of them. The server's own document is
// backend/openapi.yaml; an add-on describes its routes in a document of its
// own, a fragment merged into the server's (Merge).
//
//	s := servertest.Start(t, servertest.Options{AddOns: []addon.AddOn{notes.AddOn}})
//	s.AddUser(alice, "Alice")
//	c := apitest.New(t, s, func(r *http.Request) { s.SignIn(r, alice) }, "agentrq/backend/openapi.yaml", "openapi.yaml")
//	c.Expect(http.StatusOK, http.MethodGet, "/notes", nil)
package apitest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
)

// host is where the document's server is put, so its router matches.
const host = "http://localhost"

// Checker calls a server, checking each call against the document.
type Checker struct {
	t      testing.TB
	server http.Handler
	signIn func(*http.Request)
	doc    *openapi3.T
	router routers.Router
	called map[string]bool
}

// New checks server against the document at core with the fragments merged
// in, which must be a valid one. signIn makes a request the test's user's.
func New(t testing.TB, server http.Handler, signIn func(*http.Request), core string, fragments ...string) *Checker {
	t.Helper()
	spec, err := Merge(core, fragments...)
	if err != nil {
		t.Fatalf("the API document: %v", err)
	}
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(spec)
	if err != nil {
		t.Fatalf("the API document: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("the API document is not a valid one: %v", err)
	}
	doc.Servers = openapi3.Servers{{URL: host + "/api/v1"}}
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatalf("the API document's routes: %v", err)
	}
	return &Checker{t: t, server: server, signIn: signIn, doc: doc, router: router, called: map[string]bool{}}
}

// Call sends method path, under /api/v1, with body as JSON when it is not
// nil, and returns the answer's status and body. The test fails when the
// document has no such operation, or when the request or the answer is not as
// it says: the status among the documented ones, the body against its schema.
func (c *Checker) Call(method, path string, body any) (int, []byte) {
	c.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			c.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	req := httptest.NewRequest(method, host+"/api/v1"+path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.signIn(req)

	route, params, err := c.router.FindRoute(req)
	if err != nil {
		c.t.Errorf("%s %s is not in the API document: %v", method, path, err)
		return 0, nil
	}
	c.called[method+" "+route.Path] = true
	in := &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, MultiError: true}}
	if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
		c.t.Errorf("%s %s: the request is not as the API document says: %v", method, path, err)
	}
	// The check read the body.
	req.Body = io.NopCloser(bytes.NewReader(raw))

	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	got := rec.Body.Bytes()
	out := &openapi3filter.ResponseValidationInput{RequestValidationInput: in, Status: rec.Code, Header: rec.Result().Header,
		Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true}}
	out.SetBodyBytes(got)
	if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
		c.t.Errorf("%s %s answered %d, which is not as the API document says: %v\nbody: %s", method, path, rec.Code, err, Clip(got))
	}
	return rec.Code, got
}

// Expect is Call, failing the test unless the status is want.
func (c *Checker) Expect(want int, method, path string, body any) []byte {
	c.t.Helper()
	status, got := c.Call(method, path, body)
	if status != want {
		c.t.Errorf("%s %s answered %d, want %d: %s", method, path, status, want, Clip(got))
	}
	return got
}

// Gets are the paths of every GET of the document's that takes no path
// parameter, sorted.
func (c *Checker) Gets() []string {
	var gets []string
	for path, item := range c.doc.Paths.Map() {
		if item.Get != nil && !strings.Contains(path, "{") {
			gets = append(gets, path)
		}
	}
	sort.Strings(gets)
	return gets
}

// Uncalled are the document's operations no call reached, each its method and
// path, sorted.
func (c *Checker) Uncalled() []string {
	var left []string
	for path, item := range c.doc.Paths.Map() {
		for method := range item.Operations() {
			if op := method + " " + path; !c.called[op] {
				left = append(left, op)
			}
		}
	}
	sort.Strings(left)
	return left
}

// Clip is a body, cut to what a failure's message can show.
func Clip(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "…"
	}
	return string(b)
}
