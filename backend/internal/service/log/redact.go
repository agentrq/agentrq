// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"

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
	`|u-[0-9A-Za-z]{11}/(?:skill|pano)-[0-9A-Za-z]{11}/[0-9A-Za-z]{11}` +
	`|imports/[0-9a-f]{64}`)

// An address in a text is its path, after the scheme and host if it has them.
var addressPath = regexp.MustCompile(`((?:[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s"'<>]*)?)((?:/|%(?:25)*2[Ff])[^\s"'<>?#\\]*[^\s"'<>?#\\:;,.)\]}])`)

// serverPath starts a path of the server's own, so one without it, and with
// nothing encoded or relative, is taken for a file's on disk.
var serverPath = regexp.MustCompile(`(?i)^/+(?:api|mcp|storage|hooks|oauth2|invite|\.well-known)(?:/|$)`)

// storageLink is a public file link, or a stored file's path, in a text.
var storageLink = regexp.MustCompile(`(?i)(/storage/(?:artifacts|skills)/)([^\s"'?#]*[^\s"'?#:;,.)\]}>\\])`)

// queryValue is a query parameter in a text: its name, then its value.
var queryValue = regexp.MustCompile(`([?&][A-Za-z0-9_.%\[\]-]+=)[^&\s"'#<>]*[^&\s"'#<>:;,.)]`)

// userInfo is the user and password of an address in a text. A password may
// hold anything, as one that keeps the address from being read is quoted.
var userInfo = regexp.MustCompile(`://(?:[^/\s"'?#:]*:(?:\\.|[^"\\\n])*@|[^/\s"'?#]+@)`)

// password is the password of a connection string written as name=value.
var password = regexp.MustCompile(`(?i)\b(password=)(?:'(?:\\.|[^'\\\n])*'|[^\s'"]+)`)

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

// Scrub is s, a text such as an error's, with the secrets of any address in it
// marked or left out.
func Scrub(s string) string {
	s = userInfo.ReplaceAllString(s, "://*@")
	s = queryValue.ReplaceAllString(s, "${1}*")
	s = password.ReplaceAllString(s, "${1}*")
	s = storageLink.ReplaceAllStringFunc(s, func(link string) string {
		m := storageLink.FindStringSubmatch(link)
		return m[1] + Mark(m[2])
	})
	s = fileKey.ReplaceAllStringFunc(s, Mark)
	return addressPath.ReplaceAllStringFunc(s, func(address string) string {
		m := addressPath.FindStringSubmatch(address)
		if m[1] == "" && !ours(m[2]) {
			return address
		}
		return m[1] + Path(m[2])
	})
}

// ours reports whether a path in a text is an address's rather than a file's.
func ours(p string) bool {
	for range 3 {
		decoded, err := url.PathUnescape(p)
		if err != nil || decoded == p {
			break
		}
		if p = decoded; serverPath.MatchString(p) {
			return true
		}
	}
	return serverPath.MatchString(p) || strings.Contains(p, "%") || strings.Contains(p, "/..")
}

// Panic is what a log may hold of a recovered value: an error's or a string's
// text, else only what the value exports.
func Panic(v any) string {
	switch v.(type) {
	case error, string:
		return Scrub(fmt.Sprint(v))
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // an "&" left as it is, for Scrub to see
	if err := enc.Encode(v); err != nil {
		return fmt.Sprintf("%T", v)
	}
	return Scrub(strings.TrimSpace(out.String()))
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

// plainSegment is a path segment written as a route's or an id's is.
var plainSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]*$`)

// id is what a route takes for an id: one of the server's, a number or a mark.
var id = regexp.MustCompile(`^(?:[0-9A-Za-z]{11}|[0-9]{1,20}|[0-9a-f]{12})$`)

// mark is what Mark answers.
var mark = regexp.MustCompile(`^[0-9a-f]{12}$`)

// assetFile ends the name of one of the web app's files.
var assetFile = regexp.MustCompile(`\.(?:css|ico|jpe?g|js|json|map|png|svg|webp|woff2?)$`)

// routeWords are the fixed words of the routes, in lower case: here those the
// router does not list, the rest told by AddRoutes.
var routeWords sync.Map

func init() {
	AddRoutes("/.well-known/oauth-authorization-server/openid-configuration/oauth-protected-resource/openai-apps-challenge",
		"/api/v1/mcp/oauth2/authorize/token/register/userinfo/workspace/workspaces/tasks/events/stream",
		"/daemon/connect/sessions/terminal/browser/acp/hooks/in/healthz/readyz",
		"/storage/artifacts/skills/attachments/files/pano/assets")
}

// AddRoutes tells Path the fixed words of routes, so it shows them.
func AddRoutes(paths ...string) {
	for _, p := range paths {
		for _, s := range strings.Split(p, "/") {
			if s != "" && !strings.ContainsAny(s, ":*{+") {
				routeWords.Store(strings.ToLower(s), true)
			}
		}
	}
}

func isRouteWord(s string) bool {
	_, ok := routeWords.Load(strings.ToLower(s))
	return ok
}

// Path is a request path, as sent or as read, as a log may hold it. It shows
// only what is known to hold no secret: the routes' words, and an id after
// one. A file link and an attachment's id are marked, to follow them by.
func Path(p string) string {
	seg := strings.Split(p, "/")
	whole := plain(seg) // else what stands where cannot be told
	pano := false
	// Whether the segment before is a route's word, and which.
	before := ""
	for i, s := range seg {
		prev := before
		before = ""
		switch {
		case s == "" || s == "." || s == "..":
		case whole && prev == "storage":
			return strings.Join(append(seg[:i], storedFile(seg[i:])...), "/")
		case whole && (prev == "attachments" || prev == "files" && pano):
			seg[i] = Mark(s)
		case isRouteWord(s):
			before = strings.ToLower(s)
			pano = pano || before == "pano"
		case whole && prev != "" && id.MatchString(s):
		case whole && prev == "assets" && assetFile.MatchString(s):
		default:
			seg[i] = "*"
		}
	}
	return strings.Join(seg, "/")
}

// plain reports whether a path, split at its slashes, is written as routes
// are: nothing encoded, doubled or relative.
func plain(seg []string) bool {
	for i, s := range seg {
		if s == "." || s == ".." || s == "" && i > 0 && i < len(seg)-1 || !plainSegment.MatchString(s) {
			return false
		}
	}
	return true
}

// storedFile is what a log holds of the segments after "storage": the kind of
// file, then the mark of the rest of the link.
func storedFile(seg []string) []string {
	if seg[len(seg)-1] == "" {
		seg = seg[:len(seg)-1]
	}
	var kind []string
	if len(seg) > 1 && isRouteWord(seg[0]) {
		kind, seg = seg[:1], seg[1:]
	}
	rest := strings.Join(seg, "/")
	if !mark.MatchString(rest) {
		rest = Mark(rest)
	}
	return append(kind, rest)
}

// URL is a request's URL as a log may hold it: its path as Path has it,
// without the query, fragment or user.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	// Put together by hand: url.URL would encode the "*" of a hidden part.
	return Origin(raw) + Path(u.Path)
}

// Origin is all a log may hold of an address whose path is itself a secret,
// such as a web push endpoint: its scheme and host.
func Origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}
