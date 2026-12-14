// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

var errTestUnreadable = errors.New("unreadable")

// slackLookup verifies a signature of "good" only, and answers the account
// its body names: "42", "none", "unreadable", or "fail".
type slackLookup struct {
	deadline time.Duration
	calls    []string
}

func (l *slackLookup) Verify(timestamp, signature string, body []byte) error {
	if signature != "good" || timestamp != "1700000000" {
		return errors.New("invalid signature")
	}
	return nil
}

func (l *slackLookup) Account(ctx context.Context, path, contentType string, body []byte) (int64, error) {
	l.calls = append(l.calls, path+" "+contentType+" "+string(body))
	if d, ok := ctx.Deadline(); ok {
		l.deadline = time.Until(d)
	}
	switch string(body) {
	case "42":
		return 42, nil
	case "unreadable":
		return 0, errTestUnreadable
	case "fail":
		return 0, errors.New("connection refused")
	}
	return 0, nil
}

func newSlackLookupApp(l *slackLookup, observed *[]string) *fiber.App {
	app := fiber.New()
	p := SlackParams{Routes: app.Group(Prefix), Lookup: l, Unreadable: errTestUnreadable}
	if observed != nil {
		p.Observe = func(path, result string) { *observed = append(*observed, path+" "+result) }
	}
	Slack(p)
	return app
}

func slackLookupBody(signature, body string) string {
	return `{"path":"/slack/events","contentType":"application/json","timestamp":"1700000000","signature":"` + signature + `","body":"` + base64.StdEncoding.EncodeToString([]byte(body)) + `"}`
}

func postLookup(t *testing.T, app *fiber.App, body string) (int, string, string) {
	t.Helper()
	res, err := app.Test(httptest.NewRequest(http.MethodPost, SlackAccountPath, strings.NewReader(body)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header.Get(fiber.HeaderContentType)
}

// The lookup answers each case the cluster proxy routes by: the account's
// owner, no account, Slack's signature failing, and a body it cannot read.
func TestSlackAccountAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, body, want, result string
		status                   int
	}{
		{"an account", slackLookupBody("good", "42"), `{"account":"42"}`, "/slack/events account", 200},
		{"no account", slackLookupBody("good", "none"), `{"account":""}`, "/slack/events none", 200},
		{"Slack's signature failing", slackLookupBody("forged", "42"), ``, "/slack/events unsigned", 401},
		{"a body it cannot read", slackLookupBody("good", "unreadable"), `{"error":"cluster_slack_invalid"}`, "/slack/events invalid", 400},
		{"not JSON", `{`, `{"error":"cluster_slack_invalid"}`, " invalid", 400},
		{"not base64", `{"signature":"good","body":"%%"}`, `{"error":"cluster_slack_invalid"}`, " invalid", 400},
		{"a lookup that failed", slackLookupBody("good", "fail"), ``, "/slack/events error", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var observed []string
			l := &slackLookup{}
			code, body, contentType := postLookup(t, newSlackLookupApp(l, &observed), tc.body)
			if code != tc.status || body != tc.want {
				t.Errorf("answered %d %s, want %d %s", code, body, tc.status, tc.want)
			}
			if body != "" && contentType != fiber.MIMEApplicationJSON {
				t.Errorf("Content-Type %q", contentType)
			}
			if len(observed) != 1 || observed[0] != tc.result {
				t.Errorf("observed %v, want %s", observed, tc.result)
			}
		})
	}
}

// Slack's signature is checked before anything is looked up, and the
// lookup is bounded well within the proxy's wait; the request reaches it
// as Slack sent it.
func TestSlackAccountVerifiesFirstAndIsBounded(t *testing.T) {
	l := &slackLookup{}
	app := newSlackLookupApp(l, nil)
	if code, _, _ := postLookup(t, app, slackLookupBody("forged", "42")); code != 401 || len(l.calls) != 0 {
		t.Fatalf("a forged request answered %d, looked up %v", code, l.calls)
	}
	if code, _, _ := postLookup(t, app, slackLookupBody("good", "42")); code != 200 {
		t.Fatalf("answered %d", code)
	}
	if len(l.calls) != 1 || l.calls[0] != "/slack/events application/json 42" {
		t.Errorf("looked up %v", l.calls)
	}
	if l.deadline <= 0 || l.deadline > SlackAccountDeadline {
		t.Errorf("deadline %v, want within %v", l.deadline, SlackAccountDeadline)
	}
}
