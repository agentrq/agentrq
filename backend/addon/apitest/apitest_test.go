// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package apitest

import (
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const notes = `openapi: 3.0.3
info: { title: Notes, version: 1.0.0 }
paths:
  /notes:
    get:
      responses:
        '200': { $ref: '#/components/responses/Ok' }
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [text]
              properties:
                text: { type: string }
      responses:
        '201':
          description: made
          content:
            application/json:
              schema:
                type: object
                required: [id]
                properties:
                  id: { type: string }
  /notes/{id}:
    parameters:
      - { name: id, in: path, required: true, schema: { type: string } }
    get:
      responses:
        '200': { $ref: '#/components/responses/Ok' }
    delete:
      responses:
        '204': { description: gone }
`

// recorder is a test that keeps what it is told, and ends its goroutine when
// it is told to stop.
type recorder struct {
	testing.TB
	told []string
}

func (r *recorder) Helper()                   {}
func (r *recorder) Errorf(f string, a ...any) { r.told = append(r.told, fmt.Sprintf(f, a...)) }
func (r *recorder) Fatalf(f string, a ...any) { r.Errorf(f, a...); runtime.Goexit() }
func (r *recorder) during(f func()) (told string) {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	<-done
	told = strings.Join(r.told, "\n")
	r.told = nil
	return told
}

// served answers as the test's document says, but where a test says
// otherwise, and keeps the last request's user and body.
type served struct {
	status     int
	body       string
	user, sent string
}

func (s *served) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.user, s.sent = r.Header.Get("X-User"), string(b)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(s.status)
	_, _ = io.WriteString(w, s.body)
}

func signIn(r *http.Request) { r.Header.Set("X-User", "alice") }

// A call as the document says passes, signed in and with its body whole; the
// document's operations not called are listed.
func TestCheckerCallsTheServer(t *testing.T) {
	s := &served{status: http.StatusCreated, body: `{"id":"n1"}`}
	paths := files(t, notes)
	c := New(t, s, signIn, paths[0], paths[1:]...)

	if got := c.Gets(); !slices.Equal(got, []string{"/notes", "/tasks"}) {
		t.Errorf("Gets = %v, want each GET with no path parameter", got)
	}
	if got := c.Expect(http.StatusCreated, http.MethodPost, "/notes", map[string]any{"text": "hi"}); string(got) != `{"id":"n1"}` {
		t.Errorf("answered %s", got)
	}
	if s.user != "alice" || s.sent != `{"text":"hi"}` {
		t.Errorf("the server saw %q from %q", s.sent, s.user)
	}
	s.status, s.body = http.StatusOK, `{}`
	if status, _ := c.Call(http.MethodGet, "/notes/n1?full=1", nil); status != http.StatusOK {
		t.Errorf("GET a note answered %d", status)
	}
	if got := c.Uncalled(); !slices.Equal(got, []string{"DELETE /notes/{id}", "GET /notes", "GET /tasks"}) {
		t.Errorf("Uncalled = %v", got)
	}
}

// What is not as the document says fails the test, and says what.
func TestCheckerFailsWhatTheDocumentDoesNotSay(t *testing.T) {
	paths := files(t, notes)
	for name, c := range map[string]struct {
		server served
		call   func(*Checker)
		want   string
	}{
		"an operation it lacks": {served{}, func(c *Checker) {
			if status, body := c.Call(http.MethodPut, "/notes", nil); status != 0 || body != nil {
				t.Errorf("a call that was not made answered %d %s", status, body)
			}
		}, "PUT /notes is not in the API document"},
		"a request": {served{status: 201, body: `{"id":"n1"}`}, func(c *Checker) { c.Call(http.MethodPost, "/notes", map[string]any{"text": 1}) },
			"POST /notes: the request is not as the API document says"},
		"a status": {served{status: 409, body: `{}`}, func(c *Checker) { c.Call(http.MethodGet, "/notes", nil) },
			"GET /notes answered 409, which is not as the API document says"},
		"an answer": {served{status: 201, body: `{"id":1}`}, func(c *Checker) { c.Call(http.MethodPost, "/notes", map[string]any{"text": "hi"}) },
			"POST /notes answered 201, which is not as the API document says"},
		"another status than the test's": {served{status: 200, body: strings.Repeat("x", 700)}, func(c *Checker) { c.Expect(204, http.MethodGet, "/notes", nil) },
			"GET /notes answered 200, want 204: " + strings.Repeat("x", 600) + "…"},
		"a body that is no JSON": {served{}, func(c *Checker) { c.Call(http.MethodPost, "/notes", func() {}) },
			"POST /notes: json: unsupported type"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &recorder{TB: t}
			if told := r.during(func() { c.call(New(r, &c.server, signIn, paths[0], paths[1:]...)) }); !strings.Contains(told, c.want) || strings.Count(told, "\n") > 40 {
				t.Errorf("the test was told %q, want %q", told, c.want)
			}
		})
	}
}

// A document that cannot be read, is no OpenAPI, or is not a valid one stops
// the test.
func TestNewNeedsAValidDocument(t *testing.T) {
	for name, c := range map[string]struct{ fragment, want string }{
		"unreadable": {"openapi: [", "the API document: "},
		"no OpenAPI": {"openapi: 3.0.3\npaths:\n  /notes: [a]\n", "the API document: "},
		"a missing component": {"openapi: 3.0.3\npaths:\n  /notes:\n    get:\n      responses:\n        '200': { $ref: '#/components/responses/Gone' }\n",
			"the API document: "},
		"not valid":     {"openapi: 3.0.3\npaths:\n  /notes:\n    get: {}\n", "the API document is not a valid one: "},
		"a broken path": {"openapi: 3.0.3\npaths:\n  /notes/}:\n    get:\n      responses:\n        '200': { description: ok }\n", "the API document's routes: "},
	} {
		t.Run(name, func(t *testing.T) {
			paths := files(t, c.fragment)
			r := &recorder{TB: t}
			if told := r.during(func() { New(r, &served{}, signIn, paths[0], paths[1:]...) }); !strings.HasPrefix(told, c.want) {
				t.Errorf("the test was told %q, want %q", told, c.want)
			}
		})
	}
}
