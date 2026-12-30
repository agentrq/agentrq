// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// Every form of an address is masked in the log, whatever the answer.
func TestTheLogMasksEveryFormOfAnAddress(t *testing.T) {
	var log lockedLog
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	zlog.Logger = zerolog.New(&log)
	a := newTestApp(t, func(cfg *Config) { cfg.InTest = true }, keepingAccounts(t))

	// The last part of a file's link, and a token.
	const last, token = "Zq000000003", "kept-out-token"
	const file = "w-00000000001/00000000002/" + last
	link := "/storage/artifacts/" + file
	for name, path := range map[string]string{
		"plain":                 link,
		"with more after it":    link + "/more",
		"encoded":               "/storage%2Fartifacts%2Fw-00000000001%2F00000000002%2F" + last,
		"an encoded letter":     "/%73torage/artifacts/" + file,
		"twice encoded":         "/storage%252Fartifacts%252Fw-00000000001%252F00000000002%252F" + last,
		"with dots":             "/storage/artifacts/x/../" + file,
		"with encoded dots":     "/storage/artifacts/x/%2e%2e/" + file,
		"with one dot":          "/x/." + link,
		"dots ahead":            "/x/.." + link,
		"encoded dots ahead":    "/x/%2e%2e" + link,
		"a dotted attachment":   "/api/v1/workspaces/1/tasks/2/attachments/x/../" + last,
		"doubled slashes":       "//storage//artifacts//w-00000000001//00000000002//" + last,
		"one slash too many":    "/storage/artifacts/w-00000000001/00000000002//" + last,
		"not under its route":   "/x" + link,
		"a short link":          "/storage/artifacts/w-00000000001/0000000002/" + last,
		"an encoded hash":       link + "%23x",
		"an attachment":         "/api/v1/workspaces/1/tasks/2/attachments/" + last,
		"an attachment, dotted": "/api/v1/x/../workspaces/1/tasks/2/attachments/" + last,
		"a pano file":           "/api/v1/pano/1/files/" + last,
		"in the query":          "/nowhere?token=" + token + "&file=" + file,
		"an encoded query":      "/mcp/workspace%3Ftoken=" + token,
		"a hook, dotted":        "/api/v1/hooks/in/x/../1?token=" + token,
		"a hook's token":        "/api/v1/hooks/in/1/" + token,
		"a sign-in's return":    "/api/v1/auth/x/../callback?code=" + token + "&state=" + token,
		"CoreMCP, dotted":       "/mcp/x/..?token=" + token,
	} {
		t.Run(name, func(t *testing.T) {
			log.Reset()
			status := asRequest(a, http.MethodGet, path, "", nil).Code
			out := log.String()
			for _, secret := range []string{last, token} {
				if strings.Contains(out, secret) {
					t.Errorf("status %d, the log holds %q:\n%s", status, secret, out)
				}
			}
			if status == http.StatusNotFound {
				return // Not logged.
			}
			// The log still says what was answered.
			for _, want := range []string{`"method":"GET"`, `"status":` + strconv.Itoa(status)} {
				if !strings.Contains(out, want) {
					t.Errorf("the log lacks %s:\n%s", want, out)
				}
			}
		})
	}
}

// The words of a registered route are no secret: a line still names it.
func TestTheLogNamesTheRoute(t *testing.T) {
	log := captureLog(t)
	a := newTestApp(t, func(cfg *Config) { cfg.InTest = true }, keepingAccounts(t))

	const path = "/api/v1/hooks/registrations/00000000001/deliveries/00000000002/replay"
	asRequest(a, http.MethodPost, path, "", nil)

	// The router's line and Fiber's.
	if out := log.String(); strings.Count(out, `"path":"`+path+`"`) != 2 {
		t.Errorf("the log does not name the route:\n%s", out)
	}
}

// A 404 writes no line, the router's or Fiber's, and is counted on Prometheus:
// under its route, or under one label when it has none.
func TestANotFoundIsCountedAndNotLogged(t *testing.T) {
	t.Setenv("AGENTRQ_PROMETHEUS_ENABLED", "true")
	t.Setenv("AGENTRQ_PROMETHEUS_TOKEN", testMetricsToken)
	log := captureLog(t)
	a := newTestApp(t, func(cfg *Config) { cfg.InTest = true }, keepingAccounts(t))

	for path, label := range map[string]string{
		"/wp-login.php":                 "/*",
		"/storage/artifacts/a/b/c":      "/storage/*",
		"/api/v1/public/nowhere":        "/__unmatched__",
		"/api/v1/public/nowhere/either": "/__unmatched__",
	} {
		log.Reset()
		if status := asRequest(a, http.MethodGet, path, "", nil).Code; status != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, status)
		}
		if out := log.String(); strings.Contains(out, `"status":404`) {
			t.Errorf("%s was logged:\n%s", path, out)
		}
		scrape := asRequest(a, http.MethodGet, "/metrics?prometheus_token="+testMetricsToken, "", nil).Body.String()
		if !strings.Contains(scrape, `path="`+label+`",service="agentrq",status_code="404"} `) {
			t.Errorf("%s is not counted under %s", path, label)
		}
		if strings.Contains(scrape, "nowhere") || strings.Contains(scrape, "wp-login") {
			t.Errorf("the metrics name the path asked for, %s", path)
		}
	}
}
