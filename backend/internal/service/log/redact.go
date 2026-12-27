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

// addressPath is the path of an address in a text, after its scheme and host
// if it has them: from its first slash, however written, to what ends it.
var addressPath = regexp.MustCompile(`((?:[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s"'<>]*)?)((?:/|%(?:25)*2[Ff])[^\s"'<>?#\\]*[^\s"'<>?#\\:;,.)\]}])`)

// secretRoute is what a path that carries a secret names.
var secretRoute = regexp.MustCompile(`(?i)storage|attachments|pano|hooks`)

// queryValue is a query parameter in a text: its name, then its value.
var queryValue = regexp.MustCompile(`([?&][A-Za-z0-9_.%\[\]-]+=)[^&\s"'#<>]*[^&\s"'#<>:;,.)]`)

// userInfo is the user and password of an address in a text. A password may
// hold anything, as one that keeps the address from being read is quoted.
var userInfo = regexp.MustCompile(`://(?:[^/\s"'?#@]+@|[^/\s"'?#@:]*:(?:\\.|[^"\\\n])*@)`)

// password is the password of a connection string written as name=value.
var password = regexp.MustCompile(`(?i)\b(password=)(?:'[^']*'|[^\s'"&]+)`)

// staticFile ends the name of one of the web app's files, however long.
var staticFile = regexp.MustCompile(`\.(?:css|ico|jpe?g|js|json|map|md|png|svg|webp|woff2?)$`)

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
	s = addressPath.ReplaceAllStringFunc(s, func(address string) string {
		m := addressPath.FindStringSubmatch(address)
		if !secretRoute.MatchString(m[2]) {
			return address
		}
		return m[1] + Path(m[2])
	})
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

// plainSegment is a path segment written as a route's or an id's is.
var plainSegment = regexp.MustCompile(`^[A-Za-z0-9._~-]*$`)

// keyStart is the first part of a stored file's key.
var keyStart = regexp.MustCompile(`^[wu]-[0-9A-Za-z]{11}$`)

// tokenLength is how long a path segment is before it is taken for a token;
// an id is far shorter.
const tokenLength = 32

// routeWords are what a path that is not plain may still show. One missing
// here is hidden too.
var routeWords = words(".well-known acp admin api artifacts attachments auth authorize browser " +
	"callback commands connect daemon events files hooks in interactions invitations login " +
	"logout mcp oauth oauth-authorization-server oauth-protected-resource oauth2 " +
	"openid-configuration pano register sessions skills slack storage tasks teams terminal " +
	"token v1 workspace workspaces")

func words(list string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(list) {
		set[w] = true
	}
	return set
}

// Path is a request path, as sent or as read, as a log may hold it: what
// carries a secret is marked, and a path not written plainly keeps only its
// route words.
func Path(p string) string {
	seg := strings.Split(p, "/")
	if !plain(seg) {
		for i, s := range seg {
			if s != "" && s != "." && s != ".." && !routeWords[strings.ToLower(s)] {
				seg[i] = "*"
			}
		}
		return strings.Join(seg, "/")
	}
	pano := false
	for i := 1; i < len(seg); i++ {
		before := strings.ToLower(seg[i-1])
		pano = pano || before == "pano"
		switch {
		case seg[i] == "":
		case before == "storage":
			return joinPath(append(seg[:i], storedFile(seg[i:])...))
		case keyStart.MatchString(seg[i]),
			i >= 3 && strings.EqualFold(seg[i-3], "hooks") && strings.EqualFold(seg[i-2], "in"):
			return joinPath(append(seg[:i], Mark(strings.Join(seg[i:], "/"))))
		case before == "attachments",
			before == "files" && pano,
			len(seg[i]) >= tokenLength && !staticFile.MatchString(seg[i]),
			strings.HasPrefix(seg[i], "eyJ"): // how a signed token starts
			seg[i] = Mark(seg[i])
		}
	}
	return joinPath(seg)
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
	known := routeWords[strings.ToLower(seg[0])]
	switch {
	case len(seg) > 1 && known:
		return []string{seg[0], Mark(strings.Join(seg[1:], "/"))}
	case len(seg) == 1 && (known || len(seg[0]) < 11):
		return seg
	}
	return []string{Mark(strings.Join(seg, "/"))}
}

// joinPath puts a plain path together, marking a file key still in it.
func joinPath(seg []string) string {
	return fileKey.ReplaceAllStringFunc(strings.Join(seg, "/"), Mark)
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
