// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package maintenancegate stands before everything the server answers and, in
// maintenance mode, says so in place of it: to a person with the web app's
// page, to the API with a 503 and a fixed reason, to an agent with an answer
// in MCP's own form. Only the admin's pages, their sign-in and the web app
// itself pass; the health probes never reach it.
package maintenancegate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// StatusPath answers whether maintenance lasts, to anybody: the page asks it.
const StatusPath = "/api/v1/maintenance"

const (
	// A client is never asked to wait longer: it may end early.
	mostRetryAfter = 60
	// maxRPCBody is how much of an agent's message is read for its id.
	maxRPCBody = 8 << 20
	// maxAnswer is the most an answer to a ping may have.
	maxAnswer = 4 << 10
	// rpcCode is JSON-RPC's first code for a server's own errors.
	rpcCode = -32000
)

// Maintenance is the part of the controller it asks.
type Maintenance interface {
	Now() entity.Maintenance
	Admit() (leave func(), ok bool)
	Wait(ctx context.Context)
}

// How often a held stream says something, below what a proxy cuts an idle one
// at, and how long the held ones take to go, so all agents are not back at once.
// A test may shorten them.
var (
	holdBeat   = 20 * time.Second
	holdSpread = 5 * time.Second
)

// Mark marks a request inside Fiber, whose adaptor drops the context New gave
// it: without a mark its write waits as a job's does. An admin's route marks
// its own over it.
func Mark(c fiber.Ctx) error {
	ctx, over := writepass.WithRequest(c.Context())
	defer over()
	c.SetContext(ctx)
	return c.Next()
}

// New wraps next. mcpHosts are the hosts CoreMCP answers on at every path
// (hosts.Deployment.CoreMCPHosts), and minted is whether this server gave out
// an agent's session id: nobody else's stream is held.
func New(m Maintenance, mcpHosts []string, minted func(sessionID string) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.ToLower(r.URL.Path)
			onMCPHost := slices.Contains(mcpHosts, hostOf(r.Host))
			if open(r.Method, path, onMCPHost) {
				next.ServeHTTP(w, r)
				return
			}
			leave, ok := m.Admit()
			if !ok {
				mcp := onMCPHost || path == "/mcp" || strings.HasPrefix(path, "/mcp/")
				switch {
				case !mcp || !minted(r.Header.Get("Mcp-Session-Id")):
				case stays(r):
					hold(w, r, m)
					return
				case answersPing(r):
					// Unanswered, the server closes the session and its stream.
					serve(next, w, r)
					return
				}
				refuse(w, r, m.Now(), mcp)
				return
			}
			// A stream or a socket stays for hours and is closed, or left to
			// itself, once maintenance begins: only the rest is waited for.
			if stays(r) {
				leave()
			} else {
				defer leave()
			}
			serve(next, w, r)
		})
	}
}

func serve(next http.Handler, w http.ResponseWriter, r *http.Request) {
	ctx, over := writepass.WithRequest(r.Context())
	defer over()
	next.ServeHTTP(w, r.WithContext(ctx))
}

// open is a request that is always answered. The path is in lower case, as
// Fiber routes it. A new page of the web app is open; a new route outside
// these prefixes that is no page belongs in the list.
func open(method, path string, onMCPHost bool) bool {
	switch {
	case method == http.MethodOptions, strings.HasPrefix(path, "/admin/v1/"), strings.HasPrefix(path, "/auth/admin/"), path == StatusPath:
		return true
	case method != http.MethodGet && method != http.MethodHead:
		return false
	case strings.HasPrefix(path, "/.well-known/"), path == "/slack/callback":
		return true
	case onMCPHost, path == "/mcp":
		return false
	}
	for _, p := range []string{"/api/", "/mcp/", "/slack/", "/storage/"} {
		if strings.HasPrefix(path, p) {
			return false
		}
	}
	return true
}

// stays is a request for a stream of events or a WebSocket.
func stays(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.Header.Get("Upgrade") != "" || strings.Contains(r.Header.Get("Accept"), "text/event-stream"))
}

// hold keeps an agent's push stream open, with nothing on it, until
// maintenance is over, when the client opens it again. Claude Code gives up on
// a stream refused for some 2 seconds, and hears of no task from then on.
func hold(w http.ResponseWriter, r *http.Request, m Maintenance) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	stream := http.NewResponseController(w)
	for m.Now().Active() {
		if _, err := io.WriteString(w, ": maintenance\n\n"); err != nil || stream.Flush() != nil {
			return
		}
		beat, cancel := context.WithTimeout(r.Context(), holdBeat)
		m.Wait(beat)
		early := beat.Err() == nil && m.Now().Active()
		cancel()
		if early || r.Context().Err() != nil {
			return // this server stops, or the client left
		}
	}
	select {
	case <-time.After(rand.N(holdSpread)):
	case <-r.Context().Done():
	}
}

// answersPing is an agent's answer to what the server asked it on its stream,
// which is only ever a ping: no method, and an id. The body is put back.
func answersPing(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxAnswer+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
	var rpc struct {
		ID     json.RawMessage `json:"id"`
		Method *string         `json:"method"`
	}
	return len(body) <= maxAnswer && json.Unmarshal(body, &rpc) == nil && rpc.Method == nil && len(rpc.ID) > 0
}

func refuse(w http.ResponseWriter, r *http.Request, m entity.Maintenance, mcp bool) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", strconv.Itoa(retryAfter(m.EndsAt, time.Now())))
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Retry-After, mcp-session-id, mcp-protocol-version")
	message := Message(m)
	var body []byte
	switch {
	case mcp && r.Method == http.MethodPost:
		var rpc struct {
			ID json.RawMessage `json:"id"`
		}
		// Unread or not one message, it is answered with no id, as JSON-RPC has it.
		_ = json.NewDecoder(io.LimitReader(r.Body, maxRPCBody)).Decode(&rpc)
		body = mapper.FromMaintenanceEntityToRPCError(m, rpc.ID, rpcCode, message)
	case strings.Contains(r.Header.Get("Accept"), "text/html"):
		// A link opened in the browser: the web app's own page says the rest.
		h.Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = page.Execute(w, message)
		return
	default:
		body = mapper.FromMaintenanceEntityToRefusal(m, message)
	}
	h.Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write(body)
}

func retryAfter(ends *time.Time, now time.Time) int {
	if ends == nil {
		return mostRetryAfter
	}
	return min(max(int(ends.Sub(now)/time.Second), 10), mostRetryAfter)
}

// Message is what everybody but a browser's page is told.
func Message(m entity.Maintenance) string {
	s := "AgentRQ is in maintenance mode now: nothing was saved. Wait and send the same again; it works once maintenance is over."
	if m.EndsAt != nil {
		s += " It is expected to end at " + m.EndsAt.UTC().Format("15:04 UTC on January 2, 2006") + "."
	}
	if m.Message != "" {
		s += " The admin says: " + m.Message
	}
	return s
}

// hostOf is a request's host, lowercase and without its port, as the server
// routes it.
func hostOf(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(host)
}
