// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

func TestMark(t *testing.T) {
	// The start of SHA-256("abc").
	if got := Mark("abc"); got != "ba7816bf8f01" {
		t.Errorf("Mark = %q", got)
	}
	if got := Mark(""); got != "" {
		t.Errorf("Mark of nothing = %q", got)
	}
}

// Only a listed header is written as it came; a session id is marked, and
// anything else, listed nowhere, is hidden.
func TestHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("User-Agent", "agent/1")
	h.Add("Accept", "application/json")
	h.Add("Accept", "text/event-stream")
	h.Set("Mcp-Session-Id", "abc")
	for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "X-Api-Key",
		"Referer", "X-Origin-Verify", "Last-Event-Id", "Something-New"} {
		h.Set(name, "kept-out")
	}

	var out bytes.Buffer
	l := zerolog.New(&out)
	Headers(l.Info(), h).Send()

	var line map[string]string
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{
		"h_user-agent":          "agent/1",
		"h_accept":              "application/json, text/event-stream",
		"h_mcp-session-id":      Mark("abc"),
		"h_authorization":       "[REDACTED]",
		"h_cookie":              "[REDACTED]",
		"h_proxy-authorization": "[REDACTED]",
		"h_x-api-key":           "[REDACTED]",
		"h_referer":             "[REDACTED]",
		"h_x-origin-verify":     "[REDACTED]",
		"h_last-event-id":       "[REDACTED]",
		"h_something-new":       "[REDACTED]",
	} {
		if line[field] != want {
			t.Errorf("%s = %q, want %q", field, line[field], want)
		}
	}
}

// Only what is known to hold no secret is shown: the routes' own words, and an
// id where a route has one.
func TestPath(t *testing.T) {
	const id, att = "00000000001", "00000000003"
	file := "w-" + id + "/" + id + "/" + att
	for in, want := range map[string]string{
		"/api/v1/workspaces/" + id + "/tasks/" + id:         "/api/v1/workspaces/" + id + "/tasks/" + id,
		"/api/v1/workspaces/7/":                             "/api/v1/workspaces/7/",
		"/api/v1/workspaces/" + id + "/" + att:              "/api/v1/workspaces/" + id + "/*",
		"/api/v1/tasks/" + id + "/attachments/" + att:       "/api/v1/tasks/" + id + "/attachments/" + Mark(att),
		"/api/v1/tasks/" + id + "/Attachments/" + att + "/": "/api/v1/tasks/" + id + "/Attachments/" + Mark(att) + "/",
		"/api/v1/pano/" + id + "/files/" + att:              "/api/v1/pano/" + id + "/files/" + Mark(att),
		"/api/v1/pano/" + id + "/attachments":               "/api/v1/pano/" + id + "/attachments",
		"/api/v1/skills/a-name/files/notes.md":              "/api/v1/skills/*/files/*",
		"/api/v1/hooks/in/" + id:                            "/api/v1/hooks/in/" + id,
		"/api/v1/hooks/in/" + id + "/abcd1234":              "/api/v1/hooks/in/" + id + "/*",
		"/storage/artifacts/" + file:                        "/storage/artifacts/" + Mark(file),
		"/storage/skills/u-a/b/c/":                          "/storage/skills/" + Mark("u-a/b/c"),
		"/x/Storage/artifacts/" + file:                      "/*/Storage/artifacts/" + Mark(file),
		"/storage/artifacts/0123456789ab":                   "/storage/artifacts/0123456789ab",
		"/storage/other/b/c":                                "/storage/" + Mark("other/b/c"),
		"/storage/c":                                        "/storage/" + Mark("c"),
		"/x/" + file:                                        "/*/*/*/*",
		"/api/v1/invite/kepttoken12":                        "/api/v1/*/*",
		"/mcp/kept-token":                                   "/mcp/*",
		"/mcp/eyJhbGci.e30.c2ln":                            "/mcp/*",
		"/assets/TaskDetailView-and-friends-Bx3k9dAb.js":    "/assets/TaskDetailView-and-friends-Bx3k9dAb.js",
		"/assets/kept-token":                                "/assets/*",
		"/.well-known/oauth-protected-resource/mcp":         "/.well-known/oauth-protected-resource/mcp",
		"": "",

		// Not written plainly: only the routes' words are left.
		"/storage/artifacts/x/../" + file:   "/storage/artifacts/*/../*/*/*",
		"/api/v1/x/./workspaces/" + id:      "/api/v1/*/./workspaces/*",
		"//storage//artifacts//kept/":       "//storage//artifacts//*/",
		"/storage%2Fartifacts%2Fw-a%2Fb":    "/*",
		"/storage/artifacts/w-a%252Fb":      "/storage/artifacts/*",
		"/mcp/workspace?token=kept-out":     "/mcp/*",
		"/api/v1/workspaces;token=kept-out": "/api/v1/*",
		`/storage\artifacts\w-a`:            "/*",
		"*":                                 "*",
	} {
		if got := Path(in); got != want {
			t.Errorf("Path(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAddRoutes(t *testing.T) {
	const path = "/api/v1/gadgets/:id/levers/*"
	if got := Path("/api/v1/gadgets/7/levers"); got != "/api/v1/*/*/*" {
		t.Errorf("before: %q", got)
	}
	AddRoutes(path)
	if got := Path("/api/v1/gadgets/7/levers/kept"); got != "/api/v1/gadgets/7/levers/*" {
		t.Errorf("after: %q", got)
	}
}

func TestPanic(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{"asking /mcp?a=kept&b=kept", "asking /mcp?a=*&b=*"},
		{errors.New("no such member"), "no such member"},
		{struct {
			URL    string
			secret string
		}{"/mcp?a=kept&b=kept", "kept"}, `{"URL":"/mcp?a=*&b=*"}`},
		{func() {}, "func()"},
	} {
		if got := Panic(c.v); got != c.want {
			t.Errorf("Panic(%T) = %q, want %q", c.v, got, c.want)
		}
	}
}

func TestScrub(t *testing.T) {
	for in, want := range map[string]string{
		"cannot open password=se&kept user=a":               "cannot open password=* user=a",
		`parse "postgres://me:p@kept@host/db": bad`:         `parse "postgres://*@host/*": bad`,
		`parse "postgres://me@x.io:p/kept@host": bad`:       `parse "postgres://*@host": bad`,
		"no /%73torage/artifacts/kept/out":                  "no /*/artifacts/*/*",
		"no /invite/kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk":    "no /*/*",
		"no /mcp/eyJhbGci.e30.c2ln":                         "no /mcp/*",
		"no /x/../invite/kept":                              "no /*/../*/*",
		"Get https://host/invite/kept-token: EOF":           "Get https://host/*/*: EOF",
		"open /var/lib/agentrq/a.db: busy":                  "open /var/lib/agentrq/a.db: busy",
		`Get "https://u:p@host/x?state=kept&code=out": EOF`: `Get "https://*@host/*?state=*&code=*": EOF`,
		"parse /mcp?token=kept-out: bad":                    "parse /mcp?token=*: bad",
		"open /data/storage/artifacts/abc/def: denied":      "open /data/storage/artifacts/" + Mark("abc/def") + ": denied",
		"GET /Storage/skills/a%2Fb, refused":                "GET /Storage/skills/" + Mark("a%2Fb") + ", refused",
		"Cannot GET //storage//artifacts//kept//out":        "Cannot GET //storage//artifacts//*//*",
		"bad /storage%2Fartifacts%2Fkept%2Fout: refused":    "bad /*: refused",
		"bad %2Fstorage%2Fartifacts%2Fkept":                 "bad *",
		"no /api/v1/workspaces/1/tasks/2/attachments/3.":    "no /api/v1/workspaces/1/tasks/2/attachments/" + Mark("3") + ".",
		"no /api/v1/pano/1/files/3 here":                    "no /api/v1/pano/1/files/" + Mark("3") + " here",
		"POST /api/v1/hooks/in/1/kept-out: 404":             "POST /api/v1/hooks/in/1/*: 404",
		"<https://host/storage/artifacts/abc/def>":          "<https://host/storage/artifacts/" + Mark("abc/def") + ">",
		"[/storage/artifacts/abc/def]":                      "[/storage/artifacts/" + Mark("abc/def") + "]",
		`parse "https://u:pa#ss@host": bad`:                 `parse "https://*@host": bad`,
		`parse "https://u:p/a?s@host": bad`:                 `parse "https://*@host": bad`,
		"dial https://host:8080/x: refused":                 "dial https://host:8080/*: refused",
		`parse "postgres://u:pa ss@host/db": bad`:           `parse "postgres://*@host/*": bad`,
		`parse "https://u:p a\"ss@host": bad`:               `parse "https://*@host": bad`,
		"cannot open host=db password=kept user=a":          "cannot open host=db password=* user=a",
		"cannot open password='kept out' user=a":            "cannot open password=* user=a",
		"open /var/lib/agentrq/storage/x.db: busy":          "open /var/lib/agentrq/storage/x.db: busy",
		"why? because a=b":                                  "why? because a=b",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("Scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWhatALibraryLogsIsScrubbed(t *testing.T) {
	var out bytes.Buffer
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	zlog.Logger = zerolog.New(&out)
	if _, err := (writer{level: zerolog.WarnLevel}).Write([]byte("http: panic serving /storage/artifacts/kept/out\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "kept/out") {
		t.Errorf("line = %s", out.String())
	}
}

// An error naming a stored file, on disk or in a bucket, is written with the
// file's mark, the same one its link gets.
func TestAnErrorIsWrittenWithoutFileKeys(t *testing.T) {
	const att = "w-00000000001/00000000002/00000000003"
	const skill = "u-00000000001/skill-00000000002/00000000003"
	if upload := "imports/" + strings.Repeat("0123456789abcdef", 4); Scrub("put "+upload+" done") != "put "+Mark(upload)+" done" {
		t.Errorf("an upload is written as %q", Scrub(upload))
	}
	var out bytes.Buffer
	l := zerolog.New(&out)
	l.Error().Err(fmt.Errorf("openat %s: no such file; Get https://host/skills/%s?x=1: timeout", att, skill)).Send()
	var line map[string]string
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	want := "openat " + Mark(att) + ": no such file; Get https://host/skills/" + Mark(skill) + "?x=*: timeout"
	if line["error"] != want {
		t.Errorf("error = %q, want %q", line["error"], want)
	}
	if got := Path("/storage/artifacts/" + att); got != "/storage/artifacts/"+Scrub(att) {
		t.Errorf("Path = %q", got)
	}

	// No error writes no field, a nil pointer's included.
	out.Reset()
	var none *os.PathError
	l.Error().Err(nil).Err(none).Send()
	if strings.Contains(out.String(), `"error":`) {
		t.Errorf("line = %s", out.String())
	}
}

func TestURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:p@host/mcp?token=kept-out#frag": "https://host/mcp",
		"http://host/storage/artifacts/w-a/b/c":    "http://host/storage/artifacts/" + Mark("w-a/b/c"),
		"http://host/%zz":                          "",
		"http://host/a/../storage/artifacts/w-a":   "http://host/*/../storage/artifacts/*",
	} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://u:p@push.example/send/kept-out?k=out#f": "https://push.example",
		"http://host/%zz": "",
	} {
		if got := Origin(in); got != want {
			t.Errorf("Origin(%q) = %q, want %q", in, got, want)
		}
	}
}
