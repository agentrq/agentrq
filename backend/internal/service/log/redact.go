// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"

	"github.com/rs/zerolog"
)

// hidden stands for a value a log does not hold.
const hidden = "[REDACTED]"

// markLength is how much of its hash names a value: enough to follow one
// through a log.
const markLength = 12

// sessionHeader carries an MCP session's id, logged as its mark.
const sessionHeader = "mcp-session-id"

// loggedHeaders are the request headers a log holds as they came. Any other
// is hidden, so a header nobody thought of is never written.
var loggedHeaders = map[string]bool{
	"accept":               true,
	"accept-encoding":      true,
	"accept-language":      true,
	"connection":           true,
	"content-length":       true,
	"content-type":         true,
	"host":                 true,
	"mcp-method":           true,
	"mcp-protocol-version": true,
	"origin":               true,
	"user-agent":           true,
	"x-forwarded-host":     true,
	"x-forwarded-proto":    true,
}

// Mark is how a log names a value it does not hold: the start of its SHA-256.
func Mark(v string) string {
	if v == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])[:markLength]
}

// Header is what a log may hold of a request header.
func Header(name, value string) string {
	switch name = strings.ToLower(name); {
	case loggedHeaders[name]:
		return value
	case name == sessionHeader:
		return Mark(value)
	}
	return hidden
}

// Headers adds each header of h to ev, as h_<name>.
func Headers(ev *zerolog.Event, h http.Header) *zerolog.Event {
	for name, values := range h {
		ev = ev.Str("h_"+strings.ToLower(name), Header(name, strings.Join(values, ", ")))
	}
	return ev
}

// Path is a request path as a log may hold it. A public file's link opens the
// file by itself, and an attachment's id is the last part of its link, so both
// are marked.
func Path(p string) string {
	if rest, ok := strings.CutPrefix(p, "/storage/"); ok {
		kind, key, found := strings.Cut(rest, "/")
		if !found {
			return p
		}
		return "/storage/" + kind + "/" + Mark(key)
	}
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		if strings.EqualFold(parts[i-1], "attachments") {
			parts[i] = Mark(parts[i])
		}
	}
	return strings.Join(parts, "/")
}

// URL is a request's URL as a log may hold it: its path as Path has it,
// without the query, fragment or user.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: Path(u.Path)}).String()
}
