// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
)

var errLookupFailed = errors.New("connection refused")

// finder answers the account a call names: 42 for "mine", 7 for "theirs",
// a failed lookup for "fail", and none for anything else. It records what
// it was asked.
type finder struct {
	asked []string
}

func (f *finder) find(name string) (int64, error) {
	f.asked = append(f.asked, name)
	switch {
	case strings.Contains(name, "mine"):
		return 42, nil
	case strings.Contains(name, "theirs"):
		return 7, nil
	case strings.Contains(name, "fail"):
		return 0, errLookupFailed
	}
	return 0, nil
}

func (f *finder) Event(ctx context.Context, p slackctrl.SlackEventPayload) (int64, error) {
	if p.Event.Channel == "slow" {
		// A read that outlasts its deadline.
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return f.find("event:" + p.Event.Channel)
}

func (f *finder) Command(_ context.Context, cmd slackctrl.SlackCommand) (int64, error) {
	return f.find("command:" + cmd.ChannelID)
}

func (f *finder) Action(_ context.Context, actionID string) (int64, error) {
	return f.find("action:" + actionID)
}

const (
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)

func interactionBody(actionIDs ...string) string {
	var acts []string
	for _, id := range actionIDs {
		acts = append(acts, `{"action_id":"`+id+`"}`)
	}
	return "payload=" + url.QueryEscape(`{"type":"block_actions","actions":[`+strings.Join(acts, ",")+`]}`)
}

// Account reads each request as its handler does, and finds the account
// the controller would act for.
func TestAccount(t *testing.T) {
	for _, tc := range []struct {
		name, path, contentType, body string
		want                          int64
		err                           error
		asked                         string
	}{
		{"a mention", PathEvents, jsonType, `{"type":"event_callback","event":{"type":"app_mention","channel":"mine"}}`, 42, nil, "event:mine"},
		{"url_verification", PathEvents, jsonType, `{"type":"url_verification","challenge":"c"}`, 0, nil, ""},
		{"an event that is not JSON", PathEvents, jsonType, `{`, 0, ErrUnreadable, ""},
		{"/t", PathCommands, formType, "command=%2Ft&text=ship&channel_id=mine", 42, nil, "command:mine"},
		{"/t in an unknown channel", PathCommands, formType, "command=%2Ft&channel_id=elsewhere", 0, nil, "command:elsewhere"},
		{"another command", PathCommands, formType, "command=%2Fx&channel_id=mine", 0, nil, ""},
		{"a command form it cannot parse", PathCommands, formType, "command=%zz", 0, ErrUnreadable, ""},
		{"a button", PathInteractions, formType, interactionBody("task_respond:mine:t:allow"), 42, nil, "action:task_respond:mine:t:allow"},
		{"a raw JSON button", PathInteractions, jsonType, `{"type":"block_actions","actions":[{"action_id":"task_permission:mine:t:r:allow"}]}`, 42, nil, "action:task_permission:mine:t:r:allow"},
		{"the card's link and an unknown button", PathInteractions, formType, interactionBody(slacksvc.OpenActionID, "other:mine:x"), 0, nil, ""},
		{"buttons of one account", PathInteractions, formType, interactionBody("task_respond:none:t:allow", "task_respond:mine:t:allow", "task_permission:mine:t:r:allow"), 42, nil, "action:task_respond:none:t:allow,action:task_respond:mine:t:allow,action:task_permission:mine:t:r:allow"},
		{"buttons of two accounts", PathInteractions, formType, interactionBody("task_respond:mine:t:allow", "task_respond:theirs:t:allow"), 0, ErrUnreadable, "action:task_respond:mine:t:allow,action:task_respond:theirs:t:allow"},
		{"a button whose lookup failed", PathInteractions, formType, interactionBody("task_respond:fail:t:allow"), 0, errLookupFailed, "action:task_respond:fail:t:allow"},
		{"not block_actions", PathInteractions, formType, "payload=" + url.QueryEscape(`{"type":"view_submission"}`), 0, nil, ""},
		{"an interaction form it cannot parse", PathInteractions, formType, "payload=%zz", 0, ErrUnreadable, ""},
		{"an interaction that is not JSON", PathInteractions, jsonType, `{`, 0, ErrUnreadable, ""},
		{"a lookup that failed", PathCommands, formType, "command=%2Ft&channel_id=fail", 0, errLookupFailed, "command:fail"},
		{"a path Slack is never sent to", "/slack/oauth/callback", jsonType, `{}`, 0, ErrUnreadable, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &finder{}
			got, err := Account(context.Background(), f, tc.path, tc.contentType, []byte(tc.body))
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("Account = %d, %v; want %d, %v", got, err, tc.want, tc.err)
			}
			if asked := strings.Join(f.asked, ","); asked != tc.asked {
				t.Errorf("asked %q, want %q", asked, tc.asked)
			}
		})
	}
}

// ownerFixture serves the Slack routes wrapped by Owner, with the request's
// stamp read from its X-Test-Stamp header.
type ownerFixture struct {
	*fixture
	finder   *finder
	observed []string
}

func newOwnerFixture(observe bool) *ownerFixture {
	f := &ownerFixture{fixture: &fixture{mux: http.NewServeMux(), svc: &stubSlackService{}, ctrl: newStubController(), token: &stubTokenService{}}, finder: &finder{}}
	p := OwnerParams{
		SlackSvc: f.svc,
		Accounts: f.finder,
		Stamped: func(r *http.Request) (int64, bool) {
			switch r.Header.Get("X-Test-Stamp") {
			case "42":
				return 42, true
			case "7":
				return 7, true
			}
			return 0, false
		},
	}
	if observe {
		p.Observe = func(path, result string) { f.observed = append(f.observed, path+" "+result) }
	}
	New(Params{SlackCtrl: f.ctrl, SlackSvc: f.svc, TokenSvc: f.token, BaseURL: baseURL, Mux: f.mux, Wrap: Owner(p)})
	return f
}

func stamped(r *http.Request, account string) *http.Request {
	if account != "" {
		r.Header.Set("X-Test-Stamp", account)
	}
	return r
}

func mention(channel string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, PathEvents, strings.NewReader(`{"type":"event_callback","event":{"type":"app_mention","channel":"`+channel+`","thread_ts":"1.2","text":"hi"}}`))
	r.Header.Set("Content-Type", jsonType)
	return r
}

// A request stamped for the account it acts for runs once, as it always
// has; one acting for no account runs, stamped or not.
func TestOwnerHandlesItsOwnAccount(t *testing.T) {
	f := newOwnerFixture(true)
	if rr := f.serve(stamped(mention("mine"), "42")); rr.Code != http.StatusOK {
		t.Fatalf("answered %d", rr.Code)
	}
	if got := receive(t, f.ctrl.events); got.Event.Channel != "mine" {
		t.Errorf("the controller got %+v", got)
	}

	rr := f.serve(formRequest(PathCommands, url.Values{"command": {"/t"}, "text": {"ship"}, "channel_id": {"elsewhere"}}))
	if rr.Code != http.StatusOK || strings.Join(f.ctrl.slashArgs, ",") != "elsewhere,ship" {
		t.Errorf("a command for no account answered %d, ran %v", rr.Code, f.ctrl.slashArgs)
	}
	if strings.Join(f.observed, ",") != PathEvents+" handled,"+PathCommands+" none" {
		t.Errorf("observed %v", f.observed)
	}
	// The handler read the body the guard read, as Slack sent it.
	if len(f.svc.verified) != 4 {
		t.Errorf("verified %d times, want twice per request", len(f.svc.verified))
	}
	select {
	case ev := <-f.ctrl.events:
		t.Errorf("ran twice: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// A request for an account that is not the stamped one, or that carries no
// stamp, is refused with 503, and nothing of it runs.
func TestOwnerRefusesAnotherAccount(t *testing.T) {
	press := func() *http.Request {
		return formRequest(PathInteractions, url.Values{"payload": {`{"type":"block_actions","actions":[{"action_id":"task_permission:mine:t:r:allow"},{"action_id":"task_respond:mine:t:allow"}]}`}})
	}
	for _, tc := range []struct {
		name   string
		req    *http.Request
		result string
	}{
		{"an event stamped for another account", stamped(mention("mine"), "7"), PathEvents + " mismatch"},
		{"an event with no stamp", mention("mine"), PathEvents + " unstamped"},
		{"a command stamped for another account", stamped(formRequest(PathCommands, url.Values{"command": {"/t"}, "channel_id": {"mine"}}), "7"), PathCommands + " mismatch"},
		{"buttons stamped for another account", stamped(press(), "7"), PathInteractions + " mismatch"},
		{"buttons with no stamp", press(), PathInteractions + " unstamped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOwnerFixture(true)
			if rr := f.serve(tc.req); rr.Code != http.StatusServiceUnavailable {
				t.Errorf("answered %d, want 503", rr.Code)
			}
			if len(f.observed) != 1 || f.observed[0] != tc.result {
				t.Errorf("observed %v, want %s", f.observed, tc.result)
			}
			f.nothingRan(t)
		})
	}
}

func (f *ownerFixture) nothingRan(t *testing.T) {
	t.Helper()
	select {
	case ev := <-f.ctrl.events:
		t.Errorf("an event ran: %+v", ev)
	case a := <-f.ctrl.approvals:
		t.Errorf("an approval ran: %+v", a)
	case a := <-f.ctrl.permissions:
		t.Errorf("a permission ran: %+v", a)
	case <-time.After(50 * time.Millisecond):
	}
	if f.ctrl.slashArgs != nil {
		t.Errorf("a command ran: %v", f.ctrl.slashArgs)
	}
}

// What the guard cannot place: an unsigned request reaches the handler,
// which refuses it as it always has; one it cannot read is refused 400,
// and one whose lookup failed or outlasted AccountDeadline 503; none runs.
func TestOwnerUnsignedUnreadableAndFailed(t *testing.T) {
	f := newOwnerFixture(true)
	f.svc.verifyErr = errors.New("invalid signature")
	if rr := f.serve(stamped(mention("mine"), "42")); rr.Code != http.StatusUnauthorized {
		t.Errorf("an unsigned request answered %d", rr.Code)
	}
	if len(f.finder.asked) != 0 {
		t.Errorf("an unsigned request was looked up: %v", f.finder.asked)
	}
	f.svc.verifyErr = nil
	two := formRequest(PathInteractions, url.Values{"payload": {`{"type":"block_actions","actions":[{"action_id":"task_respond:mine:t:allow"},{"action_id":"task_respond:theirs:t:allow"}]}`}})
	if rr := f.serve(stamped(two, "42")); rr.Code != http.StatusBadRequest {
		t.Errorf("buttons of two accounts answered %d", rr.Code)
	}
	if rr := f.serve(stamped(mention("fail"), "42")); rr.Code != http.StatusServiceUnavailable {
		t.Errorf("a failed lookup answered %d", rr.Code)
	}
	start := time.Now()
	if rr := f.serve(stamped(mention("slow"), "42")); rr.Code != http.StatusServiceUnavailable {
		t.Errorf("a late lookup answered %d", rr.Code)
	}
	if took := time.Since(start); took > AccountDeadline+time.Second {
		t.Errorf("a late lookup took %v", took)
	}
	r := httptest.NewRequest(http.MethodPost, PathEvents, nil)
	r.Body = io.NopCloser(failingBody{})
	if rr := f.serve(r); rr.Code != http.StatusBadRequest {
		t.Errorf("a body that cannot be read answered %d", rr.Code)
	}
	want := PathEvents + " unsigned," + PathInteractions + " invalid," + PathEvents + " error," + PathEvents + " error"
	if got := strings.Join(f.observed, ","); got != want {
		t.Errorf("observed %s, want %s", got, want)
	}
	f.nothingRan(t)
}

// Only the signed POST routes are guarded: another method reaches the
// handler as it is, and the OAuth callback, a person's
// browser on its way to the web app, is never wrapped.
func TestOwnerGuardsOnlySignedPosts(t *testing.T) {
	f := newOwnerFixture(false)
	if rr := f.serve(httptest.NewRequest(http.MethodGet, PathEvents, nil)); rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET answered %d", rr.Code)
	}
	if rr := f.serve(httptest.NewRequest(http.MethodGet, "/slack/oauth/callback?code=c&state=s", nil)); rr.Code != http.StatusTemporaryRedirect {
		t.Errorf("the OAuth callback answered %d", rr.Code)
	}
	// No Observe: the guard still decides.
	if rr := f.serve(mention("mine")); rr.Code != http.StatusServiceUnavailable {
		t.Errorf("an unstamped request answered %d", rr.Code)
	}
	if len(f.finder.asked) != 1 {
		t.Errorf("looked up %v", f.finder.asked)
	}
}

// Lookup checks Slack's signature from the two headers the proxy passes
// on, and finds the account as Account does.
func TestLookup(t *testing.T) {
	svc := slacksvc.New(slacksvc.Config{Enabled: true, SigningSecret: "secret"})
	f := &finder{}
	l := Lookup{SlackSvc: svc, Accounts: f}
	body := []byte("command=%2Ft&channel_id=mine")
	ts, sig := signSlack("secret", body)
	if err := l.Verify(ts, sig, body); err != nil {
		t.Errorf("Slack's own signature: %v", err)
	}
	if err := l.Verify(ts, sig, []byte("command=%2Ft&channel_id=theirs")); err == nil {
		t.Error("a changed body verified")
	}
	if got, err := l.Account(context.Background(), PathCommands, formType, body); got != 42 || err != nil {
		t.Errorf("Account = %d, %v", got, err)
	}
}

// signSlack signs body as Slack does, now.
func signSlack(secret string, body []byte) (string, string) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":" + string(body)))
	return ts, "v0=" + hex.EncodeToString(mac.Sum(nil))
}
