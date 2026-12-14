// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/gofiber/fiber/v3"
)

// slackRecorder is the Slack controller itself, recording what reaches it.
type slackRecorder struct {
	slackctrl.Controller
	calls []string
	err   error
}

func (s *slackRecorder) HandleSlackEvent(_ context.Context, p slackctrl.SlackEventPayload) error {
	s.calls = append(s.calls, "event:"+p.Event.Text)
	return s.err
}

func (s *slackRecorder) HandleSlashCommand(_ context.Context, channelID, text string) (string, bool, error) {
	s.calls = append(s.calls, "command:"+channelID+":"+text)
	return "🚀 " + text, false, s.err
}

func (s *slackRecorder) HandleTaskApproval(_ context.Context, a slackctrl.SlackBlockAction) error {
	s.calls = append(s.calls, "approval:"+a.ActionID+":"+a.UserID)
	return s.err
}

func (s *slackRecorder) HandleMCPPermission(_ context.Context, a slackctrl.SlackBlockAction) error {
	s.calls = append(s.calls, "permission:"+a.ActionID+":"+a.UserID)
	return s.err
}

// slackAccounts finds account 42 for every call, but 7 for one naming
// "other" and none for one naming "none".
type slackAccounts struct{}

func (slackAccounts) account(name string) int64 {
	switch {
	case strings.Contains(name, "other"):
		return 7
	case strings.Contains(name, "none"):
		return 0
	}
	return 42
}

func (a slackAccounts) Event(_ context.Context, p slackctrl.SlackEventPayload) int64 {
	return a.account(p.Event.Channel)
}

func (a slackAccounts) Command(_ context.Context, channelID string) int64 {
	return a.account(channelID)
}

func (a slackAccounts) Action(_ context.Context, actionID string) int64 {
	return a.account(actionID)
}

// newSlackApp serves the Slack routes with no signature check in front,
// running each background call at once.
func newSlackApp(rec *slackRecorder, observed *[]string) *fiber.App {
	app := fiber.New()
	observe := func(path, where string) { *observed = append(*observed, path+" "+where) }
	Slack(SlackParams{Routes: app.Group(Prefix), Ctrl: rec, Accounts: slackAccounts{}, Observe: observe, Go: func(f func()) { f() }})
	return app
}

// post sends a call as signed for account 42.
func post(t *testing.T, app *fiber.App, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set(clusterauth.HeaderAccount, "42")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// Each call re-sent here runs on the Slack controller itself: events and
// buttons are taken at once, a slash command answers with its reply.
func TestSlackCallsRunOnTheController(t *testing.T) {
	rec := &slackRecorder{}
	var observed []string
	app := newSlackApp(rec, &observed)

	if code, _ := post(t, app, slackctrl.HomeEvents, `{"type":"event_callback","event":{"type":"app_mention","text":"hi"}}`); code != http.StatusAccepted {
		t.Errorf("event = %d", code)
	}
	if code, _ := post(t, app, slackctrl.HomeApprovals, `{"actionId":"task_respond:w:t:allow","userId":"U1"}`); code != http.StatusAccepted {
		t.Errorf("approval = %d", code)
	}
	if code, _ := post(t, app, slackctrl.HomePermissions, `{"actionId":"task_permission:w:t:r:deny","userId":"U2"}`); code != http.StatusAccepted {
		t.Errorf("permission = %d", code)
	}
	code, body := post(t, app, slackctrl.HomeCommands, `{"channelId":"C1","text":"ship"}`)
	if code != http.StatusOK || body != `{"text":"🚀 ship","ephemeral":false}` {
		t.Errorf("command = %d %s", code, body)
	}
	want := "event:hi,approval:task_respond:w:t:allow:U1,permission:task_permission:w:t:r:deny:U2,command:C1:ship"
	if got := strings.Join(rec.calls, ","); got != want {
		t.Errorf("calls = %s", got)
	}
	if len(observed) != 4 || observed[0] != slackctrl.HomeEvents+" received" {
		t.Errorf("observed %v", observed)
	}
}

// The controller's errors: a command's comes back with its reply, the
// others are logged, since Slack was answered already.
func TestSlackCallErrors(t *testing.T) {
	rec := &slackRecorder{err: errors.New("boom")}
	var observed []string
	app := newSlackApp(rec, &observed)
	_, body := post(t, app, slackctrl.HomeCommands, `{"channelId":"C1","text":"x"}`)
	if body != `{"text":"🚀 x","ephemeral":false,"error":"boom"}` {
		t.Errorf("command = %s", body)
	}
	for _, path := range []string{slackctrl.HomeEvents, slackctrl.HomeApprovals, slackctrl.HomePermissions} {
		if code, _ := post(t, app, path, `{}`); code != http.StatusAccepted {
			t.Errorf("%s = %d", path, code)
		}
	}
	if len(rec.calls) != 4 {
		t.Errorf("calls = %v", rec.calls)
	}
}

// A body that is not the call is refused, and nothing runs.
func TestSlackCallsRefuseABadBody(t *testing.T) {
	rec := &slackRecorder{}
	var observed []string
	app := newSlackApp(rec, &observed)
	for _, path := range []string{slackctrl.HomeEvents, slackctrl.HomeCommands, slackctrl.HomeApprovals, slackctrl.HomePermissions} {
		if code, _ := post(t, app, path, `not json`); code != http.StatusBadRequest {
			t.Errorf("%s = %d", path, code)
		}
	}
	if len(rec.calls) != 0 || len(observed) != 0 {
		t.Errorf("calls %v, observed %v", rec.calls, observed)
	}
}

// A call whose body acts for another account than the signed one, or for
// none, is refused before anything runs, and counted as refused.
func TestSlackCallsRefuseAnotherAccount(t *testing.T) {
	rec := &slackRecorder{}
	var observed []string
	app := newSlackApp(rec, &observed)
	for _, name := range []string{"other", "none"} {
		calls := map[string]string{
			slackctrl.HomeEvents:      `{"event":{"type":"app_mention","channel":"` + name + `","thread_ts":"1.2"}}`,
			slackctrl.HomeCommands:    `{"channelId":"` + name + `","text":"x"}`,
			slackctrl.HomeApprovals:   `{"actionId":"task_respond:` + name + `:t:allow"}`,
			slackctrl.HomePermissions: `{"actionId":"task_permission:` + name + `:t:r:allow"}`,
		}
		for path, body := range calls {
			code, answer := post(t, app, path, body)
			if code != http.StatusBadRequest || !strings.Contains(answer, ErrorAccountMismatch) {
				t.Errorf("%s for %s = %d %s", path, name, code, answer)
			}
		}
	}
	if len(rec.calls) != 0 {
		t.Errorf("ran %v", rec.calls)
	}
	if len(observed) != 8 || !strings.HasSuffix(observed[0], " "+slackctrl.HomeRefused) {
		t.Errorf("observed %v", observed)
	}
}

// Without Observe or Go, a call is counted nowhere and runs in the
// background; behind New, only a signed call reaches it.
func TestSlackCallsDefaultsAndSignature(t *testing.T) {
	ran := make(chan string, 1)
	rec := &slackRecorder{}
	auth := clusterauth.New(clusterauth.Params{Secret: "internalapi-slack-secret-0123456789", From: "agentrq-0"})
	app := fiber.New()
	_, routes := New(Params{Router: app, Auth: auth, InstanceID: "agentrq-0"})
	Slack(SlackParams{Routes: routes, Ctrl: &backgroundSlack{slackRecorder: rec, ran: ran}, Accounts: slackAccounts{}})

	if code, _ := post(t, app, slackctrl.HomeEvents, `{}`); code != http.StatusBadRequest {
		t.Errorf("an unsigned call = %d, want the protocol refusal", code)
	}
	body := `{"event":{"text":"signed"}}`
	req := httptest.NewRequest(http.MethodPost, slackctrl.HomeEvents, strings.NewReader(body))
	signer := clusterauth.New(clusterauth.Params{Secret: "internalapi-slack-secret-0123456789", From: "proxy:rp-0"})
	req.Header = signer.Sign(context.Background(), http.MethodPost, slackctrl.HomeEvents, "42", []byte(body))
	res, err := app.Test(req)
	if err != nil || res.StatusCode != http.StatusAccepted {
		t.Fatalf("signed call = %v %v", res, err)
	}
	select {
	case got := <-ran:
		if got != "signed" {
			t.Errorf("ran %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the event never ran")
	}
}

type backgroundSlack struct {
	*slackRecorder
	ran chan string
}

func (b *backgroundSlack) HandleSlackEvent(_ context.Context, p slackctrl.SlackEventPayload) error {
	b.ran <- p.Event.Text
	return nil
}
