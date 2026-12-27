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
	for in, want := range map[string]string{
		"/storage/artifacts/w-a/b/c":                  "/storage/artifacts/" + Mark("w-a/b/c"),
		"/storage/skills/u-a/b/c":                     "/storage/skills/" + Mark("u-a/b/c"),
		"/storage/c":                                  "/storage/c",
		"//Storage//artifacts/w-a/b//c/":              "/storage/artifacts/" + Mark("w-a/b/c"),
		"/api/v1/workspaces/w/tasks/t/attachments/a":  "/api/v1/workspaces/w/tasks/t/attachments/" + Mark("a"),
		"/api/v1/workspaces/w/tasks/t/Attachments/a/": "/api/v1/workspaces/w/tasks/t/Attachments/" + Mark("a") + "/",
		"/api/v1/pano/d/attachments":                  "/api/v1/pano/d/attachments",
		"/api/v1/workspaces":                          "/api/v1/workspaces",
		"":                                            "",
	} {
		if got := Path(in); got != want {
			t.Errorf("Path(%q) = %q, want %q", in, got, want)
		}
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
	want := "openat " + Mark(att) + ": no such file; Get https://host/skills/" + Mark(skill) + "?x=1: timeout"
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
	} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}
