// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	slackapi "github.com/slack-go/slack"
)

// enabledCfg is a configuration that IsEnabled accepts.
var enabledCfg = Config{
	Enabled:       true,
	SigningSecret: "signing-secret",
	ClientID:      "client-id",
	ClientSecret:  "client-secret",
}

// redirectTransport sends every request to the fake Slack API instead of
// slack.com. slack-go builds its clients with a zero http.Client, which uses
// http.DefaultTransport, so swapping that is the only way in.
type redirectTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme = rt.target.Scheme
	req.URL.Host = rt.target.Host
	req.Host = rt.target.Host
	return rt.base.RoundTrip(req)
}

// fakeSlackAPI is a stand-in for https://slack.com/api/. Each method answers
// with the JSON its handler returns, and every call is recorded.
type fakeSlackAPI struct {
	mu       sync.Mutex
	handlers map[string]func(form url.Values) string
	calls    []string
	forms    []url.Values
	server   *httptest.Server
}

func newFakeSlackAPI(t *testing.T, handlers map[string]func(form url.Values) string) *fakeSlackAPI {
	t.Helper()
	f := &fakeSlackAPI{handlers: handlers}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		method := strings.TrimPrefix(r.URL.Path, "/api/")
		f.mu.Lock()
		f.calls = append(f.calls, method)
		f.forms = append(f.forms, r.Form)
		h := f.handlers[method]
		f.mu.Unlock()
		if h == nil {
			http.Error(w, "unexpected method "+method, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(h(r.Form)))
	}))
	t.Cleanup(f.server.Close)

	target, _ := url.Parse(f.server.URL)
	orig := http.DefaultTransport
	http.DefaultTransport = redirectTransport{target: target, base: orig}
	t.Cleanup(func() { http.DefaultTransport = orig })
	return f
}

func (f *fakeSlackAPI) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func reply(s string) func(url.Values) string { return func(url.Values) string { return s } }

func TestIsEnabledNeedsTheFlagAndBothClientCredentials(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want bool
	}{
		{"all set", enabledCfg, true},
		{"flag off", Config{ClientID: "id", ClientSecret: "secret"}, false},
		{"no client id", Config{Enabled: true, ClientSecret: "secret"}, false},
		{"no client secret", Config{Enabled: true, ClientID: "id"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := New(tt.cfg).IsEnabled(); got != tt.want {
				t.Errorf("IsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClientIDIsTheConfiguredOne(t *testing.T) {
	if got := New(enabledCfg).ClientID(); got != "client-id" {
		t.Errorf("ClientID() = %q, want client-id", got)
	}
}

func TestADisabledServiceRefusesEveryCall(t *testing.T) {
	// No fake API: a disabled service must not reach the network at all.
	svc := New(Config{})
	ctx := context.Background()

	if _, err := svc.CreatePrivateChannel(ctx, "tok", "name"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("CreatePrivateChannel err = %v, want disabled", err)
	}
	if err := svc.InviteUsersToChannel(ctx, "tok", "C1", []string{"U1"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("InviteUsersToChannel err = %v, want disabled", err)
	}
	if _, err := svc.PostMessage(ctx, "tok", "C1", nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("PostMessage err = %v, want disabled", err)
	}
	if _, err := svc.PostThreadReply(ctx, "tok", "C1", "1.1", nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("PostThreadReply err = %v, want disabled", err)
	}
	if err := svc.UpdateMessage(ctx, "tok", "C1", "1.1", nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("UpdateMessage err = %v, want disabled", err)
	}
	if _, _, err := svc.TeamOf(ctx, "xoxb"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("TeamOf err = %v, want disabled", err)
	}
	if _, err := svc.ExchangeCode(ctx, "code", "https://x/cb"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("ExchangeCode err = %v, want disabled", err)
	}
}

func TestCreatePrivateChannelReturnsTheNewChannel(t *testing.T) {
	api := newFakeSlackAPI(t, map[string]func(url.Values) string{
		"conversations.create": func(form url.Values) string {
			if form.Get("name") != "agentrq-demo" || form.Get("is_private") != "true" {
				return `{"ok":false,"error":"unexpected_params"}`
			}
			return `{"ok":true,"channel":{"id":"C_NEW","name":"agentrq-demo"}}`
		},
	})

	id, err := New(enabledCfg).CreatePrivateChannel(context.Background(), "xoxb", "agentrq-demo")
	if err != nil {
		t.Fatalf("CreatePrivateChannel: %v", err)
	}
	if id != "C_NEW" {
		t.Errorf("channel = %q, want C_NEW", id)
	}
	if got := api.methods(); len(got) != 1 {
		t.Errorf("calls = %v, want a single conversations.create", got)
	}
}

func TestCreatePrivateChannelFailsOnAnErrorOtherThanNameTaken(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"conversations.create": reply(`{"ok":false,"error":"restricted_action"}`),
	})

	_, err := New(enabledCfg).CreatePrivateChannel(context.Background(), "xoxb", "agentrq-demo")
	if err == nil || !strings.Contains(err.Error(), "restricted_action") {
		t.Fatalf("err = %v, want restricted_action", err)
	}
}

func TestCreatePrivateChannelReusesATakenNameFoundOnALaterPage(t *testing.T) {
	api := newFakeSlackAPI(t, map[string]func(url.Values) string{
		"conversations.create": reply(`{"ok":false,"error":"name_taken"}`),
		"conversations.list": func(form url.Values) string {
			if form.Get("cursor") == "" {
				return `{"ok":true,"channels":[{"id":"C_OTHER","name":"other"}],"response_metadata":{"next_cursor":"page2"}}`
			}
			return `{"ok":true,"channels":[{"id":"C_OLD","name":"agentrq-demo"}],"response_metadata":{"next_cursor":""}}`
		},
	})

	id, err := New(enabledCfg).CreatePrivateChannel(context.Background(), "xoxb", "agentrq-demo")
	if err != nil {
		t.Fatalf("CreatePrivateChannel: %v", err)
	}
	if id != "C_OLD" {
		t.Errorf("channel = %q, want the existing C_OLD", id)
	}
	want := []string{"conversations.create", "conversations.list", "conversations.list"}
	if got := api.methods(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestCreatePrivateChannelFallsBackToAUniqueName(t *testing.T) {
	tests := []struct {
		name string
		list string
	}{
		{"the taken channel is not visible", `{"ok":true,"channels":[{"id":"C_OTHER","name":"other"}],"response_metadata":{"next_cursor":""}}`},
		{"listing is not allowed", `{"ok":false,"error":"missing_scope"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fallbackName string
			newFakeSlackAPI(t, map[string]func(url.Values) string{
				"conversations.create": func(form url.Values) string {
					if form.Get("name") == "agentrq-demo" {
						return `{"ok":false,"error":"name_taken"}`
					}
					fallbackName = form.Get("name")
					return `{"ok":true,"channel":{"id":"C_UNIQUE"}}`
				},
				"conversations.list": reply(tt.list),
			})

			id, err := New(enabledCfg).CreatePrivateChannel(context.Background(), "xoxb", "agentrq-demo")
			if err != nil {
				t.Fatalf("CreatePrivateChannel: %v", err)
			}
			if id != "C_UNIQUE" {
				t.Errorf("channel = %q, want C_UNIQUE", id)
			}
			suffix := strings.TrimPrefix(fallbackName, "agentrq-demo-")
			if suffix == fallbackName {
				t.Fatalf("fallback name %q does not extend the taken name", fallbackName)
			}
			if _, err := strconv.Atoi(suffix); err != nil {
				t.Errorf("fallback suffix %q is not numeric", suffix)
			}
		})
	}
}

func TestCreatePrivateChannelFailsWhenTheFallbackFailsToo(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"conversations.create": func(form url.Values) string {
			if form.Get("name") == "agentrq-demo" {
				return `{"ok":false,"error":"name_taken"}`
			}
			return `{"ok":false,"error":"too_many_channels"}`
		},
		"conversations.list": reply(`{"ok":false,"error":"missing_scope"}`),
	})

	_, err := New(enabledCfg).CreatePrivateChannel(context.Background(), "xoxb", "agentrq-demo")
	if err == nil || !strings.Contains(err.Error(), "fallback") || !strings.Contains(err.Error(), "too_many_channels") {
		t.Fatalf("err = %v, want the fallback failure", err)
	}
}

func TestInviteUsersToChannel(t *testing.T) {
	tests := []struct {
		name    string
		answer  string
		wantErr bool
	}{
		{"invited", `{"ok":true,"channel":{"id":"C1"}}`, false},
		{"already in the channel is not an error", `{"ok":false,"error":"already_in_channel"}`, false},
		{"any other failure is", `{"ok":false,"error":"user_not_found"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var users string
			newFakeSlackAPI(t, map[string]func(url.Values) string{
				"conversations.invite": func(form url.Values) string {
					users = form.Get("users")
					return tt.answer
				},
			})

			err := New(enabledCfg).InviteUsersToChannel(context.Background(), "xoxb", "C1", []string{"U1", "U2"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if users != "U1,U2" {
				t.Errorf("users = %q, want U1,U2", users)
			}
		})
	}
}

func TestPostMessageReturnsTheTimestamp(t *testing.T) {
	var form url.Values
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"chat.postMessage": func(f url.Values) string {
			form = f
			return `{"ok":true,"channel":"C1","ts":"111.222"}`
		},
	})

	ts, err := New(enabledCfg).PostMessage(context.Background(), "xoxb", "C1", BuildResultBlocks("hello"))
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}
	if ts != "111.222" {
		t.Errorf("ts = %q, want 111.222", ts)
	}
	if form.Get("channel") != "C1" || !strings.Contains(form.Get("blocks"), "hello") {
		t.Errorf("posted form = %v, want channel C1 and the blocks", form)
	}
	if form.Get("thread_ts") != "" {
		t.Errorf("a top-level message carried thread_ts %q", form.Get("thread_ts"))
	}
}

func TestPostMessageReportsTheSlackError(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"chat.postMessage": reply(`{"ok":false,"error":"channel_not_found"}`),
	})

	_, err := New(enabledCfg).PostMessage(context.Background(), "xoxb", "C1", BuildResultBlocks("hello"))
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Fatalf("err = %v, want channel_not_found", err)
	}
}

func TestPostThreadReplyPostsIntoTheThread(t *testing.T) {
	var form url.Values
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"chat.postMessage": func(f url.Values) string {
			form = f
			return `{"ok":true,"channel":"C1","ts":"333.444"}`
		},
	})

	ts, err := New(enabledCfg).PostThreadReply(context.Background(), "xoxb", "C1", "111.222", BuildResultBlocks("reply"))
	if err != nil {
		t.Fatalf("PostThreadReply: %v", err)
	}
	if ts != "333.444" {
		t.Errorf("ts = %q, want 333.444", ts)
	}
	if form.Get("thread_ts") != "111.222" {
		t.Errorf("thread_ts = %q, want 111.222", form.Get("thread_ts"))
	}
}

func TestPostThreadReplyReportsTheSlackError(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"chat.postMessage": reply(`{"ok":false,"error":"thread_not_found"}`),
	})

	_, err := New(enabledCfg).PostThreadReply(context.Background(), "xoxb", "C1", "111.222", BuildResultBlocks("reply"))
	if err == nil || !strings.Contains(err.Error(), "thread_not_found") {
		t.Fatalf("err = %v, want thread_not_found", err)
	}
}

// A press is answered at its own URL, to its presser alone, and only at
// Slack's.
func TestRespond(t *testing.T) {
	var got map[string]any
	var path string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	orig := http.DefaultTransport
	http.DefaultTransport = redirectTransport{target: target, base: orig}
	defer func() { http.DefaultTransport = orig }()

	svc, ctx := New(enabledCfg), context.Background()
	if err := svc.Respond(ctx, "https://hooks.slack.com/actions/T1/2/secret", "1.1", "hello"); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	if path != "/actions/T1/2/secret" || got["text"] != "hello" || got["response_type"] != "ephemeral" || got["replace_original"] != false || got["thread_ts"] != "1.1" {
		t.Errorf("sent %v to %s", got, path)
	}

	status = http.StatusNotFound
	if err := svc.Respond(ctx, "https://hooks.slack.com/actions/T1/2/secret", "", "hello"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v, want the failure without the URL", err)
	}
	// The URL stays out of an error of the request itself too.
	http.DefaultTransport = redirectTransport{target: &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, base: orig}
	if err := svc.Respond(ctx, "https://hooks.slack.com/actions/T1/2/secret", "", "hello"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v, want the failure without the URL", err)
	}

	for _, elsewhere := range []string{"", "http://hooks.slack.com/a", "https://example.com/a", "https://hooks.slack.com.example.com/a", "https://hooks.slack.com:8443/a", "://"} {
		if err := svc.Respond(ctx, elsewhere, "", "hello"); !errors.Is(err, errResponseURL) {
			t.Errorf("%q: err = %v, want it refused", elsewhere, err)
		}
	}
	if err := New(Config{}).Respond(ctx, "https://hooks.slack.com/a", "", "hello"); !errors.Is(err, errDisabled) {
		t.Errorf("err = %v, want disabled", err)
	}
}

func TestUpdateMessage(t *testing.T) {
	tests := []struct {
		name    string
		answer  string
		wantErr bool
	}{
		{"updated", `{"ok":true,"channel":"C1","ts":"111.222","text":""}`, false},
		{"refused", `{"ok":false,"error":"message_not_found"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var form url.Values
			newFakeSlackAPI(t, map[string]func(url.Values) string{
				"chat.update": func(f url.Values) string {
					form = f
					return tt.answer
				},
			})

			err := New(enabledCfg).UpdateMessage(context.Background(), "xoxb", "C1", "111.222", BuildResultBlocks("done"))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if form.Get("channel") != "C1" || form.Get("ts") != "111.222" {
				t.Errorf("update form = %v, want channel C1 ts 111.222", form)
			}
		})
	}
}

func TestExchangeCodeReturnsTheInstallation(t *testing.T) {
	var form url.Values
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"oauth.v2.access": func(f url.Values) string {
			form = f
			return `{"ok":true,"access_token":"xoxb-new","bot_user_id":"B1","team":{"id":"T1"},"enterprise":{"id":"E1"},"authed_user":{"id":"U1"}}`
		},
	})

	in, err := New(enabledCfg).ExchangeCode(context.Background(), "the-code", "https://app/slack/oauth/callback")
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	if want := (Installation{Token: "xoxb-new", TeamID: "T1", EnterpriseID: "E1", BotUserID: "B1", InstallerID: "U1"}); in != want {
		t.Errorf("got %+v, want %+v", in, want)
	}
	if form.Get("code") != "the-code" || form.Get("client_id") != "client-id" ||
		form.Get("client_secret") != "client-secret" || form.Get("redirect_uri") != "https://app/slack/oauth/callback" {
		t.Errorf("exchange form = %v", form)
	}
}

// An organisation-wide install names no team, and is the organisation's.
func TestExchangeCodeOfAnOrganisationWideInstall(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{
		"oauth.v2.access": reply(`{"ok":true,"access_token":"xoxb-org","bot_user_id":"B1","team":null,"enterprise":{"id":"E1"},"is_enterprise_install":true,"authed_user":{"id":"U1"}}`),
	})
	if in, err := New(enabledCfg).ExchangeCode(context.Background(), "code", "https://app/cb"); err != nil || in.TeamID != "E1" {
		t.Errorf("team = %q, %v; want the organisation", in.TeamID, err)
	}
}

func TestTeamOf(t *testing.T) {
	for _, tc := range []struct{ name, answer, team, organisation, err string }{
		{"an organisation's token", `{"ok":true,"team_id":"T1","enterprise_id":"E1"}`, "E1", "E1", ""},
		{"a team's token", `{"ok":true,"team_id":"T1"}`, "T1", "", ""},
		{"a token of no team", `{"ok":true}`, "", "", "names no team"},
		{"a revoked token", `{"ok":false,"error":"token_revoked"}`, "", "", "token_revoked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newFakeSlackAPI(t, map[string]func(url.Values) string{"auth.test": reply(tc.answer)})
			team, organisation, err := New(enabledCfg).TeamOf(context.Background(), "xoxb")
			if team != tc.team || organisation != tc.organisation || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q, %q, %v", team, organisation, err)
			}
		})
	}
}

func TestRetryAfterIsSlacksRateLimit(t *testing.T) {
	limited := fmt.Errorf("slack: auth revoke: %w", &slackapi.RateLimitedError{RetryAfter: 30 * time.Second})
	if wait, ok := RetryAfter(limited); !ok || wait != 30*time.Second {
		t.Errorf("%v, %v", wait, ok)
	}
	for _, err := range []error{nil, errors.New("slack: auth revoke: invalid_auth")} {
		if wait, ok := RetryAfter(err); ok || wait != 0 {
			t.Errorf("%v: %v, %v", err, wait, ok)
		}
	}
}

func TestRevokeToken(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		ok, dead     bool
	}{
		{"ended", `{"ok":true,"revoked":true}`, true, false},
		{"ended already", `{"ok":false,"error":"token_revoked"}`, false, true},
		{"its account is gone", `{"ok":false,"error":"account_inactive"}`, false, true},
		{"refused", `{"ok":false,"error":"invalid_auth"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSlackAPI(t, map[string]func(url.Values) string{"auth.revoke": reply(tc.answer)})
			err := New(enabledCfg).RevokeToken(context.Background(), "xoxb")
			if (err == nil) != tc.ok || IsTokenDead(err) != tc.dead {
				t.Errorf("err = %v, dead %v", err, IsTokenDead(err))
			}
			if !slices.Equal(api.methods(), []string{"auth.revoke"}) || api.forms[0].Get("token") != "xoxb" {
				t.Errorf("called %v with %v", api.methods(), api.forms)
			}
		})
	}
	if err := New(Config{}).RevokeToken(context.Background(), "xoxb"); err == nil {
		t.Error("a disabled service called Slack")
	}
}

func TestExchangeCodeFailures(t *testing.T) {
	tests := []struct {
		name    string
		answer  string
		wantErr string
	}{
		{"slack names the error", `{"ok":false,"error":"invalid_code"}`, "oauth exchange failed"},
		{"slack says no without a reason", `{"ok":false}`, "oauth exchange response error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newFakeSlackAPI(t, map[string]func(url.Values) string{
				"oauth.v2.access": reply(tt.answer),
			})

			_, err := New(enabledCfg).ExchangeCode(context.Background(), "code", "https://app/cb")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestExchangeCodeFailsWhenSlackIsUnreachable(t *testing.T) {
	api := newFakeSlackAPI(t, nil)
	api.server.Close()

	_, err := New(enabledCfg).ExchangeCode(context.Background(), "code", "https://app/cb")
	if err == nil || !strings.Contains(err.Error(), "oauth exchange failed") {
		t.Fatalf("err = %v, want oauth exchange failed", err)
	}
}

func signedRequest(secret, ts, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/slack/events", strings.NewReader(body))
	if ts != "" {
		r.Header.Set("X-Slack-Request-Timestamp", ts)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":" + body))
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return r
}

func TestVerifyRequest(t *testing.T) {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	old := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	body := `{"type":"event_callback"}`

	tests := []struct {
		name    string
		cfg     Config
		req     *http.Request
		wantErr string
	}{
		{"valid", enabledCfg, signedRequest("signing-secret", now, body), ""},
		{"no signing secret configured", Config{}, signedRequest("signing-secret", now, body), "signing secret not configured"},
		{"no timestamp", enabledCfg, signedRequest("signing-secret", "", body), "missing X-Slack-Request-Timestamp"},
		{"timestamp is not a number", enabledCfg, signedRequest("signing-secret", "yesterday", body), "invalid timestamp"},
		{"replayed request", enabledCfg, signedRequest("signing-secret", old, body), "too old"},
		{"signed with another secret", enabledCfg, signedRequest("other-secret", now, body), "invalid signature"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := New(tt.cfg).VerifyRequest(tt.req, []byte(body))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("VerifyRequest: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestVerifyRequestRejectsATamperedBody(t *testing.T) {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	r := signedRequest("signing-secret", now, `{"a":1}`)
	if err := New(enabledCfg).VerifyRequest(r, []byte(`{"a":2}`)); err == nil {
		t.Fatal("a body other than the signed one was accepted")
	}
}

func sectionText(t *testing.T, b slackapi.Block) string {
	t.Helper()
	s, ok := b.(*slackapi.SectionBlock)
	if !ok {
		t.Fatalf("block is %T, want *SectionBlock", b)
	}
	return s.Text.Text
}

func actionIDs(t *testing.T, b slackapi.Block) []string {
	t.Helper()
	a, ok := b.(*slackapi.ActionBlock)
	if !ok {
		t.Fatalf("block is %T, want *ActionBlock", b)
	}
	var ids []string
	for _, el := range a.Elements.ElementSet {
		ids = append(ids, el.(*slackapi.ButtonBlockElement).ActionID)
	}
	return ids
}

func TestBuildTaskBlocks(t *testing.T) {
	plain := BuildTaskBlocks("W", "T", "Fix <b>", "a & b", false)
	if len(plain) != 2 {
		t.Fatalf("blocks = %d, want header and divider only", len(plain))
	}
	if got := sectionText(t, plain[0]); !strings.Contains(got, "Fix &lt;b&gt;") || !strings.Contains(got, "a &amp; b") {
		t.Errorf("header = %q, want the title and body escaped", got)
	}

	withButtons := BuildTaskBlocks("W", "T", "title", "body", true)
	if len(withButtons) != 3 {
		t.Fatalf("blocks = %d, want header, divider and buttons", len(withButtons))
	}
	want := "task_respond:W:T:allow,task_respond:W:T:allow_all,task_respond:W:T:reject"
	if got := strings.Join(actionIDs(t, withButtons[2]), ","); got != want {
		t.Errorf("action ids = %q, want %q", got, want)
	}
}

func TestBuildMessageBlocksNamesTheSender(t *testing.T) {
	tests := []struct {
		sender string
		want   string
	}{
		{"agent", "🤖 *Agent:* hi &lt;there&gt;"},
		{"human", "👤 *Human:* hi &lt;there&gt;"},
		{"Ada", "👤 *Ada:* hi &lt;there&gt;"},
	}
	for _, tt := range tests {
		blocks := BuildMessageBlocks(tt.sender, "hi <there>")
		if got := sectionText(t, blocks[0]); got != tt.want {
			t.Errorf("sender %q: text = %q, want %q", tt.sender, got, tt.want)
		}
	}
}

func TestBuildSystemAndResultBlocksKeepMentions(t *testing.T) {
	if got := sectionText(t, BuildSystemMessageBlocks("ping <@U1>")[0]); got != "ping <@U1>" {
		t.Errorf("system text = %q, want the mention unescaped", got)
	}
	if got := sectionText(t, BuildResultBlocks("done by <@U1>")[0]); got != "done by <@U1>" {
		t.Errorf("result text = %q, want the mention unescaped", got)
	}
}

func TestBuildPermissionRequestBlocks(t *testing.T) {
	r := PermissionRequest{WorkspaceID: "W", TaskID: "T", CardID: "M", TaskURL: "https://x/t", Tool: "Bash", Label: "Command", Main: "ls", Args: "n: 1", Agent: "Lists", Whole: true}
	blocks := BuildPermissionRequestBlocks(r)
	if got := strings.Join(actionIDs(t, blocks[len(blocks)-1]), ","); got != "task_permission:W:T:M:allow,task_permission:W:T:M:deny" || len(blocks) != 7 {
		t.Errorf("whole: %d blocks, action ids %q", len(blocks), got)
	}
	r.Whole, r.Main = false, ""
	blocks = BuildPermissionRequestBlocks(r)
	if got := strings.Join(actionIDs(t, blocks[len(blocks)-1]), ","); got != "task_permission:W:T:M:deny,open_in_agentrq" || len(blocks) != 6 {
		t.Errorf("not whole: %d blocks, action ids %q", len(blocks), got)
	}
	r.Result = "✅ Allowed by <@U1>"
	blocks = BuildPermissionRequestBlocks(r)
	if len(blocks) != 6 || sectionText(t, blocks[3]) != wasNotWhole || sectionText(t, blocks[5]) != r.Result {
		t.Errorf("answered: %d blocks", len(blocks))
	}
	r.Args, r.Agent = "", ""
	if blocks = BuildPermissionRequestBlocks(r); len(blocks) != 3 || sectionText(t, blocks[1]) != hadNoInput {
		t.Errorf("answered, nothing sent: %d blocks", len(blocks))
	}
	r.Result = ""
	if blocks = BuildPermissionRequestBlocks(r); len(blocks) != 3 || sectionText(t, blocks[1]) != noInput {
		t.Errorf("nothing sent: %d blocks", len(blocks))
	}
}

func TestBuildChannelNameFromWorkspace(t *testing.T) {
	tests := []struct {
		name string
		in   string
		id   int64
		want string
	}{
		{"spaces and punctuation", "My Cool_Project! (v2)", 35, "agentrq-my-cool-project-v2-z"},
		{"edges trimmed", "--Hello--", 36, "agentrq-hello-10"},
		{"long name cut to sixty without a trailing hyphen", strings.Repeat("a", 59) + " bcd", 1, "agentrq-" + strings.Repeat("a", 59) + "-1"},
		{"a long id, eighty in all", strings.Repeat("a", 70), 1<<63 - 1, "agentrq-" + strings.Repeat("a", 58) + "-1y2p0ij32e8e7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BuildChannelNameFromWorkspace(tt.in, tt.id); got != tt.want {
				t.Errorf("BuildChannelNameFromWorkspace(%q, %d) = %q, want %q", tt.in, tt.id, got, tt.want)
			}
		})
	}
}

func TestTheCodeExchangeHasATimeLimit(t *testing.T) {
	was := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = was })
	limited := false
	http.DefaultTransport = roundTripper(func(r *http.Request) (*http.Response, error) {
		_, limited = r.Context().Deadline()
		return nil, context.Canceled
	})
	if _, err := New(enabledCfg).ExchangeCode(context.Background(), "code", "https://app/cb"); err == nil || !limited {
		t.Errorf("limited = %v, %v", limited, err)
	}
}

func TestOrganisationTeamsReadsEveryPage(t *testing.T) {
	api := newFakeSlackAPI(t, map[string]func(url.Values) string{"auth.teams.list": func(form url.Values) string {
		if form.Get("cursor") == "" {
			return `{"ok":true,"teams":[{"id":"T1"}],"response_metadata":{"next_cursor":"more"}}`
		}
		return `{"ok":true,"teams":[{"id":"T2"}]}`
	}})
	teams, err := New(enabledCfg).OrganisationTeams(context.Background(), "xoxb")
	if err != nil || !slices.Equal(teams, []string{"T1", "T2"}) || len(api.methods()) != 2 {
		t.Errorf("%v, %v after %v", teams, err, api.methods())
	}
}

func TestOrganisationTeamsSlackRefuses(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{"auth.teams.list": reply(`{"ok":false,"error":"invalid_auth"}`)})
	if teams, err := New(enabledCfg).OrganisationTeams(context.Background(), "xoxb"); err == nil || teams != nil {
		t.Errorf("a refusal: %v, %v", teams, err)
	}
}

func TestPostEphemeral(t *testing.T) {
	api := newFakeSlackAPI(t, map[string]func(url.Values) string{"chat.postEphemeral": reply(`{"ok":true,"message_ts":"1.2"}`)})
	if err := New(enabledCfg).PostEphemeral(context.Background(), "xoxb", "C1", "U9", "1.1", "no"); err != nil {
		t.Fatal(err)
	}
	f := api.forms[0]
	if f.Get("channel") != "C1" || f.Get("user") != "U9" || f.Get("thread_ts") != "1.1" || f.Get("text") != "no" {
		t.Errorf("sent %v", f)
	}
}

func TestPostEphemeralSlackRefuses(t *testing.T) {
	newFakeSlackAPI(t, map[string]func(url.Values) string{"chat.postEphemeral": reply(`{"ok":false,"error":"user_not_in_channel"}`)})
	if err := New(enabledCfg).PostEphemeral(context.Background(), "xoxb", "C1", "U9", "1.1", "no"); err == nil {
		t.Error("a refusal is not reported")
	}
}

func TestADisabledServiceAsksNothingOfAPersonsSide(t *testing.T) {
	svc, ctx := New(Config{}), context.Background()
	_, teams := svc.OrganisationTeams(ctx, "xoxb")
	for _, err := range []error{teams, svc.PostEphemeral(ctx, "xoxb", "C1", "U9", "1.1", "no")} {
		if err == nil {
			t.Error("a disabled service called Slack")
		}
	}
}

// A Slack that takes a refusal and never answers holds nobody for good.
func TestAPrivateRefusalSlackNeverAnswersGivesUp(t *testing.T) {
	held := make(chan struct{})
	newFakeSlackAPI(t, map[string]func(url.Values) string{"chat.postEphemeral": func(url.Values) string { <-held; return `{"ok":true}` }})
	t.Cleanup(func() { close(held) }) // before the server closes, which waits for it
	orig := postTimeout
	postTimeout = 50 * time.Millisecond
	t.Cleanup(func() { postTimeout = orig })
	if err := New(enabledCfg).PostEphemeral(context.Background(), "xoxb", "C1", "U9", "1.1", "no"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestFileInfo(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		want         File
		is           error
		fails        bool
		says         string
	}{
		{name: "a file", answer: `{"ok":true,"file":{"id":"F1","name":"a.txt","mimetype":"text/plain","url_private_download":"https://files.slack.com/a","permalink":"https://team.slack.com/a","size":7}}`,
			want: File{Name: "a.txt", MimeType: "text/plain", URLPrivateDownload: "https://files.slack.com/a", Permalink: "https://team.slack.com/a", Size: 7}},
		{name: "a token that may not read files", answer: `{"ok":false,"error":"missing_scope","needed":"files:read"}`, is: ErrNoFileAccess, fails: true},
		{name: "no such file", answer: `{"ok":false,"error":"file_not_found"}`, fails: true, says: "file_not_found"},
		{name: "no answer of Slack's", answer: `<html>`, fails: true, says: "the request failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSlackAPI(t, map[string]func(url.Values) string{"files.info": reply(tc.answer)})
			got, err := New(enabledCfg).FileInfo(context.Background(), "xoxb", "F1")
			if got != tc.want || (err != nil) != tc.fails || (tc.is != nil) != errors.Is(err, ErrNoFileAccess) {
				t.Errorf("%+v, %v", got, err)
			}
			if err != nil && !strings.Contains(err.Error(), tc.says) {
				t.Errorf("says %v", err)
			}
			if api.forms[0].Get("file") != "F1" {
				t.Errorf("asked %v", api.forms)
			}
		})
	}
	if _, err := New(Config{}).FileInfo(context.Background(), "xoxb", "F1"); err == nil {
		t.Error("a disabled service called Slack")
	}
}

// A Slack that takes a post and never answers holds nobody for good.
func TestAPostSlackNeverAnswersGivesUp(t *testing.T) {
	held := make(chan struct{})
	wait := func(url.Values) string { <-held; return `{"ok":true}` }
	newFakeSlackAPI(t, map[string]func(url.Values) string{"chat.postMessage": wait, "chat.postEphemeral": wait, "chat.update": wait})
	t.Cleanup(func() { close(held) }) // before the server closes, which waits for them
	orig := postTimeout
	postTimeout = 50 * time.Millisecond
	t.Cleanup(func() { postTimeout = orig })
	svc, ctx := New(enabledCfg), context.Background()
	_, posted := svc.PostMessage(ctx, "xoxb", "C1", nil)
	_, replied := svc.PostThreadReply(ctx, "xoxb", "C1", "1.1", nil)
	for i, err := range []error{posted, replied, svc.PostEphemeral(ctx, "xoxb", "C1", "U9", "1.1", "no"), svc.UpdateMessage(ctx, "xoxb", "C1", "1.1", nil)} {
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("call %d: %v", i, err)
		}
	}
}

func TestCheckChannel(t *testing.T) {
	for _, tc := range []struct {
		name, answer   string
		fails, missing bool
	}{
		{"one the token reads", `{"ok":true,"channel":{"id":"C1"}}`, false, false},
		{"one it does not find", `{"ok":false,"error":"channel_not_found"}`, true, false},
		{"one it may not read", `{"ok":false,"error":"missing_scope"}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeSlackAPI(t, map[string]func(url.Values) string{"conversations.info": reply(tc.answer)})
			err := New(enabledCfg).CheckChannel(context.Background(), "xoxb", "C1")
			if (err != nil) != tc.fails || IsMissingScope(err) != tc.missing || api.forms[0].Get("channel") != "C1" {
				t.Errorf("%v, %v", err, api.forms)
			}
		})
	}
	if err := New(Config{}).CheckChannel(context.Background(), "xoxb", "C1"); err == nil {
		t.Error("a disabled service called Slack")
	}
}
