// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// capture sends zlog's global logger to a buffer for the test.
func capture(t *testing.T) *bytes.Buffer {
	t.Helper()
	old := log.Logger
	ResetRefusalLimits()
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	return &buf
}

func decode(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("%q is not one JSON line: %v", buf.String(), err)
	}
	return line
}

func TestSuccessIsLabelledAtInfo(t *testing.T) {
	buf := capture(t)
	Success(AuthLogin, ActorUser, RequestSourceAPI).Str("user_id", "0abc").Msg("signed in")

	got := decode(t, buf)
	want := map[string]any{"level": "info", "audit": float64(1), "action": "auth.login", "outcome": "success", "user_id": "0abc", "actor": "user", "request_source": "api", "message": "signed in"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (line %s)", k, got[k], v, buf.String())
		}
	}
	if _, ok := got["reason"]; ok {
		t.Errorf("a success carries no reason: %s", buf.String())
	}
}

func TestFailureIsLabelledAtWarnWithItsReason(t *testing.T) {
	buf := capture(t)
	Failure(AdminLogin, ActorSysAdmin, RequestSourceAPI, "invalid_token").Msg("admin sign-in refused")

	got := decode(t, buf)
	want := map[string]any{"level": "warn", "audit": float64(1), "action": "admin.login", "outcome": "failure", "reason": "invalid_token", "actor": "sys_admin"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v (line %s)", k, got[k], v, buf.String())
		}
	}
}

// The label is written once, by the helper: a caller never adds it.
func TestTheLabelIsWrittenOnce(t *testing.T) {
	buf := capture(t)
	Success(AuthLogout, ActorUser, RequestSourceAPI).Msg("")
	if n := bytes.Count(buf.Bytes(), []byte(`"audit":1`)); n != 1 {
		t.Errorf("label written %d times: %s", n, buf.String())
	}
}

// The helper follows the global logger as it is at each call, so lines carry
// what the server's Setup stamps on it, and a logger swapped later is used.
func TestItFollowsTheGlobalLogger(t *testing.T) {
	capture(t)
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf).With().Str("name", "agentrq").Logger()
	Success(AuthLogin, ActorUser, RequestSourceAPI).Msg("")
	if got := decode(t, &buf); got["name"] != "agentrq" {
		t.Errorf("line %s lost the global logger's fields", buf.String())
	}
}

func TestADisabledLoggerWritesNothing(t *testing.T) {
	buf := capture(t)
	log.Logger = zerolog.New(buf).Level(zerolog.Disabled)
	Success(AuthLogin, ActorUser, RequestSourceAPI).Str("user_id", "x").Msg("")
	Failure(AuthLogin, ActorUser, RequestSourceAPI, "r").Msg("")
	RequestSuccess(&http.Request{}, AuthLogin, ActorUser, RequestSourceAPI).Msg("")
	RequestFailure(&http.Request{}, AuthLogin, ActorUser, RequestSourceAPI, "r").Msg("")
	if buf.Len() != 0 {
		t.Errorf("a disabled logger wrote %q", buf.String())
	}
}

// The point of building on zerolog: an audit line allocates nothing.
func TestAnAuditLineAllocatesNothing(t *testing.T) {
	capture(t)
	log.Logger = zerolog.New(io.Discard)
	r := &http.Request{RemoteAddr: "203.0.113.7:51234", Header: http.Header{"User-Agent": {"curl/8.5.0"}}}
	allocs := testing.AllocsPerRun(1000, func() {
		RequestSuccess(r, AuthLogin, ActorUser, RequestSourceAPI).Str("user_id", "0nuZI1O4JlV").Str("method", "google").Msg("signed in")
		RequestFailure(r, AdminLogin, ActorSysAdmin, RequestSourceAPI, "rate_limited").Msg("admin sign-in refused")
		// A base62 id from an int64 costs nothing either: String is inlined
		// and its text never leaves the call, so no helper is needed for it.
		Success(AuthLogin, ActorUser, RequestSourceAPI).Str("team_id", monoflake.ID(7364582810243072).String()).Msg("team created")
	})
	if allocs != 0 {
		t.Errorf("an audit line allocates %v times, want 0", allocs)
	}
}

// A request's line says where it came from: the address the trusted-proxy
// middleware left in RemoteAddr, and the user agent.
func TestRequestLinesNameTheClient(t *testing.T) {
	for addr, want := range map[string]string{
		"203.0.113.7:51234": "203.0.113.7",
		"[2001:db8::1]:443": "2001:db8::1",
		"203.0.113.7":       "203.0.113.7",
		"":                  "",
	} {
		r := &http.Request{RemoteAddr: addr, Header: http.Header{"User-Agent": {"curl/8.5.0"}}}
		for _, write := range []func(){
			func() { RequestSuccess(r, AuthOAuthTokenIssue, ActorAgent, RequestSourceWebhook).Msg("") },
			func() {
				RequestFailure(r, AccountHookRequestReceive, ActorAgent, RequestSourceWebhook, "invalid_token").Msg("")
			},
		} {
			buf := capture(t)
			write()
			line := decode(t, buf)
			if line["ip"] != want || line["user_agent"] != "curl/8.5.0" || line["actor"] != "agent" || line["request_source"] != "webhook" {
				t.Errorf("RemoteAddr %q: line %s, want ip %q, the user agent and the actor", addr, buf.String(), want)
			}
		}
	}
}

func BenchmarkSuccess(b *testing.B) {
	old := log.Logger
	b.Cleanup(func() { log.Logger = old })
	log.Logger = zerolog.New(io.Discard)
	b.ReportAllocs()
	for b.Loop() {
		Success(AuthLogin, ActorUser, RequestSourceAPI).Str("user_id", "0nuZI1O4JlV").Str("method", "google").Msg("signed in")
	}
}

// An audit line is written only through this package, so every one carries
// the label and the same fields: a line with its own "[audit]" prefix or its
// own "audit" field would slip past a pipeline's filter, or split the trail
// in two.
func TestNoHandWrittenAuditLines(t *testing.T) {
	handWritten := regexp.MustCompile(`"\[audit\]|\.Int\("audit",|\.Bool\("audit",|\.Str\("audit",`)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// This package is where the label is written.
		if d.IsDir() && (d.Name() == "mocks" || d.Name() == "node_modules" || path == filepath.Join("..", "audit")) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if loc := handWritten.FindIndex(b); loc != nil {
			t.Errorf("%s:%d writes an audit line by hand: use audit.Success or audit.Failure", path, bytes.Count(b[:loc[0]], []byte("\n"))+1)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
