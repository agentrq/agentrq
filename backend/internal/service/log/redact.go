// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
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

// fileKey is the shape of a stored file's key, which ends its public link.
var fileKey = regexp.MustCompile(`w-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}/[0-9A-Za-z]{11}` +
	`|u-[0-9A-Za-z]{11}/(?:skill|pano)-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}`)

// An error names the file it failed on, in any line that holds one.
func init() {
	zerolog.ErrorMarshalFunc = marshalError
}

func marshalError(err error) any {
	if v := reflect.ValueOf(err); err == nil || v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	return Scrub(err.Error())
}

// Scrub is s with each file key in it marked.
func Scrub(s string) string {
	return fileKey.ReplaceAllStringFunc(s, Mark)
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

// Path is a request path as a log may hold it: a public file's link and an
// attachment's id, the last part of its link, are marked.
func Path(p string) string {
	// However the slashes and the case are written, a link stays one edit
	// from working.
	seg := strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
	if len(seg) > 2 && strings.EqualFold(seg[0], "storage") {
		return "/storage/" + seg[1] + "/" + Mark(strings.Join(seg[2:], "/"))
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
