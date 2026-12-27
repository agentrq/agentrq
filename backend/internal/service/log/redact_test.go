// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package log

import (
	"bytes"
	"encoding/json"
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

func TestPath(t *testing.T) {
	const id = "00000000003"
	for in, want := range map[string]string{
		"/storage/artifacts/w-a/b/c":                     "/storage/artifacts/" + Mark("w-a/b/c"),
		"/storage/skills/u-a/b/c/":                       "/storage/skills/" + Mark("u-a/b/c"),
		"/x/Storage/artifacts/w-a/b/c":                   "/x/Storage/artifacts/" + Mark("w-a/b/c"),
		"/storage/c":                                     "/storage/c",
		"/storage/w-00000000001":                         "/storage/" + Mark("w-00000000001"),
		"/storage/other/b/c":                             "/storage/" + Mark("other/b/c"),
		"/x/w-00000000001/00000000002/" + id:             "/x/" + Mark("w-00000000001/00000000002/"+id),
		"/x/w-00000000001/0000":                          "/x/" + Mark("w-00000000001/0000"),
		"/api/v1/workspaces/w/tasks/t/attachments/a":     "/api/v1/workspaces/w/tasks/t/attachments/" + Mark("a"),
		"/api/v1/workspaces/w/tasks/t/Attachments/a/":    "/api/v1/workspaces/w/tasks/t/Attachments/" + Mark("a") + "/",
		"/api/v1/pano/d/attachments":                     "/api/v1/pano/d/attachments",
		"/api/v1/pano/d/files/" + id:                     "/api/v1/pano/d/files/" + Mark(id),
		"/api/v1/skills/s/files/notes.md":                "/api/v1/skills/s/files/notes.md",
		"/api/v1/hooks/in/" + id:                         "/api/v1/hooks/in/" + id,
		"/api/v1/hooks/in/" + id + "/kept-out/more":      "/api/v1/hooks/in/" + id + "/" + Mark("kept-out/more"),
		"/invite/" + strings.Repeat("k", 32):             "/invite/" + Mark(strings.Repeat("k", 32)),
		"/mcp/eyJhbGci.e30.c2ln":                         "/mcp/" + Mark("eyJhbGci.e30.c2ln"),
		"/api/v1/workspaces":                             "/api/v1/workspaces",
		"/assets/TaskDetailView-and-friends-Bx3k9dAb.js": "/assets/TaskDetailView-and-friends-Bx3k9dAb.js",
		"/.well-known/oauth-protected-resource/mcp":      "/.well-known/oauth-protected-resource/mcp",
		"": "",

		// Not plain: only the route's words are left.
		"/storage/artifacts/x/../w-a/b/c":   "/storage/artifacts/*/../*/*/*",
		"/x/./storage/artifacts/w-a/b/c":    "/*/./storage/artifacts/*/*/*",
		"//Storage//artifacts/w-a/b//c/":    "//Storage//artifacts/*/*//*/",
		"/storage%2Fartifacts%2Fw-a%2Fb":    "/*",
		"/storage/artifacts/w-a%252Fb":      "/storage/artifacts/*",
		"/mcp/workspace?token=kept-out":     "/mcp/*",
		"/hooks/in/" + id + "&token=secret": "/hooks/in/*",
		"/api;token=kept-out":               "/*",
		`/storage\artifacts\w-a`:            "/*",
		"*":                                 "*",
	} {
		if got := Path(in); got != want {
			t.Errorf("Path(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrub(t *testing.T) {
	for in, want := range map[string]string{
		`Get "https://u:p@host/x?state=kept&code=out": EOF`: `Get "https://*@host/x?state=*&code=*": EOF`,
		"parse /mcp?token=kept-out: bad":                    "parse /mcp?token=*: bad",
		"open /data/storage/artifacts/abc/def: denied":      "open /data/storage/artifacts/" + Mark("abc/def") + ": denied",
		"GET /Storage/skills/a%2Fb, refused":                "GET /Storage/skills/*, refused",
		"Cannot GET //storage//artifacts//kept//out":        "Cannot GET //storage//artifacts//*//*",
		"bad /storage%2Fartifacts%2Fkept%2Fout: refused":    "bad /*: refused",
		"bad %2Fstorage%2Fartifacts%2Fkept":                 "bad *",
		"no /api/v1/workspaces/1/tasks/2/attachments/3.":    "no /api/v1/workspaces/1/tasks/2/attachments/" + Mark("3") + ".",
		"no /api/v1/pano/1/files/3 here":                    "no /api/v1/pano/1/files/" + Mark("3") + " here",
		"POST /api/v1/hooks/in/1/kept-out: 404":             "POST /api/v1/hooks/in/1/" + Mark("kept-out") + ": 404",
		"<https://host/storage/artifacts/abc/def>":          "<https://host/storage/artifacts/" + Mark("abc/def") + ">",
		"[/storage/artifacts/abc/def]":                      "[/storage/artifacts/" + Mark("abc/def") + "]",
		`parse "https://u:pa#ss@host": bad`:                 `parse "https://*@host": bad`,
		`parse "https://u:p/a?s@host": bad`:                 `parse "https://*@host": bad`,
		"dial https://host:8080/x: refused":                 "dial https://host:8080/x: refused",
		`parse "postgres://u:pa ss@host/db": bad`:           `parse "postgres://*@host/db": bad`,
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
